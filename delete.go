package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Deleting from the results list. Only things the last scan listed, inside
// the folder that was scanned, can be deleted - never the scanned folder
// itself - and the page always shows what will go and asks first.

type deletePlan struct {
	Path     string `json:"path"`
	Name     string `json:"name"`
	FileOK   bool   `json:"fileOK"` // the film file itself can be deleted
	FileSize int64  `json:"fileSize"`

	Folder      string   `json:"folder"` // the film's folder, if it can be deleted as a whole
	FolderName  string   `json:"folderName"`
	FolderFiles int      `json:"folderFiles"`
	FolderSize  int64    `json:"folderSize"`
	OtherFilms  []string `json:"otherFilms"` // other checked films that are in that folder too
	NoFolderWhy string   `json:"noFolderWhy"`

	Recycle bool `json:"recycle"` // goes to the Recycle Bin (false: deleted for good)
}

const maxFolderEntries = 3000

func insideFolder(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func findResult(results []*Result, p string) *Result {
	for _, r := range results {
		if r.Path == p {
			return r
		}
	}
	return nil
}

// planDelete works out what deleting this result could remove.
func planDelete(root string, results []*Result, p string) (*deletePlan, error) {
	r := findResult(results, p)
	if r == nil || root == "" {
		return nil, fmt.Errorf("this isn't in the results any more - scan again")
	}
	if !insideFolder(root, p) {
		return nil, fmt.Errorf("only things inside the scanned folder can be deleted")
	}
	pl := &deletePlan{Path: p, Name: filepath.Base(p), Recycle: canRecycle(p)}
	folder := filepath.Dir(p)
	st, err := os.Lstat(p)
	switch {
	case err == nil && st.Mode().IsRegular():
		pl.FileOK, pl.FileSize = true, st.Size()
	case err == nil && st.IsDir():
		folder = p
	case errors.Is(err, fs.ErrNotExist) && r.IsFile:
		return nil, fmt.Errorf("it's already gone - it was moved or deleted")
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return nil, fmt.Errorf("can't reach it: %v", err)
	}

	// Can the film's whole folder go (subtitles, posters, extras and all)?
	others := []string{}
	for _, o := range results {
		if o.IsFile && o.Path != p && insideFolder(folder, o.Path) {
			others = append(others, filepath.Base(o.Path))
		}
	}
	_, _, year := findYear(filepath.Base(folder))
	switch {
	case !insideFolder(root, folder):
		pl.NoFolderWhy = "This film isn't in a folder of its own."
	case len(others) > 0 && (year == 0 || len(others) > 3):
		pl.NoFolderWhy = fmt.Sprintf("Its folder holds %d other films, so only the file itself can be deleted.", len(others))
	default:
		n, size, err := folderSize(folder)
		if err != nil {
			pl.NoFolderWhy = err.Error()
			break
		}
		pl.Folder, pl.FolderName, pl.FolderFiles, pl.FolderSize, pl.OtherFilms = folder, filepath.Base(folder), n, size, others
	}
	if !pl.FileOK && pl.Folder == "" {
		return nil, fmt.Errorf("%s Delete it from Explorer instead (Show in folder).", pl.NoFolderWhy)
	}
	return pl, nil
}

func folderSize(dir string) (files int, size int64, err error) {
	seen := 0
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if seen++; seen > maxFolderEntries {
			return fmt.Errorf("that folder holds too many files to delete from here")
		}
		if d.Type().IsRegular() {
			files++
			if i, err := d.Info(); err == nil {
				size += i.Size()
			}
		}
		return nil
	})
	return
}

// doDelete deletes what the person chose and returns which path went.
func doDelete(root string, results []*Result, p string, wholeFolder bool) (gone string, recycled bool, err error) {
	pl, err := planDelete(root, results, p)
	if err != nil {
		return "", false, err
	}
	target := p
	if wholeFolder {
		if pl.Folder == "" {
			return "", false, errors.New(pl.NoFolderWhy)
		}
		target = pl.Folder
	} else if !pl.FileOK {
		return "", false, fmt.Errorf("choose to delete the folder")
	}
	recycled, err = removePath(target, pl.Recycle)
	if err != nil {
		logf("delete %s: %v", target, err)
		if errors.Is(err, errCancelled) {
			return "", false, err
		}
		if _, serr := os.Stat(target); serr != nil && errors.Is(serr, fs.ErrNotExist) {
			return target, recycled, nil // it went anyway
		}
		return "", false, fmt.Errorf("couldn't delete it: %s", friendlyDeleteError(err))
	}
	logf("deleted %s (recycle bin: %v)", target, recycled)
	return target, recycled, nil
}

var errCancelled = errors.New("not deleted")

func friendlyDeleteError(err error) string {
	s := err.Error()
	l := strings.ToLower(s)
	switch {
	case strings.Contains(l, "being used by another process") || strings.Contains(l, "sharing violation"):
		return "it's open in another program (close your video player and try again)"
	case strings.Contains(l, "access is denied") || strings.Contains(l, "permission denied"):
		return "you don't have permission to delete it on the NAS (check the shared folder's permissions)"
	case strings.Contains(l, "read-only"):
		return "the drive or file is read-only"
	}
	return s
}

// dropResults removes everything at or under gone from the results.
func dropResults(results []*Result, gone string) []*Result {
	out := results[:0:0]
	for _, r := range results {
		if r.Path == gone || insideFolder(gone, r.Path) {
			continue
		}
		out = append(out, r)
	}
	return out
}
