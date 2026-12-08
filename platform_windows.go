//go:build windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"
)

var (
	kernel32            = syscall.NewLazyDLL("kernel32.dll")
	shell32             = syscall.NewLazyDLL("shell32.dll")
	procSetConsoleTitle = kernel32.NewProc("SetConsoleTitleW")
	procSetConsoleOutCP = kernel32.NewProc("SetConsoleOutputCP")
	procShellExecute    = shell32.NewProc("ShellExecuteW")
)

func platformInit() {
	if len(os.Args) > 1 {
		attachParentConsole()
	}
	procSetConsoleOutCP.Call(65001) // UTF-8, so film names with accents print correctly
	if t, err := syscall.UTF16PtrFromString("FilmCheck"); err == nil {
		procSetConsoleTitle.Call(uintptr(unsafe.Pointer(t)))
	}
}

// hideWindow stops ffprobe/ffmpeg from flashing up their own console windows.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}

func appDataDir() string {
	if d := os.Getenv("LOCALAPPDATA"); d != "" {
		return filepath.Join(d, "FilmCheck")
	}
	if d, err := os.UserConfigDir(); err == nil {
		return filepath.Join(d, "FilmCheck")
	}
	return "FilmCheck-data"
}

func shellOpen(target string) error {
	verb, _ := syscall.UTF16PtrFromString("open")
	t, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	r, _, _ := procShellExecute.Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(t)), 0, 0, 1)
	if r <= 32 {
		return fmt.Errorf("Windows couldn't open it (code %d)", r)
	}
	return nil
}

func openURL(u string) error  { return shellOpen(u) }
func openFile(p string) error { return shellOpen(p) }

// revealFile opens Explorer with the file selected.
func revealFile(p string) error {
	if st, err := os.Stat(p); err == nil && st.IsDir() {
		return shellOpen(p)
	}
	cmd := exec.Command("explorer.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer.exe /select,"` + p + `"`}
	return cmd.Start()
}

func documentsDir() string {
	home, _ := os.UserHomeDir()
	for _, d := range []string{filepath.Join(home, "Documents"), filepath.Join(home, "OneDrive", "Documents")} {
		if st, err := os.Stat(d); err == nil && st.IsDir() {
			return d
		}
	}
	return home
}

// startDetached starts a program in its own new console window.
func startDetached(exe string, args ...string) error {
	cmd := exec.Command(exe, args...)
	cmd.Dir = filepath.Dir(exe)
	return cmd.Start()
}
