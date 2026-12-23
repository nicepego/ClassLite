//go:build !windows

// ClassLite 電腦教室 v2.6.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

package main

import "os"

// Linux stand-in for tests: CLASSLITE_PICK holds the "chosen" folder.
func pickFolder(title, initial string) (string, bool) {
	p := os.Getenv("CLASSLITE_PICK")
	return p, p != ""
}
