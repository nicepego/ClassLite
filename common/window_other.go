//go:build !windows

package common

import "errors"

// Test stand-ins for the window broadcast (Linux).

type WindowInfo struct {
	Handle uintptr `json:"hwnd"`
	Title  string  `json:"title"`
	Exe    string  `json:"exe"`
	PID    uint32  `json:"-"`
}

var (
	ErrWindowGone      = errors.New("視窗已經關閉")
	ErrWindowMinimized = errors.New("視窗縮到最小了")
)

// One fake window (handle 101) at 200,100 sized 1280x720; 102 is "closed".
func ListWindows(skipPIDs ...uint32) []WindowInfo {
	return []WindowInfo{{Handle: 101, Title: "測試網頁 - Google Chrome", Exe: "chrome.exe"}}
}

func WindowBounds(h uintptr) (x, y, w, ht int, err error) {
	if h != 101 {
		return 0, 0, 0, 0, ErrWindowGone
	}
	return 200, 100, 1280, 720, nil
}

func CaptureWindow(h uintptr) (*Shot, error) {
	x, y, w, ht, err := WindowBounds(h)
	if err != nil {
		return nil, err
	}
	full, err := CaptureScreen(false)
	if err != nil {
		return nil, err
	}
	pix := make([]byte, w*ht*4)
	for r := 0; r < ht; r++ {
		copy(pix[r*w*4:(r+1)*w*4], full.Pix[((y+r)*full.W+x)*4:((y+r)*full.W+x+w)*4])
	}
	return &Shot{W: w, H: ht, Pix: pix}, nil
}
