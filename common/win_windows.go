//go:build windows

// ClassLite 電腦教室 v2.6.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

package common

import (
	"errors"
	"os/exec"
	"syscall"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	ole32    = syscall.NewLazyDLL("ole32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	pGetDC                         = user32.NewProc("GetDC")
	pReleaseDC                     = user32.NewProc("ReleaseDC")
	pGetSystemMetrics              = user32.NewProc("GetSystemMetrics")
	pGetCursorInfo                 = user32.NewProc("GetCursorInfo")
	pGetIconInfo                   = user32.NewProc("GetIconInfo")
	pDrawIconEx                    = user32.NewProc("DrawIconEx")
	pSetProcessDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")
	pSetProcessDPIAware            = user32.NewProc("SetProcessDPIAware")
	pMessageBoxW                   = user32.NewProc("MessageBoxW")
	pCreateCompatibleDC            = gdi32.NewProc("CreateCompatibleDC")
	pCreateCompatibleBitmap        = gdi32.NewProc("CreateCompatibleBitmap")
	pSelectObject                  = gdi32.NewProc("SelectObject")
	pBitBlt                        = gdi32.NewProc("BitBlt")
	pGetDIBits                     = gdi32.NewProc("GetDIBits")
	pDeleteObject                  = gdi32.NewProc("DeleteObject")
	pDeleteDC                      = gdi32.NewProc("DeleteDC")
	pShellExecuteW                 = shell32.NewProc("ShellExecuteW")
	pSHGetKnownFolderPath          = shell32.NewProc("SHGetKnownFolderPath")
	pCoTaskMemFree                 = ole32.NewProc("CoTaskMemFree")
	pCreateMutexW                  = kernel32.NewProc("CreateMutexW")
)

type BITMAPINFOHEADER struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

type BITMAPINFO struct {
	Header BITMAPINFOHEADER
	Colors [4]byte
}

type point struct{ X, Y int32 }

type cursorInfo struct {
	CbSize  uint32
	Flags   uint32
	HCursor uintptr
	Pt      point
}

type iconInfo struct {
	FIcon    int32
	XHotspot uint32
	YHotspot uint32
	HbmMask  uintptr
	HbmColor uintptr
}

// MakeDPIAware makes screen coordinates real pixels on Windows 11 with
// display scaling (125%, 150% ...). Call first thing in main.
func MakeDPIAware() {
	if pSetProcessDpiAwarenessContext.Find() == nil {
		// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = -4
		r, _, _ := pSetProcessDpiAwarenessContext.Call(^uintptr(3))
		if r != 0 {
			return
		}
	}
	pSetProcessDPIAware.Call()
}

func ScreenSize() (int, int) {
	w, _, _ := pGetSystemMetrics.Call(0) // SM_CXSCREEN
	h, _, _ := pGetSystemMetrics.Call(1) // SM_CYSCREEN
	return int(w), int(h)
}

// CursorPos returns the mouse position on the primary screen.
func CursorPos() (x, y int, visible bool) {
	var ci cursorInfo
	ci.CbSize = uint32(unsafe.Sizeof(ci))
	if r, _, _ := pGetCursorInfo.Call(uintptr(unsafe.Pointer(&ci))); r == 0 {
		return 0, 0, false
	}
	return int(ci.Pt.X), int(ci.Pt.Y), ci.Flags&1 != 0
}

// CaptureScreen grabs the primary monitor as BGRA.
func CaptureScreen(withCursor bool) (*Shot, error) {
	w, h := ScreenSize()
	if w <= 0 || h <= 0 {
		return nil, errors.New("no screen")
	}
	screenDC, _, _ := pGetDC.Call(0)
	if screenDC == 0 {
		return nil, errors.New("GetDC failed")
	}
	defer pReleaseDC.Call(0, screenDC)
	memDC, _, _ := pCreateCompatibleDC.Call(screenDC)
	if memDC == 0 {
		return nil, errors.New("CreateCompatibleDC failed")
	}
	defer pDeleteDC.Call(memDC)
	bmp, _, _ := pCreateCompatibleBitmap.Call(screenDC, uintptr(w), uintptr(h))
	if bmp == 0 {
		return nil, errors.New("CreateCompatibleBitmap failed")
	}
	defer pDeleteObject.Call(bmp)
	old, _, _ := pSelectObject.Call(memDC, bmp)
	const SRCCOPY = 0x00CC0020
	const CAPTUREBLT = 0x40000000
	pBitBlt.Call(memDC, 0, 0, uintptr(w), uintptr(h), screenDC, 0, 0, SRCCOPY|CAPTUREBLT)

	if withCursor {
		var ci cursorInfo
		ci.CbSize = uint32(unsafe.Sizeof(ci))
		if r, _, _ := pGetCursorInfo.Call(uintptr(unsafe.Pointer(&ci))); r != 0 && ci.Flags&1 != 0 && ci.HCursor != 0 {
			var ii iconInfo
			hx, hy := int32(0), int32(0)
			if r, _, _ := pGetIconInfo.Call(ci.HCursor, uintptr(unsafe.Pointer(&ii))); r != 0 {
				hx, hy = int32(ii.XHotspot), int32(ii.YHotspot)
				if ii.HbmMask != 0 {
					pDeleteObject.Call(ii.HbmMask)
				}
				if ii.HbmColor != 0 {
					pDeleteObject.Call(ii.HbmColor)
				}
			}
			const DI_NORMAL = 3
			pDrawIconEx.Call(memDC, uintptr(ci.Pt.X-hx), uintptr(ci.Pt.Y-hy), ci.HCursor, 0, 0, 0, 0, DI_NORMAL)
		}
	}
	pSelectObject.Call(memDC, old)

	var bi BITMAPINFO
	bi.Header.BiSize = uint32(unsafe.Sizeof(bi.Header))
	bi.Header.BiWidth = int32(w)
	bi.Header.BiHeight = -int32(h) // top-down
	bi.Header.BiPlanes = 1
	bi.Header.BiBitCount = 32
	pix := make([]byte, w*h*4)
	r, _, _ := pGetDIBits.Call(memDC, bmp, 0, uintptr(h), uintptr(unsafe.Pointer(&pix[0])), uintptr(unsafe.Pointer(&bi)), 0)
	if r == 0 {
		return nil, errors.New("GetDIBits failed")
	}
	return &Shot{W: w, H: h, Pix: pix}, nil
}

func u16(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}

const (
	MB_OK           = 0x0
	MB_YESNOCANCEL  = 0x3
	MB_YESNO        = 0x4
	MB_ICONERROR    = 0x10
	MB_ICONQUESTION = 0x20
	MB_ICONINFO     = 0x40
	MB_TOPMOST      = 0x40000
	IDYES           = 6
	IDNO            = 7
)

func MessageBox(title, text string, flags uintptr) int {
	r, _, _ := pMessageBoxW.Call(0, uintptr(unsafe.Pointer(u16(text))), uintptr(unsafe.Pointer(u16(title))), flags|MB_TOPMOST)
	return int(r)
}

// RunElevated starts a program through the UAC prompt. Returns false if
// the user said no.
func RunElevated(file, args string) bool {
	r, _, _ := pShellExecuteW.Call(0, uintptr(unsafe.Pointer(u16("runas"))),
		uintptr(unsafe.Pointer(u16(file))), uintptr(unsafe.Pointer(u16(args))), 0, 0 /*SW_HIDE*/)
	return r > 32
}

func OpenURL(url string) {
	pShellExecuteW.Call(0, uintptr(unsafe.Pointer(u16("open"))),
		uintptr(unsafe.Pointer(u16(url))), 0, 0, 1 /*SW_SHOWNORMAL*/)
}

// HiddenCmd runs a console program without flashing a window.
func HiddenCmd(name string, args ...string) *exec.Cmd {
	c := exec.Command(name, args...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	return c
}

type guid struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

// DesktopDir returns the user's real Desktop folder (handles OneDrive
// redirection, which is common on Windows 11).
func DesktopDir() string {
	return knownFolder(guid{0xB4BFCC3A, 0xDB2C, 0x424C, [8]byte{0xB0, 0x29, 0x7F, 0xE9, 0x9A, 0x87, 0xC6, 0x41}})
}

// DocumentsDir returns the user's real Documents folder.
func DocumentsDir() string {
	return knownFolder(guid{0xFDD39AD0, 0x238F, 0x46AF, [8]byte{0xAD, 0xB4, 0x6C, 0x85, 0x48, 0x03, 0x69, 0xC7}})
}

func knownFolder(id guid) string {
	var p *uint16
	r, _, _ := pSHGetKnownFolderPath.Call(uintptr(unsafe.Pointer(&id)), 0, 0, uintptr(unsafe.Pointer(&p)))
	if r != 0 || p == nil {
		return ""
	}
	defer pCoTaskMemFree.Call(uintptr(unsafe.Pointer(p)))
	return utf16PtrToString(p)
}

func utf16PtrToString(p *uint16) string {
	var s []uint16
	for ptr := unsafe.Pointer(p); ; ptr = unsafe.Add(ptr, 2) {
		c := *(*uint16)(ptr)
		if c == 0 {
			break
		}
		s = append(s, c)
	}
	return syscall.UTF16ToString(s)
}

// SingleInstance returns false if another copy holding the same name runs.
func SingleInstance(name string) bool {
	h, _, err := pCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(u16(name))))
	if h == 0 {
		return true
	}
	if errno, ok := err.(syscall.Errno); ok && errno == 183 { // ERROR_ALREADY_EXISTS
		syscall.CloseHandle(syscall.Handle(h)) // don't keep the other copy's mutex alive
		return false
	}
	return true
}
