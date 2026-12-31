// ClassLite 電腦教室 v2.8.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

// Package common holds what the teacher and student programs share:
// the wire protocol, discovery, screen capture and image helpers.
package common

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
)

// Version is shown in the teacher panel; a newer teacher program uses it
// to replace an older copy still running in the background.
const Version = "2.8.2"

const (
	DiscoveryPort = 47800 // UDP, teacher listens
	TCPPort       = 47801 // TCP, teacher listens
	WebPort       = 47880 // teacher control panel, 127.0.0.1 only
	Magic         = "CLASSLITE1"
	MaxPayload    = 1 << 30 // 1 GiB hard cap per message
)

// Message types.
const (
	// student -> teacher
	MsgHello byte = 1 // JSON Hello
	MsgThumb byte = 2 // JPEG

	// both directions
	MsgPing byte = 3

	// teacher -> student
	MsgBcastStart byte = 10
	MsgBcastFrame byte = 11 // JPEG
	MsgBcastStop  byte = 12
	MsgLock       byte = 13
	MsgUnlock     byte = 14
	MsgFile       byte = 15 // uint16 name length, name (UTF-8), data
	MsgFocus      byte = 16 // 1 byte: 1 = send big thumbnails, 0 = normal
	MsgControl    byte = 43 // v2.8 teacher -> student: 1 byte, 1 = teacher is remote-controlling (repeat every few s), 0 = stop
	MsgInput      byte = 44 // v2.8 teacher -> student: JSON []InputEvent to play on this PC
	MsgCtrlNote   byte = 45 // v2.8.1 student -> teacher: UTF-8 text why input cannot get through ("" = fine again)
	MsgCursor     byte = 17 // teacher mouse during broadcast: int32 x, y, screenW, screenH, uint8 visible
)

type Hello struct {
	ID      string `json:"id"` // random per student process; lets the teacher drop a stale connection after a reconnect
	Name    string `json:"name"`
	User    string `json:"user"`
	Channel int    `json:"channel"`
	ScreenW int    `json:"screenW"`
	ScreenH int    `json:"screenH"`
	Version string `json:"version"`           // empty = older than 2.2
	MAC     string `json:"mac,omitempty"`     // network card, for remote wake-up
	Guarded bool   `json:"guarded,omitempty"` // started again by the guard after being closed
	Nonce   string `json:"nonce,omitempty"`   // v2.6: for the pairing-key check
	KeyFP   string `json:"keyFP,omitempty"`   // v2.6: fingerprint of this student's pairing key ("" = none)
}

// WriteMsg writes one framed message. Callers must not write to the same
// connection from two goroutines at once.
func WriteMsg(w io.Writer, t byte, p []byte) error {
	var hdr [5]byte
	hdr[0] = t
	binary.BigEndian.PutUint32(hdr[1:], uint32(len(p)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	if len(p) > 0 {
		_, err := w.Write(p)
		return err
	}
	return nil
}

func ReadMsg(r *bufio.Reader) (byte, []byte, error) {
	var hdr [5]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(hdr[1:])
	if n > MaxPayload {
		return 0, nil, errors.New("message too large")
	}
	p := make([]byte, n)
	if _, err := io.ReadFull(r, p); err != nil {
		return 0, nil, err
	}
	return hdr[0], p, nil
}

func EncodeCursor(x, y, w, h int, visible bool) []byte {
	b := make([]byte, 17)
	binary.BigEndian.PutUint32(b[0:], uint32(int32(x)))
	binary.BigEndian.PutUint32(b[4:], uint32(int32(y)))
	binary.BigEndian.PutUint32(b[8:], uint32(int32(w)))
	binary.BigEndian.PutUint32(b[12:], uint32(int32(h)))
	if visible {
		b[16] = 1
	}
	return b
}

func DecodeCursor(b []byte) (x, y, w, h int, visible bool, ok bool) {
	if len(b) < 17 {
		return
	}
	x = int(int32(binary.BigEndian.Uint32(b[0:])))
	y = int(int32(binary.BigEndian.Uint32(b[4:])))
	w = int(int32(binary.BigEndian.Uint32(b[8:])))
	h = int(int32(binary.BigEndian.Uint32(b[12:])))
	return x, y, w, h, b[16] == 1, true
}

func EncodeFile(name string, data []byte) []byte {
	nb := []byte(name)
	if len(nb) > 60000 {
		nb = nb[:60000]
	}
	out := make([]byte, 2+len(nb)+len(data))
	binary.BigEndian.PutUint16(out, uint16(len(nb)))
	copy(out[2:], nb)
	copy(out[2+len(nb):], data)
	return out
}

func DecodeFile(p []byte) (string, []byte, error) {
	if len(p) < 2 {
		return "", nil, errors.New("bad file message")
	}
	n := int(binary.BigEndian.Uint16(p))
	if len(p) < 2+n {
		return "", nil, errors.New("bad file message")
	}
	return string(p[2 : 2+n]), p[2+n:], nil
}

// ---- discovery ----

func HelloPacket(channel int) []byte {
	return []byte(fmt.Sprintf("%s HELLO %d", Magic, channel))
}

func TeacherPacket(channel, port int) []byte {
	return []byte(fmt.Sprintf("%s TEACHER %d %d", Magic, channel, port))
}

// ParsePacket returns kind ("HELLO"/"TEACHER"), channel and (for TEACHER) port.
func ParsePacket(b []byte) (kind string, channel, port int, ok bool) {
	f := strings.Fields(string(b))
	if len(f) < 3 || f[0] != Magic {
		return "", 0, 0, false
	}
	ch, err := strconv.Atoi(f[2])
	if err != nil {
		return "", 0, 0, false
	}
	switch f[1] {
	case "HELLO":
		return "HELLO", ch, 0, true
	case "TEACHER":
		if len(f) < 4 {
			return "", 0, 0, false
		}
		p, err := strconv.Atoi(f[3])
		if err != nil {
			return "", 0, 0, false
		}
		return "TEACHER", ch, p, true
	}
	return "", 0, 0, false
}

// ---- teacher mouse over UDP ----
// The student registers its UDP socket with the teacher every 2 s; the
// teacher answers with tiny mouse packets. Mouse updates then never wait
// behind big picture data on the TCP connection.

func CursorRegisterPacket(channel int, sid string) []byte {
	return []byte(fmt.Sprintf("%s CURSOR %d %s", Magic, channel, sid))
}

func ParseCursorRegister(b []byte) (channel int, sid string, ok bool) {
	f := strings.Fields(string(b))
	if len(f) != 4 || f[0] != Magic || f[1] != "CURSOR" {
		return 0, "", false
	}
	ch, err := strconv.Atoi(f[2])
	if err != nil {
		return 0, "", false
	}
	return ch, f[3], true
}

var cursorMagic = []byte("CL1M")

func CursorDatagram(seq uint32, cursor []byte) []byte {
	b := make([]byte, 0, 8+len(cursor))
	b = append(b, cursorMagic...)
	b = binary.BigEndian.AppendUint32(b, seq)
	return append(b, cursor...)
}

func ParseCursorDatagram(b []byte) (seq uint32, cursor []byte, ok bool) {
	if len(b) < 8+17 || !bytes.Equal(b[:4], cursorMagic) {
		return 0, nil, false
	}
	return binary.BigEndian.Uint32(b[4:]), b[8:], true
}

// BroadcastAddrs lists the limited broadcast address plus every local
// subnet's directed broadcast address, so discovery works on PCs with
// several network adapters.
func BroadcastAddrs(port int) []*net.UDPAddr {
	seen := map[string]bool{}
	var out []*net.UDPAddr
	add := func(ip net.IP) {
		k := ip.String()
		if !seen[k] {
			seen[k] = true
			out = append(out, &net.UDPAddr{IP: ip, Port: port})
		}
	}
	add(net.IPv4bcast)
	ifs, _ := net.Interfaces()
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := ipn.IP.To4()
			if ip4 == nil || len(ipn.Mask) != 4 {
				continue
			}
			b := make(net.IP, 4)
			for i := 0; i < 4; i++ {
				b[i] = ip4[i] | ^ipn.Mask[i]
			}
			add(b)
		}
	}
	return out
}

// LoadChannel decides which classroom (channel) this program belongs to:
//  1. channel.txt next to the exe, if present;
//  2. otherwise a number after 教室 / 頻道 in the exe's file name,
//     e.g. "ClassLite學生端-教室3.exe" -> 3;
//  3. otherwise 1.
func LoadChannel() int {
	if n, ok := ChannelOverride(); ok {
		return n
	}
	return 1
}

// ChannelOverride reports a channel fixed by channel.txt next to the exe
// or by the exe's file name; ok=false when neither says anything.
func ChannelOverride() (int, bool) {
	exe, err := os.Executable()
	if err != nil {
		return 0, false
	}
	if b, err := os.ReadFile(filepath.Join(filepath.Dir(exe), "channel.txt")); err == nil {
		b = bytes.TrimPrefix(b, []byte{0xEF, 0xBB, 0xBF})
		if n, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && n >= 1 && n <= 999 {
			return n, true
		}
	}
	if n := ChannelFromName(filepath.Base(exe)); n > 0 {
		return n, true
	}
	return 0, false
}

var channelRe = regexp.MustCompile(`(?i)(教室|頻道|教室|频道|room|ch)\s*[-_ ]?\s*(\d{1,3})`)

// ChannelFromName finds "教室3" / "頻道 3" / "room3" in a file name; 0 if none.
func ChannelFromName(name string) int {
	m := channelRe.FindStringSubmatch(name)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[2])
	if n < 1 || n > 999 {
		return 0
	}
	return n
}

// ---- images ----

// Shot is a captured screen in BGRA, top-down rows, stride = W*4.
type Shot struct {
	W, H int
	Pix  []byte
}

// Scaled returns an RGBA copy no wider than maxW (aspect kept), using box
// averaging so text stays readable when shrinking.
func (s *Shot) Scaled(maxW int) *image.RGBA {
	dw, dh := s.W, s.H
	if dw > maxW {
		dh = s.H * maxW / s.W
		dw = maxW
	}
	if dh < 1 {
		dh = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	if dw == s.W && dh == s.H {
		for i := 0; i+3 < len(s.Pix) && i+3 < len(dst.Pix); i += 4 {
			dst.Pix[i] = s.Pix[i+2]
			dst.Pix[i+1] = s.Pix[i+1]
			dst.Pix[i+2] = s.Pix[i]
			dst.Pix[i+3] = 255
		}
		return dst
	}
	stride := s.W * 4
	parallelRows(dh, func(y0, y1 int) {
		s.scaleRows(dst, dw, dh, stride, y0, y1)
	})
	return dst
}

// parallelRows splits rows [0,h) over the CPU cores.
func parallelRows(h int, f func(y0, y1 int)) {
	n := runtime.NumCPU()
	if n > 8 {
		n = 8
	}
	if n < 2 || h < 64 {
		f(0, h)
		return
	}
	var wg sync.WaitGroup
	step := (h + n - 1) / n
	for y := 0; y < h; y += step {
		wg.Add(1)
		go func(y0, y1 int) {
			defer wg.Done()
			f(y0, y1)
		}(y, min(y+step, h))
	}
	wg.Wait()
}

func (s *Shot) scaleRows(dst *image.RGBA, dw, dh, stride, yStart, yEnd int) {
	for y := yStart; y < yEnd; y++ {
		sy0 := y * s.H / dh
		sy1 := (y + 1) * s.H / dh
		if sy1 <= sy0 {
			sy1 = sy0 + 1
		}
		for x := 0; x < dw; x++ {
			sx0 := x * s.W / dw
			sx1 := (x + 1) * s.W / dw
			if sx1 <= sx0 {
				sx1 = sx0 + 1
			}
			var r, g, b, n uint32
			for sy := sy0; sy < sy1; sy++ {
				row := sy * stride
				for sx := sx0; sx < sx1; sx++ {
					o := row + sx*4
					b += uint32(s.Pix[o])
					g += uint32(s.Pix[o+1])
					r += uint32(s.Pix[o+2])
					n++
				}
			}
			d := dst.PixOffset(x, y)
			dst.Pix[d] = uint8(r / n)
			dst.Pix[d+1] = uint8(g / n)
			dst.Pix[d+2] = uint8(b / n)
			dst.Pix[d+3] = 255
		}
	}
}

func EncodeJPEG(img image.Image, quality int) []byte {
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality})
	return buf.Bytes()
}

// CaptureJPEG grabs the screen and returns a JPEG no wider than maxW.
func CaptureJPEG(maxW, quality int, withCursor bool) ([]byte, error) {
	s, err := CaptureScreen(withCursor)
	if err != nil {
		return nil, err
	}
	return EncodeJPEG(s.Scaled(maxW), quality), nil
}

// InputEvent is one mouse or keyboard event for remote control (v2.8).
// T: "m" move, "d"/"u" button down/up (B: 0 left, 1 middle, 2 right),
// "w" wheel (D: +120 = one notch away from the user), "k" key (C: the
// browser's KeyboardEvent.code, Down: pressed or released).
// X, Y: 0..1 across the student's primary screen.
type InputEvent struct {
	T    string  `json:"t"`
	X    float64 `json:"x,omitempty"`
	Y    float64 `json:"y,omitempty"`
	B    int     `json:"b,omitempty"`
	D    int     `json:"d,omitempty"`
	C    string  `json:"c,omitempty"`
	Down bool    `json:"down,omitempty"`
}
