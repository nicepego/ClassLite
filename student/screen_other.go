//go:build !windows

// ClassLite 電腦教室 v2.8.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

package main

import (
	"log"
	"sync/atomic"
)

// Linux stand-in: just logs what the window would show.
type fakeUI struct {
	frames, mframes, cursors atomic.Int64
	mode                     atomic.Int64
	early                    atomic.Int64 // pictures that arrived while not in broadcast mode
}

func newScreenUI() screenUI { return &fakeUI{} }

func (f *fakeUI) SetMode(m int) { f.mode.Store(int64(m)); log.Printf("[畫面] 模式=%d", m) }

func (f *fakeUI) SetFrame(b []byte) {
	n := f.frames.Add(1)
	if n%10 == 1 {
		log.Printf("[畫面] 收到廣播第 %d 張 (%d KB)", n, len(b)/1024)
	}
}

func (f *fakeUI) SetBGRA(p []byte, w, h int) {
	if m := int(f.mode.Load()); !isBroadcast(m) {
		log.Printf("[畫面] 注意：模式 %d 時收到畫面（第 %d 次）", m, f.early.Add(1))
	}
	n := f.mframes.Add(1)
	if n%25 == 1 {
		log.Printf("[畫面] 差異畫面第 %d 張 (%dx%d)", n, w, h)
	}
}

func (f *fakeUI) SetCursor(x, y, w, h int, vis bool) {
	if n := f.cursors.Add(1); n%60 == 1 {
		log.Printf("[畫面] 滑鼠 %d,%d (第 %d 次)", x, y, n)
	}
}

func (f *fakeUI) SetStretch(b bool) { log.Printf("[畫面] 填滿=%v", b) }

func (f *fakeUI) SetLockText(t string) { log.Printf("[畫面] 黑屏文字=%q", t) }

func (f *fakeUI) SetControlled(on bool) { log.Printf("[畫面] 遠端操控提示=%v", on) }

func (f *fakeUI) SetCountdown(sec int, label string) {
	log.Printf("[畫面] 倒數 %d 秒 %q", sec, label)
}

func showNotice(text string) { log.Printf("[訊息視窗] %s", text) }

func runGuard() { log.Printf("[守護] 只支援 Windows") }

func openFolder(dir string) { log.Printf("[開資料夾] %s", dir) }

func handleInstall() bool { return false }
