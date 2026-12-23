//go:build !windows

// ClassLite 電腦教室 v2.6.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

package main

import (
	"os"

	"classlite/common"
)

func openPanel(url string) *os.Process                  { common.OpenURL(url); return nil }
func watchPanel(p *os.Process, url string, quit func()) {}
func keepWatching(pid int, url string, quit func())     {}
func closePanel()                                       {}
