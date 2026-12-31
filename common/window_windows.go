//go:build windows

// ClassLite 電腦教室 v2.8.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

package common

// Broadcasting one program window instead of the whole screen (v2.7).

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

var (
	dwmapi                      = syscall.NewLazyDLL("dwmapi.dll")
	pDwmGetWindowAttribute      = dwmapi.NewProc("DwmGetWindowAttribute")
	pEnumWindows                = user32.NewProc("EnumWindows")
	pIsWindowVisible            = user32.NewProc("IsWindowVisible")
	pIsWindow                   = user32.NewProc("IsWindow")
	pIsIconicW                  = user32.NewProc("IsIconic")
	pGetWindowTextW             = user32.NewProc("GetWindowTextW")
	pGetWindowTextLengthW       = user32.NewProc("GetWindowTextLengthW")
	pGetWindowLongPtrW          = user32.NewProc("GetWindowLongPtrW")
	pGetWindow                  = user32.NewProc("GetWindow")
	pGetWindowRect              = user32.NewProc("GetWindowRect")
	pGetWindowThreadProcessId   = user32.NewProc("GetWindowThreadProcessId")
	pPrintWindow                = user32.NewProc("PrintWindow")
	pGetWindowDC                = user32.NewProc("GetWindowDC")
	pOpenProcessW               = kernel32.NewProc("OpenProcess")
	pQueryFullProcessImageNameW = kernel32.NewProc("QueryFullProcessImageNameW")
	pCloseHandleW               = kernel32.NewProc("CloseHandle")
)

// WindowInfo describes a window the teacher can broadcast.
type WindowInfo struct {
	Handle uintptr `json:"hwnd"`
	Title  string  `json:"title"`
	Exe    string  `json:"exe"`
	PID    uint32  `json:"-"`
}

var (
	ErrWindowGone      = errors.New("視窗已經關閉")
	ErrWindowMinimized = errors.New("視窗縮到最小了")
)

type winRect struct{ Left, Top, Right, Bottom int32 }

func windowTitle(h uintptr) string {
	n, _, _ := pGetWindowTextLengthW.Call(h)
	if n == 0 {
		return ""
	}
	buf := make([]uint16, n+1)
	pGetWindowTextW.Call(h, uintptr(unsafe.Pointer(&buf[0])), n+1)
	return syscall.UTF16ToString(buf)
}

func windowPID(h uintptr) uint32 {
	var pid uint32
	pGetWindowThreadProcessId.Call(h, uintptr(unsafe.Pointer(&pid)))
	return pid
}

func processExe(pid uint32) string {
	const PROCESS_QUERY_LIMITED_INFORMATION = 0x1000
	ph, _, _ := pOpenProcessW.Call(PROCESS_QUERY_LIMITED_INFORMATION, 0, uintptr(pid))
	if ph == 0 {
		return ""
	}
	defer pCloseHandleW.Call(ph)
	buf := make([]uint16, 1024)
	n := uint32(len(buf))
	if r, _, _ := pQueryFullProcessImageNameW.Call(ph, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n))); r == 0 {
		return ""
	}
	return filepath.Base(syscall.UTF16ToString(buf[:n]))
}

func isCloaked(h uintptr) bool {
	const DWMWA_CLOAKED = 14
	var v uint32
	r, _, _ := pDwmGetWindowAttribute.Call(h, DWMWA_CLOAKED, uintptr(unsafe.Pointer(&v)), 4)
	return r == 0 && v != 0
}

// ListWindows returns the normal program windows on the desktop (what the
// taskbar shows), skipping this program's own and those in skipPIDs.
func ListWindows(skipPIDs ...uint32) []WindowInfo {
	self := uint32(os.Getpid())
	var out []WindowInfo
	cb := syscall.NewCallback(func(h, _ uintptr) uintptr {
		if v, _, _ := pIsWindowVisible.Call(h); v == 0 {
			return 1
		}
		const GW_OWNER = 4
		if o, _, _ := pGetWindow.Call(h, GW_OWNER); o != 0 {
			return 1
		}
		const GWL_EXSTYLE = ^uintptr(19) // -20
		const WS_EX_TOOLWINDOW = 0x80
		if ex, _, _ := pGetWindowLongPtrW.Call(h, GWL_EXSTYLE); ex&WS_EX_TOOLWINDOW != 0 {
			return 1
		}
		if isCloaked(h) {
			return 1
		}
		t := windowTitle(h)
		if strings.TrimSpace(t) == "" || t == "Program Manager" {
			return 1
		}
		pid := windowPID(h)
		if pid == self {
			return 1
		}
		for _, p := range skipPIDs {
			if pid == p {
				return 1
			}
		}
		out = append(out, WindowInfo{Handle: h, Title: t, Exe: processExe(pid), PID: pid})
		return 1
	})
	pEnumWindows.Call(cb, 0)
	return out
}

// WindowBounds is the window's visible area on the screen (without the
// invisible resize borders of Windows 10/11).
func WindowBounds(h uintptr) (x, y, w, ht int, err error) {
	if ok, _, _ := pIsWindow.Call(h); ok == 0 {
		return 0, 0, 0, 0, ErrWindowGone
	}
	var r winRect
	const DWMWA_EXTENDED_FRAME_BOUNDS = 9
	if res, _, _ := pDwmGetWindowAttribute.Call(h, DWMWA_EXTENDED_FRAME_BOUNDS, uintptr(unsafe.Pointer(&r)), unsafe.Sizeof(r)); res != 0 {
		pGetWindowRect.Call(h, uintptr(unsafe.Pointer(&r)))
	}
	return int(r.Left), int(r.Top), int(r.Right - r.Left), int(r.Bottom - r.Top), nil
}

// CaptureWindow grabs one window, even when other windows cover it.
func CaptureWindow(h uintptr) (*Shot, error) {
	if ok, _, _ := pIsWindow.Call(h); ok == 0 {
		return nil, ErrWindowGone
	}
	if ic, _, _ := pIsIconicW.Call(h); ic != 0 {
		return nil, ErrWindowMinimized
	}
	var wr winRect
	pGetWindowRect.Call(h, uintptr(unsafe.Pointer(&wr)))
	fw, fh := int(wr.Right-wr.Left), int(wr.Bottom-wr.Top)
	if fw <= 0 || fh <= 0 {
		return nil, ErrWindowMinimized
	}
	vx, vy, vw, vh, err := WindowBounds(h)
	if err != nil {
		return nil, err
	}
	// Visible part inside the full window rectangle.
	ox, oy := vx-int(wr.Left), vy-int(wr.Top)
	if ox < 0 || oy < 0 || ox+vw > fw || oy+vh > fh || vw <= 0 || vh <= 0 {
		ox, oy, vw, vh = 0, 0, fw, fh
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
	bmp, _, _ := pCreateCompatibleBitmap.Call(screenDC, uintptr(fw), uintptr(fh))
	if bmp == 0 {
		return nil, errors.New("CreateCompatibleBitmap failed")
	}
	defer pDeleteObject.Call(bmp)
	old, _, _ := pSelectObject.Call(memDC, bmp)
	const PW_RENDERFULLCONTENT = 2 // needed for Chrome, Edge and other GPU-drawn windows
	r, _, _ := pPrintWindow.Call(h, memDC, PW_RENDERFULLCONTENT)
	if r == 0 {
		// Older programs: copy what is on the screen at that spot.
		const SRCCOPY = 0x00CC0020
		pBitBlt.Call(memDC, 0, 0, uintptr(fw), uintptr(fh), screenDC, uintptr(wr.Left), uintptr(wr.Top), SRCCOPY)
	}
	pSelectObject.Call(memDC, old)

	var bi BITMAPINFO
	bi.Header.BiSize = uint32(unsafe.Sizeof(bi.Header))
	bi.Header.BiWidth = int32(fw)
	bi.Header.BiHeight = -int32(fh)
	bi.Header.BiPlanes = 1
	bi.Header.BiBitCount = 32
	full := make([]byte, fw*fh*4)
	if r, _, _ := pGetDIBits.Call(memDC, bmp, 0, uintptr(fh), uintptr(unsafe.Pointer(&full[0])), uintptr(unsafe.Pointer(&bi)), 0); r == 0 {
		return nil, errors.New("GetDIBits failed")
	}
	if ox == 0 && oy == 0 && vw == fw && vh == fh {
		return &Shot{W: fw, H: fh, Pix: full}, nil
	}
	pix := make([]byte, vw*vh*4)
	for y := 0; y < vh; y++ {
		copy(pix[y*vw*4:(y+1)*vw*4], full[((oy+y)*fw+ox)*4:((oy+y)*fw+ox+vw)*4])
	}
	return &Shot{W: vw, H: vh, Pix: pix}, nil
}
