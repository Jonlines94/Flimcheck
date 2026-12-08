package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Updates are published as GitHub Releases on this repository. Each release
// carries filmcheck.exe and version.json ({"version","notes","sha256"}).
// "releases/latest/download/..." is a plain redirect, so it needs no API key
// and isn't subject to GitHub's API rate limits.
const updateRepo = "Jonlines94/Flimcheck"

var latestManifestURL = "https://github.com/" + updateRepo + "/releases/latest/download/version.json"

type UpdateState struct {
	Current   string  `json:"current"`
	Latest    string  `json:"latest"`
	Notes     string  `json:"notes"`
	Available bool    `json:"available"`
	State     string  `json:"state"` // "", "checking", "downloading", "restarting", "error"
	Message   string  `json:"message"`
	Progress  float64 `json:"progress"`
	Checked   string  `json:"checked"`
}

type manifest struct {
	Version string `json:"version"`
	Notes   string `json:"notes"`
	SHA256  string `json:"sha256"`
}

type Updater struct {
	mu    sync.Mutex
	st    UpdateState
	man   *manifest
	httpc *http.Client
}

func NewUpdater() *Updater {
	return &Updater{st: UpdateState{Current: version}, httpc: &http.Client{Timeout: 30 * time.Second}}
}

func (u *Updater) State() UpdateState {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.st
}

func (u *Updater) set(f func(*UpdateState)) { u.mu.Lock(); f(&u.st); u.mu.Unlock() }

// newer reports whether version a is newer than b ("2.10.0" > "2.9.1").
func newer(a, b string) bool {
	pa, pb := strings.Split(strings.TrimPrefix(a, "v"), "."), strings.Split(strings.TrimPrefix(b, "v"), ".")
	for i := 0; i < 3; i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			return x > y
		}
	}
	return false
}

// Check asks GitHub for the latest release. Quiet on failure: being offline
// mustn't get in the way of scanning.
func (u *Updater) Check(ctx context.Context) error {
	u.mu.Lock()
	if u.st.State == "downloading" || u.st.State == "restarting" {
		u.mu.Unlock()
		return nil
	}
	u.st.State = "checking"
	u.mu.Unlock()

	m, err := u.fetchManifest(ctx)
	u.set(func(s *UpdateState) {
		s.State = ""
		s.Checked = time.Now().Format(time.RFC3339)
		if err != nil {
			s.Message = "Couldn't check for updates: " + err.Error()
			return
		}
		s.Message = ""
		s.Latest = m.Version
		s.Notes = m.Notes
		s.Available = newer(m.Version, version)
	})
	if err == nil {
		u.mu.Lock()
		u.man = m
		u.mu.Unlock()
	}
	return err
}

func (u *Updater) fetchManifest(ctx context.Context) (*manifest, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", latestManifestURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := u.httpc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("no connection (%s)", shortErr(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		return nil, fmt.Errorf("no releases published yet")
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("GitHub answered HTTP %d", resp.StatusCode)
	}
	var m manifest
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&m); err != nil {
		return nil, fmt.Errorf("update information is damaged")
	}
	if m.Version == "" || len(m.SHA256) != 64 {
		return nil, fmt.Errorf("update information is incomplete")
	}
	return &m, nil
}

// Install downloads the new filmcheck.exe next to the running one, checks
// its fingerprint, and swaps it in. Windows won't let a running program be
// overwritten, but it can be renamed, so the old one becomes
// filmcheck.old.exe and is deleted the next time FilmCheck starts.
// It returns the path of the new program, ready to start.
func (u *Updater) Install() (string, error) {
	if runtime.GOOS != "windows" {
		return "", fmt.Errorf("automatic updates are only for the Windows version")
	}
	u.mu.Lock()
	m := u.man
	busy := u.st.State == "downloading" || u.st.State == "restarting"
	u.mu.Unlock()
	if busy {
		return "", fmt.Errorf("an update is already being installed")
	}
	if m == nil || !newer(m.Version, version) {
		return "", fmt.Errorf("there's no newer version to install")
	}
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	if p, err := filepath.EvalSymlinks(self); err == nil {
		self = p
	}
	dir := filepath.Dir(self)
	newPath := filepath.Join(dir, "filmcheck.new.exe")
	oldPath := strings.TrimSuffix(self, filepath.Ext(self)) + ".old.exe"

	u.set(func(s *UpdateState) { s.State = "downloading"; s.Progress = 0; s.Message = "Downloading update..." })
	fail := func(err error) (string, error) {
		os.Remove(newPath)
		u.set(func(s *UpdateState) { s.State = "error"; s.Message = err.Error() })
		return "", err
	}

	exeURL := fmt.Sprintf("https://github.com/%s/releases/download/v%s/filmcheck.exe", updateRepo, m.Version)
	err = downloadFile(exeURL, newPath, func(p float64, msg string) {
		u.set(func(s *UpdateState) { s.Progress = p; s.Message = "Downloading update: " + msg })
	})
	if err != nil {
		if os.IsPermission(err) || strings.Contains(strings.ToLower(err.Error()), "access is denied") {
			return fail(fmt.Errorf("can't save the update in %s - move filmcheck.exe to your Desktop or Documents and try again", dir))
		}
		return fail(fmt.Errorf("download failed: %v", err))
	}
	sum, err := fileSHA256(newPath)
	if err != nil {
		return fail(err)
	}
	if !strings.EqualFold(sum, m.SHA256) {
		return fail(fmt.Errorf("the downloaded update was damaged (fingerprint mismatch) - please try again"))
	}

	os.Remove(oldPath)
	if err := os.Rename(self, oldPath); err != nil {
		return fail(fmt.Errorf("couldn't replace the program: %v", err))
	}
	if err := os.Rename(newPath, self); err != nil {
		os.Rename(oldPath, self) // put the old one back
		return fail(fmt.Errorf("couldn't replace the program: %v", err))
	}
	u.set(func(s *UpdateState) { s.State = "restarting"; s.Progress = 1; s.Message = "Restarting FilmCheck..." })
	return self, nil
}

func fileSHA256(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// cleanupOldVersion removes the previous version left behind by an update.
// The old program may still be closing, so keep trying for a little while.
func cleanupOldVersion() {
	self, err := os.Executable()
	if err != nil {
		return
	}
	old := strings.TrimSuffix(self, filepath.Ext(self)) + ".old.exe"
	go func() {
		for i := 0; i < 20; i++ {
			if err := os.Remove(old); err == nil || os.IsNotExist(err) {
				return
			}
			time.Sleep(time.Second)
		}
	}()
	os.Remove(filepath.Join(filepath.Dir(self), "filmcheck.new.exe"))
}

// runCLIUpdate is "filmcheck.exe -update": check and install from the command line.
func runCLIUpdate() int {
	u := NewUpdater()
	fmt.Println("FilmCheck", version, "- checking for updates...")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := u.Check(ctx); err != nil {
		fmt.Println(err)
		return 1
	}
	st := u.State()
	if !st.Available {
		fmt.Println("You have the latest version.")
		return 0
	}
	fmt.Printf("Installing version %s...\n", st.Latest)
	if _, err := u.Install(); err != nil {
		fmt.Println("Update failed:", err)
		return 1
	}
	fmt.Printf("Updated to %s.\n", st.Latest)
	return 0
}
