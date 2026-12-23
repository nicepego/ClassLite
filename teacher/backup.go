// ClassLite 電腦教室 v2.6.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

package main

// Automatic backup of the teacher's settings (v2.6.2).
//
// Seats, renamed students, network-card addresses for wake-up, options and
// the pairing key live in %APPDATA%\ClassLite. On a teacher PC with a
// restore card (or after a new Windows account / reinstall) that folder
// comes back empty. So we copy it, whenever it changes, to a folder on
// another fixed drive (D:\ClassLite備份, which restore cards usually leave
// alone), and when the teacher program starts with an empty folder it
// takes the newest backup it can find. Nothing to set up.

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const backupFolderName = "ClassLite備份"

func settingsDir() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, "ClassLite")
}

// settingsFiles are the files worth keeping (not logs, not caches).
func settingsFiles(dir string) []string {
	var out []string
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		n := e.Name()
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(n), ".json") || strings.HasSuffix(n, ".tmp") {
			continue
		}
		out = append(out, n)
	}
	return out
}

var backupState struct {
	sync.Mutex
	dir          string
	last         time.Time
	restoredFrom string
	err          string
}

// backupDir: the first place backups go (see backupCandidates).
func backupDir() string {
	c := backupCandidates()
	if len(c) == 0 {
		return ""
	}
	return c[0]
}

// restoreIfEmpty runs at start-up, before any settings are read.
func restoreIfEmpty() {
	dst := settingsDir()
	if len(settingsFiles(dst)) > 0 {
		return
	}
	best, bestTime := "", time.Time{}
	for _, d := range backupCandidates() {
		files := settingsFiles(d)
		if len(files) == 0 {
			continue
		}
		var newest time.Time
		for _, f := range files {
			if st, err := os.Stat(filepath.Join(d, f)); err == nil && st.ModTime().After(newest) {
				newest = st.ModTime()
			}
		}
		if newest.After(bestTime) {
			best, bestTime = d, newest
		}
	}
	if best == "" {
		return
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return
	}
	n := 0
	for _, f := range settingsFiles(best) {
		if b, err := os.ReadFile(filepath.Join(best, f)); err == nil && os.WriteFile(filepath.Join(dst, f), b, 0o600) == nil {
			n++
		}
	}
	log.Printf("設定資料夾是空的，已從備份 %s 還原 %d 個檔案（備份時間 %s）", best, n, bestTime.Format("2006-01-02 15:04"))
	backupState.Lock()
	backupState.restoredFrom = best + "（" + bestTime.Format("2006-01-02 15:04") + "）"
	backupState.Unlock()
}

// backupLoop copies changed settings to the backup folder every 20 s.
func backupLoop() {
	for {
		backupOnce()
		time.Sleep(20 * time.Second)
	}
}

func backupOnce() {
	dst := backupDir()
	backupState.Lock()
	backupState.dir = dst
	backupState.Unlock()
	if dst == "" {
		return
	}
	src := settingsDir()
	files := settingsFiles(src)
	if len(files) == 0 {
		return
	}
	if _, err := os.Stat(dst); err != nil {
		if err := os.MkdirAll(dst, 0o700); err != nil {
			backupState.Lock()
			backupState.err = err.Error()
			backupState.Unlock()
			return
		}
		protectFolder(dst) // the pairing key is in there: keep it from students
		os.WriteFile(filepath.Join(dst, "說明.txt"), []byte("\uFEFF"+
			"ClassLite 老師端的自動備份（座位、學生名稱、遠端開機的網卡位址、設定、配對金鑰）。\r\n"+
			"老師端的設定不見時（例如還原卡、換帳號、重灌），會自動從這裡還原。\r\n"+
			"請不要刪除這個資料夾，也不要把它分享給學生。\r\n"), 0o600)
	}
	changed := false
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(src, f))
		if err != nil {
			continue
		}
		old, _ := os.ReadFile(filepath.Join(dst, f))
		if bytes.Equal(old, b) {
			continue
		}
		tmp := filepath.Join(dst, f+".tmp")
		if os.WriteFile(tmp, b, 0o600) == nil && os.Rename(tmp, filepath.Join(dst, f)) == nil {
			changed = true
		}
	}
	backupState.Lock()
	if changed || backupState.last.IsZero() {
		backupState.last = time.Now()
	}
	backupState.err = ""
	backupState.Unlock()
}

func backupStatus() map[string]any {
	backupState.Lock()
	defer backupState.Unlock()
	st := map[string]any{"dir": backupState.dir, "restoredFrom": backupState.restoredFrom, "err": backupState.err}
	if !backupState.last.IsZero() {
		st["last"] = backupState.last.Format("15:04")
	}
	return st
}
