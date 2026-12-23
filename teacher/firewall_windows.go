//go:build windows

// ClassLite 電腦教室 v2.6.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

package main

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"classlite/common"
)

const fwRule = "ClassLite-Teacher"

func markerPath() string {
	d, _ := os.UserConfigDir()
	return filepath.Join(d, "ClassLite", "firewall.txt")
}

func ruleExists() bool {
	return common.HiddenCmd("netsh", "advfirewall", "firewall", "show", "rule", "name="+fwRule).Run() == nil
}

// ensureFirewall opens the two ports (and this program) in Windows
// Firewall, asking for admin rights once. Students need no firewall change.
func ensureFirewall() bool {
	exe, _ := os.Executable()
	if ruleExists() {
		if b, err := os.ReadFile(markerPath()); err == nil && strings.EqualFold(string(b), exe) {
			return true
		}
	}
	q := `"` + fwRule + `"`
	cmd := `/c netsh advfirewall firewall delete rule name=` + q +
		` & netsh advfirewall firewall add rule name=` + q + ` dir=in action=allow protocol=UDP localport=47800 profile=any` +
		` & netsh advfirewall firewall add rule name=` + q + ` dir=in action=allow protocol=TCP localport=47801 profile=any` +
		` & netsh advfirewall firewall add rule name=` + q + ` dir=in action=allow program="` + exe + `" profile=any`
	if !common.RunElevated("cmd.exe", cmd) {
		return ruleExists()
	}
	for i := 0; i < 40; i++ { // wait for the elevated netsh to finish
		time.Sleep(250 * time.Millisecond)
		if ruleExists() {
			time.Sleep(500 * time.Millisecond)
			os.MkdirAll(filepath.Dir(markerPath()), 0o755)
			os.WriteFile(markerPath(), []byte(exe), 0o644)
			return true
		}
	}
	return false
}
