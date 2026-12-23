//go:build windows

// ClassLite 電腦教室 v2.6.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

package main

import (
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"classlite/common"
)

// askChannel shows a small window: "這台電腦屬於第幾間教室（頻道）？ [ 3 ]".
// Returns 0 if the user cancels.
func askChannel(prompt string, def int) int {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	var (
		pRegisterClassExW = user32.NewProc("RegisterClassExW")
		pCreateWindowExW  = user32.NewProc("CreateWindowExW")
		pDefWindowProcW   = user32.NewProc("DefWindowProcW")
		pGetMessageW      = user32.NewProc("GetMessageW")
		pIsDialogMessageW = user32.NewProc("IsDialogMessageW")
		pTranslateMessage = user32.NewProc("TranslateMessage")
		pDispatchMessageW = user32.NewProc("DispatchMessageW")
		pDestroyWindow    = user32.NewProc("DestroyWindow")
		pPostQuitMessage  = user32.NewProc("PostQuitMessage")
		pSendMessageW     = user32.NewProc("SendMessageW")
		pGetWindowTextW   = user32.NewProc("GetWindowTextW")
		pSetFocus         = user32.NewProc("SetFocus")
		pGetDpiForSystem  = user32.NewProc("GetDpiForSystem")
		pGetSysColorBrush = user32.NewProc("GetSysColorBrush")
		pLoadCursorW      = user32.NewProc("LoadCursorW")
		pSetForegroundWin = user32.NewProc("SetForegroundWindow")
		pCreateFontW      = gdi32.NewProc("CreateFontW")
		pGetModuleHandleW = kernel32.NewProc("GetModuleHandleW")
	)

	dpi := uintptr(96)
	if pGetDpiForSystem.Find() == nil {
		if d, _, _ := pGetDpiForSystem.Call(); d > 0 {
			dpi = d
		}
	}
	px := func(v int) uintptr { return uintptr(v * int(dpi) / 96) }

	const (
		wmCommand = 0x0111
		wmClose   = 0x0010
		wmDestroy = 0x0002
		wmSetFont = 0x0030
		emSetSel  = 0x00B1
	)
	result := 0
	var hwnd, edit uintptr
	proc := syscall.NewCallback(func(h, msg, wp, lp uintptr) uintptr {
		switch msg {
		case wmCommand:
			switch wp & 0xFFFF {
			case 1: // 確定 (also Enter)
				buf := make([]uint16, 16)
				pGetWindowTextW.Call(edit, uintptr(unsafe.Pointer(&buf[0])), 16)
				n, err := strconv.Atoi(strings.TrimSpace(syscall.UTF16ToString(buf)))
				if err != nil || n < 1 || n > 999 {
					common.MessageBox(title, "請輸入 1 到 999 的數字。", common.MB_OK|common.MB_ICONERROR)
					pSetFocus.Call(edit)
					return 0
				}
				result = n
				pDestroyWindow.Call(h)
			case 2: // 取消 (also Esc)
				pDestroyWindow.Call(h)
			}
			return 0
		case wmClose:
			pDestroyWindow.Call(h)
			return 0
		case wmDestroy:
			pPostQuitMessage.Call(0)
			return 0
		}
		r, _, _ := pDefWindowProcW.Call(h, msg, wp, lp)
		return r
	})

	hinst, _, _ := pGetModuleHandleW.Call(0)
	cls := u16("ClassLiteAskChannel")
	brush, _, _ := pGetSysColorBrush.Call(15) // COLOR_BTNFACE
	arrow, _, _ := pLoadCursorW.Call(0, 32512)
	wc := wndClassEx{LpfnWndProc: proc, HInstance: hinst, LpszClassName: cls, HbrBackground: brush, HCursor: arrow}
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	sw, sh := common.ScreenSize()
	w, h := px(540), px(280)
	const wsCaption, wsSysMenu, wsVisible, wsChild, wsTabStop, wsBorder = 0x00C00000, 0x00080000, 0x10000000, 0x40000000, 0x00010000, 0x00800000
	const wsExTopmost, wsExDlgModal = 0x8, 0x1
	hwnd, _, _ = pCreateWindowExW.Call(wsExTopmost|wsExDlgModal, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(u16(title))),
		wsCaption|wsSysMenu|wsVisible, (uintptr(sw)-w)/2, (uintptr(sh)-h)/2, w, h, 0, 0, hinst, 0)

	font, _, _ := pCreateFontW.Call(^uintptr(px(18)-1), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0,
		uintptr(unsafe.Pointer(u16("Microsoft JhengHei UI"))))
	big, _, _ := pCreateFontW.Call(^uintptr(px(26)-1), 0, 0, 0, 700, 0, 0, 0, 1, 0, 0, 5, 0,
		uintptr(unsafe.Pointer(u16("Microsoft JhengHei UI"))))
	child := func(class, text string, style, x, y, cw, ch, id uintptr, f uintptr) uintptr {
		c, _, _ := pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16(class))), uintptr(unsafe.Pointer(u16(text))),
			wsChild|wsVisible|style, px(int(x)), px(int(y)), px(int(cw)), px(int(ch)), hwnd, id, hinst, 0)
		pSendMessageW.Call(c, wmSetFont, f, 1)
		return c
	}
	child("STATIC", prompt, 0, 20, 16, 490, 110, 0, font)
	edit = child("EDIT", strconv.Itoa(def), wsBorder|wsTabStop|0x2000 /*ES_NUMBER*/ |0x1 /*ES_CENTER*/, 20, 134, 120, 44, 100, big)
	pSendMessageW.Call(edit, 0x00C5 /*EM_LIMITTEXT*/, 3, 0)
	child("BUTTON", "確定", wsTabStop|0x1 /*BS_DEFPUSHBUTTON*/, 300, 186, 100, 38, 1, font)
	child("BUTTON", "取消", wsTabStop, 410, 186, 100, 38, 2, font)
	pSetForegroundWin.Call(hwnd)
	pSetFocus.Call(edit)
	pSendMessageW.Call(edit, emSetSel, 0, ^uintptr(0))

	var m msgT
	for {
		r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		if ok, _, _ := pIsDialogMessageW.Call(hwnd, uintptr(unsafe.Pointer(&m))); ok != 0 {
			continue // Tab, Enter (=確定), Esc (=取消)
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	return result
}
