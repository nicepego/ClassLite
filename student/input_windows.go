//go:build windows

// ClassLite 電腦教室 v2.8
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

func sendMouse(dx, dy int32, data uint32, flags uint32) {
	in := mouseInput{Type: inputMouse, Dx: dx, Dy: dy, MouseData: data, Flags: flags}
	pSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
}

func sendKey(vk uint16, ext, up bool) {
	scan, _, _ := pMapVirtualKeyW.Call(uintptr(vk), 0) // MAPVK_VK_TO_VSC
	in := keybdInput{Type: inputKeyboard, Vk: vk, Scan: uint16(scan)}
	if ext {
		in.Flags |= keyExtended
	}
	if up {
		in.Flags |= keyUp
	}
	pSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
}

// playInput plays the teacher's events. pressed tracks keys held down so
// they can be released when control ends (no stuck Ctrl or Shift).
func playInput(evs []common.InputEvent, pressed map[string]bool) {
	for _, e := range evs {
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
			sendMouse(x, y, 0, f)
		case "w":
			sendMouse(0, 0, uint32(int32(e.D)), mouseWheel)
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
			sendKey(vk, ext, !e.Down)
		}
	}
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
