// ClassLite 電腦教室 v2.6.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

package common

import (
	"fmt"
	"strings"
)

// Whole-class actions.
const (
	MsgPower     byte = 21 // teacher -> student: JSON PowerCmd
	MsgOpen      byte = 22 // teacher -> student: JSON OpenCmd
	MsgListApps  byte = 23 // teacher -> student: "what is open?"
	MsgAppList   byte = 24 // student -> teacher: JSON []AppInfo
	MsgCloseApps byte = 25 // teacher -> student: JSON CloseCmd
	MsgSnapReq   byte = 26 // teacher -> student: JSON SnapReq
	MsgSnapData  byte = 27 // student -> teacher: header (HomeworkHeader.Batch) + full-size JPEG
)

type PowerCmd struct {
	Action string `json:"action"` // shutdown | restart | logoff | abort
	Delay  int    `json:"delay"`  // seconds; 0 = now
}

type OpenCmd struct {
	ID     int    `json:"id"`     // round number, echoed back in the result
	Target string `json:"target"` // URL, program name or full path
	Args   string `json:"args,omitempty"`
}

// Student screen stream (demo).
const (
	MsgStreamStart byte = 31 // teacher -> student: start sending your screen
	MsgStreamFrame byte = 32 // student -> teacher: JPEG
	MsgStreamStop  byte = 33
)

// Messages and countdown.
const (
	MsgNotice    byte = 34 // teacher -> student: JSON Notice
	MsgCountdown byte = 35 // teacher -> student: JSON Countdown (Seconds <= 0 = stop)
)

type Notice struct {
	Text string `json:"text"`
}

type Countdown struct {
	Seconds int    `json:"seconds"`
	Label   string `json:"label"`
}

// MsgOpenResult: student -> teacher, JSON OpenResult.
const MsgOpenResult byte = 29

type OpenResult struct {
	ID    int    `json:"id"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// MinStudentVersion: student programs older than this miss features the
// teacher program uses; the panel asks to update them.
const MinStudentVersion = "2.3"

// VersionLess compares "2.1" < "2.10" < "3.0".
func VersionLess(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			fmt.Sscan(pa[i], &x)
		}
		if i < len(pb) {
			fmt.Sscan(pb[i], &y)
		}
		if x != y {
			return x < y
		}
	}
	return false
}

type AppInfo struct {
	Exe   string `json:"exe"`   // e.g. chrome.exe
	Title string `json:"title"` // window title
}

type CloseCmd struct {
	Exes  []string `json:"exes"`
	Force bool     `json:"force"`
}

type SnapReq struct {
	Batch string `json:"batch"`
}

// Protected programs are never closed: closing them would break the
// student's desktop or this program itself.
var protectedExe = map[string]bool{
	"explorer.exe": true, "classlitestudent.exe": true, "dwm.exe": true, "csrss.exe": true,
	"winlogon.exe": true, "sihost.exe": true, "shellexperiencehost.exe": true,
	"startmenuexperiencehost.exe": true, "searchhost.exe": true, "searchapp.exe": true,
	"textinputhost.exe": true, "applicationframehost.exe": true, "lockapp.exe": true,
	"ctfmon.exe": true, "taskmgr.exe": false, "systemsettings.exe": false,
	"svchost.exe": true, "lsass.exe": true, "services.exe": true, "smss.exe": true,
	"wininit.exe": true, "fontdrvhost.exe": true, "runtimebroker.exe": true,
}

func IsProtectedExe(exe string) bool {
	e := strings.ToLower(strings.TrimSpace(exe))
	if e == "" || strings.ContainsAny(e, `\/:*?"<>|`) {
		return true // not a plain program name: refuse
	}
	return protectedExe[e]
}

// Browsers for the "close all browsers" shortcut.
var Browsers = []string{"chrome.exe", "msedge.exe", "firefox.exe", "brave.exe", "opera.exe", "iexplore.exe"}
