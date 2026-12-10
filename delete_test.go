package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDelete(t *testing.T) {
	root := t.TempDir()
	mk := func(rel string) string {
		p := filepath.Join(root, rel)
		os.MkdirAll(filepath.Dir(p), 0755)
		os.WriteFile(p, []byte("12345"), 0644)
		return p
	}
	film := mk("Bad Film (2010)/Bad Film (2010).mkv")
	mk("Bad Film (2010)/Bad Film (2010).srt")
	loose := mk("Loose Film (2001).mkv")
	catA := mk("Action/Film A (2001).mkv")
	mk("Action/Film B (2002).mkv")
	empty := filepath.Join(root, "Empty (2011)")
	os.MkdirAll(empty, 0755)
	outside := filepath.Join(t.TempDir(), "x.mkv")
	os.WriteFile(outside, []byte("1"), 0644)
	res := []*Result{{Path: film, IsFile: true}, {Path: loose, IsFile: true}, {Path: catA, IsFile: true},
		{Path: filepath.Join(root, "Action/Film B (2002).mkv"), IsFile: true}, {Path: empty}, {Path: outside, IsFile: true}, {Path: root}}

	if _, err := planDelete(root, res, filepath.Join(root, "Nope.mkv")); err == nil {
		t.Error("path not in results was allowed")
	}
	if _, err := planDelete(root, res, outside); err == nil {
		t.Error("path outside the scanned folder was allowed")
	}
	if _, err := planDelete(root, res, root); err == nil {
		t.Error("the scanned folder itself was allowed")
	}
	pl, err := planDelete(root, res, film)
	if err != nil || !pl.FileOK || pl.Folder != filepath.Dir(film) || pl.FolderFiles != 2 || pl.FolderSize != 10 {
		t.Errorf("film plan wrong: %+v %v", pl, err)
	}
	if pl, _ := planDelete(root, res, loose); pl == nil || pl.Folder != "" || !pl.FileOK {
		t.Errorf("loose film must offer the file only: %+v", pl)
	}
	if pl, _ := planDelete(root, res, catA); pl == nil || pl.Folder != "" {
		t.Errorf("category folder holding other films must not be offered: %+v", pl)
	}
	if pl, err := planDelete(root, res, empty); err != nil || pl.FileOK || pl.Folder != empty {
		t.Errorf("empty folder plan wrong: %+v %v", pl, err)
	}
	if _, _, err := doDelete(root, res, loose, true); err == nil {
		t.Error("whole-folder delete of a loose film was allowed")
	}
	gone, _, err := doDelete(root, res, film, true)
	if err != nil || gone != filepath.Dir(film) {
		t.Fatalf("folder delete: %v %v", gone, err)
	}
	if _, err := os.Stat(gone); !os.IsNotExist(err) {
		t.Error("folder still there")
	}
	res = dropResults(res, gone)
	if findResult(res, film) != nil || len(res) != 6 {
		t.Errorf("results not dropped: %d", len(res))
	}
	if _, err := planDelete(root, append(res, &Result{Path: film, IsFile: true}), film); err == nil {
		t.Error("deleting an already-deleted film should say it's gone")
	}
	if gone, _, err := doDelete(root, res, catA, false); err != nil || gone != catA {
		t.Errorf("file delete: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "Action/Film B (2002).mkv")); err != nil {
		t.Error("deleting one file removed its neighbour")
	}
}
