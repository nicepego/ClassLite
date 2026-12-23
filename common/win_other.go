//go:build !windows

// ClassLite 電腦教室 v2.6.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

// Stand-ins so the programs can be run and tested on Linux. The fake
// screen is a moving pattern with a frame counter.
package common

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
)

var fakeFrame atomic.Int64

func MakeDPIAware() {}

var fakeCursor atomic.Int64

func CursorPos() (int, int, bool) {
	n := int(fakeCursor.Add(1))
	return (n * 13) % 1920, (n * 7) % 1080, true
}

func ScreenSize() (int, int) { return 1920, 1080 }

func CaptureScreen(withCursor bool) (*Shot, error) {
	w, h := 1920, 1080
	n := int(fakeFrame.Add(1))
	pix := make([]byte, w*h*4)
	bx := (n * 37) % (w - 200)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			o := (y*w + x) * 4
			pix[o] = byte(x / 8)
			pix[o+1] = byte(y / 5)
			pix[o+2] = 90
			if x >= bx && x < bx+200 && y >= 400 && y < 600 {
				pix[o], pix[o+1], pix[o+2] = 255, 255, 255
			}
			pix[o+3] = 255
		}
	}
	return &Shot{W: w, H: h, Pix: pix}, nil
}

const (
	MB_OK, MB_YESNOCANCEL, MB_YESNO, MB_ICONERROR, MB_ICONQUESTION, MB_ICONINFO, MB_TOPMOST = 0, 3, 4, 0x10, 0x20, 0x40, 0x40000
	IDYES, IDNO                                                                             = 6, 7
)

func MessageBox(title, text string, flags uintptr) int {
	log.Printf("[MessageBox] %s: %s", title, text)
	return IDYES
}

func RunElevated(file, args string) bool { return false }

func OpenURL(url string) { fmt.Println("open:", url) }

func HiddenCmd(name string, args ...string) *exec.Cmd { return exec.Command(name, args...) }

func DesktopDir() string {
	if d := os.Getenv("CLASSLITE_DESKTOP"); d != "" {
		return d
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, "Desktop")
}

func DocumentsDir() string {
	if d := os.Getenv("CLASSLITE_DOCS"); d != "" {
		return d
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, "Documents")
}

func SingleInstance(name string) bool { return true }
