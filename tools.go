package main

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Tools locates (and on Windows, downloads) the helper programs:
// ffprobe/ffmpeg from FFmpeg, and optionally whisper.cpp for listening.
type Tools struct {
	mu           sync.Mutex
	FFprobe      string
	FFmpeg       string
	WhisperCli   string
	WhisperModel string

	FFStatus      SetupStatus
	WhisperStatus SetupStatus
}

type SetupStatus struct {
	State    string  `json:"state"` // "ready", "missing", "downloading", "error"
	Progress float64 `json:"progress"`
	Message  string  `json:"message"`
}

var ffmpegURLs = []string{
	"https://github.com/BtbN/FFmpeg-Builds/releases/download/latest/ffmpeg-master-latest-win64-lgpl.zip",
	"https://www.gyan.dev/ffmpeg/builds/ffmpeg-release-essentials.zip",
}

const whisperZipURL = "https://github.com/ggml-org/whisper.cpp/releases/download/v1.8.2/whisper-bin-x64.zip"
const whisperModelURL = "https://huggingface.co/ggerganov/whisper.cpp/resolve/main/ggml-base.bin"
const whisperModelName = "ggml-base.bin"

func exeName(n string) string {
	if runtime.GOOS == "windows" {
		return n + ".exe"
	}
	return n
}

func toolsDir() string { return filepath.Join(appDataDir(), "tools") }

func searchDirs() []string {
	var dirs []string
	if self, err := os.Executable(); err == nil {
		d := filepath.Dir(self)
		dirs = append(dirs, d, filepath.Join(d, "ffmpeg", "bin"), filepath.Join(d, "ffmpeg"), filepath.Join(d, "whisper"))
	}
	dirs = append(dirs, toolsDir())
	return dirs
}

func findProgram(name string) string {
	exe := exeName(name)
	for _, d := range searchDirs() {
		p := filepath.Join(d, exe)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	if p, err := exec.LookPath(exe); err == nil {
		return p
	}
	return ""
}

func findFile(name string) string {
	for _, d := range searchDirs() {
		p := filepath.Join(d, name)
		if st, err := os.Stat(p); err == nil && st.Size() > 1e6 {
			return p
		}
	}
	return ""
}

func NewTools() *Tools {
	t := &Tools{}
	t.Refresh()
	return t
}

func (t *Tools) Refresh() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.FFprobe, t.FFmpeg = findProgram("ffprobe"), findProgram("ffmpeg")
	if t.FFStatus.State != "downloading" {
		if t.FFprobe != "" && t.FFmpeg != "" {
			t.FFStatus = SetupStatus{State: "ready"}
		} else if t.FFStatus.State != "error" {
			t.FFStatus = SetupStatus{State: "missing"}
		}
	}
	t.WhisperCli = findProgram("whisper-cli")
	t.WhisperModel = findFile(whisperModelName)
	if t.WhisperStatus.State != "downloading" {
		if t.WhisperCli != "" && t.WhisperModel != "" {
			t.WhisperStatus = SetupStatus{State: "ready"}
		} else if t.WhisperStatus.State != "error" {
			t.WhisperStatus = SetupStatus{State: "missing"}
		}
	}
}

func (t *Tools) FFReady() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.FFprobe != "" && t.FFmpeg != ""
}

func (t *Tools) WhisperReady() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.WhisperCli != "" && t.WhisperModel != "" && t.FFmpeg != ""
}

func (t *Tools) Status() (SetupStatus, SetupStatus) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.FFStatus, t.WhisperStatus
}

func (t *Tools) setFF(s SetupStatus) { t.mu.Lock(); t.FFStatus = s; t.mu.Unlock() }
func (t *Tools) setWh(s SetupStatus) { t.mu.Lock(); t.WhisperStatus = s; t.mu.Unlock() }

// DownloadFFmpeg fetches a Windows FFmpeg build and keeps ffprobe.exe and ffmpeg.exe.
func (t *Tools) DownloadFFmpeg() {
	t.mu.Lock()
	if t.FFStatus.State == "downloading" {
		t.mu.Unlock()
		return
	}
	t.FFStatus = SetupStatus{State: "downloading", Message: "Starting download..."}
	t.mu.Unlock()

	if runtime.GOOS != "windows" {
		t.setFF(SetupStatus{State: "error", Message: "Install ffmpeg with your package manager (e.g. apt install ffmpeg)."})
		return
	}
	var lastErr error
	for _, u := range ffmpegURLs {
		err := downloadAndExtract(u, toolsDir(), []string{"ffprobe.exe", "ffmpeg.exe"}, nil, func(p float64, msg string) {
			t.setFF(SetupStatus{State: "downloading", Progress: p, Message: msg})
		})
		if err == nil {
			t.mu.Lock()
			t.FFStatus = SetupStatus{State: "ready"}
			t.mu.Unlock()
			t.Refresh()
			return
		}
		lastErr = err
	}
	t.setFF(SetupStatus{State: "error", Message: "Download failed: " + lastErr.Error()})
}

// DownloadWhisper fetches whisper.cpp and its speech model (about 150 MB).
func (t *Tools) DownloadWhisper() {
	t.mu.Lock()
	if t.WhisperStatus.State == "downloading" {
		t.mu.Unlock()
		return
	}
	t.WhisperStatus = SetupStatus{State: "downloading", Message: "Starting download..."}
	t.mu.Unlock()
	if runtime.GOOS != "windows" {
		t.setWh(SetupStatus{State: "error", Message: "Put whisper-cli and ggml-base.bin next to the program."})
		return
	}
	err := downloadAndExtract(whisperZipURL, toolsDir(), []string{"whisper-cli.exe"}, regexp.MustCompile(`(?i)\.dll$`), func(p float64, msg string) {
		t.setWh(SetupStatus{State: "downloading", Progress: p * 0.1, Message: "Speech recogniser: " + msg})
	})
	if err == nil {
		err = downloadFile(whisperModelURL, filepath.Join(toolsDir(), whisperModelName), func(p float64, msg string) {
			t.setWh(SetupStatus{State: "downloading", Progress: 0.1 + p*0.9, Message: "Language model: " + msg})
		})
	}
	if err != nil {
		t.setWh(SetupStatus{State: "error", Message: "Download failed: " + err.Error()})
		return
	}
	t.mu.Lock()
	t.WhisperStatus = SetupStatus{State: "ready"}
	t.mu.Unlock()
	t.Refresh()
}

var dlClient = &http.Client{Timeout: 0}

func downloadFile(u, dest string, prog func(float64, string)) error {
	os.MkdirAll(filepath.Dir(dest), 0755)
	req, _ := http.NewRequest("GET", u, nil)
	req.Header.Set("User-Agent", userAgent)
	resp, err := dlClient.Do(req)
	if err != nil {
		return fmt.Errorf("no connection (%s)", shortErr(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("server answered HTTP %d", resp.StatusCode)
	}
	tmp := dest + ".download"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	total := resp.ContentLength
	var got int64
	buf := make([]byte, 256*1024)
	last := time.Time{}
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				f.Close()
				os.Remove(tmp)
				return werr
			}
			got += int64(n)
			if time.Since(last) > 250*time.Millisecond {
				last = time.Now()
				p := 0.0
				msg := fmt.Sprintf("%.0f MB downloaded", float64(got)/1e6)
				if total > 0 {
					p = float64(got) / float64(total)
					msg = fmt.Sprintf("%.0f of %.0f MB", float64(got)/1e6, float64(total)/1e6)
				}
				prog(p, msg)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			os.Remove(tmp)
			return fmt.Errorf("download interrupted (%s)", shortErr(rerr))
		}
	}
	f.Close()
	if total > 0 && got != total {
		os.Remove(tmp)
		return fmt.Errorf("download incomplete")
	}
	os.Remove(dest)
	return os.Rename(tmp, dest)
}

// downloadAndExtract downloads a zip and copies out the named files (matched
// by base name, anywhere in the zip) plus any whose name matches extra.
func downloadAndExtract(u, destDir string, names []string, extra *regexp.Regexp, prog func(float64, string)) error {
	os.MkdirAll(destDir, 0755)
	zipPath := filepath.Join(destDir, "download-"+strconv.FormatInt(time.Now().UnixNano(), 36)+".zip")
	defer os.Remove(zipPath)
	if err := downloadFile(u, zipPath, prog); err != nil {
		return err
	}
	prog(1, "Unpacking...")
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("downloaded file is damaged: %v", err)
	}
	defer zr.Close()
	want := map[string]bool{}
	for _, n := range names {
		want[strings.ToLower(n)] = true
	}
	found := map[string]bool{}
	for _, f := range zr.File {
		base := strings.ToLower(filepath.Base(f.Name))
		if f.FileInfo().IsDir() || !(want[base] || (extra != nil && extra.MatchString(base))) {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out := filepath.Join(destDir, filepath.Base(f.Name))
		tmp := out + ".tmp"
		w, err := os.Create(tmp)
		if err != nil {
			rc.Close()
			return err
		}
		_, err = io.Copy(w, rc)
		rc.Close()
		w.Close()
		if err != nil {
			os.Remove(tmp)
			return err
		}
		os.Remove(out)
		if err := os.Rename(tmp, out); err != nil {
			return err
		}
		found[base] = true
	}
	for n := range want {
		if !found[n] {
			return fmt.Errorf("%s not found in the download", n)
		}
	}
	return nil
}

// ---------- listening (spoken language identification) ----------

var reDetected = regexp.MustCompile(`auto-detected language: ([a-z]{2,3}) \(p = ([0-9.]+)\)`)

// listen takes two 30-second clips of an audio track and asks whisper which
// language is being spoken. Returns the language and its confidence (0-1).
func (s *Scanner) listen(ctx context.Context, path string, audioIdx int, dur float64) (string, float64, error) {
	best, bestP := "", 0.0
	votes := map[string]float64{}
	tmpDir := filepath.Join(os.TempDir(), "filmcheck")
	os.MkdirAll(tmpDir, 0755)
	for i, frac := range []float64{0.3, 0.6} {
		wav := filepath.Join(tmpDir, fmt.Sprintf("clip-%d-%d.wav", time.Now().UnixNano(), i))
		_, _, err := runCmd(ctx, 3*time.Minute, s.tools.FFmpeg, "-v", "error", "-nostdin", "-y",
			"-ss", fmt.Sprintf("%.0f", dur*frac), "-i", path, "-map", fmt.Sprintf("0:a:%d", audioIdx),
			"-t", "30", "-ac", "1", "-ar", "16000", "-c:a", "pcm_s16le", wav)
		if err != nil {
			os.Remove(wav)
			if ctx.Err() != nil {
				return "", 0, ctx.Err()
			}
			continue
		}
		threads := runtime.NumCPU()
		if threads > 8 {
			threads = 8
		}
		s.listenMu.Lock()
		out, stderr, err := runCmd(ctx, 3*time.Minute, s.tools.WhisperCli, "-m", s.tools.WhisperModel,
			"-f", wav, "-l", "auto", "-dl", "-t", strconv.Itoa(threads))
		s.listenMu.Unlock()
		os.Remove(wav)
		if err != nil && ctx.Err() != nil {
			return "", 0, ctx.Err()
		}
		m := reDetected.FindStringSubmatch(string(out) + stderr)
		if m == nil {
			continue
		}
		p, _ := strconv.ParseFloat(m[2], 64)
		l := canonLang(m[1])
		votes[l] += p
		if p > bestP {
			best, bestP = l, p
		}
	}
	if best == "" {
		return "", 0, fmt.Errorf("could not identify the language")
	}
	// if the two clips disagree, trust the one with the most total confidence
	for l, v := range votes {
		if v > votes[best] {
			best = l
		}
	}
	conf := votes[best] / 2
	if conf < bestP && len(votes) == 1 {
		conf = bestP
	}
	return best, conf, nil
}
