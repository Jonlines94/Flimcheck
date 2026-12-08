//go:build windows

package main

import (
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

const pickScript = `
Add-Type -AssemblyName System.Windows.Forms
$owner = New-Object System.Windows.Forms.Form -Property @{TopMost=$true; ShowInTaskbar=$false}
$d = New-Object System.Windows.Forms.FolderBrowserDialog
$d.Description = 'Choose the folder that holds your films'
$d.ShowNewFolderButton = $false
$start = [Environment]::GetEnvironmentVariable('FILMCHECK_START')
if ($start -and (Test-Path -LiteralPath $start)) { $d.SelectedPath = $start }
if ($d.ShowDialog($owner) -eq [System.Windows.Forms.DialogResult]::OK) {
  [Console]::Out.Write([Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($d.SelectedPath)))
}
`

// pickFolder shows the standard Windows "choose a folder" dialog.
func pickFolder(start string) (string, error) {
	enc := base64.StdEncoding.EncodeToString(utf16le(pickScript))
	cmd := exec.Command("powershell.exe", "-NoProfile", "-STA", "-ExecutionPolicy", "Bypass", "-EncodedCommand", enc)
	cmd.Env = append(os.Environ(), "FILMCHECK_START="+start)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("the folder picker isn't available - type or paste the path instead")
	}
	s := strings.TrimSpace(string(out))
	if s == "" {
		return "", nil // cancelled
	}
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func utf16le(s string) []byte {
	u := syscall.StringToUTF16(s)
	u = u[:len(u)-1]
	b := make([]byte, len(u)*2)
	for i, c := range u {
		b[2*i] = byte(c)
		b[2*i+1] = byte(c >> 8)
	}
	return b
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
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000010} // CREATE_NEW_CONSOLE
	return cmd.Start()
}
