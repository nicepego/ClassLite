//go:build !windows

// ClassLite 電腦教室 v2.6.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

package main

import "log"

// Linux stand-ins: the filter itself runs; there is no system setting.
func sysProxyApply(port int, teacherIP string) string {
	log.Printf("[系統Proxy] 指向 127.0.0.1:%d，略過 %s", port, teacherIP)
	return ""
}
func sysProxyEnsure(port int, teacherIP string) {}
func sysProxyRestore()                          { log.Printf("[系統Proxy] 還原") }
