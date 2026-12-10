//go:build !windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

func platformInit()            {}
func hideWindow(cmd *exec.Cmd) {}

func appDataDir() string {
	if d := os.Getenv("FILMCHECK_DATA"); d != "" {
		return d
	}
	d, err := os.UserConfigDir()
	if err != nil {
		return "filmcheck-data"
	}
	return filepath.Join(d, "filmcheck")
}

func openURL(u string) error  { return exec.Command("xdg-open", u).Start() }
func openFile(p string) error { return exec.Command("xdg-open", p).Start() }
func revealFile(p string) error {
	return exec.Command("xdg-open", filepath.Dir(p)).Start()
}
func pickFolder(start string) (string, error) {
	return "", fmt.Errorf("the folder picker isn't available - type or paste the path instead")
}
func documentsDir() string {
	if d := os.Getenv("FILMCHECK_DATA"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return home
}

func startDetached(exe string, args ...string) error {
	cmd := exec.Command(exe, args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Start()
}

func showWindow(url string) bool { return false }
func bringToFront()              {}
func messageBox(title, text string) {
	fmt.Println(title + ": " + text)
}

func canRecycle(p string) bool { return false }

func removePath(p string, recycle bool) (bool, error) {
	if st, err := os.Lstat(p); err == nil && st.IsDir() {
		return false, os.RemoveAll(p)
	}
	return false, os.Remove(p)
}
