//go:build windows

// ClassLite 電腦教室 v2.6.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

package main

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"classlite/common"
)

var (
	pEnumWindows          = user32.NewProc("EnumWindows")
	pIsWindowVisibleA     = user32.NewProc("IsWindowVisible")
	pGetWindowTextW       = user32.NewProc("GetWindowTextW")
	pGetWindowTextLengthW = user32.NewProc("GetWindowTextLengthW")
	pGetWindowThreadPID   = user32.NewProc("GetWindowThreadProcessId")
	pGetWindow            = user32.NewProc("GetWindow")
	pGetWindowLongPtrW    = user32.NewProc("GetWindowLongPtrW")
	pOpenProcess          = kernel32.NewProc("OpenProcess")
	pCloseHandle          = kernel32.NewProc("CloseHandle")
	pQueryFullImageName   = kernel32.NewProc("QueryFullProcessImageNameW")
	dwmapi                = syscall.NewLazyDLL("dwmapi.dll")
	pDwmGetWindowAttr     = dwmapi.NewProc("DwmGetWindowAttribute")
	pShellExecuteW        = syscall.NewLazyDLL("shell32.dll").NewProc("ShellExecuteW")
)

// ---- power ----

var (
	powerMu      sync.Mutex
	logoffCancel chan struct{}
)

func doPower(c common.PowerCmd) {
	powerMu.Lock()
	defer powerMu.Unlock()
	what := map[string]string{"shutdown": "關機", "restart": "重新開機", "logoff": "登出"}[c.Action]
	switch c.Action {
	case "abort":
		common.HiddenCmd("shutdown", "/a").Run()
		if logoffCancel != nil {
			close(logoffCancel)
			logoffCancel = nil
		}
		go common.MessageBox("ClassLite", "老師已取消關機／登出。", common.MB_OK|common.MB_ICONINFO)
		return
	case "shutdown", "restart":
		flag := "/s"
		if c.Action == "restart" {
			flag = "/r"
		}
		args := []string{flag, "/t", fmt.Sprint(c.Delay)}
		if c.Delay > 0 {
			args = append(args, "/c", fmt.Sprintf("老師將在 %d 秒後%s，請立刻存檔！", c.Delay, what))
			go common.MessageBox("ClassLite — 老師的通知", fmt.Sprintf("老師將在 %d 秒後%s電腦。\n\n請立刻把作業存檔！", c.Delay, what), common.MB_OK|common.MB_ICONINFO)
		}
		if err := common.HiddenCmd("shutdown", args...).Run(); err != nil {
			log.Printf("%s失敗: %v", what, err)
		}
	case "logoff":
		if c.Delay <= 0 {
			common.HiddenCmd("shutdown", "/l").Run()
			return
		}
		if logoffCancel != nil {
			close(logoffCancel)
		}
		cancel := make(chan struct{})
		logoffCancel = cancel
		go common.MessageBox("ClassLite — 老師的通知", fmt.Sprintf("老師將在 %d 秒後登出這台電腦。\n\n請立刻把作業存檔！", c.Delay), common.MB_OK|common.MB_ICONINFO)
		go func() {
			select {
			case <-cancel:
			case <-time.After(time.Duration(c.Delay) * time.Second):
				common.HiddenCmd("shutdown", "/l").Run()
			}
		}()
	}
}

// ---- open a website or program ----

var (
	pCoInitializeEx = syscall.NewLazyDLL("ole32.dll").NewProc("CoInitializeEx")
	pCoUninitialize = syscall.NewLazyDLL("ole32.dll").NewProc("CoUninitialize")
)

func shellErr(code uintptr) string {
	switch code {
	case 2:
		return "找不到這個檔案或程式"
	case 3:
		return "找不到這個路徑"
	case 5:
		return "沒有權限開啟"
	case 31:
		return "沒有程式可以開這種檔案"
	}
	return fmt.Sprintf("無法開啟（代碼 %d）", code)
}

func isURL(t string) bool {
	l := strings.ToLower(t)
	return strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://")
}

// openTarget opens a website (default browser) or starts a program.
func openTarget(c common.OpenCmd) error {
	// The shell needs COM on this thread, or it may silently do nothing.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pCoInitializeEx.Call(0, 0x2|0x4) // APARTMENTTHREADED | DISABLE_OLE1DDE
	defer pCoUninitialize.Call()

	t, _ := syscall.UTF16PtrFromString(c.Target)
	var a *uint16
	if c.Args != "" {
		a, _ = syscall.UTF16PtrFromString(c.Args)
	}
	op, _ := syscall.UTF16PtrFromString("open")
	r, _, _ := pShellExecuteW.Call(0, uintptr(unsafe.Pointer(op)), uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(a)), 0, 1 /*SW_SHOWNORMAL*/)
	if r > 32 {
		return nil
	}
	log.Printf("ShellExecute %s 失敗（%d），改用其他方式", c.Target, r)
	// Plan B
	if isURL(c.Target) {
		if err := exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", c.Target).Start(); err == nil {
			return nil
		}
		return fmt.Errorf("無法開啟網址：%s", shellErr(r))
	}
	path, err := exec.LookPath(c.Target)
	if err != nil {
		return fmt.Errorf("%s：%s", shellErr(r), c.Target)
	}
	cmd := exec.Command(path)
	if c.Args != "" {
		cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `"` + path + `" ` + c.Args}
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("無法啟動：%v", err)
	}
	return nil
}

// ---- list / close programs ----

func exeOfWindow(hwnd uintptr) string {
	var pid uint32
	pGetWindowThreadPID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 {
		return ""
	}
	h, _, _ := pOpenProcess.Call(0x1000 /*PROCESS_QUERY_LIMITED_INFORMATION*/, 0, uintptr(pid))
	if h == 0 {
		return ""
	}
	defer pCloseHandle.Call(h)
	buf := make([]uint16, 1024)
	n := uint32(len(buf))
	if r, _, _ := pQueryFullImageName.Call(h, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n))); r == 0 {
		return ""
	}
	return filepath.Base(syscall.UTF16ToString(buf[:n]))
}

var (
	enumMu   sync.Mutex
	enumList []common.AppInfo
	enumCB   = syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
		if v, _, _ := pIsWindowVisibleA.Call(hwnd); v == 0 {
			return 1
		}
		if owner, _, _ := pGetWindow.Call(hwnd, 4 /*GW_OWNER*/); owner != 0 {
			return 1
		}
		if ex, _, _ := pGetWindowLongPtrW.Call(hwnd, ^uintptr(19) /*GWL_EXSTYLE*/); ex&0x80 != 0 { // tool window
			return 1
		}
		var cloaked uint32
		pDwmGetWindowAttr.Call(hwnd, 14 /*DWMWA_CLOAKED*/, uintptr(unsafe.Pointer(&cloaked)), 4)
		if cloaked != 0 {
			return 1 // hidden store app / other virtual desktop
		}
		n, _, _ := pGetWindowTextLengthW.Call(hwnd)
		if n == 0 {
			return 1
		}
		buf := make([]uint16, n+1)
		pGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), n+1)
		exe := exeOfWindow(hwnd)
		if exe == "" || common.IsProtectedExe(exe) {
			return 1
		}
		enumList = append(enumList, common.AppInfo{Exe: exe, Title: syscall.UTF16ToString(buf)})
		return 1
	})
)

// listApps lists the windows the student can see on the taskbar.
func listApps() []common.AppInfo {
	enumMu.Lock()
	defer enumMu.Unlock()
	enumList = nil
	pEnumWindows.Call(enumCB, 0)
	return enumList
}

func closeApps(c common.CloseCmd) {
	self := strings.ToLower(filepath.Base(os.Args[0]))
	for _, exe := range c.Exes {
		if common.IsProtectedExe(exe) || strings.EqualFold(exe, self) {
			continue
		}
		args := []string{"/im", exe}
		if c.Force {
			args = append([]string{"/f"}, args...)
		}
		args = append(args, "/t")
		if err := common.HiddenCmd("taskkill", args...).Run(); err != nil {
			log.Printf("關閉 %s：%v", exe, err)
		}
	}
}

// showNotice pops up the teacher's message on top of everything.
func showNotice(text string) {
	common.MessageBox("📢 老師的訊息", text, common.MB_OK|common.MB_ICONINFO)
}
