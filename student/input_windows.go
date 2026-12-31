//go:build windows

// ClassLite 電腦教室 v2.8.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

package main

// Remote control (v2.8): play the teacher's mouse and keyboard on this PC.

import (
	"syscall"
	"unsafe"

	"classlite/common"
)

var (
	pSendInput      = syscall.NewLazyDLL("user32.dll").NewProc("SendInput")
	pInFgWindow     = syscall.NewLazyDLL("user32.dll").NewProc("GetForegroundWindow")
	pInFromPoint    = syscall.NewLazyDLL("user32.dll").NewProc("WindowFromPoint")
	pInAncestor     = syscall.NewLazyDLL("user32.dll").NewProc("GetAncestor")
	pInSetFg        = syscall.NewLazyDLL("user32.dll").NewProc("SetForegroundWindow")
	pInSwitchTo     = syscall.NewLazyDLL("user32.dll").NewProc("SwitchToThisWindow")
	pInFindWindow   = syscall.NewLazyDLL("user32.dll").NewProc("FindWindowW")
	pInMetrics      = syscall.NewLazyDLL("user32.dll").NewProc("GetSystemMetrics")
	pInOpenToken    = syscall.NewLazyDLL("advapi32.dll").NewProc("OpenProcessToken")
	pInTokenInfo    = syscall.NewLazyDLL("advapi32.dll").NewProc("GetTokenInformation")
	pMapVirtualKeyW = syscall.NewLazyDLL("user32.dll").NewProc("MapVirtualKeyW")
)

// INPUT for 64-bit Windows (40 bytes).
type mouseInput struct {
	Type      uint32
	_         uint32
	Dx, Dy    int32
	MouseData uint32
	Flags     uint32
	Time      uint32
	_         uint32
	Extra     uintptr
}

type keybdInput struct {
	Type  uint32
	_     uint32
	Vk    uint16
	Scan  uint16
	Flags uint32
	Time  uint32
	_     uint32
	Extra uintptr
	_     [8]byte
}

const (
	inputMouse    = 0
	inputKeyboard = 1

	mouseMove       = 0x0001
	mouseLeftDown   = 0x0002
	mouseLeftUp     = 0x0004
	mouseRightDown  = 0x0008
	mouseRightUp    = 0x0010
	mouseMiddleDown = 0x0020
	mouseMiddleUp   = 0x0040
	mouseWheel      = 0x0800
	mouseAbsolute   = 0x8000

	keyExtended = 0x0001
	keyUp       = 0x0002
)

func sendMouse(dx, dy int32, data uint32, flags uint32) bool {
	in := mouseInput{Type: inputMouse, Dx: dx, Dy: dy, MouseData: data, Flags: flags}
	n, _, _ := pSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
	return n == 1
}

func sendKey(vk uint16, ext, up bool) bool {
	scan, _, _ := pMapVirtualKeyW.Call(uintptr(vk), 0) // MAPVK_VK_TO_VSC
	in := keybdInput{Type: inputKeyboard, Vk: vk, Scan: uint16(scan)}
	if ext {
		in.Flags |= keyExtended
	}
	if up {
		in.Flags |= keyUp
	}
	n, _, _ := pSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
	return n == 1
}

// ---- windows run as administrator block injected input ----
//
// Windows drops every SendInput while the window in front belongs to a
// program running as administrator (UIPI). On school PCs that is often a
// tray tool started at sign-in (restore card, vendor utility, antivirus)
// that takes the front right after boot, or again when the student
// minimizes everything. Then the teacher's clicks do nothing at all, even
// on the desktop or the taskbar.

// processElevated reports whether hwnd's program runs as administrator, and its name.
// A process we may not even query counts as elevated.
func processElevated(hwnd uintptr) (bool, string) {
	name := exeOfWindow(hwnd)
	var pid uint32
	pGetWindowThreadPID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 {
		return false, name
	}
	h, _, _ := pOpenProcess.Call(0x1000 /*PROCESS_QUERY_LIMITED_INFORMATION*/, 0, uintptr(pid))
	if h == 0 {
		return true, name
	}
	defer pCloseHandle.Call(h)
	var tok uintptr
	if r, _, _ := pInOpenToken.Call(h, 0x0008 /*TOKEN_QUERY*/, uintptr(unsafe.Pointer(&tok))); r == 0 {
		return true, name
	}
	defer pCloseHandle.Call(tok)
	var elev, n uint32
	if r, _, _ := pInTokenInfo.Call(tok, 20 /*TokenElevation*/, uintptr(unsafe.Pointer(&elev)), 4, uintptr(unsafe.Pointer(&n))); r == 0 {
		return false, name
	}
	return elev != 0, name
}

// bringForward tries to put a normal window in front, so input gets through
// again: the window under the click if there is one, otherwise the desktop.
func bringForward(px, py int32) bool {
	var target uintptr
	if px >= 0 {
		pt := uintptr(uint32(px)) | uintptr(uint32(py))<<32
		if w, _, _ := pInFromPoint.Call(pt); w != 0 {
			target, _, _ = pInAncestor.Call(w, 2 /*GA_ROOT*/)
		}
	}
	if target != 0 {
		if el, _ := processElevated(target); el {
			target = 0 // clicking on the admin window itself cannot work
		}
	}
	if target == 0 {
		cls, _ := syscall.UTF16PtrFromString("Progman") // the desktop
		target, _, _ = pInFindWindow.Call(uintptr(unsafe.Pointer(cls)), 0)
	}
	if target == 0 {
		return false
	}
	if r, _, _ := pInSetFg.Call(target); r == 0 {
		pInSwitchTo.Call(target, 1)
	}
	fg, _, _ := pInFgWindow.Call()
	if fg == 0 {
		return false
	}
	el, _ := processElevated(fg)
	return !el
}

// blockedNote explains to the teacher why input does not get through.
func blockedNote() string {
	fg, _, _ := pInFgWindow.Call()
	if fg == 0 {
		return "學生機拒絕了遠端操控的輸入（原因不明）。請學生在桌面點一下再試。"
	}
	el, name := processElevated(fg)
	if name == "" {
		name = "某個程式"
	}
	if el {
		return "學生機最前面的「" + name + "」是以系統管理員身分執行的程式，Windows 不允許操控它；它在最前面時，連桌面和工作列也點不到。請學生關掉它或點一下桌面，或把它設定成不要以系統管理員身分執行。"
	}
	return "學生機拒絕了遠端操控的輸入（最前面的程式：" + name + "）。請學生在桌面點一下再試。"
}

// playInput plays the teacher's events. pressed tracks keys held down so
// they can be released when control ends (no stuck Ctrl or Shift).
func playInput(evs []common.InputEvent, pressed map[string]bool) string {
	note := ""
	sw, _, _ := pInMetrics.Call(0)
	sh, _, _ := pInMetrics.Call(1)
	// retry runs one input again after putting a normal window in front.
	retry := func(px, py int32, f func() bool) {
		if f() {
			return
		}
		if bringForward(px, py) && f() {
			return
		}
		note = blockedNote()
	}
	for _, e := range evs {
		if note != "" && e.T != "k" {
			continue // blocked: don't keep trying every mouse move in this batch
		}
		switch e.T {
		case "m", "d", "u":
			x := int32(clamp01(e.X) * 65535)
			y := int32(clamp01(e.Y) * 65535)
			var f uint32 = mouseMove | mouseAbsolute
			if e.T == "d" || e.T == "u" {
				down := e.T == "d"
				switch e.B {
				case 2:
					f |= pick(down, mouseRightDown, mouseRightUp)
				case 1:
					f |= pick(down, mouseMiddleDown, mouseMiddleUp)
				default:
					f |= pick(down, mouseLeftDown, mouseLeftUp)
				}
			}
			px, py := int32(clamp01(e.X)*float64(sw-1)), int32(clamp01(e.Y)*float64(sh-1))
			if e.T == "d" {
				// Put the window under the click in front first, if an admin window is.
				if fg, _, _ := pInFgWindow.Call(); fg != 0 {
					if el, _ := processElevated(fg); el {
						bringForward(px, py)
					}
				}
			}
			retry(px, py, func() bool { return sendMouse(x, y, 0, f) })
		case "w":
			retry(-1, -1, func() bool { return sendMouse(0, 0, uint32(int32(e.D)), mouseWheel) })
		case "k":
			vk, ext, ok := vkFor(e.C)
			if !ok {
				continue
			}
			if e.Down {
				pressed[e.C] = true
			} else {
				delete(pressed, e.C)
			}
			if !sendKey(vk, ext, !e.Down) && note == "" {
				retry(-1, -1, func() bool { return sendKey(vk, ext, !e.Down) })
			}
		}
	}
	return note
}

// releaseKeys lets go of every key the teacher left pressed.
func releaseKeys(pressed map[string]bool) {
	for c := range pressed {
		if vk, ext, ok := vkFor(c); ok {
			sendKey(vk, ext, true)
		}
		delete(pressed, c)
	}
}

func pick(c bool, a, b uint32) uint32 {
	if c {
		return a
	}
	return b
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
