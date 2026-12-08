package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------- options & results ----------

type Options struct {
	Folder       string  `json:"folder"`
	Lang         string  `json:"lang"`
	Listen       bool    `json:"listen"`       // identify spoken language with whisper
	CheckEndings bool    `json:"checkEndings"` // decode last 90s looking for frozen/blank endings
	CheckRuntime bool    `json:"checkRuntime"` // compare with official runtime (Wikidata / TMDb)
	CheckQuality bool    `json:"checkQuality"`
	MinRes       string  `json:"minRes"` // "480", "720", "1080", "2160"
	RequireSubs  bool    `json:"requireSubs"`
	MinMinutes   float64 `json:"minMinutes"`
	Deep         bool    `json:"deep"`
	TMDbKey      string  `json:"tmdbKey"`
	Workers      int     `json:"workers"`
}

func defaultOptions() Options {
	return Options{Lang: "eng", CheckEndings: true, CheckRuntime: true, CheckQuality: true,
		MinRes: "720", MinMinutes: 60, Workers: 4}
}

func (o *Options) normalise() {
	o.Folder = strings.Trim(strings.TrimSpace(o.Folder), `"`)
	if canonLang(o.Lang) == "" {
		o.Lang = "eng"
	}
	o.Lang = canonLang(o.Lang)
	if o.Workers < 1 {
		o.Workers = 1
	}
	if o.Workers > 16 {
		o.Workers = 16
	}
	if o.MinRes == "" {
		o.MinRes = "720"
	}
	if o.MinMinutes <= 0 {
		o.MinMinutes = 60
	}
}

const (
	sevOK    = 0
	sevWarn  = 1
	sevError = 2
)

const (
	catLanguage = "language"
	catMissing  = "missing"
	catQuality  = "quality"
)

type Issue struct {
	Sev int    `json:"sev"`
	Cat string `json:"cat"`
	Msg string `json:"msg"`
}

type Result struct {
	Path          string  `json:"path"`
	Rel           string  `json:"rel"`
	Name          string  `json:"name"`
	Folder        string  `json:"folder"`
	IsFile        bool    `json:"isFile"`
	Size          int64   `json:"size"`
	Duration      float64 `json:"duration"`
	Official      int     `json:"official,omitempty"`
	OfficialTitle string  `json:"officialTitle,omitempty"`
	Audio         string  `json:"audio"`
	Subs          string  `json:"subs"`
	Quality       string  `json:"quality"`
	Issues        []Issue `json:"issues"`
	Status        int     `json:"status"`
}

func (r *Result) add(sev int, cat, format string, a ...any) {
	r.Issues = append(r.Issues, Issue{sev, cat, fmt.Sprintf(format, a...)})
}

func (r *Result) finish(root string) {
	r.Status = sevOK
	for _, i := range r.Issues {
		if i.Sev > r.Status {
			r.Status = i.Sev
		}
	}
	rel, err := filepath.Rel(root, r.Path)
	if err != nil {
		rel = r.Path
	}
	r.Rel = rel
	r.Name = filepath.Base(r.Path)
	r.Folder = filepath.Dir(rel)
	if r.Folder == "." {
		r.Folder = ""
	}
}

// ---------- language handling ----------

var langGroups = [][]string{
	{"eng", "en", "english"},
	{"fre", "fra", "fr", "french", "francais"},
	{"ger", "deu", "de", "german", "deutsch"},
	{"spa", "es", "spanish", "espanol", "castellano"},
	{"ita", "it", "italian", "italiano"},
	{"por", "pt", "portuguese", "portugues"},
	{"dut", "nld", "nl", "dutch", "nederlands"},
	{"rus", "ru", "russian"},
	{"jpn", "ja", "japanese"},
	{"kor", "ko", "korean"},
	{"chi", "zho", "zh", "chinese", "cmn", "yue", "mandarin", "cantonese"},
	{"hin", "hi", "hindi"},
	{"tam", "ta", "tamil"},
	{"tel", "te", "telugu"},
	{"ara", "ar", "arabic"},
	{"tur", "tr", "turkish"},
	{"pol", "pl", "polish"},
	{"swe", "sv", "swedish"},
	{"nor", "no", "nob", "nno", "nn", "norwegian"},
	{"dan", "da", "danish"},
	{"fin", "fi", "finnish"},
	{"cze", "ces", "cs", "czech"},
	{"hun", "hu", "hungarian"},
	{"gre", "ell", "el", "greek"},
	{"heb", "he", "hebrew"},
	{"tha", "th", "thai"},
	{"vie", "vi", "vietnamese"},
	{"ukr", "uk", "ukrainian"},
	{"rum", "ron", "ro", "romanian"},
	{"ind", "id", "indonesian"},
	{"per", "fas", "fa", "persian"},
	{"mal", "ml", "malayalam"},
	{"ben", "bn", "bengali"},
	{"urd", "ur", "urdu"},
	{"kan", "kn", "kannada"},
	{"mar", "mr", "marathi"},
	{"pan", "pa", "punjabi"},
	{"slo", "slk", "sk", "slovak"},
	{"hrv", "hr", "croatian"},
	{"srp", "sr", "serbian"},
	{"bul", "bg", "bulgarian"},
	{"ice", "isl", "is", "icelandic"},
	{"msa", "may", "ms", "malay"},
	{"tgl", "tl", "fil", "tagalog"},
}

var langCanon = map[string]string{}
var langName = map[string]string{}

func init() {
	for _, g := range langGroups {
		for _, c := range g {
			langCanon[c] = g[0]
		}
		for _, c := range g {
			if len(c) > 3 {
				langName[g[0]] = strings.ToUpper(c[:1]) + c[1:]
				break
			}
		}
	}
}

func canonLang(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if i := strings.IndexAny(s, "-_"); i > 0 { // "en-US", "pt_BR"
		s = s[:i]
	}
	if s == "" || s == "und" || s == "unknown" || s == "zxx" || s == "mis" || s == "mul" || s == "qaa" {
		return ""
	}
	if c, ok := langCanon[s]; ok {
		return c
	}
	return s
}

func prettyLang(code string) string {
	if code == "" {
		return "untagged"
	}
	if n, ok := langName[code]; ok {
		return n
	}
	return code
}

// Release-name words that suggest a foreign-language copy.
var foreignTokens = map[string]string{
	"french": "fre", "truefrench": "fre", "vff": "fre", "vf": "fre", "vfq": "fre", "vf2": "fre",
	"german": "ger", "deutsch": "ger", "ger": "ger",
	"spanish": "spa", "castellano": "spa", "latino": "spa", "esp": "spa", "spa": "spa",
	"italian": "ita", "ita": "ita",
	"russian": "rus", "rus": "rus",
	"hindi": "hin", "tamil": "tam", "telugu": "tel",
	"dutch": "dut", "polish": "pol", "pl": "pol", "turkish": "tur",
	"japanese": "jpn", "korean": "kor", "chinese": "chi",
	"portuguese": "por", "dublado": "por",
	"swedish": "swe", "danish": "dan", "norwegian": "nor", "finnish": "fin",
	"czech": "cze", "hungarian": "hun", "greek": "gre",
}

// Release-name words for cinema recordings and other poor sources.
var poorSourceTokens = map[string]string{
	"cam": "camcorder recording in a cinema", "camrip": "camcorder recording in a cinema", "hdcam": "camcorder recording in a cinema",
	"ts": "telesync (cinema recording)", "hdts": "telesync (cinema recording)", "telesync": "telesync (cinema recording)", "pdvd": "telesync (cinema recording)",
	"tc": "telecine copy", "hdtc": "telecine copy", "telecine": "telecine copy",
	"scr": "screener copy", "dvdscr": "screener copy", "screener": "screener copy", "bdscr": "screener copy",
	"r5": "R5 early release", "workprint": "unfinished workprint", "wp": "unfinished workprint",
}

var tokenSplit = regexp.MustCompile(`[^A-Za-z0-9]+`)

// releaseTokens returns the words of a file and folder name that describe
// the copy rather than the film: those after the year
// ("Movie.2015.FRENCH.1080p"), or, with no year, words in capitals. This
// keeps titles such as "French Kiss (1995)" or "Cam (2018)" from counting.
func releaseTokens(path string) []string {
	var out []string
	for _, seg := range []string{filepath.Base(filepath.Dir(path)), strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))} {
		if _, end, _ := findYear(seg); end > 0 {
			out = append(out, tokenSplit.Split(seg[end:], -1)...)
			continue
		}
		for _, t := range tokenSplit.Split(seg, -1) {
			if len(t) >= 2 && t == strings.ToUpper(t) && strings.ToLower(t) != t {
				out = append(out, t)
			}
		}
	}
	return out
}

// short tokens like "TS", "ITA" only count in capitals, to avoid matching ordinary words
func tokenMatch(tok string, table map[string]string) (string, bool) {
	v, ok := table[strings.ToLower(tok)]
	if !ok {
		return "", false
	}
	if len(tok) <= 3 && tok != strings.ToUpper(tok) {
		return "", false
	}
	return v, true
}

// ---------- ffprobe JSON ----------

type probeStream struct {
	Index        int               `json:"index"`
	CodecType    string            `json:"codec_type"`
	CodecName    string            `json:"codec_name"`
	Profile      string            `json:"profile"`
	Width        int               `json:"width"`
	Height       int               `json:"height"`
	Channels     int               `json:"channels"`
	BitRate      string            `json:"bit_rate"`
	AvgFrameRate string            `json:"avg_frame_rate"`
	Duration     string            `json:"duration"`
	Tags         map[string]string `json:"tags"`
	Disposition  map[string]int    `json:"disposition"`
}

type probeFormat struct {
	Duration  string `json:"duration"`
	StartTime string `json:"start_time"`
	Size      string `json:"size"`
	BitRate   string `json:"bit_rate"`
}

type probeResult struct {
	Streams []probeStream `json:"streams"`
	Format  probeFormat   `json:"format"`
}

func tag(t map[string]string, key string) string {
	for k, v := range t {
		if strings.EqualFold(k, key) {
			return v
		}
	}
	return ""
}

func streamBitrate(s probeStream) float64 {
	if b, err := strconv.ParseFloat(s.BitRate, 64); err == nil && b > 0 {
		return b
	}
	for k, v := range s.Tags { // MKV: BPS or BPS-eng
		if strings.EqualFold(k, "BPS") || strings.HasPrefix(strings.ToUpper(k), "BPS-") {
			if b, err := strconv.ParseFloat(v, 64); err == nil && b > 0 {
				return b
			}
		}
	}
	return 0
}

func streamDur(s probeStream) float64 {
	if d, err := strconv.ParseFloat(s.Duration, 64); err == nil && d > 0 {
		return d
	}
	for k, t := range s.Tags { // MKV: "DURATION" / "DURATION-eng" like 01:52:03.123000000
		if strings.EqualFold(k, "DURATION") || strings.HasPrefix(strings.ToUpper(k), "DURATION-") {
			var h, m int
			var sec float64
			if n, _ := fmt.Sscanf(t, "%d:%d:%f", &h, &m, &sec); n == 3 {
				return float64(h*3600+m*60) + sec
			}
		}
	}
	return 0
}

// ---------- scanner ----------

type Progress struct {
	Phase   string `json:"phase"` // "listing", "checking", "done", "stopped"
	Done    int    `json:"done"`
	Total   int    `json:"total"`
	Current string `json:"current"`
}

type Scanner struct {
	opt      Options
	tools    *Tools
	lookup   *RuntimeLookup
	listenMu sync.Mutex // whisper is CPU-heavy: one at a time
	OnResult func(*Result)
	OnProg   func(Progress)
}

func runCmd(ctx context.Context, timeout time.Duration, name string, args ...string) ([]byte, string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	hideWindow(cmd)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if ctx.Err() == context.DeadlineExceeded {
		err = fmt.Errorf("timed out after %s", timeout)
	} else if ctx.Err() != nil {
		err = ctx.Err()
	}
	return out, stderr.String(), err
}

func (s *Scanner) Run(ctx context.Context) error {
	o := s.opt
	st, err := os.Stat(o.Folder)
	if err != nil {
		return fmt.Errorf("cannot open folder %q: %v", o.Folder, err)
	}
	if !st.IsDir() {
		return fmt.Errorf("%q is not a folder", o.Folder)
	}
	s.OnProg(Progress{Phase: "listing", Current: o.Folder})
	files, extra := s.collect(ctx)
	for _, r := range extra {
		r.finish(o.Folder)
		s.OnResult(r)
	}
	total := len(files)
	s.OnProg(Progress{Phase: "checking", Total: total})

	jobs := make(chan string)
	var wg sync.WaitGroup
	var mu sync.Mutex
	done := 0
	for w := 0; w < o.Workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range jobs {
				if ctx.Err() != nil {
					continue
				}
				r := s.checkFile(ctx, p)
				if ctx.Err() != nil {
					continue // a cancelled check is incomplete; don't report it
				}
				r.finish(o.Folder)
				mu.Lock()
				done++
				s.OnResult(r)
				s.OnProg(Progress{Phase: "checking", Done: done, Total: total, Current: filepath.Base(p)})
				mu.Unlock()
			}
		}()
	}
	for _, p := range files {
		if ctx.Err() != nil {
			break
		}
		jobs <- p
	}
	close(jobs)
	wg.Wait()
	if ctx.Err() != nil {
		s.OnProg(Progress{Phase: "stopped", Done: done, Total: total})
		return nil
	}
	s.OnProg(Progress{Phase: "done", Done: done, Total: total})
	return nil
}

// ---------- collecting files ----------

var videoExts = map[string]bool{
	".mkv": true, ".mp4": true, ".m4v": true, ".avi": true, ".mov": true,
	".wmv": true, ".ts": true, ".m2ts": true, ".mpg": true, ".mpeg": true,
	".webm": true, ".flv": true, ".vob": true, ".divx": true, ".ogm": true, ".mts": true,
}

var incompleteExts = map[string]bool{
	".part": true, ".!qb": true, ".crdownload": true, ".partial": true,
	".download": true, ".!ut": true, ".bc!": true, ".aria2": true,
}

var subExts = map[string]bool{".srt": true, ".ass": true, ".ssa": true, ".sub": true, ".idx": true, ".sup": true, ".vtt": true}

// Never films: system and recycle-bin folders.
var skipDirs = map[string]bool{
	"#recycle": true, "$recycle.bin": true, "system volume information": true, "#snapshot": true,
	"lost+found": true,
}

// Extras and subtitles kept inside a film's own folder. Only skipped there,
// so a library folder that happens to be called "Shorts" or "Other" is
// still checked.
var extrasDirs = map[string]bool{
	"extras": true, "featurettes": true, "behind the scenes": true, "deleted scenes": true,
	"trailers": true, "samples": true, "sample": true, "interviews": true, "shorts": true,
	"other": true, "scenes": true, "specials": true, "bonus": true,
	"subs": true, "subtitles": true, "sub": true,
}

// Multi-part films: "CD1", "Disc 2" anywhere, "Part 1"/"pt2" only after the
// year, so separate films such as "Deathly Hallows Part 1 (2010)" don't count.
var cdPart = regexp.MustCompile(`(?i)[ ._\-\[(](cd|disc|disk|dvd|part|pt)[ ._\-]?(\d)(?:[ ._\-\])]|$)`)

func partMarker(stem string) (start, num int, ok bool) {
	for _, m := range cdPart.FindAllStringSubmatchIndex(stem, -1) {
		kind := strings.ToLower(stem[m[2]:m[3]])
		if kind == "part" || kind == "pt" {
			if ys, _, _ := findYear(stem); ys < 0 || ys > m[0] {
				continue
			}
		}
		n, _ := strconv.Atoi(stem[m[4]:m[5]])
		return m[0], n, true
	}
	return 0, 0, false
}

// Sample and trailer files: "sample-movie.mkv", "Movie (2010)-trailer.mkv".
var sampleRe = regexp.MustCompile(`(?i)^sample[ ._\-]|[ ._\-\[(](sample|trailer)[\])]?$`)

func dirHasVideoFile(dir string, cache map[string]bool) bool {
	if v, ok := cache[dir]; ok {
		return v
	}
	v := false
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if !e.IsDir() && videoExts[strings.ToLower(filepath.Ext(e.Name()))] {
				v = true
				break
			}
		}
	}
	cache[dir] = v
	return v
}

func (s *Scanner) collect(ctx context.Context) ([]string, []*Result) {
	root := s.opt.Folder
	var files []string
	var extra []*Result
	dirHasVideo := map[string]bool{}
	var dirs []string
	parts := map[string]map[int]bool{}
	partName := map[string]string{}
	videoDirCache := map[string]bool{}
	lastProg := time.Now()

	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if ctx.Err() != nil {
			return filepath.SkipAll
		}
		if err != nil {
			if p == root {
				return err
			}
			r := &Result{Path: p}
			r.add(sevError, catMissing, "Cannot read this: %v", err)
			extra = append(extra, r)
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if p != root && (strings.HasPrefix(name, ".") || strings.HasPrefix(name, "@") || skipDirs[strings.ToLower(name)]) {
				return filepath.SkipDir
			}
			if p != root && extrasDirs[strings.ToLower(name)] && dirHasVideoFile(filepath.Dir(p), videoDirCache) {
				return filepath.SkipDir
			}
			dirs = append(dirs, p)
			if time.Since(lastProg) > 300*time.Millisecond {
				s.OnProg(Progress{Phase: "listing", Done: len(files), Current: p})
				lastProg = time.Now()
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(name))
		dir := filepath.Dir(p)
		if incompleteExts[ext] {
			r := &Result{Path: p, IsFile: true}
			r.add(sevError, catMissing, "Unfinished download (%s file) - the film was never fully downloaded", ext)
			extra = append(extra, r)
			dirHasVideo[dir] = true
			return nil
		}
		if !videoExts[ext] {
			return nil
		}
		stem := strings.TrimSuffix(name, filepath.Ext(name))
		if sampleRe.MatchString(stem) || strings.HasPrefix(name, "._") {
			return nil
		}
		dirHasVideo[dir] = true
		files = append(files, p)
		if at, n, ok := partMarker(stem); ok {
			key := strings.ToLower(filepath.Join(dir, stem[:at]))
			if parts[key] == nil {
				parts[key] = map[int]bool{}
			}
			parts[key][n] = true
			partName[key] = filepath.Join(dir, strings.TrimSpace(stem[:at]))
		}
		return nil
	})

	for key, ps := range parts {
		max := 0
		for n := range ps {
			if n > max {
				max = n
			}
		}
		var missing []string
		for i := 1; i <= max; i++ {
			if !ps[i] {
				missing = append(missing, strconv.Itoa(i))
			}
		}
		if len(ps) == 1 && max == 1 {
			missing = append(missing, "2")
		}
		if len(missing) > 0 {
			r := &Result{Path: partName[key]}
			r.add(sevError, catMissing, "Film is split into parts but part %s is missing", strings.Join(missing, ", "))
			extra = append(extra, r)
		}
	}

	for _, d := range dirs {
		if d == root || dirHasVideo[d] {
			continue
		}
		entries, err := os.ReadDir(d)
		if err != nil {
			continue
		}
		hasSubdir, hasFiles := false, false
		for _, e := range entries {
			if e.IsDir() {
				if !strings.HasPrefix(e.Name(), "@") && !strings.HasPrefix(e.Name(), ".") {
					hasSubdir = true
				}
			} else if !strings.HasPrefix(e.Name(), ".") && !strings.EqualFold(e.Name(), "thumbs.db") && !strings.EqualFold(e.Name(), "desktop.ini") {
				hasFiles = true
			}
		}
		if !hasSubdir {
			// only folders named like a film ("Title (Year)") are expected to hold one
			if ys, _, _ := findYear(filepath.Base(d)); ys < 0 {
				continue
			}
			r := &Result{Path: d}
			if hasFiles {
				r.add(sevError, catMissing, "Folder has no film in it (only other files)")
			} else {
				r.add(sevWarn, catMissing, "Empty folder")
			}
			extra = append(extra, r)
		}
	}
	sort.Strings(files)
	return files, extra
}

// ---------- checking one file ----------

func (s *Scanner) checkFile(ctx context.Context, path string) *Result {
	o := s.opt
	r := &Result{Path: path, IsFile: true}
	if st, err := os.Stat(path); err == nil {
		r.Size = st.Size()
	}
	if r.Size == 0 {
		r.add(sevError, catMissing, "File is empty (0 bytes)")
		return r
	}

	out, stderr, err := runCmd(ctx, 3*time.Minute, s.tools.FFprobe, "-v", "error", "-print_format", "json",
		"-show_format", "-show_streams", path)
	var pr probeResult
	if err != nil || json.Unmarshal(out, &pr) != nil || len(pr.Streams) == 0 {
		msg := firstLine(stderr)
		if i := strings.Index(msg, "] "); i >= 0 && strings.HasPrefix(msg, "[") {
			msg = msg[i+2:]
		}
		if msg == "" && err != nil {
			msg = err.Error()
		}
		r.add(sevError, catMissing, "Damaged - the file can't be read (%s)", msg)
		return r
	}

	var video, audio, subs []probeStream
	for _, st := range pr.Streams {
		switch st.CodecType {
		case "video":
			if st.Disposition["attached_pic"] == 1 || st.CodecName == "mjpeg" || st.CodecName == "png" {
				continue
			}
			video = append(video, st)
		case "audio":
			audio = append(audio, st)
		case "subtitle":
			subs = append(subs, st)
		}
	}
	r.Duration, _ = strconv.ParseFloat(pr.Format.Duration, 64)
	startTime, _ := strconv.ParseFloat(pr.Format.StartTime, 64)

	if len(video) == 0 {
		r.add(sevError, catMissing, "No picture - the file has no video")
	}
	if len(audio) == 0 {
		r.add(sevError, catMissing, "No sound - the file has no audio track")
	}

	// ---- official runtime lookup (also gives the film's original language) ----
	var info *FilmInfo
	if o.CheckRuntime && s.lookup != nil {
		info = s.lookup.Lookup(ctx, path)
		if info != nil && info.Runtime > 0 {
			r.Official = info.Runtime
			r.OfficialTitle = info.Title
		}
	}

	// ---- language ----
	defIdx := 0
	for i, a := range audio {
		if a.Disposition["default"] == 1 {
			defIdx = i
			break
		}
	}
	var audioLangs []string
	expIdx := -1
	allUntagged := true
	for i, a := range audio {
		l := canonLang(tag(a.Tags, "language"))
		audioLangs = append(audioLangs, prettyLang(l))
		if l != "" {
			allUntagged = false
		}
		if l == o.Lang && expIdx < 0 {
			expIdx = i
		}
	}
	r.Audio = strings.Join(audioLangs, ", ")
	defLang := ""
	if len(audio) > 0 {
		defLang = canonLang(tag(audio[defIdx].Tags, "language"))
	}

	nameHint := ""
	for _, tok := range releaseTokens(path) {
		if l, ok := tokenMatch(tok, foreignTokens); ok && l != o.Lang {
			nameHint = l
			break
		}
	}
	origLang := ""
	if info != nil {
		origLang = info.OrigLang
	}

	// Listening to the audio overrides the tags, which are often wrong.
	heard := map[int]string{} // audio index -> detected language (canon) when confident
	if o.Listen && s.tools.WhisperReady() && len(audio) > 0 && r.Duration > 120 {
		idxs := []int{defIdx}
		if expIdx >= 0 && expIdx != defIdx {
			idxs = append(idxs, expIdx)
		}
		for _, ai := range idxs {
			l, p, err := s.listen(ctx, path, ai, r.Duration)
			if err == nil && p >= 0.6 && l != "" {
				heard[ai] = l
			}
		}
	}

	if len(audio) > 0 {
		defHeard, defHeardOK := heard[defIdx]
		switch {
		case defHeardOK && defHeard == o.Lang:
			if defLang != "" && defLang != o.Lang {
				r.add(sevWarn, catLanguage, "Audio is tagged %s but sounds %s - the tag is wrong, the film is fine", prettyLang(defLang), prettyLang(o.Lang))
			}
		case defHeardOK && defHeard != o.Lang:
			if h, ok := heard[expIdx]; expIdx >= 0 && ok && h == o.Lang {
				r.add(sevWarn, catLanguage, "Plays in %s by default - the %s track is there but isn't the default", prettyLang(defHeard), prettyLang(o.Lang))
			} else if origLang != "" && origLang == defHeard {
				r.add(sevWarn, catLanguage, "Foreign-language film: spoken in its original %s, no %s dub", prettyLang(defHeard), prettyLang(o.Lang))
			} else if defLang == o.Lang {
				r.add(sevError, catLanguage, "Wrong language: tagged %s but the audio is actually %s", prettyLang(o.Lang), prettyLang(defHeard))
			} else {
				r.add(sevError, catLanguage, "Wrong language: the audio is %s", prettyLang(defHeard))
			}
		case expIdx >= 0 && defIdx != expIdx && defLang != "":
			r.add(sevWarn, catLanguage, "Has %s audio, but plays in %s by default", prettyLang(o.Lang), prettyLang(defLang))
		case expIdx >= 0:
			// tagged correctly
		case allUntagged:
			if nameHint != "" {
				r.add(sevError, catLanguage, "Probably wrong language: the file name says %s (audio isn't labelled)", prettyLang(nameHint))
			} else if origLang != "" && origLang != o.Lang {
				r.add(sevWarn, catLanguage, "Check language: audio isn't labelled and this is originally a %s film", prettyLang(origLang))
			} else {
				r.add(sevWarn, catLanguage, "Audio language isn't labelled - can't confirm it's %s", prettyLang(o.Lang))
			}
		default:
			if origLang != "" && origLang != o.Lang && containsLang(audio, origLang) {
				r.add(sevWarn, catLanguage, "Foreign-language film: audio is the original %s, no %s dub", prettyLang(origLang), prettyLang(o.Lang))
			} else {
				r.add(sevError, catLanguage, "Wrong language: audio is %s, no %s", r.Audio, prettyLang(o.Lang))
			}
		}
		if nameHint != "" && expIdx >= 0 && !(heard[expIdx] == o.Lang) {
			r.add(sevWarn, catLanguage, "File name says %s although the audio is tagged %s", prettyLang(nameHint), prettyLang(o.Lang))
		}
	}

	// ---- subtitles ----
	var subLangs []string
	subHasExpected := false
	for _, st := range subs {
		l := canonLang(tag(st.Tags, "language"))
		subLangs = append(subLangs, prettyLang(l))
		subHasExpected = subHasExpected || l == o.Lang
	}
	for _, l := range sidecarSubs(path) {
		subLangs = append(subLangs, prettyLang(l)+" (file)")
		subHasExpected = subHasExpected || l == o.Lang
	}
	r.Subs = strings.Join(subLangs, ", ")
	foreign := false
	for _, i := range r.Issues {
		if i.Cat == catLanguage && strings.HasPrefix(i.Msg, "Foreign-language") {
			foreign = true
		}
	}
	if o.RequireSubs && !subHasExpected {
		r.add(sevWarn, catLanguage, "No %s subtitles", prettyLang(o.Lang))
	} else if foreign && !subHasExpected {
		r.add(sevWarn, catLanguage, "...and no %s subtitles to follow it with", prettyLang(o.Lang))
	}

	// ---- length / missing content ----
	if r.Duration <= 0 {
		r.add(sevWarn, catMissing, "Length unknown - the file may be damaged")
	} else {
		mins := r.Duration / 60
		_, _, isPart := partMarker(strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
		if r.Official > 0 && !isPart {
			off := float64(r.Official)
			short := off - mins
			// allow for PAL speed-up (4%) and slightly different cuts
			if mins < off*0.93-3 {
				r.add(sevError, catMissing, "About %.0f minutes missing: runs %s but the film is %d min (%s)", short, fmtDur(r.Duration), r.Official, info.Source)
			}
		} else if mins < o.MinMinutes && !isPart {
			r.add(sevWarn, catMissing, "Only %s long - sample, extra or incomplete copy?", fmtDur(r.Duration))
		}
		if ctx.Err() == nil {
			s.checkTail(ctx, r, startTime, len(video) > 0, len(audio) > 0)
		}
		if o.CheckEndings && ctx.Err() == nil && len(video) > 0 && !hasPrefixIssue(r, "Cut off") {
			s.checkEnding(ctx, r, defIdx, len(audio) > 0)
		}
	}
	if len(audio) > 0 && len(video) > 0 && !hasPrefixIssue(r, "Cut off") && !hasPrefixIssue(r, "Sound stops") {
		vd := streamDur(video[0])
		ad := 0.0
		for _, a := range audio {
			if d := streamDur(a); d > ad {
				ad = d
			}
		}
		if vd > 0 && ad > 0 && vd-ad > 120 {
			r.add(sevError, catMissing, "Sound stops %s before the end", fmtDur(vd-ad))
		}
	}

	// ---- quality ----
	if len(video) > 0 {
		r.Quality = s.quality(r, pr, video[0], audio, path)
	}

	if o.Deep && ctx.Err() == nil {
		s.deepScan(ctx, r)
	}
	return r
}

func hasPrefixIssue(r *Result, prefix string) bool {
	for _, i := range r.Issues {
		if strings.HasPrefix(i.Msg, prefix) {
			return true
		}
	}
	return false
}

func containsLang(audio []probeStream, l string) bool {
	for _, a := range audio {
		if canonLang(tag(a.Tags, "language")) == l {
			return true
		}
	}
	return false
}

// ---------- quality ----------

func resLabel(w, h int) (string, int) {
	switch {
	case w >= 3200 || h >= 1800:
		return "4K", 2160
	case w >= 1800 || h >= 1000:
		return "1080p", 1080
	case w >= 1200 || h >= 700:
		return "720p", 720
	case w >= 640 || h >= 400:
		return "SD", 480
	default:
		return fmt.Sprintf("%dx%d", w, h), 240
	}
}

var codecNames = map[string]string{
	"h264": "H.264", "hevc": "H.265", "av1": "AV1", "vp9": "VP9", "mpeg4": "XviD/DivX",
	"msmpeg4v3": "DivX 3", "msmpeg4v2": "MS-MPEG4", "mpeg2video": "MPEG-2", "mpeg1video": "MPEG-1",
	"vc1": "VC-1", "wmv3": "WMV", "wmv2": "WMV", "rv40": "RealVideo", "rv30": "RealVideo", "h263": "H.263",
}

// how many bits each codec needs relative to H.264 for the same quality
var codecFactor = map[string]float64{
	"hevc": 0.6, "av1": 0.55, "vp9": 0.65, "h264": 1, "vc1": 1.2, "wmv3": 1.3,
	"mpeg4": 1.5, "msmpeg4v3": 1.6, "msmpeg4v2": 1.7, "mpeg2video": 2.2, "mpeg1video": 3,
}

func (s *Scanner) quality(r *Result, pr probeResult, v probeStream, audio []probeStream, path string) string {
	o := s.opt
	label, tier := resLabel(v.Width, v.Height)
	codec := codecNames[v.CodecName]
	if codec == "" {
		codec = strings.ToUpper(v.CodecName)
	}
	vbr := streamBitrate(v)
	if vbr == 0 {
		total, _ := strconv.ParseFloat(pr.Format.BitRate, 64)
		if total == 0 && r.Duration > 0 {
			total = float64(r.Size) * 8 / r.Duration
		}
		ab := 0.0
		for _, a := range audio {
			b := streamBitrate(a)
			if b == 0 {
				b = 192000
			}
			ab += b
		}
		vbr = total - ab
	}
	ch := 0
	abr := 0.0
	acodec := ""
	for _, a := range audio {
		if a.Channels > ch {
			ch = a.Channels
			abr = streamBitrate(a)
			acodec = a.CodecName
		}
	}
	chs := map[int]string{1: "mono", 2: "stereo", 6: "5.1", 8: "7.1"}[ch]
	if chs == "" && ch > 0 {
		chs = fmt.Sprintf("%dch", ch)
	}
	parts := []string{label, codec}
	if vbr > 0 {
		parts = append(parts, fmtRate(vbr))
	}
	if chs != "" {
		parts = append(parts, chs)
	}
	summary := strings.Join(parts, " · ")
	if !o.CheckQuality {
		return summary
	}

	for _, tok := range releaseTokens(path) {
		if what, ok := tokenMatch(tok, poorSourceTokens); ok {
			r.add(sevError, catQuality, "Poor source: file name says it's a %s", what)
			break
		}
	}

	minTier, _ := strconv.Atoi(o.MinRes)
	if tier < 480 {
		r.add(sevError, catQuality, "Very low resolution (%dx%d)", v.Width, v.Height)
	} else if tier < minTier {
		r.add(sevWarn, catQuality, "Low resolution: %s (%dx%d)", label, v.Width, v.Height)
	}

	// Bitrate needed for decent H.264 at each resolution, scaled by codec efficiency.
	need := map[int]float64{2160: 10e6, 1080: 3.5e6, 720: 1.8e6, 480: 0.9e6, 240: 0.4e6}[tier]
	f := codecFactor[v.CodecName]
	if f == 0 {
		f = 1
	}
	need *= f
	if vbr > 0 && need > 0 && !hasPrefixIssue(r, "Cut off") {
		if vbr < need*0.3 {
			r.add(sevError, catQuality, "Very low bitrate for %s (%s) - picture will be blocky", label, fmtRate(vbr))
		} else if vbr < need*0.5 {
			r.add(sevWarn, catQuality, "Low bitrate for %s (%s) - picture may look soft or blocky", label, fmtRate(vbr))
		}
	}
	_, year := ParseTitle(path)
	minABR := 80000.0
	if acodec == "opus" {
		minABR = 48000
	}
	if ch == 1 && (year == 0 || year >= 1975) { // older films were often made in mono
		r.add(sevWarn, catQuality, "Mono sound")
	} else if ch > 1 && abr > 0 && abr < minABR {
		r.add(sevWarn, catQuality, "Low audio quality (%.0f kbps)", abr/1000)
	}
	return summary
}

// ---------- missing endings ----------

// checkTail jumps to 45 seconds before the end and reads a few hundred
// five seconds of data. A file cut short by an interrupted copy or
// download has no data there even though its header says the film is
// that long.
func (s *Scanner) checkTail(ctx context.Context, r *Result, startTime float64, hasVideo, hasAudio bool) {
	end := startTime + r.Duration
	seek := end - 45
	if seek < startTime {
		seek = startTime
	}
	out, _, err := runCmd(ctx, 3*time.Minute, s.tools.FFprobe, "-v", "error",
		"-read_intervals", fmt.Sprintf("%.3f%%+5", seek),
		"-show_entries", "packet=codec_type,pts_time,dts_time",
		"-of", "csv=p=0", r.Path)
	if err != nil && len(out) == 0 {
		if ctx.Err() == nil {
			r.add(sevWarn, catMissing, "Couldn't read the end of the file: %v", err)
		}
		return
	}
	lastV, lastA := -1.0, -1.0
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Split(strings.TrimSpace(line), ",")
		if len(f) < 2 {
			continue
		}
		t, err := strconv.ParseFloat(f[1], 64)
		if err != nil && len(f) > 2 {
			t, err = strconv.ParseFloat(f[2], 64)
		}
		if err != nil {
			continue
		}
		switch f[0] {
		case "video":
			if t > lastV {
				lastV = t
			}
		case "audio":
			if t > lastA {
				lastA = t
			}
		}
	}
	last := lastV
	if lastA > last {
		last = lastA
	}
	const slack = 60.0
	if last < 0 {
		r.add(sevError, catMissing, "Cut off: the end of the film is missing (no data in the last few minutes)")
		return
	}
	if last < end-slack {
		r.add(sevError, catMissing, "Cut off: the film stops at %s of %s", fmtDur(last-startTime), fmtDur(r.Duration))
		return
	}
	if hasVideo && (lastV < 0 || lastV < end-slack) && hasAudio {
		r.add(sevError, catMissing, "Cut off: the picture stops before the end")
	}
	if hasAudio && (lastA < 0 || lastA < end-slack) && hasVideo {
		r.add(sevError, catMissing, "Sound stops before the end of the film")
	}
}

var (
	reFreezeStart = regexp.MustCompile(`freeze_start: ([0-9.]+)`)
	reFreezeDur   = regexp.MustCompile(`freeze_duration: ([0-9.]+)`)
	reBlack       = regexp.MustCompile(`black_start:([0-9.]+) black_end:([0-9.]+)`)
	reSilStart    = regexp.MustCompile(`silence_start: (-?[0-9.]+)`)
	reSilDur      = regexp.MustCompile(`silence_duration: ([0-9.]+)`)
)

// checkEnding decodes the last 90 seconds (key frames only, so it's quick)
// and looks for a picture that is frozen or blank with no sound - which is
// what a broken or missing ending usually looks like.
func (s *Scanner) checkEnding(ctx context.Context, r *Result, audioIdx int, hasAudio bool) {
	window := 90.0
	if r.Duration < window*2 {
		return
	}
	args := []string{"-hide_banner", "-nostdin", "-v", "info", "-sseof", fmt.Sprintf("-%.0f", window),
		"-skip_frame", "nokey", "-i", r.Path, "-map", "0:v:0"}
	filters := "scale=160:-2,freezedetect=n=0.003:d=40,blackdetect=d=40:pix_th=0.10"
	args = append(args, "-vf", filters)
	if hasAudio {
		args = append(args, "-map", fmt.Sprintf("0:a:%d", audioIdx), "-af", "silencedetect=n=-50dB:d=40")
	}
	args = append(args, "-f", "null", "-")
	_, stderr, err := runCmd(ctx, 4*time.Minute, s.tools.FFmpeg, args...)
	if err != nil && ctx.Err() != nil {
		return
	}
	frozen := spanFrom(stderr, reFreezeStart, reFreezeDur, window)
	silent := window
	if hasAudio {
		silent = spanFrom(stderr, reSilStart, reSilDur, window)
	}
	black := 0.0
	for _, m := range reBlack.FindAllStringSubmatch(stderr, -1) {
		a, _ := strconv.ParseFloat(m[1], 64)
		b, _ := strconv.ParseFloat(m[2], 64)
		black += b - a
	}
	// A still black picture also counts as "frozen": that's a black ending, not a broken one.
	if black >= frozen*0.8 {
		frozen = 0
	}
	switch {
	case frozen >= 50 && silent >= 50:
		r.add(sevError, catMissing, "Broken ending: the picture freezes with no sound for the last %.0f seconds", minF(frozen, silent))
	case black >= 80 && silent >= 80:
		r.add(sevWarn, catMissing, "Ending may be missing: the last %.0f seconds are black and silent", minF(black, silent))
	case frozen >= 85:
		r.add(sevWarn, catMissing, "Ending may be broken: the picture is frozen for the last %.0f seconds", frozen)
	}
}

// spanFrom adds up detected spans; a span that starts but never ends runs to the end of the window.
func spanFrom(text string, startRe, durRe *regexp.Regexp, window float64) float64 {
	starts := startRe.FindAllStringSubmatch(text, -1)
	durs := durRe.FindAllStringSubmatch(text, -1)
	total := 0.0
	for _, d := range durs {
		v, _ := strconv.ParseFloat(d[1], 64)
		total += v
	}
	if len(starts) > len(durs) {
		st, _ := strconv.ParseFloat(starts[len(starts)-1][1], 64)
		if st < 0 {
			st = 0
		}
		total += window - st
	}
	return total
}

func minF(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

func (s *Scanner) deepScan(ctx context.Context, r *Result) {
	timeout := time.Duration(r.Duration*2+600) * time.Second
	_, stderr, err := runCmd(ctx, timeout, s.tools.FFmpeg, "-v", "error", "-nostdin", "-i", r.Path, "-map", "0:v:0?", "-map", "0:a?", "-f", "null", "-")
	if ctx.Err() != nil {
		return
	}
	lines := nonEmptyLines(stderr)
	if err != nil && len(lines) == 0 {
		r.add(sevError, catMissing, "Full check failed: %v", err)
		return
	}
	if len(lines) > 0 {
		sev := sevWarn
		if len(lines) > 50 {
			sev = sevError
		}
		r.add(sev, catMissing, "Full check: %d damaged spots found (picture glitches or skips likely)", len(lines))
	}
}

func sidecarSubs(video string) []string {
	dir := filepath.Dir(video)
	stem := strings.ToLower(strings.TrimSuffix(filepath.Base(video), filepath.Ext(video)))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var langs []string
	check := func(name string) {
		if !subExts[strings.ToLower(filepath.Ext(name))] {
			return
		}
		base := strings.ToLower(strings.TrimSuffix(name, filepath.Ext(name)))
		l := ""
		for _, tok := range tokenSplit.Split(base, -1) {
			if c, ok := langCanon[tok]; ok {
				l = c
			}
		}
		langs = append(langs, l)
	}
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() {
			ln := strings.ToLower(n)
			if ln == "subs" || ln == "subtitles" || ln == "sub" {
				if sub, err := os.ReadDir(filepath.Join(dir, n)); err == nil {
					for _, x := range sub {
						if !x.IsDir() {
							check(x.Name())
						}
					}
				}
			}
			continue
		}
		if strings.HasPrefix(strings.ToLower(n), stem) {
			check(n)
		}
	}
	return langs
}

// ---------- helpers ----------

func fmtDur(sec float64) string {
	if sec <= 0 {
		return ""
	}
	s := int(sec + 0.5)
	return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
}

func fmtRate(bps float64) string {
	if bps < 1e6 {
		return fmt.Sprintf("%.0f kbps", bps/1000)
	}
	return fmt.Sprintf("%.1f Mbps", bps/1e6)
}

func firstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return l
		}
	}
	return ""
}

func nonEmptyLines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}
