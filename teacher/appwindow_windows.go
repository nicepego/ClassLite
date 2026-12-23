//go:build windows

// ClassLite 電腦教室 v2.6.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

package main

// The control panel in a window of its own (v2.5.3).
//
// Microsoft Edge, which every Windows 10/11 PC has, can show a page as an
// "app": its own window and taskbar button, no address bar, tabs or
// extensions. We give it a profile of its own, so the teacher's ad
// blockers and other add-ons never get in the way. Without Edge the panel
// opens in the default browser as before.

import (
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"classlite/common"
)

// edgePath finds msedge.exe ("" = not installed).
func edgePath() string {
	var dirs []string
	for _, env := range []string{"ProgramFiles(x86)", "ProgramFiles", "LOCALAPPDATA"} {
		if d := os.Getenv(env); d != "" {
			dirs = append(dirs, d)
		}
	}
	for _, d := range dirs {
		p := filepath.Join(d, "Microsoft", "Edge", "Application", "msedge.exe")
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

func panelProfileDir() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "ClassLite", "PanelWindow")
}

// openPanel shows the panel. With Edge it returns the window's process
// (nil when it fell back to the default browser).
func openPanel(url string) *os.Process {
	if os.Getenv("CLASSLITE_BROWSER") == "default" { // escape hatch for troubleshooting
		common.OpenURL(url)
		return nil
	}
	edge := edgePath()
	if edge == "" {
		common.OpenURL(url)
		return nil
	}
	w, h := common.ScreenSize()
	ww, wh := w*9/10, h*9/10
	if ww < 1100 {
		ww = w
	}
	if wh < 700 {
		wh = h
	}
	cmd := exec.Command(edge,
		"--app="+url,
		"--user-data-dir="+panelProfileDir(),
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-extensions",
		"--disable-sync",
		"--disable-features=Translate,msEdgeSidebarV2,msHubApps,msUndersideButton",
		"--window-size="+strconv.Itoa(ww)+","+strconv.Itoa(wh),
		"--window-position="+strconv.Itoa((w-ww)/2)+","+strconv.Itoa((h-wh)/2),
	)
	if err := cmd.Start(); err != nil {
		log.Printf("無法用 Edge 開啟面板，改用預設瀏覽器: %v", err)
		common.OpenURL(url)
		return nil
	}
	panelPID.Store(int64(cmd.Process.Pid))
	return cmd.Process
}

// watchPanel waits for the panel window to close, then asks whether to end
// the teacher program. quit releases the students and exits.
func watchPanel(p *os.Process, url string, quit func()) {
	for p != nil {
		start := time.Now()
		p.Wait()
		if quitting.Load() {
			return
		}
		if time.Since(start) < 4*time.Second {
			// Edge handed the window to a copy that was already running
			// (or failed to start): nothing to watch here.
			return
		}
		if int64(p.Pid) != panelPID.Load() {
			return // a newer window is being watched elsewhere
		}
		r := common.MessageBox("ClassLite 電腦教室",
			"控制面板視窗已關閉。\n\n"+
				"「是」：結束老師端（廣播、黑屏、網路管制都會解除）\n"+
				"「否」：重新打開控制面板",
			common.MB_YESNO|common.MB_ICONQUESTION|common.MB_TOPMOST)
		if r == common.IDYES {
			quit()
			return
		}
		p = openPanel(url)
	}
}

// keepWatching lets a restarted teacher program (after a channel switch)
// keep watching the window its previous copy opened.
func keepWatching(pid int, url string, quit func()) {
	if pid <= 0 {
		return
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return
	}
	go watchPanel(p, url, quit)
}

// closePanel closes the panel window (when the teacher program ends from
// the panel's own 結束 button).
func closePanel() {
	if pid := panelPID.Load(); pid > 0 {
		if p, err := os.FindProcess(int(pid)); err == nil {
			p.Kill()
		}
	}
}
