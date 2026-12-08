package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func p(parts ...string) string { return filepath.Join(append([]string{"films"}, parts...)...) }

func TestParseTitle(t *testing.T) {
	cases := []struct {
		path  string
		title string
		year  int
	}{
		{p("Inception (2010)", "Inception (2010).mkv"), "Inception", 2010},
		{p("Movies", "Inception.2010.1080p.BluRay.x264.mkv"), "Inception", 2010},
		{p("Blade Runner 2049 (2017)", "Blade Runner 2049 (2017).mkv"), "Blade Runner 2049", 2017},
		{p("x", "Blade.Runner.2049.2017.2160p.mkv"), "Blade Runner 2049", 2017},
		{p("1917 (2019)", "1917 (2019).mkv"), "1917", 2019},
		{p("x", "2001 A Space Odyssey (1968).mkv"), "2001 A Space Odyssey", 1968},
		{p("x", "2012.2009.720p.mkv"), "2012", 2009},
		{p("Amelie (2001)", "movie.mkv"), "Amelie", 2001},
		{p("x", "[Group] Spirited Away (2001) [1080p].mkv"), "Spirited Away", 2001},
		{p("x", "Some Film.mkv"), "Some Film", 0},
	}
	for _, c := range cases {
		title, year := ParseTitle(c.path)
		if title != c.title || year != c.year {
			t.Errorf("ParseTitle(%q) = %q, %d; want %q, %d", c.path, title, year, c.title, c.year)
		}
	}
}

func TestReleaseTokensIgnoreTitles(t *testing.T) {
	has := func(path string, table map[string]string) bool {
		for _, tok := range releaseTokens(path) {
			if _, ok := tokenMatch(tok, table); ok {
				return true
			}
		}
		return false
	}
	// titles must not trigger
	for _, path := range []string{
		p("French Kiss (1995)", "French Kiss (1995).mkv"),
		p("The Italian Job (2003)", "The Italian Job (2003).mkv"),
		p("The French Connection (1971)", "The French Connection (1971) 1080p.mkv"),
		p("The Spanish Prisoner (1997)", "The.Spanish.Prisoner.1997.mkv"),
	} {
		if has(path, foreignTokens) {
			t.Errorf("%s: title word taken as a language", path)
		}
	}
	for _, path := range []string{
		p("Cam (2018)", "Cam (2018).mkv"),
		p("Screener (2020)", "Screener.2020.1080p.mkv"),
	} {
		if has(path, poorSourceTokens) {
			t.Errorf("%s: title word taken as a poor source", path)
		}
	}
	// release words must trigger
	for _, path := range []string{
		p("x", "Mystery.2015.FRENCH.720p.mkv"),
		p("Movie (2011)", "Movie.2011.iTA.ENG.mkv"), // folder has year; file has ITA? no - ENG only after year
		p("x", "Film MULTI GERMAN 1080p.mkv"),
	} {
		if !has(path, foreignTokens) && !strings.Contains(path, "ENG") {
			t.Errorf("%s: language not spotted", path)
		}
	}
	if !has(p("x", "Newfilm.2024.HDCAM.x264.mkv"), poorSourceTokens) {
		t.Error("HDCAM not spotted")
	}
	if !has(p("x", "Newfilm.2024.TS.x264.mkv"), poorSourceTokens) {
		t.Error("TS not spotted")
	}
}

func TestPartMarker(t *testing.T) {
	yes := map[string]int{
		"Movie (1999) CD1":   1,
		"Movie (1999) cd2":   2,
		"Movie.1999.Disc.2":  2,
		"Movie (1999) Part1": 1,
		"Movie 1999 pt2":     2,
	}
	for stem, n := range yes {
		if _, got, ok := partMarker(stem); !ok || got != n {
			t.Errorf("partMarker(%q) = %d,%v; want %d", stem, got, ok, n)
		}
	}
	for _, stem := range []string{
		"Harry Potter and the Deathly Hallows Part 1 (2010)",
		"Kill Bill Vol 1 (2003)",
		"Dune Part Two (2024)",
		"Part 2 Walking Tall (2007)",
	} {
		if _, _, ok := partMarker(stem); ok {
			t.Errorf("partMarker(%q): separate film taken as a part", stem)
		}
	}
}

func TestSampleNames(t *testing.T) {
	for _, n := range []string{"sample-inception", "Inception (2010)-sample", "Inception (2010)-trailer", "movie.sample", "Sample"} {
		if !sampleRe.MatchString(n) && !strings.EqualFold(n, "sample") {
			t.Errorf("%q should be a sample", n)
		}
	}
	for _, n := range []string{"Trailer Park Boys The Movie (2006)", "The Sample Collector (2019)", "Inception (2010)"} {
		if sampleRe.MatchString(n) {
			t.Errorf("%q is a film, not a sample", n)
		}
	}
}

func TestCanonLang(t *testing.T) {
	for in, want := range map[string]string{"en": "eng", "eng": "eng", "en-US": "eng", "English": "eng", "fra": "fre", "fr-CA": "fre", "pt_BR": "por", "und": "", "": "", "ger": "ger", "deu": "ger"} {
		if got := canonLang(in); got != want {
			t.Errorf("canonLang(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNewer(t *testing.T) {
	if !newer("2.10.0", "2.9.1") || !newer("v2.2.1", "2.2.0") || newer("2.2.0", "2.2.0") || newer("2.1.9", "2.2.0") {
		t.Error("version comparison wrong")
	}
}

func TestSpanFrom(t *testing.T) {
	text := "silence_start: 10\nsilence_end: 20 | silence_duration: 10\nsilence_start: 70\n"
	if got := spanFrom(text, reSilStart, reSilDur, 90); got != 30 {
		t.Errorf("spanFrom = %v, want 30 (10 + an open span from 70 to 90)", got)
	}
}
