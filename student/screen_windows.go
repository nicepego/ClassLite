//go:build windows

// ClassLite 電腦教室 v2.8.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

package main

import (
	"bytes"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"classlite/common"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	pRegisterClassExW      = user32.NewProc("RegisterClassExW")
	pCreateWindowExW       = user32.NewProc("CreateWindowExW")
	pDefWindowProcW        = user32.NewProc("DefWindowProcW")
	pGetMessageW           = user32.NewProc("GetMessageW")
	pTranslateMessage      = user32.NewProc("TranslateMessage")
	pDispatchMessageW      = user32.NewProc("DispatchMessageW")
	pPostMessageW          = user32.NewProc("PostMessageW")
	pShowWindow            = user32.NewProc("ShowWindow")
	pSetWindowPos          = user32.NewProc("SetWindowPos")
	pSetForegroundWin      = user32.NewProc("SetForegroundWindow")
	pInvalidateRect        = user32.NewProc("InvalidateRect")
	pBeginPaint            = user32.NewProc("BeginPaint")
	pEndPaint              = user32.NewProc("EndPaint")
	pGetClientRect         = user32.NewProc("GetClientRect")
	pClientToScreen        = user32.NewProc("ClientToScreen")
	pFillRect              = user32.NewProc("FillRect")
	pDrawTextW             = user32.NewProc("DrawTextW")
	pSetTimer              = user32.NewProc("SetTimer")
	pKillTimer             = user32.NewProc("KillTimer")
	pSetCursor             = user32.NewProc("SetCursor")
	pLoadCursorW           = user32.NewProc("LoadCursorW")
	pSetWindowsHookExW     = user32.NewProc("SetWindowsHookExW")
	pUnhookWindowsHook     = user32.NewProc("UnhookWindowsHookEx")
	pCallNextHookEx        = user32.NewProc("CallNextHookEx")
	pGetDC                 = user32.NewProc("GetDC")
	pReleaseDC             = user32.NewProc("ReleaseDC")
	pSetWindowLongPtrW     = user32.NewProc("SetWindowLongPtrW")
	pSetWindowTextW        = user32.NewProc("SetWindowTextW")
	pGetWindowRect         = user32.NewProc("GetWindowRect")
	pIsIconic              = user32.NewProc("IsIconic")
	pIsZoomed              = user32.NewProc("IsZoomed")
	pIsWindowVisible       = user32.NewProc("IsWindowVisible")
	pSetLayeredWindowAttr  = user32.NewProc("SetLayeredWindowAttributes")
	pGetDpiForWindow       = user32.NewProc("GetDpiForWindow")
	pGetStockObject        = gdi32.NewProc("GetStockObject")
	pSetStretchBltMode     = gdi32.NewProc("SetStretchBltMode")
	pSetBrushOrgEx         = gdi32.NewProc("SetBrushOrgEx")
	pStretchDIBits         = gdi32.NewProc("StretchDIBits")
	pCreateFontW           = gdi32.NewProc("CreateFontW")
	pSelectObject          = gdi32.NewProc("SelectObject")
	pSetTextColor          = gdi32.NewProc("SetTextColor")
	pSetBkMode             = gdi32.NewProc("SetBkMode")
	pCreateCompatibleDC    = gdi32.NewProc("CreateCompatibleDC")
	pCreateCompatBitmap    = gdi32.NewProc("CreateCompatibleBitmap")
	pDeleteObject          = gdi32.NewProc("DeleteObject")
	pDeleteDC              = gdi32.NewProc("DeleteDC")
	pBitBlt                = gdi32.NewProc("BitBlt")
	pCreateSolidBrush      = gdi32.NewProc("CreateSolidBrush")
	pCreatePen             = gdi32.NewProc("CreatePen")
	pPolygon               = gdi32.NewProc("Polygon")
	pGetModuleHandleW      = kernel32.NewProc("GetModuleHandleW")
	pGetTextExtentPoint32W = gdi32.NewProc("GetTextExtentPoint32W")
)

const (
	wmSize          = 0x0005
	wmClose         = 0x0010
	wmPaint         = 0x000F
	wmEraseBkgnd    = 0x0014
	wmQueryEndSess  = 0x0011
	wmSetCursor     = 0x0020
	wmDisplayChange = 0x007E
	wmMove          = 0x0003
	wmTimer         = 0x0113
	wmAppMode       = 0x8001
	wmAppFrame      = 0x8002
	wmAppCursor     = 0x8003
	wmAppCountdown  = 0x8004

	wsPopup            = 0x80000000
	wsOverlappedWindow = 0x00CF0000
	wsExTopmost        = 0x00000008
	wsExTransparent    = 0x00000020
	wsExToolWindow     = 0x00000080
	wsExAppWindow      = 0x00040000
	wsExLayered        = 0x00080000
	wsExNoActivate     = 0x08000000

	gwlStyle   = ^uintptr(15) // -16
	gwlExStyle = ^uintptr(19) // -20

	swHide     = 0
	swShow     = 5
	swShowNA   = 8
	swMinimize = 6
	swRestore  = 9

	swpNoSize       = 0x0001
	swpNoMove       = 0x0002
	swpNoZOrder     = 0x0004
	swpNoActivate   = 0x0010
	swpFrameChanged = 0x0020
	swpShowWindow   = 0x0040
	hwndTopmost     = ^uintptr(0) // -1
	hwndNoTopmost   = ^uintptr(1) // -2

	srcCopy  = 0x00CC0020
	colorKey = 0x00FF00FF // magenta = see-through in the cursor window
)

type wndClassEx struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

type msgT struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	PtX     int32
	PtY     int32
	Private uint32
}

type rect struct{ L, T, R, B int32 }
type point struct{ X, Y int32 }

type paintStruct struct {
	Hdc         uintptr
	FErase      int32
	RcPaint     rect
	FRestore    int32
	FIncUpdate  int32
	RgbReserved [32]byte
}

// gdiBuf is an off-screen bitmap.
type gdiBuf struct {
	dc, bmp uintptr
	w, h    int
}

func (b *gdiBuf) ensure(ref uintptr, w, h int) {
	if b.dc != 0 && b.w == w && b.h == h {
		return
	}
	if b.bmp != 0 {
		pDeleteObject.Call(b.bmp)
	}
	if b.dc != 0 {
		pDeleteDC.Call(b.dc)
	}
	sdc, _, _ := pGetDC.Call(0)
	b.dc, _, _ = pCreateCompatibleDC.Call(sdc)
	b.bmp, _, _ = pCreateCompatBitmap.Call(sdc, uintptr(w), uintptr(h))
	pReleaseDC.Call(0, sdc)
	pSelectObject.Call(b.dc, b.bmp)
	b.w, b.h = w, h
}

type winUI struct {
	hwnd uintptr // the full-screen / window picture
	cur  uintptr // the teacher's mouse: a tiny see-through window on top
	font uintptr
	curS int // cursor window size in pixels

	mu    sync.Mutex
	mode  int
	pix   []byte // newest teacher picture, BGRA
	fw    int
	fh    int
	cw    int // picture window client size
	ch    int
	front *gdiBuf // what paint shows (scaled to cw x ch)
	spare *gdiBuf // what the render goroutine draws into
	// where the picture sits inside the client area
	dx, dy, dw, dh int

	curX, curY, curW, curH int
	curVis                 bool
	curPending             atomic.Bool

	renderReq chan struct{}
	stretch   bool   // guarded by mu
	lockText  string // guarded by mu

	// countdown overlay (top-right corner)
	cdHwnd  uintptr
	cdFont  uintptr
	cdEnd   time.Time // guarded by mu
	cdLabel string    // guarded by mu
	ctrlOn  bool      // guarded by mu: teacher is remote-controlling this PC
	cdDone  time.Time // UI thread: when "時間到" was first shown

	// UI thread only
	hookK, hookM uintptr
	windowed     bool
	winRect      rect
	curShown     bool
}

var theUI *winUI

func newScreenUI() screenUI {
	u := &winUI{front: &gdiBuf{}, spare: &gdiBuf{}, renderReq: make(chan struct{}, 1)}
	theUI = u
	ready := make(chan struct{})
	go u.loop(ready)
	<-ready
	go u.renderLoop()
	return u
}

func u16(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}

func (u *winUI) SetMode(mode int) {
	// Drop the old picture here, in the same order as the pictures that
	// arrive after this call. (Doing it later on the window thread could
	// throw away a picture that already belongs to the next broadcast,
	// leaving a black window until the teacher's screen changes.)
	if !isBroadcast(mode) {
		u.mu.Lock()
		u.pix = nil
		u.mu.Unlock()
	}
	pPostMessageW.Call(u.hwnd, wmAppMode, uintptr(mode), 0)
}

func (u *winUI) SetFrame(data []byte) {
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return
	}
	b := img.Bounds()
	rgba := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(rgba, rgba.Bounds(), img, b.Min, draw.Src)
	p := rgba.Pix
	for i := 0; i+3 < len(p); i += 4 {
		p[i], p[i+2] = p[i+2], p[i] // RGBA -> BGRA
	}
	u.SetBGRA(p, b.Dx(), b.Dy())
}

func (u *winUI) SetBGRA(p []byte, w, h int) {
	if len(p) < w*h*4 || w <= 0 || h <= 0 {
		return
	}
	u.mu.Lock()
	u.pix, u.fw, u.fh = p, w, h
	u.mu.Unlock()
	u.requestRender()
}

func (u *winUI) SetLockText(text string) {
	u.mu.Lock()
	u.lockText = text
	u.mu.Unlock()
	pInvalidateRect.Call(u.hwnd, 0, 0)
}

func (u *winUI) SetCountdown(seconds int, label string) {
	u.mu.Lock()
	if seconds > 0 {
		u.cdEnd, u.cdLabel = time.Now().Add(time.Duration(seconds)*time.Second), label
	} else {
		u.cdEnd, u.cdLabel = time.Time{}, ""
	}
	u.mu.Unlock()
	pPostMessageW.Call(u.hwnd, wmAppCountdown, 0, 0)
}

func (u *winUI) SetControlled(on bool) {
	u.mu.Lock()
	u.ctrlOn = on
	u.mu.Unlock()
	pPostMessageW.Call(u.hwnd, wmAppCountdown, 0, 0)
}

func (u *winUI) SetStretch(fill bool) {
	u.mu.Lock()
	changed := u.stretch != fill
	u.stretch = fill
	u.mu.Unlock()
	if changed {
		u.requestRender()
	}
}

func (u *winUI) requestRender() {
	select {
	case u.renderReq <- struct{}{}:
	default:
	}
}

// SetCursor may be called hundreds of times a second; only the newest
// position matters, so at most one message waits in the queue.
func (u *winUI) SetCursor(x, y, w, h int, vis bool) {
	u.mu.Lock()
	u.curX, u.curY, u.curW, u.curH, u.curVis = x, y, w, h, vis
	u.mu.Unlock()
	if u.curPending.CompareAndSwap(false, true) {
		pPostMessageW.Call(u.hwnd, wmAppCursor, 0, 0)
	}
}

// renderLoop scales each new picture to the window size in the
// background, so the UI thread (and the mouse) never waits for it.
func (u *winUI) renderLoop() {
	runtime.LockOSThread()
	for range u.renderReq {
		u.mu.Lock()
		pix, fw, fh, cw, ch, mode, stretch := u.pix, u.fw, u.fh, u.cw, u.ch, u.mode, u.stretch
		u.mu.Unlock()
		if !isBroadcast(mode) || pix == nil || fw <= 0 || fh <= 0 || cw <= 0 || ch <= 0 {
			continue
		}
		u.spare.ensure(0, cw, ch)
		dw, dh := cw, cw*fh/fw
		if dh > ch {
			dh, dw = ch, ch*fw/fh
		}
		if stretch {
			dw, dh = cw, ch
		}
		dx, dy := (cw-dw)/2, (ch-dh)/2
		full := rect{0, 0, int32(cw), int32(ch)}
		black, _, _ := pGetStockObject.Call(4)
		pFillRect.Call(u.spare.dc, uintptr(unsafe.Pointer(&full)), black)
		var bi common.BITMAPINFO
		bi.Header.BiSize = uint32(unsafe.Sizeof(bi.Header))
		bi.Header.BiWidth = int32(fw)
		bi.Header.BiHeight = -int32(fh)
		bi.Header.BiPlanes = 1
		bi.Header.BiBitCount = 32
		pSetStretchBltMode.Call(u.spare.dc, 4) // HALFTONE
		pSetBrushOrgEx.Call(u.spare.dc, 0, 0, 0)
		pStretchDIBits.Call(u.spare.dc, uintptr(dx), uintptr(dy), uintptr(dw), uintptr(dh),
			0, 0, uintptr(fw), uintptr(fh), uintptr(unsafe.Pointer(&pix[0])),
			uintptr(unsafe.Pointer(&bi)), 0, srcCopy)
		u.mu.Lock()
		u.front, u.spare = u.spare, u.front
		u.dx, u.dy, u.dw, u.dh = dx, dy, dw, dh
		u.mu.Unlock()
		pPostMessageW.Call(u.hwnd, wmAppFrame, 0, 0)
	}
}

func (u *winUI) loop(ready chan struct{}) {
	runtime.LockOSThread()
	hinst, _, _ := pGetModuleHandleW.Call(0)
	arrow, _, _ := pLoadCursorW.Call(0, 32512) // IDC_ARROW
	cb := syscall.NewCallback(wndProc)

	cls := u16("ClassLiteStudentScreen")
	wc := wndClassEx{HCursor: arrow, LpfnWndProc: cb, HInstance: hinst, LpszClassName: cls}
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	ccls := u16("ClassLiteTeacherMouse")
	wc2 := wndClassEx{LpfnWndProc: syscall.NewCallback(cursorProc), HInstance: hinst, LpszClassName: ccls}
	wc2.CbSize = uint32(unsafe.Sizeof(wc2))
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc2)))

	w, h := common.ScreenSize()
	u.hwnd, _, _ = pCreateWindowExW.Call(wsExTopmost|wsExToolWindow, uintptr(unsafe.Pointer(cls)),
		uintptr(unsafe.Pointer(u16("ClassLite"))), wsPopup, 0, 0, uintptr(w), uintptr(h), 0, 0, hinst, 0)

	dpi, _, _ := pGetDpiForWindow.Call(u.hwnd)
	if dpi == 0 {
		dpi = 96
	}
	u.curS = int(32 * dpi / 96)
	// Owned by the picture window: always just above it, hidden with it.
	u.cur, _, _ = pCreateWindowExW.Call(wsExLayered|wsExTransparent|wsExTopmost|wsExToolWindow|wsExNoActivate,
		uintptr(unsafe.Pointer(ccls)), 0, wsPopup, 0, 0, uintptr(u.curS), uintptr(u.curS), u.hwnd, 0, hinst, 0)
	pSetLayeredWindowAttr.Call(u.cur, colorKey, 0, 1 /*LWA_COLORKEY*/)

	u.font, _, _ = pCreateFontW.Call(uintptr(-int32(h/14)), 0, 0, 0, 700, 0, 0, 0, 1, 0, 0, 5, 0,
		uintptr(unsafe.Pointer(u16("Microsoft JhengHei UI"))))

	// Countdown: a small see-through-to-clicks box in the top-right corner.
	dcls := u16("ClassLiteCountdown")
	wc3 := wndClassEx{LpfnWndProc: syscall.NewCallback(countdownProc), HInstance: hinst, LpszClassName: dcls}
	wc3.CbSize = uint32(unsafe.Sizeof(wc3))
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc3)))
	u.cdHwnd, _, _ = pCreateWindowExW.Call(wsExLayered|wsExTransparent|wsExTopmost|wsExToolWindow|wsExNoActivate,
		uintptr(unsafe.Pointer(dcls)), 0, wsPopup, 0, 0, 10, 10, 0, 0, hinst, 0)
	pSetLayeredWindowAttr.Call(u.cdHwnd, 0, 235, 2 /*LWA_ALPHA*/)
	u.cdFont, _, _ = pCreateFontW.Call(^uintptr(uintptr(30*dpi/96)-1), 0, 0, 0, 700, 0, 0, 0, 1, 0, 0, 5, 0,
		uintptr(unsafe.Pointer(u16("Microsoft JhengHei UI"))))
	close(ready)

	var m msgT
	for {
		r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

var hookProc = syscall.NewCallback(func(code, wparam, lparam uintptr) uintptr {
	if int32(code) >= 0 {
		return 1 // swallow every key and mouse event while the screen is taken over
	}
	r, _, _ := pCallNextHookEx.Call(0, code, wparam, lparam)
	return r
})

// updateClientSize records the picture window size and re-renders if it changed.
func (u *winUI) updateClientSize() {
	var rc rect
	pGetClientRect.Call(u.hwnd, uintptr(unsafe.Pointer(&rc)))
	u.mu.Lock()
	changed := u.cw != int(rc.R) || u.ch != int(rc.B)
	u.cw, u.ch = int(rc.R), int(rc.B)
	u.mu.Unlock()
	if changed {
		u.requestRender()
	}
}

func (u *winUI) applyMode(mode int) {
	u.mu.Lock()
	u.mode = mode
	if !isBroadcast(mode) {
		u.curVis = false
		u.dw = 0
	}
	u.mu.Unlock()
	if mode == modeNormal || mode == modeWindow {
		u.unhook()
		pKillTimer.Call(u.hwnd, 1)
	}
	switch mode {
	case modeNormal:
		pShowWindow.Call(u.hwnd, swHide)
		u.placeCursor()
		return
	case modeWindow:
		u.toWindow()
	default:
		u.toFullscreenStyle()
		u.cover()
		hinst, _, _ := pGetModuleHandleW.Call(0)
		if u.hookK == 0 {
			u.hookK, _, _ = pSetWindowsHookExW.Call(13 /*WH_KEYBOARD_LL*/, hookProc, hinst, 0)
		}
		if u.hookM == 0 {
			u.hookM, _, _ = pSetWindowsHookExW.Call(14 /*WH_MOUSE_LL*/, hookProc, hinst, 0)
		}
		pSetTimer.Call(u.hwnd, 1, 1000, 0)
	}
	u.updateClientSize()
	u.requestRender()
	pInvalidateRect.Call(u.hwnd, 0, 0)
	u.placeCursor()
}

func (u *winUI) unhook() {
	if u.hookK != 0 {
		pUnhookWindowsHook.Call(u.hookK)
		u.hookK = 0
	}
	if u.hookM != 0 {
		pUnhookWindowsHook.Call(u.hookM)
		u.hookM = 0
	}
}

// toWindow turns the screen into an ordinary window with a title bar the
// student can move, resize, maximize or minimize.
func (u *winUI) toWindow() {
	if u.windowed {
		if ic, _, _ := pIsIconic.Call(u.hwnd); ic != 0 {
			pShowWindow.Call(u.hwnd, swRestore) // the student minimized it last time
		}
		pShowWindow.Call(u.hwnd, swShow)
		pSetForegroundWin.Call(u.hwnd)
		return
	}
	u.windowed = true
	pSetWindowLongPtrW.Call(u.hwnd, gwlStyle, wsOverlappedWindow)
	pSetWindowLongPtrW.Call(u.hwnd, gwlExStyle, wsExAppWindow)
	pSetWindowTextW.Call(u.hwnd, uintptr(unsafe.Pointer(u16("老師的畫面（可以拖曳邊框調整大小）"))))
	r := u.winRect
	if r.R <= r.L || r.B <= r.T {
		sw, sh := common.ScreenSize()
		w, h := sw*60/100, sh*60/100
		r = rect{int32((sw - w) / 2), int32((sh - h) / 2), int32((sw + w) / 2), int32((sh + h) / 2)}
	}
	pSetWindowPos.Call(u.hwnd, hwndNoTopmost, uintptr(r.L), uintptr(r.T), uintptr(r.R-r.L), uintptr(r.B-r.T),
		swpFrameChanged|swpShowWindow)
	pShowWindow.Call(u.hwnd, swShow)
	pSetForegroundWin.Call(u.hwnd)
}

func (u *winUI) toFullscreenStyle() {
	if !u.windowed {
		return
	}
	// A minimized (X in window mode) or maximized window would stay that
	// way: the black screen / full-screen broadcast would sit hidden in the
	// taskbar. Restore it first.
	ic, _, _ := pIsIconic.Call(u.hwnd)
	zm, _, _ := pIsZoomed.Call(u.hwnd)
	if ic != 0 || zm != 0 {
		pShowWindow.Call(u.hwnd, swRestore)
	}
	var r rect
	if ok, _, _ := pGetWindowRect.Call(u.hwnd, uintptr(unsafe.Pointer(&r))); ok != 0 && r.R-r.L > 200 {
		u.winRect = r // remember the student's window size for next time
	}
	u.windowed = false
	pSetWindowLongPtrW.Call(u.hwnd, gwlStyle, wsPopup)
	pSetWindowLongPtrW.Call(u.hwnd, gwlExStyle, wsExTopmost|wsExToolWindow)
	pSetWindowPos.Call(u.hwnd, hwndTopmost, 0, 0, 0, 0, swpFrameChanged|swpNoMove|swpNoSize)
}

// cover puts the window over the whole screen, above everything.
func (u *winUI) cover() {
	if ic, _, _ := pIsIconic.Call(u.hwnd); ic != 0 {
		pShowWindow.Call(u.hwnd, swRestore)
	}
	w, h := common.ScreenSize()
	pSetWindowPos.Call(u.hwnd, hwndTopmost, 0, 0, uintptr(w), uintptr(h), swpShowWindow)
	pShowWindow.Call(u.hwnd, swShow)
	pSetForegroundWin.Call(u.hwnd)
	if v, _, _ := pIsWindowVisible.Call(u.cdHwnd); v != 0 { // countdown stays on top
		pSetWindowPos.Call(u.cdHwnd, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
	}
}

// ---- countdown ----

func (u *winUI) cdText() (string, uint32, bool) {
	u.mu.Lock()
	ctrl := u.ctrlOn
	u.mu.Unlock()
	t, c, ok := u.countdownText()
	if ctrl { // always visible while the teacher controls this PC
		note := "🖱️ 老師正在遠端操控這台電腦"
		if ok {
			return note + "　" + t, 0x00005AC8, true
		}
		return note, 0x00005AC8, true // orange (BGR)
	}
	return t, c, ok
}

func (u *winUI) countdownText() (string, uint32, bool) {
	u.mu.Lock()
	end, label := u.cdEnd, u.cdLabel
	u.mu.Unlock()
	if end.IsZero() {
		return "", 0, false
	}
	left := int(time.Until(end).Seconds() + 0.999)
	if left <= 0 {
		if u.cdDone.IsZero() {
			u.cdDone = time.Now()
		}
		if time.Since(u.cdDone) > 15*time.Second {
			u.mu.Lock()
			u.cdEnd = time.Time{}
			u.mu.Unlock()
			return "", 0, false
		}
		t := "⏰ 時間到！"
		if label != "" {
			t = "⏰ " + label + "：時間到！"
		}
		return t, 0x002626DC, true // red (BGR)
	}
	u.cdDone = time.Time{}
	t := fmt.Sprintf("%02d:%02d", left/60, left%60)
	if left >= 3600 {
		t = fmt.Sprintf("%d:%02d:%02d", left/3600, left/60%60, left%60)
	}
	if label != "" {
		t = label + "　" + t
	}
	if left <= 60 {
		return t, 0x002626DC, true
	}
	return t, 0x00372F1F, true // dark grey-blue
}

// updateCountdown shows/hides the box and sizes it to the text.
func (u *winUI) updateCountdown() {
	text, _, show := u.cdText()
	if !show {
		pKillTimer.Call(u.cdHwnd, 7)
		pShowWindow.Call(u.cdHwnd, swHide)
		return
	}
	dpi, _, _ := pGetDpiForWindow.Call(u.hwnd)
	if dpi == 0 {
		dpi = 96
	}
	sw, _ := common.ScreenSize()
	// measure the text with the real font
	var size struct{ CX, CY int32 }
	hdc, _, _ := pGetDC.Call(u.cdHwnd)
	old, _, _ := pSelectObject.Call(hdc, u.cdFont)
	t16, _ := syscall.UTF16FromString(text)
	pGetTextExtentPoint32W.Call(hdc, uintptr(unsafe.Pointer(&t16[0])), uintptr(len(t16)-1), uintptr(unsafe.Pointer(&size)))
	pSelectObject.Call(hdc, old)
	pReleaseDC.Call(u.cdHwnd, hdc)
	w := int(size.CX) + int(dpi)*40/96
	h := int(dpi) * 56 / 96
	m := int(dpi) * 16 / 96
	pSetWindowPos.Call(u.cdHwnd, hwndTopmost, uintptr(sw-w-m), uintptr(m), uintptr(w), uintptr(h), swpNoActivate|swpShowWindow)
	pInvalidateRect.Call(u.cdHwnd, 0, 0)
	pSetTimer.Call(u.cdHwnd, 7, 500, 0)
}

func countdownProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	u := theUI
	switch msg {
	case wmTimer:
		u.updateCountdown()
		return 0
	case wmEraseBkgnd:
		return 1
	case wmPaint:
		var ps paintStruct
		hdc, _, _ := pBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		var rc rect
		pGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
		text, bg, _ := u.cdText()
		br, _, _ := pCreateSolidBrush.Call(uintptr(bg))
		pFillRect.Call(hdc, uintptr(unsafe.Pointer(&rc)), br)
		pDeleteObject.Call(br)
		old, _, _ := pSelectObject.Call(hdc, u.cdFont)
		pSetTextColor.Call(hdc, 0x00FFFFFF)
		pSetBkMode.Call(hdc, 1)
		pDrawTextW.Call(hdc, uintptr(unsafe.Pointer(u16(text))), ^uintptr(0), uintptr(unsafe.Pointer(&rc)), 0x1|0x4|0x20)
		pSelectObject.Call(hdc, old)
		pEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, msg, wparam, lparam)
	return r
}

// placeCursor moves the little mouse window. Moving a window is done by
// Windows itself, so this is as smooth as a real mouse.
func (u *winUI) placeCursor() {
	u.curPending.Store(false)
	u.mu.Lock()
	x, y, w, h, vis := u.curX, u.curY, u.curW, u.curH, u.curVis
	dx, dy, dw, dh, mode := u.dx, u.dy, u.dw, u.dh, u.mode
	u.mu.Unlock()
	show := vis && isBroadcast(mode) && w > 0 && h > 0 && dw > 0 && dh > 0
	if show {
		if v, _, _ := pIsWindowVisible.Call(u.hwnd); v == 0 {
			show = false
		} else if ic, _, _ := pIsIconic.Call(u.hwnd); ic != 0 {
			show = false
		}
	}
	if !show {
		if u.curShown {
			pShowWindow.Call(u.cur, swHide)
			u.curShown = false
		}
		return
	}
	pt := point{int32(dx + x*dw/w), int32(dy + y*dh/h)}
	pClientToScreen.Call(u.hwnd, uintptr(unsafe.Pointer(&pt)))
	flags := uintptr(swpNoSize | swpNoActivate | swpNoZOrder)
	if !u.curShown {
		flags = swpNoSize | swpNoActivate | swpShowWindow
		u.curShown = true
		pSetWindowPos.Call(u.cur, hwndTopmost, uintptr(pt.X), uintptr(pt.Y), 0, 0, flags)
		return
	}
	pSetWindowPos.Call(u.cur, 0, uintptr(pt.X), uintptr(pt.Y), 0, 0, flags)
}

func cursorProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	if msg == wmPaint {
		theUI.paintCursor(hwnd)
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, msg, wparam, lparam)
	return r
}

func wndProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	u := theUI
	if hwnd != u.hwnd && u.hwnd != 0 {
		r, _, _ := pDefWindowProcW.Call(hwnd, msg, wparam, lparam)
		return r
	}
	switch msg {
	case wmAppMode:
		u.applyMode(int(wparam))
		return 0
	case wmAppFrame:
		pInvalidateRect.Call(hwnd, 0, 0)
		u.placeCursor() // picture area may have moved
		return 0
	case wmAppCursor:
		u.placeCursor()
		return 0
	case wmTimer:
		// Only while full screen: a tick that was already queued when the
		// broadcast / black screen ended must not bring the window back.
		u.mu.Lock()
		full := u.mode != modeNormal && u.mode != modeWindow
		u.mu.Unlock()
		if full && !u.windowed {
			u.cover()
		}
		return 0
	case wmAppCountdown:
		u.cdDone = time.Time{}
		u.updateCountdown()
		return 0
	case wmDisplayChange:
		u.mu.Lock()
		vis := u.mode != modeNormal
		u.mu.Unlock()
		if vis && !u.windowed {
			u.cover()
		}
		u.updateClientSize()
		return 0
	case wmSize:
		if ic, _, _ := pIsIconic.Call(hwnd); ic == 0 {
			u.updateClientSize()
		}
		u.placeCursor()
	case wmMove:
		u.placeCursor()
	case wmClose:
		if u.windowed {
			pShowWindow.Call(hwnd, swMinimize) // in window mode the X just minimizes
		}
		return 0 // full screen: Alt+F4 does nothing
	case wmQueryEndSess:
		return 1 // let Windows shut down
	case wmEraseBkgnd:
		return 1
	case wmSetCursor:
		if u.windowed {
			break // normal arrows, incl. the resize arrows on the border
		}
		pSetCursor.Call(0) // full screen: hide the student's own (locked) mouse
		return 1
	case wmPaint:
		u.paint(hwnd)
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, msg, wparam, lparam)
	return r
}

// paintCursor draws a white arrow with a black outline on the see-through
// magenta background.
func (u *winUI) paintCursor(hwnd uintptr) {
	var ps paintStruct
	hdc, _, _ := pBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	defer pEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	full := rect{0, 0, int32(u.curS), int32(u.curS)}
	bg, _, _ := pCreateSolidBrush.Call(colorKey)
	pFillRect.Call(hdc, uintptr(unsafe.Pointer(&full)), bg)
	pDeleteObject.Call(bg)
	k := float64(u.curS) / 32
	shape := []point{{0, 0}, {0, 22}, {5, 17}, {9, 26}, {13, 24}, {9, 16}, {16, 16}}
	pts := make([]point, len(shape))
	for i, p := range shape {
		pts[i] = point{int32(float64(p.X)*k + 1), int32(float64(p.Y)*k + 1)}
	}
	pw := int(k + 0.5)
	if pw < 1 {
		pw = 1
	}
	pen, _, _ := pCreatePen.Call(0, uintptr(pw), 0x000000)
	brush, _, _ := pCreateSolidBrush.Call(0x00FFFFFF)
	oldPen, _, _ := pSelectObject.Call(hdc, pen)
	oldBrush, _, _ := pSelectObject.Call(hdc, brush)
	pPolygon.Call(hdc, uintptr(unsafe.Pointer(&pts[0])), uintptr(len(pts)))
	pSelectObject.Call(hdc, oldPen)
	pSelectObject.Call(hdc, oldBrush)
	pDeleteObject.Call(pen)
	pDeleteObject.Call(brush)
}

func (u *winUI) paint(hwnd uintptr) {
	var ps paintStruct
	hdc, _, _ := pBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	defer pEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	var rc rect
	pGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	black, _, _ := pGetStockObject.Call(4) // BLACK_BRUSH

	u.mu.Lock()
	mode := u.mode
	if isBroadcast(mode) && u.dw > 0 && u.front.dc != 0 {
		p := ps.RcPaint
		if u.front.w != int(rc.R) || u.front.h != int(rc.B) {
			pFillRect.Call(hdc, uintptr(unsafe.Pointer(&p)), black) // mid-resize
		}
		pBitBlt.Call(hdc, uintptr(p.L), uintptr(p.T), uintptr(p.R-p.L), uintptr(p.B-p.T),
			u.front.dc, uintptr(p.L), uintptr(p.T), srcCopy)
		u.mu.Unlock()
		return
	}
	u.mu.Unlock()

	pFillRect.Call(hdc, uintptr(unsafe.Pointer(&rc)), black)
	text := ""
	switch mode {
	case modeLock:
		text = "老師上課中，請專心聽講"
		u.mu.Lock()
		if u.lockText != "" {
			text = u.lockText
		}
		u.mu.Unlock()
	case modeBroadcast, modeWindow:
		text = "正在接收老師畫面…"
	}
	if text != "" {
		old, _, _ := pSelectObject.Call(hdc, u.font)
		pSetTextColor.Call(hdc, 0x00FFFFFF)
		pSetBkMode.Call(hdc, 1) // TRANSPARENT
		pDrawTextW.Call(hdc, uintptr(unsafe.Pointer(u16(text))), ^uintptr(0),
			uintptr(unsafe.Pointer(&rc)), 0x1|0x4|0x20) // center, vcenter, singleline
		pSelectObject.Call(hdc, old)
	}
}
