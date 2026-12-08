package main

import (
	"encoding/csv"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

var catLabel = map[string]string{catLanguage: "Language", catMissing: "Missing content", catQuality: "Quality"}

func sevName(s int) string {
	switch s {
	case sevError:
		return "Problem"
	case sevWarn:
		return "Check"
	}
	return "OK"
}

func sortResults(rs []*Result) {
	sort.SliceStable(rs, func(i, j int) bool {
		if rs[i].Status != rs[j].Status {
			return rs[i].Status > rs[j].Status
		}
		return strings.ToLower(rs[i].Rel) < strings.ToLower(rs[j].Rel)
	})
}

func reportsDir() string { return filepath.Join(documentsDir(), "FilmCheck Reports") }

// writeReports saves an HTML report and a CSV (for Excel) and returns their paths.
func writeReports(o Options, results []*Result, ignored map[string]bool, stopped bool) (string, string, error) {
	rs := append([]*Result(nil), results...)
	sortResults(rs)
	dir := reportsDir()
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", "", err
	}
	stamp := time.Now().Format("2006-01-02 1504")
	csvPath := filepath.Join(dir, "FilmCheck "+stamp+".csv")
	htmlPath := filepath.Join(dir, "FilmCheck "+stamp+".html")
	if err := writeCSV(csvPath, rs, ignored); err != nil {
		return "", "", err
	}
	if err := writeHTML(htmlPath, o, rs, ignored, stopped); err != nil {
		return "", csvPath, err
	}
	return htmlPath, csvPath, nil
}

func writeCSV(p string, rs []*Result, ignored map[string]bool) error {
	f, err := os.Create(p)
	if err != nil {
		return err
	}
	defer f.Close()
	f.WriteString("\uFEFF") // so Excel reads accented characters correctly
	w := csv.NewWriter(f)
	w.Write([]string{"Status", "Film", "Folder", "Language issues", "Missing content", "Quality issues",
		"Length", "Official length (min)", "Audio", "Subtitles", "Quality", "Size (GB)", "Marked OK", "Full path"})
	for _, r := range rs {
		by := map[string][]string{}
		for _, i := range r.Issues {
			by[i.Cat] = append(by[i.Cat], i.Msg)
		}
		off := ""
		if r.Official > 0 {
			off = fmt.Sprint(r.Official)
		}
		ign := ""
		if ignored[r.Path] {
			ign = "yes"
		}
		w.Write([]string{sevName(r.Status), r.Name, r.Folder, strings.Join(by[catLanguage], "; "),
			strings.Join(by[catMissing], "; "), strings.Join(by[catQuality], "; "), fmtDur(r.Duration), off,
			r.Audio, r.Subs, r.Quality, fmt.Sprintf("%.2f", float64(r.Size)/1e9), ign, r.Path})
	}
	w.Flush()
	return w.Error()
}

func writeHTML(p string, o Options, rs []*Result, ignored map[string]bool, stopped bool) error {
	esc := html.EscapeString
	counts := map[string]int{}
	ok, films := 0, 0
	for _, r := range rs {
		if r.IsFile {
			films++
		}
		if ignored[r.Path] {
			continue
		}
		seen := map[string]bool{}
		for _, i := range r.Issues {
			if !seen[i.Cat] {
				counts[i.Cat]++
				seen[i.Cat] = true
			}
		}
		if r.Status == sevOK && r.IsFile {
			ok++
		}
	}
	var b strings.Builder
	b.WriteString(`<!DOCTYPE html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>FilmCheck report</title><style>
:root{--bg:#f6f7f9;--card:#fff;--ink:#1c1f24;--mute:#6b7280;--line:#e5e7eb;--red:#c0392b;--amber:#b7791f;--green:#2f855a}
body{font-family:"Segoe UI",system-ui,sans-serif;margin:0;background:var(--bg);color:var(--ink)}
main{max-width:1200px;margin:0 auto;padding:28px}
h1{margin:0;font-size:26px}.meta{color:var(--mute);margin:6px 0 20px}
.tiles{display:grid;grid-template-columns:repeat(4,1fr);gap:12px;margin-bottom:20px}
.tile{background:var(--card);border:1px solid var(--line);border-radius:10px;padding:14px 16px}
.tile b{display:block;font-size:28px}.tile span{color:var(--mute)}
input{padding:8px 12px;border:1px solid var(--line);border-radius:8px;width:300px;font:inherit}
table{width:100%;border-collapse:collapse;background:var(--card);border:1px solid var(--line);border-radius:10px;overflow:hidden;margin-top:12px;font-size:14px}
th,td{padding:10px 12px;border-bottom:1px solid var(--line);text-align:left;vertical-align:top}
th{background:#f0f2f5;font-weight:600}
.badge{font-size:12px;font-weight:600;padding:3px 8px;border-radius:999px;white-space:nowrap}
.s2 .badge{background:#fde8e6;color:var(--red)}.s1 .badge{background:#fdf3dc;color:var(--amber)}.s0 .badge{background:#e3f4ea;color:var(--green)}
.path{color:var(--mute);font-size:12px;word-break:break-all}
ul{margin:0;padding-left:16px}.cat{font-size:11px;color:var(--mute);text-transform:uppercase;letter-spacing:.03em}
.ign{opacity:.5}
</style></head><body><main>`)
	fmt.Fprintf(&b, `<h1>FilmCheck report</h1><div class=meta>%s &middot; %s &middot; films should be in %s%s</div>`,
		time.Now().Format("2 January 2006, 15:04"), esc(o.Folder), esc(prettyLang(o.Lang)),
		map[bool]string{true: " &middot; <b>scan was stopped early</b>", false: ""}[stopped])
	fmt.Fprintf(&b, `<div class=tiles><div class=tile><b style="color:var(--red)">%d</b><span>Wrong language</span></div><div class=tile><b style="color:var(--red)">%d</b><span>Missing content</span></div><div class=tile><b style="color:var(--amber)">%d</b><span>Poor quality</span></div><div class=tile><b style="color:var(--green)">%d</b><span>All good (of %d films)</span></div></div>`,
		counts[catLanguage], counts[catMissing], counts[catQuality], ok, films)
	b.WriteString(`<input id=q placeholder="Search films..." oninput=f()> <label><input type=checkbox id=ok onchange=f()> show films with no problems</label>`)
	b.WriteString(`<table><thead><tr><th>Status</th><th>Film</th><th>What's wrong</th><th>Length</th><th>Audio</th><th>Quality</th></tr></thead><tbody>`)
	for _, r := range rs {
		cls := fmt.Sprintf("s%d", r.Status)
		if ignored[r.Path] {
			cls += " ign"
		}
		fmt.Fprintf(&b, `<tr class="%s"><td><span class=badge>%s</span></td><td>%s<div class=path>%s</div></td><td><ul>`,
			cls, sevName(r.Status), esc(r.Name), esc(r.Folder))
		for _, i := range r.Issues {
			fmt.Fprintf(&b, "<li><span class=cat>%s</span> %s</li>", esc(catLabel[i.Cat]), esc(i.Msg))
		}
		length := fmtDur(r.Duration)
		if r.Official > 0 {
			length += fmt.Sprintf("<div class=path>official %d min</div>", r.Official)
		}
		fmt.Fprintf(&b, "</ul></td><td>%s</td><td>%s</td><td>%s</td></tr>", length, esc(r.Audio), esc(r.Quality))
	}
	b.WriteString(`</tbody></table></main><script>
function f(){const q=document.getElementById('q').value.toLowerCase(),ok=document.getElementById('ok').checked;
for(const tr of document.querySelectorAll('tbody tr')){tr.style.display=((ok||!tr.classList.contains('s0'))&&tr.textContent.toLowerCase().includes(q))?'':'none'}}
f();</script></body></html>`)
	return os.WriteFile(p, []byte(b.String()), 0644)
}
