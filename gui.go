package main

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

//go:embed web/index.html
var indexHTML []byte

const guiPort = 47615

type savedScan struct {
	Folder   string    `json:"folder"`
	Finished time.Time `json:"finished"`
	Stopped  bool      `json:"stopped"`
	Options  Options   `json:"options"`
	Results  []*Result `json:"results"`
	Report   string    `json:"report"`
	CSV      string    `json:"csv"`
}

type App struct {
	mu      sync.Mutex
	token   string
	tools   *Tools
	updater *Updater
	restart func(newExe string)

	prefill     string
	prefillSeq  int
	browserMode bool
	settings    Options
	ignored     map[string]bool

	gen      int
	results  []*Result
	prog     Progress
	running  bool
	cancel   context.CancelFunc
	notices  []string
	started  time.Time
	finished time.Time
	folder   string
	scanOpts Options
	report   string
	csv      string
	errMsg   string
}

func dataPath(name string) string { return filepath.Join(appDataDir(), name) }

func loadJSON(name string, v any) bool {
	b, err := os.ReadFile(dataPath(name))
	return err == nil && json.Unmarshal(b, v) == nil
}

func saveJSON(name string, v any) {
	os.MkdirAll(appDataDir(), 0755)
	if b, err := json.MarshalIndent(v, "", " "); err == nil {
		tmp := dataPath(name + ".tmp")
		if os.WriteFile(tmp, b, 0644) == nil {
			os.Rename(tmp, dataPath(name))
		}
	}
}

func newApp(tools *Tools) *App {
	a := &App{tools: tools, updater: NewUpdater(), settings: defaultOptions(), ignored: map[string]bool{}}
	loadJSON("settings.json", &a.settings)
	loadJSON("ignored.json", &a.ignored)
	var tok struct{ Token string }
	if loadJSON("session.json", &tok) && len(tok.Token) == 32 {
		a.token = tok.Token
	} else {
		b := make([]byte, 16)
		rand.Read(b)
		a.token = hex.EncodeToString(b)
		saveJSON("session.json", map[string]string{"Token": a.token})
	}
	var last savedScan
	if loadJSON("last-scan.json", &last) {
		a.results, a.folder, a.finished, a.scanOpts = last.Results, last.Folder, last.Finished, last.Options
		a.report, a.csv = last.Report, last.CSV
		a.prog = Progress{Phase: "done", Done: len(last.Results), Total: len(last.Results)}
		if last.Stopped {
			a.prog.Phase = "stopped"
		}
	}
	return a
}

// runGUI opens FilmCheck's window. The app inside it talks to a small
// server on this computer only (127.0.0.1), which does the actual work.
// folder, if given (a folder dragged onto filmcheck.exe), is filled in.
func runGUI(afterUpdate bool, folder string) int {
	tools := NewTools()
	app := newApp(tools)
	logf("starting version %s (after update: %v)", version, afterUpdate)

	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", guiPort))
	for i := 0; err != nil && afterUpdate && i < 240; i++ {
		// the previous version is still letting go of the port
		if i == 0 {
			logf("port busy, waiting: %v", err)
		}
		time.Sleep(250 * time.Millisecond)
		ln, err = net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", guiPort))
	}
	if err != nil {
		logf("port %d unavailable: %v", guiPort, err)
		// Probably already open: bring that window forward instead.
		if alreadyRunning(app.token) {
			showExisting(app.token, folder)
			return 0
		}
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			messageBox("FilmCheck", "FilmCheck couldn't start: "+err.Error())
			return 1
		}
	}
	addr := ln.Addr().(*net.TCPAddr)
	logf("listening on port %d", addr.Port)
	u := fmt.Sprintf("http://127.0.0.1:%d/?t=%s", addr.Port, app.token)
	if folder != "" {
		app.setPrefill(folder)
	}

	if !tools.FFReady() {
		go tools.DownloadFFmpeg()
	}

	srv := &http.Server{Handler: app.routes(addr.Port)}
	app.restart = func(newExe string) {
		// Let go of the port, start the new version, then close.
		srv.Close()
		ln.Close()
		time.Sleep(300 * time.Millisecond)
		err := startDetached(newExe, "-after-update")
		logf("restarting as %s: %v", newExe, err)
		if err != nil {
			messageBox("FilmCheck", "The update is installed, but FilmCheck couldn't restart by itself. Please open filmcheck.exe again.")
		}
		os.Exit(0)
	}
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			logf("server stopped: %v", err)
		}
	}()
	go func() { // check for updates now, then every 6 hours
		for {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			app.updater.Check(ctx)
			cancel()
			time.Sleep(6 * time.Hour)
		}
	}()

	if showWindow(u) {
		// Window closed: stop any scan and give its helpers a moment to finish.
		app.stopScan()
		for i := 0; i < 50; i++ {
			app.mu.Lock()
			running := app.running
			app.mu.Unlock()
			if !running {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		return 0
	}
	// No window available (very old Windows without WebView2): use the browser.
	app.mu.Lock()
	app.browserMode = true
	app.mu.Unlock()
	fmt.Println("FilmCheck is running at", u)
	if err := openURL(u); err != nil {
		messageBox("FilmCheck", "Open this address in your web browser:\n"+u)
	}
	select {} // keep serving until "Quit" is clicked in the page
}

func showExisting(token, folder string) {
	b, _ := json.Marshal(map[string]string{"Folder": folder})
	req, _ := http.NewRequest("POST", fmt.Sprintf("http://127.0.0.1:%d/api/show", guiPort), strings.NewReader(string(b)))
	req.Header.Set("X-Token", token)
	req.Header.Set("Content-Type", "application/json")
	if resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req); err == nil {
		resp.Body.Close()
	}
}

func (a *App) setPrefill(folder string) {
	a.mu.Lock()
	a.prefill = folder
	a.prefillSeq++
	a.mu.Unlock()
}

func (a *App) stopScan() {
	a.mu.Lock()
	if a.cancel != nil {
		a.cancel()
	}
	a.mu.Unlock()
}

func alreadyRunning(token string) bool {
	c := &http.Client{Timeout: 2 * time.Second}
	resp, err := c.Get(fmt.Sprintf("http://127.0.0.1:%d/api/hello", guiPort))
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 100))
	return strings.HasPrefix(string(b), "filmcheck")
}

func (a *App) routes(port int) http.Handler {
	mux := http.NewServeMux()
	okHosts := map[string]bool{fmt.Sprintf("127.0.0.1:%d", port): true, fmt.Sprintf("localhost:%d", port): true}

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(indexHTML)
	})
	mux.HandleFunc("/api/hello", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "filmcheck") })

	api := func(path string, h func(r *http.Request) (any, error)) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			// Only this page may use the API: blocks other websites and DNS-rebinding tricks.
			if !okHosts[r.Host] || r.Header.Get("X-Token") != a.token {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			if r.Method != http.MethodPost && path != "/api/state" {
				http.Error(w, "POST only", http.StatusMethodNotAllowed)
				return
			}
			v, err := h(r)
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			if err != nil {
				w.WriteHeader(400)
				json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
				return
			}
			json.NewEncoder(w).Encode(v)
		})
	}

	api("/api/state", a.apiState)
	api("/api/scan", a.apiScan)
	api("/api/stop", func(r *http.Request) (any, error) {
		a.mu.Lock()
		if a.cancel != nil {
			a.cancel()
		}
		a.mu.Unlock()
		return "ok", nil
	})
	api("/api/settings", func(r *http.Request) (any, error) {
		var o Options
		if err := json.NewDecoder(r.Body).Decode(&o); err != nil {
			return nil, err
		}
		a.mu.Lock()
		a.settings = o
		saveJSON("settings.json", o)
		a.mu.Unlock()
		return "ok", nil
	})
	api("/api/pick", func(r *http.Request) (any, error) {
		var req struct{ Start string }
		json.NewDecoder(r.Body).Decode(&req)
		p, err := pickFolder(req.Start)
		return map[string]string{"folder": p}, err
	})
	api("/api/open", func(r *http.Request) (any, error) {
		var req struct{ Path, How string }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			return nil, err
		}
		a.mu.Lock()
		switch req.Path {
		case ":report":
			req.Path = a.report
		case ":csv":
			req.Path = a.csv
		}
		a.mu.Unlock()
		if req.Path == "" {
			return nil, fmt.Errorf("nothing to open yet")
		}
		if _, err := os.Stat(req.Path); err != nil {
			return nil, fmt.Errorf("can't find it any more - was it moved or deleted?")
		}
		if req.How == "reveal" {
			return "ok", revealFile(req.Path)
		}
		return "ok", openFile(req.Path)
	})
	api("/api/ignore", func(r *http.Request) (any, error) {
		var req struct {
			Path    string
			Ignored bool
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			return nil, err
		}
		a.mu.Lock()
		if req.Ignored {
			a.ignored[req.Path] = true
		} else {
			delete(a.ignored, req.Path)
		}
		saveJSON("ignored.json", a.ignored)
		a.mu.Unlock()
		return "ok", nil
	})
	api("/api/delete", func(r *http.Request) (any, error) {
		var req struct {
			Path string
			What string // "plan", "file" or "folder"
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			return nil, err
		}
		a.mu.Lock()
		running, root, results := a.running, a.folder, a.results
		a.mu.Unlock()
		if running {
			return nil, fmt.Errorf("wait for the scan to finish (or stop it), then delete")
		}
		if req.What == "plan" {
			return planDelete(root, results, req.Path)
		}
		gone, recycled, err := doDelete(root, results, req.Path, req.What == "folder")
		if err != nil {
			return nil, err
		}
		a.mu.Lock()
		if !a.running && a.folder == root {
			a.results = dropResults(a.results, gone)
			for k := range a.ignored {
				if k == gone || insideFolder(gone, k) {
					delete(a.ignored, k)
				}
			}
			saveJSON("ignored.json", a.ignored)
			a.gen++
			a.prog.Done, a.prog.Total = len(a.results), len(a.results)
			saveJSON("last-scan.json", savedScan{Folder: a.folder, Finished: a.finished, Stopped: a.prog.Phase == "stopped",
				Options: a.scanOpts, Results: a.results, Report: a.report, CSV: a.csv})
		}
		a.mu.Unlock()
		return map[string]any{"deleted": gone, "recycled": recycled}, nil
	})
	api("/api/show", func(r *http.Request) (any, error) {
		var req struct{ Folder string }
		json.NewDecoder(r.Body).Decode(&req)
		if req.Folder != "" {
			a.setPrefill(req.Folder)
		}
		bringToFront()
		return "ok", nil
	})
	api("/api/quit", func(r *http.Request) (any, error) {
		a.stopScan()
		go func() { time.Sleep(300 * time.Millisecond); os.Exit(0) }()
		return "ok", nil
	})
	api("/api/update", func(r *http.Request) (any, error) {
		var req struct{ What string }
		json.NewDecoder(r.Body).Decode(&req)
		if req.What == "check" {
			ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
			defer cancel()
			if err := a.updater.Check(ctx); err != nil {
				return nil, err
			}
			return a.updater.State(), nil
		}
		a.mu.Lock()
		running := a.running
		a.mu.Unlock()
		if running {
			return nil, fmt.Errorf("finish or stop the scan first, then install the update")
		}
		go func() {
			exe, err := a.updater.Install()
			logf("install update: %v", err)
			if err == nil && a.restart != nil {
				time.Sleep(700 * time.Millisecond) // let the page see "restarting"
				a.restart(exe)
			}
		}()
		return "ok", nil
	})
	api("/api/setup", func(r *http.Request) (any, error) {
		var req struct{ What string }
		json.NewDecoder(r.Body).Decode(&req)
		switch req.What {
		case "ffmpeg":
			go a.tools.DownloadFFmpeg()
		case "whisper":
			go a.tools.DownloadWhisper()
		case "recheck":
			a.tools.Refresh()
		}
		return "ok", nil
	})
	return mux
}

func (a *App) apiState(r *http.Request) (any, error) {
	since := 0
	gen := -1
	fmt.Sscanf(r.URL.Query().Get("since"), "%d", &since)
	fmt.Sscanf(r.URL.Query().Get("gen"), "%d", &gen)
	ff, wh := a.tools.Status()
	a.mu.Lock()
	defer a.mu.Unlock()
	reset := gen != a.gen || since > len(a.results) || since < 0
	if reset {
		since = 0
	}
	elapsed := 0.0
	if !a.started.IsZero() && a.running {
		elapsed = time.Since(a.started).Seconds()
	}
	return map[string]any{
		"version":     version,
		"update":      a.updater.State(),
		"prefill":     a.prefill,
		"prefillSeq":  a.prefillSeq,
		"browserMode": a.browserMode,
		"ffmpeg":      ff,
		"whisper":     wh,
		"settings":    a.settings,
		"ignored":     a.ignored,
		"running":     a.running,
		"progress":    a.prog,
		"elapsed":     elapsed,
		"folder":      a.folder,
		"finished":    a.finished,
		"report":      a.report,
		"error":       a.errMsg,
		"notices":     a.notices,
		"gen":         a.gen,
		"reset":       reset,
		"results":     a.results[since:],
		"count":       len(a.results),
	}, nil
}

func (a *App) apiScan(r *http.Request) (any, error) {
	var o Options
	if err := json.NewDecoder(r.Body).Decode(&o); err != nil {
		return nil, err
	}
	o.normalise()
	if o.Folder == "" {
		return nil, fmt.Errorf("choose the folder your films are in first")
	}
	if st, err := os.Stat(o.Folder); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("can't open %q - check the path, and that the NAS is switched on and connected", o.Folder)
	}
	if !a.tools.FFReady() {
		return nil, fmt.Errorf("still getting the video tools ready - wait for the download to finish")
	}
	if o.Listen && !a.tools.WhisperReady() {
		return nil, fmt.Errorf("the language listener isn't downloaded yet - click 'Download' next to it, or untick it")
	}
	a.mu.Lock()
	if a.running {
		a.mu.Unlock()
		return nil, fmt.Errorf("a scan is already running")
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	a.running = true
	a.gen++
	a.results = nil
	a.notices = nil
	a.errMsg = ""
	a.report, a.csv = "", ""
	a.folder = o.Folder
	a.scanOpts = o
	a.started = time.Now()
	a.prog = Progress{Phase: "listing"}
	saved := o
	saved.Folder = o.Folder
	a.settings = saved
	saveJSON("settings.json", saved)
	a.mu.Unlock()

	go func() {
		var lookup *RuntimeLookup
		if o.CheckRuntime {
			lookup = NewRuntimeLookup(o.TMDbKey)
			lookup.OnNotice = func(s string) { a.mu.Lock(); a.notices = append(a.notices, s); a.mu.Unlock() }
		}
		sc := &Scanner{opt: o, tools: a.tools, lookup: lookup}
		sc.OnResult = func(res *Result) { a.mu.Lock(); a.results = append(a.results, res); a.mu.Unlock() }
		sc.OnProg = func(p Progress) { a.mu.Lock(); a.prog = p; a.mu.Unlock() }
		lastSave := time.Now()
		go func() { // save the cache now and then, so a crash doesn't lose lookups
			for ctx.Err() == nil {
				time.Sleep(30 * time.Second)
				if lookup != nil && time.Since(lastSave) > 25*time.Second {
					lookup.Save()
				}
			}
		}()
		err := sc.Run(ctx)
		if lookup != nil {
			lookup.Save()
		}
		a.mu.Lock()
		if err != nil {
			a.errMsg = err.Error()
		}
		results := append([]*Result(nil), a.results...)
		stopped := ctx.Err() != nil
		ignored := map[string]bool{}
		for k, v := range a.ignored {
			ignored[k] = v
		}
		a.mu.Unlock()

		html, csvp, rerr := writeReports(o, results, ignored, stopped)
		a.mu.Lock()
		a.running = false
		a.finished = time.Now()
		a.report, a.csv = html, csvp
		if rerr != nil {
			a.notices = append(a.notices, "Couldn't save the report: "+rerr.Error())
		}
		saveJSON("last-scan.json", savedScan{Folder: o.Folder, Finished: a.finished, Stopped: stopped,
			Options: o, Results: results, Report: html, CSV: csvp})
		a.mu.Unlock()
		cancel()
	}()
	return "ok", nil
}

// logf appends a line to FilmCheck's log (in %LOCALAPPDATA%\FilmCheck),
// which helps work out what happened if starting or updating goes wrong.
func logf(format string, a ...any) {
	p := dataPath("filmcheck.log")
	if st, err := os.Stat(p); err == nil && st.Size() > 1<<20 {
		os.Rename(p, p+".1")
	}
	os.MkdirAll(appDataDir(), 0755)
	f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s [pid %d] %s\n", time.Now().Format("2006-01-02 15:04:05"), os.Getpid(), fmt.Sprintf(format, a...))
}
