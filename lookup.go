package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// FilmInfo is what we know about a film from an online database.
type FilmInfo struct {
	Title    string `json:"title"`
	Year     int    `json:"year"`
	Runtime  int    `json:"runtime"` // minutes
	OrigLang string `json:"origLang"`
	Source   string `json:"source"`
}

type cacheEntry struct {
	Info    *FilmInfo `json:"info"` // nil = not found
	Checked time.Time `json:"checked"`
}

// RuntimeLookup finds official runtimes on Wikidata (free, no key) or
// TMDb (if the user supplies an API key). Results are cached on disk.
type RuntimeLookup struct {
	tmdbKey   string
	client    *http.Client
	mu        sync.Mutex
	reqMu     sync.Mutex // one request at a time, politely spaced
	lastReq   time.Time
	cache     map[string]cacheEntry
	cachePath string
	dirty     bool
	failures  int
	disabled  string
	OnNotice  func(string)
}

const userAgent = "FilmCheck/2.0 (home film library checker)"

func NewRuntimeLookup(tmdbKey string) *RuntimeLookup {
	l := &RuntimeLookup{
		tmdbKey: strings.TrimSpace(tmdbKey),
		client:  &http.Client{Timeout: 20 * time.Second},
		cache:   map[string]cacheEntry{},
	}
	l.cachePath = filepath.Join(appDataDir(), "film-info-cache.json")
	if b, err := os.ReadFile(l.cachePath); err == nil {
		json.Unmarshal(b, &l.cache)
	}
	return l
}

func (l *RuntimeLookup) Save() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.dirty {
		return
	}
	if b, err := json.Marshal(l.cache); err == nil {
		os.MkdirAll(filepath.Dir(l.cachePath), 0755)
		os.WriteFile(l.cachePath, b, 0644)
		l.dirty = false
	}
}

// yearRe finds a release year: 19xx or 20xx standing on its own.
var yearRe = regexp.MustCompile(`(?:19|20)\d{2}`)

func isYearEdge(c byte) bool { return strings.IndexByte(" ._-()[]", c) >= 0 }

// findYear returns where a film's year is in a name, or -1. A year in
// brackets wins ("1917 (2019)"); otherwise the last one, ignoring years
// that haven't happened ("Blade Runner 2049 (2017)", "Movie.2049.2017").
func findYear(s string) (start, end, year int) {
	maxYear := time.Now().Year() + 1
	best := -1
	var bs, be, by int
	for _, m := range yearRe.FindAllStringIndex(s, -1) {
		a, b := m[0], m[1]
		if a == 0 || !isYearEdge(s[a-1]) || (b < len(s) && !isYearEdge(s[b])) {
			continue // a name can't start with its year, and 19999 isn't one
		}
		y, _ := strconv.Atoi(s[a:b])
		if y < 1900 || y > maxYear {
			continue
		}
		bracketed := s[a-1] == '(' || s[a-1] == '['
		score := 1
		if bracketed {
			score = 2
		}
		if score >= best {
			best, bs, be, by = score, a, b, y
			if bracketed {
				bs--
				if be < len(s) && (s[be] == ')' || s[be] == ']') {
					be++
				}
			}
		}
	}
	if best < 0 {
		return -1, -1, 0
	}
	return bs, be, by
}

var bracketJunk = regexp.MustCompile(`\[[^\]]*\]|\{[^}]*\}`)
var cutWords = regexp.MustCompile(`(?i)[ ._\-](1080p|720p|2160p|480p|4k|uhd|bluray|blu-ray|brrip|bdrip|web-?dl|webrip|dvdrip|hdtv|x264|x265|h264|h265|hevc|remux|extended|unrated|directors|remastered|proper|repack)([ ._\-].*)?$`)

// ParseTitle pulls "Title" and year out of a file or folder name.
func ParseTitle(path string) (string, int) {
	cands := []string{strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)), filepath.Base(filepath.Dir(path))}
	clean := func(t string) string {
		t = strings.NewReplacer(".", " ", "_", " ").Replace(t)
		t = strings.TrimSpace(strings.TrimRight(strings.TrimSpace(t), "-([ "))
		return strings.Join(strings.Fields(t), " ")
	}
	for _, s := range cands {
		s = strings.TrimSpace(bracketJunk.ReplaceAllString(s, " "))
		if st, _, y := findYear(s); st > 0 {
			if t := clean(s[:st]); t != "" {
				return t, y
			}
		}
	}
	// no year anywhere: use the file name without release junk
	s := strings.TrimSpace(bracketJunk.ReplaceAllString(cands[0], " "))
	s = cutWords.ReplaceAllString(s, "")
	s = cdPart.ReplaceAllString(" "+s, "")
	return clean(s), 0
}

func (l *RuntimeLookup) Lookup(ctx context.Context, path string) *FilmInfo {
	title, year := ParseTitle(path)
	if title == "" || year == 0 {
		// without a year there are too many films with the same name to be sure
		return nil
	}
	src := "wd"
	if l.tmdbKey != "" {
		src = "tmdb"
	}
	key := src + "|" + strings.ToLower(title) + "|" + strconv.Itoa(year)
	l.mu.Lock()
	if e, ok := l.cache[key]; ok && (e.Info != nil || time.Since(e.Checked) < 14*24*time.Hour) {
		l.mu.Unlock()
		return e.Info
	}
	disabled := l.disabled
	l.mu.Unlock()
	if disabled != "" {
		return nil
	}

	var info *FilmInfo
	var err error
	if l.tmdbKey != "" {
		info, err = l.tmdb(ctx, title, year)
	} else {
		info, err = l.wikidata(ctx, title, year)
	}
	if err != nil {
		l.mu.Lock()
		l.failures++
		if l.failures >= 4 && l.disabled == "" {
			l.disabled = err.Error()
			if l.OnNotice != nil {
				l.OnNotice("Official runtime check turned off for this scan: " + err.Error())
			}
		}
		l.mu.Unlock()
		return nil
	}
	l.mu.Lock()
	l.failures = 0
	l.cache[key] = cacheEntry{Info: info, Checked: time.Now()}
	l.dirty = true
	l.mu.Unlock()
	return info
}

func (l *RuntimeLookup) getJSON(ctx context.Context, u string, header map[string]string, v any) error {
	l.reqMu.Lock()
	defer l.reqMu.Unlock()
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		if wait := 250*time.Millisecond - time.Since(l.lastReq); wait > 0 {
			time.Sleep(wait)
		}
		l.lastReq = time.Now()
		req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
		if err != nil {
			return err
		}
		req.Header.Set("User-Agent", userAgent)
		req.Header.Set("Accept", "application/json")
		for k, val := range header {
			req.Header.Set(k, val)
		}
		resp, err := l.client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			lastErr = fmt.Errorf("no internet connection? (%v)", shortErr(err))
			if attempt >= 1 {
				return lastErr // network down: give up quickly
			}
			time.Sleep(time.Second)
			continue
		}
		if resp.StatusCode == 429 || resp.StatusCode >= 500 {
			resp.Body.Close()
			lastErr = fmt.Errorf("the film database is busy (HTTP %d)", resp.StatusCode)
			wait := time.Duration(3*(attempt+1)) * time.Second
			if ra, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && ra > 0 {
				wait = time.Duration(ra) * time.Second
				if wait > 90*time.Second {
					wait = 90 * time.Second
				}
			}
			select {
			case <-time.After(wait):
			case <-ctx.Done():
				return ctx.Err()
			}
			continue
		}
		if resp.StatusCode == 401 {
			resp.Body.Close()
			return fmt.Errorf("TMDb didn't accept the API key")
		}
		if resp.StatusCode != 200 {
			resp.Body.Close()
			return fmt.Errorf("film database answered HTTP %d", resp.StatusCode)
		}
		err = json.NewDecoder(resp.Body).Decode(v)
		resp.Body.Close()
		return err
	}
	return lastErr
}

func shortErr(err error) string {
	s := err.Error()
	if i := strings.LastIndex(s, ": "); i >= 0 {
		return s[i+2:]
	}
	return s
}

// ---------- Wikidata ----------

var wdLangs = map[string]string{
	"Q1860": "eng", "Q150": "fre", "Q188": "ger", "Q1321": "spa", "Q652": "ita", "Q5146": "por",
	"Q7411": "dut", "Q7737": "rus", "Q5287": "jpn", "Q9176": "kor", "Q7850": "chi", "Q9192": "chi",
	"Q9186": "chi", "Q1568": "hin", "Q5885": "tam", "Q8097": "tel", "Q13955": "ara", "Q256": "tur",
	"Q809": "pol", "Q9027": "swe", "Q9043": "nor", "Q9035": "dan", "Q1412": "fin", "Q9056": "cze",
	"Q9067": "hun", "Q9129": "gre", "Q9288": "heb", "Q9217": "tha", "Q9199": "vie", "Q8798": "ukr",
	"Q7913": "rum", "Q9240": "ind", "Q9168": "per", "Q36236": "mal", "Q33673": "ben", "Q1617": "urd",
}

var yearFilm = regexp.MustCompile(`((?:19|20)\d{2}).*\bfilm\b`)

type wdSnak struct {
	Mainsnak struct {
		Datavalue struct {
			Value json.RawMessage `json:"value"`
		} `json:"datavalue"`
	} `json:"mainsnak"`
	Rank string `json:"rank"`
}

func (l *RuntimeLookup) wikidata(ctx context.Context, title string, year int) (*FilmInfo, error) {
	q := url.Values{"action": {"wbsearchentities"}, "search": {title}, "language": {"en"}, "uselang": {"en"},
		"type": {"item"}, "limit": {"12"}, "format": {"json"}}
	var sr struct {
		Search []struct {
			ID          string `json:"id"`
			Label       string `json:"label"`
			Description string `json:"description"`
		} `json:"search"`
	}
	if err := l.getJSON(ctx, "https://www.wikidata.org/w/api.php?"+q.Encode(), nil, &sr); err != nil {
		return nil, err
	}
	// Candidates whose description says they're a film, best year match first.
	var ids []string
	var exact, near, other []string
	for _, c := range sr.Search {
		d := strings.ToLower(c.Description)
		if !strings.Contains(d, "film") || strings.Contains(d, "film series") || strings.Contains(d, "festival") || strings.Contains(d, "soundtrack") {
			continue
		}
		if m := yearFilm.FindStringSubmatch(d); m != nil && year > 0 {
			y, _ := strconv.Atoi(m[1])
			switch {
			case y == year:
				exact = append(exact, c.ID)
			case y == year-1 || y == year+1:
				near = append(near, c.ID)
			}
			continue
		}
		other = append(other, c.ID)
	}
	ids = append(append(append(ids, exact...), near...), other...)
	if len(ids) == 0 {
		return nil, nil
	}
	if len(ids) > 6 {
		ids = ids[:6]
	}
	q = url.Values{"action": {"wbgetentities"}, "ids": {strings.Join(ids, "|")}, "props": {"claims|labels"},
		"languages": {"en"}, "format": {"json"}}
	var er struct {
		Entities map[string]struct {
			Labels map[string]struct {
				Value string `json:"value"`
			} `json:"labels"`
			Claims map[string][]wdSnak `json:"claims"`
		} `json:"entities"`
	}
	if err := l.getJSON(ctx, "https://www.wikidata.org/w/api.php?"+q.Encode(), nil, &er); err != nil {
		return nil, err
	}
	for _, id := range ids {
		e, ok := er.Entities[id]
		if !ok {
			continue
		}
		info := &FilmInfo{Source: "Wikidata", Title: e.Labels["en"].Value}
		// release year: earliest publication date
		for _, c := range e.Claims["P577"] {
			var v struct {
				Time string `json:"time"`
			}
			if json.Unmarshal(c.Mainsnak.Datavalue.Value, &v) == nil && len(v.Time) >= 5 {
				if y, err := strconv.Atoi(v.Time[1:5]); err == nil && (info.Year == 0 || y < info.Year) {
					info.Year = y
				}
			}
		}
		if year > 0 && info.Year > 0 && (info.Year < year-1 || info.Year > year+1) {
			continue
		}
		// runtime: the shortest listed version (theatrical cut), in minutes
		for _, c := range e.Claims["P2047"] {
			var v struct {
				Amount string `json:"amount"`
				Unit   string `json:"unit"`
			}
			if json.Unmarshal(c.Mainsnak.Datavalue.Value, &v) != nil {
				continue
			}
			amt, err := strconv.ParseFloat(strings.TrimPrefix(v.Amount, "+"), 64)
			if err != nil || amt <= 0 {
				continue
			}
			switch {
			case strings.HasSuffix(v.Unit, "/Q11574"): // second
				amt /= 60
			case strings.HasSuffix(v.Unit, "/Q25235"): // hour
				amt *= 60
			case strings.HasSuffix(v.Unit, "/Q7727"): // minute
			default:
				continue
			}
			m := int(amt + 0.5)
			if m >= 40 && (info.Runtime == 0 || m < info.Runtime) {
				info.Runtime = m
			}
		}
		for _, c := range e.Claims["P364"] {
			var v struct {
				ID string `json:"id"`
			}
			if json.Unmarshal(c.Mainsnak.Datavalue.Value, &v) == nil {
				if l, ok := wdLangs[v.ID]; ok {
					info.OrigLang = l
					break
				}
			}
		}
		if info.Runtime > 0 || info.OrigLang != "" {
			return info, nil
		}
	}
	return nil, nil
}

// ---------- TMDb ----------

func (l *RuntimeLookup) tmdb(ctx context.Context, title string, year int) (*FilmInfo, error) {
	auth := func(u string) (string, map[string]string) {
		if len(l.tmdbKey) > 40 { // v4 "read access token"
			return u, map[string]string{"Authorization": "Bearer " + l.tmdbKey}
		}
		return u + "&api_key=" + url.QueryEscape(l.tmdbKey), nil
	}
	q := url.Values{"query": {title}}
	if year > 0 {
		q.Set("year", strconv.Itoa(year))
	}
	var sr struct {
		Results []struct {
			ID int `json:"id"`
		} `json:"results"`
	}
	u, h := auth("https://api.themoviedb.org/3/search/movie?" + q.Encode())
	if err := l.getJSON(ctx, u, h, &sr); err != nil {
		return nil, err
	}
	if len(sr.Results) == 0 {
		return nil, nil
	}
	var m struct {
		Title            string `json:"title"`
		Runtime          int    `json:"runtime"`
		OriginalLanguage string `json:"original_language"`
		ReleaseDate      string `json:"release_date"`
	}
	u, h = auth(fmt.Sprintf("https://api.themoviedb.org/3/movie/%d?x=1", sr.Results[0].ID))
	if err := l.getJSON(ctx, u, h, &m); err != nil {
		return nil, err
	}
	info := &FilmInfo{Title: m.Title, Runtime: m.Runtime, OrigLang: canonLang(m.OriginalLanguage), Source: "TMDb"}
	if len(m.ReleaseDate) >= 4 {
		info.Year, _ = strconv.Atoi(m.ReleaseDate[:4])
	}
	return info, nil
}
