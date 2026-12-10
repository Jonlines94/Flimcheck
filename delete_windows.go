//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

var (
	procGetDriveType    = kernel32.NewProc("GetDriveTypeW")
	procSHFileOperation = shell32.NewProc("SHFileOperationW")
)

// canRecycle says whether Windows can send this to the Recycle Bin. Network
// shares (\\NAS\Movies, or a mapped drive) have none, so a delete there is
// permanent - unless the NAS keeps its own recycle bin for the share.
func canRecycle(p string) bool {
	p = filepath.Clean(p)
	if strings.HasPrefix(p, `\\`) {
		return false
	}
	vol := filepath.VolumeName(p)
	if vol == "" {
		return false
	}
	root, _ := syscall.UTF16PtrFromString(vol + `\`)
	t, _, _ := procGetDriveType.Call(uintptr(unsafe.Pointer(root)))
	return t == 3 // DRIVE_FIXED
}

type shFileOp struct {
	Hwnd    uintptr
	Func    uint32
	From    *uint16
	To      *uint16
	Flags   uint16
	Aborted int32
	Names   uintptr
	Title   *uint16
}

const (
	foDelete           = 3
	fofSilent          = 0x0004
	fofNoConfirmation  = 0x0010
	fofAllowUndo       = 0x0040
	fofNoErrorUI       = 0x0400
	fofWantNukeWarning = 0x4000
)

func removePath(p string, recycle bool) (bool, error) {
	if !recycle || len(p) >= 250 {
		if st, err := os.Lstat(p); err == nil && st.IsDir() {
			return false, os.RemoveAll(p)
		}
		return false, os.Remove(p)
	}
	type res struct {
		code    uintptr
		aborted bool
	}
	ch := make(chan res, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		procCoInitializeEx.Call(0, 0x2)
		from, _ := syscall.UTF16FromString(p)
		from = append(from, 0) // the list ends with two zeros
		winMu.Lock()
		owner := winHwnd
		winMu.Unlock()
		// If a film is too big for the Recycle Bin, Windows asks before deleting it for good.
		op := shFileOp{Hwnd: owner, Func: foDelete, From: &from[0],
			Flags: fofAllowUndo | fofNoConfirmation | fofSilent | fofNoErrorUI | fofWantNukeWarning}
		r, _, _ := procSHFileOperation.Call(uintptr(unsafe.Pointer(&op)))
		ch <- res{r, op.Aborted != 0}
	}()
	r := <-ch
	if r.aborted {
		return false, errCancelled
	}
	if r.code != 0 {
		if _, err := os.Stat(p); err == nil {
			return false, shellOpError(r.code)
		}
	}
	return true, nil
}

type shellOpError uintptr

func (e shellOpError) Error() string {
	switch e {
	case 0x20, 0x21:
		return "it is being used by another process"
	case 0x5, 0x78:
		return "access is denied"
	case 0x2, 0x3, 0x7C:
		return "it can't be found"
	}
	return fmt.Sprintf("Windows couldn't delete it (code %#x)", uintptr(e))
}
