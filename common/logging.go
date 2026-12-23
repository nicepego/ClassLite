// ClassLite 電腦教室 v2.6.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

package common

import (
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
)

// LogDir is %LOCALAPPDATA%\ClassLite on Windows.
func LogDir() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = os.TempDir()
	}
	dir = filepath.Join(dir, "ClassLite")
	os.MkdirAll(dir, 0o755)
	return dir
}

// SetupLog appends to <name>.log (kept across restarts, rotated at 2 MB)
// and makes a crash write its reason to <name>-crash.txt, so a problem
// on a school PC can be found afterwards.
func SetupLog(name string) {
	dir := LogDir()
	p := filepath.Join(dir, name+".log")
	if fi, err := os.Stat(p); err == nil && fi.Size() > 2<<20 {
		os.Rename(p, p+".old")
	}
	if f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
		log.SetOutput(f)
	}
	log.SetFlags(log.LstdFlags | log.Lshortfile)
	if cf, err := os.OpenFile(filepath.Join(dir, name+"-crash.txt"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
		debug.SetCrashOutput(cf, debug.CrashOptions{})
	}
	log.Printf("===== 啟動 %s v%s =====", name, Version)
}

// Recover logs a panic with its stack instead of letting it kill the
// program. Use as: defer common.Recover("what")
func Recover(what string) {
	if r := recover(); r != nil {
		log.Printf("!!! %s 發生錯誤: %v\n%s", what, r, debug.Stack())
	}
}
