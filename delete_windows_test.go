//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A network path (as a NAS share is) has no Recycle Bin: the delete must
// still work, and be reported as permanent.
func TestDeleteOnNetworkPath(t *testing.T) {
	local := t.TempDir()
	vol := filepath.VolumeName(local)
	root := `\\localhost\` + strings.TrimSuffix(vol, ":") + `$` + strings.TrimPrefix(local, vol)
	if _, err := os.Stat(root); err != nil {
		t.Skip("admin share not reachable:", err)
	}
	film := filepath.Join(root, "Film (2010)", "Film (2010).mkv")
	os.MkdirAll(filepath.Dir(film), 0755)
	os.WriteFile(film, []byte("x"), 0644)
	res := []*Result{{Path: film, IsFile: true}}
	pl, err := planDelete(root, res, film)
	if err != nil || pl.Recycle {
		t.Fatalf("network path should say permanent: %+v %v", pl, err)
	}
	gone, recycled, err := doDelete(root, res, film, true)
	if err != nil || recycled || gone != filepath.Dir(film) {
		t.Fatalf("network delete: %v %v %v", gone, recycled, err)
	}
	if _, err := os.Stat(filepath.Join(local, "Film (2010)")); !os.IsNotExist(err) {
		t.Fatal("folder still there")
	}
	if !canRecycle(local) {
		t.Error("local fixed drive should use the Recycle Bin")
	}
}
