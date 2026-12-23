// ClassLite 電腦教室 v2.6.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

package main

import (
	"fmt"
	"log"
	"net"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"classlite/common"
)

// ---- 💬 message ----

func (s *server) notice(ids []int, text string) (int, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return 0, fmt.Errorf("請輸入訊息")
	}
	if utf8.RuneCountInString(text) > 500 {
		return 0, fmt.Errorf("訊息太長（最多 500 字）")
	}
	n := s.sendJSON(ids, common.MsgNotice, common.Notice{Text: text})
	log.Printf("訊息 → %d 台：%s", n, text)
	return n, nil
}

// ---- 🌑 black-screen text ----

func (s *server) setLockText(text string) {
	text = strings.TrimSpace(text)
	if utf8.RuneCountInString(text) > 60 {
		text = string([]rune(text)[:60])
	}
	s.mu.Lock()
	s.opts.LockText = text
	saveOptions(s.channel, s.opts)
	var locked []*client
	for _, c := range s.clients {
		if c.locked {
			locked = append(locked, c)
		}
	}
	s.mu.Unlock()
	for _, c := range locked { // update screens that are black right now
		c.sendCtrl(common.MsgLock, []byte(text))
	}
}

// ---- ⏱ countdown ----

type countdown struct {
	mu    sync.Mutex
	end   time.Time
	label string
	all   bool
	count int
}

func (s *server) startCountdown(ids []int, seconds int, label string) (int, error) {
	if seconds < 0 || seconds > 24*3600 {
		return 0, fmt.Errorf("時間不正確")
	}
	label = strings.TrimSpace(label)
	if utf8.RuneCountInString(label) > 30 {
		label = string([]rune(label)[:30])
	}
	n := s.sendJSON(ids, common.MsgCountdown, common.Countdown{Seconds: seconds, Label: label})
	s.cd.mu.Lock()
	if seconds > 0 {
		s.cd.end, s.cd.label, s.cd.all, s.cd.count = time.Now().Add(time.Duration(seconds)*time.Second), label, len(ids) == 0, n
	} else {
		s.cd.end = time.Time{}
	}
	s.cd.mu.Unlock()
	log.Printf("倒數 %d 秒「%s」→ %d 台", seconds, label, n)
	return n, nil
}

// countdownFor late joiners (whole-class countdown only).
func (s *server) countdownLeft() (int, string, bool) {
	s.cd.mu.Lock()
	defer s.cd.mu.Unlock()
	left := int(time.Until(s.cd.end).Seconds())
	if left <= 0 {
		return 0, "", false
	}
	return left, s.cd.label, s.cd.all
}

// countdownState is for the panel. After time is up the students show
// "時間到！" for 15 s; it stays here meanwhile so the teacher can close it.
func (s *server) countdownState() map[string]any {
	s.cd.mu.Lock()
	defer s.cd.mu.Unlock()
	if s.cd.end.IsZero() || time.Since(s.cd.end) > 15*time.Second {
		return nil
	}
	left := int(time.Until(s.cd.end).Seconds() + 0.999)
	if left < 0 {
		left = 0
	}
	return map[string]any{"left": left, "label": s.cd.label, "all": s.cd.all, "count": s.cd.count}
}

// ---- ⚡ remote wake-up (Wake-on-LAN) ----

func magicPacket(mac net.HardwareAddr) []byte {
	p := make([]byte, 0, 102)
	for i := 0; i < 6; i++ {
		p = append(p, 0xFF)
	}
	for i := 0; i < 16; i++ {
		p = append(p, mac...)
	}
	return p
}

type wakeResult struct {
	Sent  []string `json:"sent"`
	NoMAC []string `json:"noMac"`
	On    int      `json:"alreadyOn"`
}

// wake sends wake-up packets to the given seats (by computer name), or to
// every seat that is not connected when hosts is empty.
func (s *server) wake(hosts []string) (*wakeResult, error) {
	want := map[string]bool{}
	for _, h := range hosts {
		want[strings.ToLower(h)] = true
	}
	online := map[string]bool{}
	for _, c := range s.snapshot() {
		online[strings.ToLower(c.name)] = true
	}
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{})
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	res := &wakeResult{Sent: []string{}, NoMAC: []string{}}
	var packets [][]byte
	for _, seat := range s.layout.all() {
		k := strings.ToLower(seat.Host)
		if len(want) > 0 && !want[k] {
			continue
		}
		name := seat.Name
		if name == "" {
			name = seat.Host
		}
		if online[k] {
			res.On++
			continue
		}
		mac, err := net.ParseMAC(seat.MAC)
		if err != nil || len(mac) != 6 {
			res.NoMAC = append(res.NoMAC, name)
			continue
		}
		packets = append(packets, magicPacket(mac))
		res.Sent = append(res.Sent, name)
	}
	dsts := append(common.BroadcastAddrs(9), common.BroadcastAddrs(7)...)
	for round := 0; round < 3; round++ { // packets can get lost; send a few times
		for _, p := range packets {
			for _, d := range dsts {
				conn.WriteToUDP(p, d)
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	log.Printf("遠端開機：送出 %d 台，沒有網卡資料 %d 台", len(res.Sent), len(res.NoMAC))
	return res, nil
}

// ---- 🛡 guard notices ----

type guardEvent struct {
	Name string    `json:"name"`
	At   time.Time `json:"at"`
}

func (s *server) noteGuarded(name string) {
	s.guardMu.Lock()
	defer s.guardMu.Unlock()
	s.guardEv = append(s.guardEv, guardEvent{name, time.Now()})
	if len(s.guardEv) > 30 {
		s.guardEv = s.guardEv[len(s.guardEv)-30:]
	}
	log.Printf("%s 的學生端被關閉過，已自動重新啟動", name)
}

func (s *server) guardEvents() []guardEvent {
	s.guardMu.Lock()
	defer s.guardMu.Unlock()
	return append([]guardEvent{}, s.guardEv...)
}

func (s *server) clearGuardEvents() {
	s.guardMu.Lock()
	s.guardEv = nil
	s.guardMu.Unlock()
}
