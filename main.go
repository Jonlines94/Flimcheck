// FilmCheck: finds films on a NAS (or any folder) that are in the wrong
// language, are missing content (cut off, broken endings, missing parts) or
// are poor quality.
//
// Double-click it for the easy browser-based window; give it a folder on the
// command line for a text-only scan.
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// version is set at release time with -ldflags "-X main.version=..."
var version = "2.5.0"

func pause() {
	fmt.Print("\nPress Enter to close...")
	bufio.NewReader(os.Stdin).ReadString('\n')
}

func main() {
	platformInit()
	cleanupOldVersion()
	if len(os.Args) == 1 {
		os.Exit(runGUI(false, ""))
	}
	if len(os.Args) == 2 && os.Args[1] == "-after-update" {
		os.Exit(runGUI(true, ""))
	}
	if len(os.Args) == 2 && !strings.HasPrefix(os.Args[1], "-") {
		// a folder dragged onto filmcheck.exe: open the window with it filled in
		if st, err := os.Stat(os.Args[1]); err == nil && st.IsDir() {
			os.Exit(runGUI(false, os.Args[1]))
		}
	}
	if len(os.Args) == 2 && (os.Args[1] == "-update" || os.Args[1] == "--update") {
		os.Exit(runCLIUpdate())
	}
	os.Exit(runCLI())
}

func runCLI() int {
	o := defaultOptions()
	flag.StringVar(&o.Lang, "lang", o.Lang, "language the films should be in (eng, fre, ger, spa...)")
	flag.BoolVar(&o.Listen, "listen", false, "listen to the audio to identify the spoken language (needs whisper)")
	flag.BoolVar(&o.CheckEndings, "endings", true, "check the last 90 seconds play properly")
	flag.BoolVar(&o.CheckRuntime, "runtime", true, "compare with each film's official runtime (internet)")
	flag.BoolVar(&o.CheckQuality, "quality", true, "check picture and sound quality")
	flag.StringVar(&o.MinRes, "min-res", o.MinRes, "lowest acceptable resolution: 480, 720, 1080 or 2160")
	flag.BoolVar(&o.RequireSubs, "subs", false, "warn when there are no subtitles in your language")
	flag.Float64Var(&o.MinMinutes, "min-minutes", o.MinMinutes, "warn about films shorter than this when the official runtime is unknown")
	flag.BoolVar(&o.Deep, "deep", false, "decode every file in full (very slow over a network)")
	flag.StringVar(&o.TMDbKey, "tmdb-key", os.Getenv("TMDB_API_KEY"), "optional TMDb API key for runtimes")
	flag.IntVar(&o.Workers, "workers", o.Workers, "files to check at once")
	outDir := flag.String("out", "", "folder for the reports (default: Documents\\FilmCheck Reports)")
	setup := flag.Bool("setup", false, "download FFmpeg (and whisper with -listen) then exit")
	flag.Bool("update", false, "check for a newer version and install it")
	showVer := flag.Bool("version", false, "print version")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "FilmCheck %s\n\nDouble-click filmcheck.exe to open it, or scan from the command line:\n\n", version)
		fmt.Fprintf(os.Stderr, "  filmcheck.exe [options] <folder>\n  e.g. filmcheck.exe -lang eng \\\\NAS\\Movies\n\nOptions:\n")
		flag.PrintDefaults()
	}
	flag.Parse()
	if *showVer {
		fmt.Println("FilmCheck", version)
		return 0
	}
	tools := NewTools()
	if *setup || !tools.FFReady() || (o.Listen && !tools.WhisperReady()) {
		if !tools.FFReady() {
			fmt.Println("Downloading FFmpeg (one-time)...")
			waitDownload(tools.DownloadFFmpeg, func() SetupStatus { s, _ := tools.Status(); return s })
		}
		if o.Listen && !tools.WhisperReady() {
			fmt.Println("Downloading the language listener (one-time)...")
			waitDownload(tools.DownloadWhisper, func() SetupStatus { _, s := tools.Status(); return s })
		}
		if !tools.FFReady() {
			fmt.Println("FFmpeg isn't available. Put ffprobe.exe and ffmpeg.exe next to filmcheck.exe.")
			return 2
		}
		if *setup {
			return 0
		}
	}
	o.Folder = strings.Join(flag.Args(), " ")
	o.normalise()
	if o.Folder == "" {
		flag.Usage()
		return 2
	}

	ctx, cancel := context.WithCancel(context.Background())
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	go func() { <-sig; fmt.Println("\nStopping..."); cancel() }()

	var lookup *RuntimeLookup
	if o.CheckRuntime {
		lookup = NewRuntimeLookup(o.TMDbKey)
		lookup.OnNotice = func(s string) { fmt.Println("\n" + s) }
	}
	var mu sync.Mutex
	var results []*Result
	sc := &Scanner{opt: o, tools: tools, lookup: lookup}
	sc.OnResult = func(r *Result) { mu.Lock(); results = append(results, r); mu.Unlock() }
	sc.OnProg = func(p Progress) {
		if p.Phase == "checking" && p.Total > 0 {
			fmt.Printf("\r  %d / %d  %-60.60s", p.Done, p.Total, p.Current)
		}
	}
	fmt.Printf("Scanning %s (films should be in %s)\n", o.Folder, prettyLang(o.Lang))
	start := time.Now()
	if err := sc.Run(ctx); err != nil {
		fmt.Println("ERROR:", err)
		return 2
	}
	if lookup != nil {
		lookup.Save()
	}
	fmt.Printf("\r%-80s\rDone in %s.\n\n", "", time.Since(start).Round(time.Second))
	sortResults(results)
	nErr, nWarn := 0, 0
	for _, r := range results {
		if r.Status == sevOK {
			continue
		}
		if r.Status == sevError {
			nErr++
		} else {
			nWarn++
		}
		fmt.Printf("[%s] %s\n", strings.ToUpper(sevName(r.Status)), r.Rel)
		for _, i := range r.Issues {
			fmt.Printf("     - %s: %s\n", catLabel[i.Cat], i.Msg)
		}
	}
	fmt.Printf("\n%d with problems, %d to check.\n", nErr, nWarn)
	var html, csvp string
	var err error
	if *outDir != "" {
		os.MkdirAll(*outDir, 0755)
		stamp := time.Now().Format("2006-01-02 1504")
		csvp = filepath.Join(*outDir, "FilmCheck "+stamp+".csv")
		html = filepath.Join(*outDir, "FilmCheck "+stamp+".html")
		if err = writeCSV(csvp, results, nil); err == nil {
			err = writeHTML(html, o, results, nil, ctx.Err() != nil)
		}
	} else {
		html, csvp, err = writeReports(o, results, nil, ctx.Err() != nil)
	}
	if err != nil {
		fmt.Println("Couldn't save the report:", err)
	} else {
		fmt.Println("Report:", html)
		fmt.Println("Excel: ", csvp)
	}
	if nErr > 0 {
		return 1
	}
	return 0
}

func waitDownload(start func(), status func() SetupStatus) {
	go start()
	time.Sleep(200 * time.Millisecond)
	for {
		s := status()
		if s.State != "downloading" {
			fmt.Printf("\r%-70s\r", "")
			if s.State == "error" {
				fmt.Println(s.Message)
			}
			return
		}
		fmt.Printf("\r  %-60s", s.Message)
		time.Sleep(500 * time.Millisecond)
	}
}
