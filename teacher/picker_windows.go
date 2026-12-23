//go:build windows

// ClassLite 電腦教室 v2.6.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

package main

import (
	"runtime"
	"sync"
	"syscall"
	"unsafe"
)

var (
	shell32 = syscall.NewLazyDLL("shell32.dll")
	ole32   = syscall.NewLazyDLL("ole32.dll")
	user32  = syscall.NewLazyDLL("user32.dll")

	pSHBrowseForFolderW   = shell32.NewProc("SHBrowseForFolderW")
	pSHGetPathFromIDListW = shell32.NewProc("SHGetPathFromIDListW")
	pCoInitializeEx       = ole32.NewProc("CoInitializeEx")
	pCoUninitialize       = ole32.NewProc("CoUninitialize")
	pCoTaskMemFree        = ole32.NewProc("CoTaskMemFree")
	pSetWindowPos         = user32.NewProc("SetWindowPos")
	pSetForegroundWindow  = user32.NewProc("SetForegroundWindow")
	pSendMessageW         = user32.NewProc("SendMessageW")
)

type browseInfo struct {
	HwndOwner      uintptr
	PidlRoot       uintptr
	PszDisplayName *uint16
	LpszTitle      *uint16
	UlFlags        uint32
	Lpfn           uintptr
	LParam         uintptr
	IImage         int32
}

var (
	pickMu      sync.Mutex // one folder dialog at a time
	pickInitial *uint16
	pickCB      = syscall.NewCallback(func(hwnd, msg, lparam, data uintptr) uintptr {
		if msg == 1 { // BFFM_INITIALIZED: bring the dialog in front of the browser
			const swpNoSize, swpNoMove = 0x1, 0x2
			pSetWindowPos.Call(hwnd, ^uintptr(0) /*HWND_TOPMOST*/, 0, 0, 0, 0, swpNoSize|swpNoMove)
			pSetForegroundWindow.Call(hwnd)
			if pickInitial != nil {
				pSendMessageW.Call(hwnd, 0x400+103 /*BFFM_SETSELECTIONW*/, 1, uintptr(unsafe.Pointer(pickInitial)))
			}
		}
		return 0
	})
)

// pickFolder shows the Windows "選擇資料夾" dialog on the teacher PC.
func pickFolder(title, initial string) (string, bool) {
	pickMu.Lock()
	defer pickMu.Unlock()
	type res struct {
		path string
		ok   bool
	}
	ch := make(chan res, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		pCoInitializeEx.Call(0, 2 /*COINIT_APARTMENTTHREADED*/)
		defer pCoUninitialize.Call()
		t, _ := syscall.UTF16PtrFromString(title)
		pickInitial = nil
		if initial != "" {
			pickInitial, _ = syscall.UTF16PtrFromString(initial)
		}
		name := make([]uint16, 260)
		bi := browseInfo{
			PszDisplayName: &name[0],
			LpszTitle:      t,
			UlFlags:        0x1 | 0x10 | 0x40, // folders only, edit box, new style (with 新增資料夾)
			Lpfn:           pickCB,
		}
		pidl, _, _ := pSHBrowseForFolderW.Call(uintptr(unsafe.Pointer(&bi)))
		if pidl == 0 {
			ch <- res{}
			return
		}
		defer pCoTaskMemFree.Call(pidl)
		buf := make([]uint16, 1024)
		r, _, _ := pSHGetPathFromIDListW.Call(pidl, uintptr(unsafe.Pointer(&buf[0])))
		if r == 0 {
			ch <- res{}
			return
		}
		ch <- res{syscall.UTF16ToString(buf), true}
	}()
	r := <-ch
	return r.path, r.ok
}
