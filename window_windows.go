//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
)

func init() {
	// The window must live on the program's first thread.
	runtime.LockOSThread()
	// Sharp text on high-resolution screens.
	if p := syscall.NewLazyDLL("user32.dll").NewProc("SetProcessDpiAwarenessContext"); p.Find() == nil {
		p.Call(^uintptr(3)) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 (-4)
	} else if p := syscall.NewLazyDLL("user32.dll").NewProc("SetProcessDPIAware"); p.Find() == nil {
		p.Call()
	}
}

var (
	user32                  = syscall.NewLazyDLL("user32.dll")
	ole32                   = syscall.NewLazyDLL("ole32.dll")
	procMessageBox          = user32.NewProc("MessageBoxW")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	procShowWindow          = user32.NewProc("ShowWindow")
	procIsIconic            = user32.NewProc("IsIconic")
	procSendMessage         = user32.NewProc("SendMessageW")
	procSHBrowseForFolder   = shell32.NewProc("SHBrowseForFolderW")
	procSHGetPathFromIDList = shell32.NewProc("SHGetPathFromIDListW")
	procCoInitializeEx      = ole32.NewProc("CoInitializeEx")
	procCoTaskMemFree       = ole32.NewProc("CoTaskMemFree")
	procAttachConsole       = kernel32.NewProc("AttachConsole")
)

var (
	winMu   sync.Mutex
	winHwnd uintptr
)

func messageBox(title, text string) {
	t, _ := syscall.UTF16PtrFromString(title)
	m, _ := syscall.UTF16PtrFromString(text)
	winMu.Lock()
	owner := winHwnd
	winMu.Unlock()
	procMessageBox.Call(owner, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), 0x40) // MB_ICONINFORMATION
}

// showWindow opens FilmCheck's own window showing the app and returns when
// it is closed. It returns false if the window can't be created (no WebView2
// runtime), so the caller can fall back to the web browser.
func showWindow(url string) bool {
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		AutoFocus: true,
		DataPath:  filepath.Join(appDataDir(), "window"),
		WindowOptions: webview2.WindowOptions{
			Title:  "FilmCheck",
			Width:  1240,
			Height: 900,
			Center: true,
		},
	})
	if w == nil {
		logf("window could not be created (WebView2 missing?)")
		return false
	}
	defer w.Destroy()
	w.SetSize(760, 560, webview2.HintMin)
	winMu.Lock()
	winHwnd = uintptr(w.Window())
	winMu.Unlock()
	w.Navigate(url)
	logf("window open")
	w.Run()
	logf("window closed")
	return true
}

// bringToFront shows the window if FilmCheck is opened a second time.
func bringToFront() {
	winMu.Lock()
	h := winHwnd
	winMu.Unlock()
	if h == 0 {
		return
	}
	if r, _, _ := procIsIconic.Call(h); r != 0 {
		procShowWindow.Call(h, 9) // SW_RESTORE
	}
	procSetForegroundWindow.Call(h)
}

// ---------- folder chooser ----------

type browseInfo struct {
	Owner       uintptr
	Root        uintptr
	DisplayName *uint16
	Title       *uint16
	Flags       uint32
	Callback    uintptr
	LParam      uintptr
	Image       int32
}

const (
	bifReturnOnlyFS   = 0x0001
	bifEditBox        = 0x0010
	bifValidate       = 0x0020
	bifNewDialogStyle = 0x0040
	bifNoNewFolder    = 0x0200
	bffmInitialized   = 1
	bffmSetSelectionW = 0x400 + 103
)

var browseStart *uint16
var browseCallback = syscall.NewCallback(func(hwnd, msg, lp, data uintptr) uintptr {
	if msg == bffmInitialized && browseStart != nil {
		procSendMessage.Call(hwnd, bffmSetSelectionW, 1, uintptr(unsafe.Pointer(browseStart)))
	}
	return 0
})

var pickMu sync.Mutex

// pickFolder shows the Windows "choose a folder" dialog. Network drives are
// listed under "This PC" / "Network", and a path such as \\NAS\Movies can be
// typed into the box at the bottom.
func pickFolder(start string) (string, error) {
	pickMu.Lock()
	defer pickMu.Unlock()
	type res struct {
		p   string
		err error
	}
	ch := make(chan res, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		procCoInitializeEx.Call(0, 0x2) // COINIT_APARTMENTTHREADED
		title, _ := syscall.UTF16PtrFromString("Choose the folder that holds your films. You can also type a network path such as \\\\NAS\\Movies in the box below.")
		browseStart = nil
		if start != "" {
			browseStart, _ = syscall.UTF16PtrFromString(start)
		}
		name := make([]uint16, 260)
		winMu.Lock()
		owner := winHwnd
		winMu.Unlock()
		bi := browseInfo{Owner: owner, DisplayName: &name[0], Title: title,
			Flags:    bifReturnOnlyFS | bifEditBox | bifNewDialogStyle | bifNoNewFolder | bifValidate,
			Callback: browseCallback}
		pidl, _, _ := procSHBrowseForFolder.Call(uintptr(unsafe.Pointer(&bi)))
		if pidl == 0 {
			ch <- res{"", nil} // cancelled
			return
		}
		defer procCoTaskMemFree.Call(pidl)
		buf := make([]uint16, 32768)
		if r, _, _ := procSHGetPathFromIDList.Call(pidl, uintptr(unsafe.Pointer(&buf[0]))); r == 0 {
			ch <- res{"", fmt.Errorf("that isn't a folder on a drive - choose a folder, or type its path into the box")}
			return
		}
		ch <- res{syscall.UTF16ToString(buf), nil}
	}()
	r := <-ch
	return r.p, r.err
}

// attachParentConsole lets "filmcheck.exe <folder>" print to the command
// prompt it was started from (the program itself has no console window).
func attachParentConsole() {
	if h, err := syscall.GetStdHandle(syscall.STD_OUTPUT_HANDLE); err == nil && h != 0 && h != syscall.InvalidHandle {
		return // output already goes somewhere (a pipe or file)
	}
	if r, _, _ := procAttachConsole.Call(^uintptr(0)); r == 0 { // ATTACH_PARENT_PROCESS
		return
	}
	if f, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0); err == nil {
		os.Stdout, os.Stderr = f, f
	}
	if f, err := os.OpenFile("CONIN$", os.O_RDONLY, 0); err == nil {
		os.Stdin = f
	}
}
