// ClassLite 電腦教室 v2.8.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

// 老師端：回應學生的尋找、管理連線、廣播畫面，控制面板在瀏覽器。
package main

import (
	"bufio"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"classlite/common"
)

const (
	bcastQuality   = 70
	bcastInterval  = 100 * time.Millisecond // TCP picture: up to 10 frames per second
	tileInterval   = 40 * time.Millisecond  // v2.5 tile picture: up to 25 frames per second
	tileQuality    = 75
	mcastBudget    = 5_000_000            // multicast (optional): at most ~40 Mbit/s on average
	cursorInterval = 8 * time.Millisecond // mouse up to ~125 times per second
)

type client struct {
	id      int
	ver     string // student program version ("" = older than 2.2)
	guarded bool   // the guard had to restart it (a student closed it)
	scrW    int    // student's screen size
	scrH    int
	sid     string
	name    string
	user    string
	ip      string
	conn    net.Conn

	ctrl     chan outMsg
	frameMu  sync.Mutex
	frame    []byte
	frameSig chan struct{}

	cursorMu  sync.Mutex
	cursor    []byte
	cursorSig chan struct{}

	thumbMu  sync.Mutex
	thumb    []byte
	thumbVer int64

	paired      bool                        // v2.6: this student checks the pairing key
	controlling atomic.Bool                 // v2.8: the teacher is remote-controlling this student
	ctrlNote    atomic.Value                // v2.8.1: string, why the student cannot play the teacher's input ("" = fine)
	mcast       atomic.Bool                 // v2.5+: gets the broadcast picture by multicast
	tileReset   atomic.Bool                 // start its tile picture over (writer resets tiles)
	tiles       common.TileState            // owned by the writer goroutine
	udpAddr     atomic.Pointer[net.UDPAddr] // where to send mouse packets
	udpSeen     atomic.Int64                // unix ms of last registration

	focusUntil atomic.Int64 // unix ms
	focusSent  atomic.Bool

	// guarded by server.mu
	watching bool // receiving the broadcast
	locked   bool // black screen
}

type outMsg struct {
	t byte
	p []byte
}

type server struct {
	channel  int
	udp      *net.UDPConn
	layout   *layout
	hw       *homework
	net      common.NetCmd // current internet limit for this channel
	apps     appScan
	opens    openRound
	cd       countdown
	guardMu  sync.Mutex
	guardEv  []guardEvent // students who closed the student program
	snap     snapRound
	cmd      sync.Mutex // keeps teacher commands in order
	mu       sync.Mutex
	clients  map[int]*client
	nextID   int
	bcast    bool
	bcastW   bool // window mode: students can resize and keep using their PC
	bcastAll bool // whole class: students who connect later join in
	bcastSrc int  // 0 = teacher's screen; else the student shown as a demo
	lockAll  bool // whole class black screen: late joiners too
	opts     options
	bcastOn  chan struct{}
	board    *common.TileBoard // the broadcast picture as tiles (v2.5)

	capErr        atomic.Value // string: why the teacher screen cannot be captured ("" = fine)
	bcastWin      uintptr      // v2.7: broadcast only this window (0 = whole screen)
	bcastWinTitle string
	winNote       string               // e.g. "the window was closed", for the panel
	pairPriv      ed25519.PrivateKey   // v2.6 pairing key (nil = not used)
	rejected      map[string]rejection // students turned away because of the pairing key
	dupNames      map[string]time.Time // computer names used by more than one PC
}

func main() {
	common.MakeDPIAware()
	webURL := fmt.Sprintf("http://127.0.0.1:%d/", common.WebPort)

	restarted := len(os.Args) > 1 && os.Args[1] == "--restarted"
	oldPanel := 0 // the panel window the previous copy opened (channel switch)
	if restarted && len(os.Args) > 2 {
		fmt.Sscanf(os.Args[2], "--panel-pid=%d", &oldPanel)
	}
	if restarted {
		// Switching channel: the previous copy is on its way out.
		for i := 0; i < 60; i++ {
			c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", common.WebPort), 300*time.Millisecond)
			if err != nil {
				break
			}
			c.Close()
			time.Sleep(250 * time.Millisecond)
		}
		time.Sleep(300 * time.Millisecond)
	} else if c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", common.WebPort), 500*time.Millisecond); err == nil {
		c.Close()
		if runningVersion(webURL) == common.Version {
			openPanel(webURL) // another window on the running copy
			return
		}
		if !replaceOld(webURL) {
			common.MessageBox("ClassLite 老師端", "背景還有舊版的老師端在執行，無法自動關閉。\n請重新開機後再開啟老師端。", common.MB_OK|common.MB_ICONERROR)
			return
		}
	}
	setupLog()
	restoreIfEmpty() // settings wiped (restore card, new account)? take the latest backup
	go backupLoop()
	fwOK := ensureFirewall()

	// Channel: the one picked in the panel last time; else from the file
	// name / channel.txt (older per-classroom copies); else 1.
	conf := loadConf()
	ch := conf.Channel
	if ch < 1 || ch > 999 {
		ch = common.LoadChannel()
	}
	opts := loadOptions(ch)
	s := &server{channel: ch, layout: loadLayout(ch), opts: opts, hw: newHomework(ch, opts.HomeworkDir), clients: map[int]*client{}, bcastOn: make(chan struct{}, 1),
		board: &common.TileBoard{Quality: tileQuality}, pairPriv: common.PrivFromText(conf.PairKey), rejected: map[string]rejection{}, dupNames: map[string]time.Time{}}

	udp, err := net.ListenUDP("udp4", &net.UDPAddr{Port: common.DiscoveryPort})
	if err != nil {
		common.MessageBox("ClassLite 老師端", "無法啟動（UDP 47800 被占用）。\n是不是已經開了另一個老師端？\n\n"+err.Error(), common.MB_OK|common.MB_ICONERROR)
		return
	}
	ln, err := net.Listen("tcp4", fmt.Sprintf(":%d", common.TCPPort))
	if err != nil {
		common.MessageBox("ClassLite 老師端", "無法啟動（TCP 47801 被占用）。\n\n"+err.Error(), common.MB_OK|common.MB_ICONERROR)
		return
	}
	web, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", common.WebPort))
	if err != nil {
		common.MessageBox("ClassLite 老師端", "無法開啟控制面板。\n\n"+err.Error(), common.MB_OK|common.MB_ICONERROR)
		return
	}

	s.udp = udp
	go s.answerDiscovery(udp)
	go s.acceptLoop(ln)
	go s.broadcastLoop()
	go s.focusLoop()
	log.Printf("老師端啟動，頻道 %d", s.channel)
	if restarted {
		keepWatching(oldPanel, webURL, s.quit)
	} else {
		go watchPanel(openPanel(webURL), webURL, s.quit)
	}
	http.Serve(web, s.routes(&fwOK))
}

// switchChannel saves the new channel and restarts the teacher program on
// it. Students of the old channel are released and stop seeing this PC.
func (s *server) switchChannel(ch int) {
	c := loadConf()
	c.Channel = ch
	saveConf(c)
	log.Printf("切換到頻道 %d，重新啟動老師端", ch)
	s.release(nil)
	time.Sleep(400 * time.Millisecond) // let the release messages go out
	exe, err := os.Executable()
	if err == nil {
		cmd := exec.Command(exe, "--restarted", fmt.Sprintf("--panel-pid=%d", panelPID.Load()))
		if err := cmd.Start(); err != nil {
			log.Printf("無法重新啟動: %v", err)
		}
	}
	time.Sleep(200 * time.Millisecond)
	os.Exit(0)
}

// The panel window (Edge app window), see appwindow_windows.go.
var (
	panelPID atomic.Int64
	quitting atomic.Bool
)

type rejection struct {
	Why  string
	When time.Time
}

func (s *server) noteRejected(name, why string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok := s.rejected[name]; !ok || old.Why != why {
		log.Printf("拒絕學生 %s：%s", name, why)
	}
	s.rejected[name] = rejection{why, time.Now()}
}

// pairState is for the panel.
func (s *server) pairState() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := map[string]any{"on": s.pairPriv != nil}
	if s.pairPriv != nil {
		st["fp"] = common.Fingerprint(s.pairPriv.Public().(ed25519.PublicKey))
	}
	rej := []map[string]string{}
	for n, r := range s.rejected {
		if time.Since(r.When) > 2*time.Minute { // it stopped trying
			delete(s.rejected, n)
			continue
		}
		rej = append(rej, map[string]string{"name": n, "why": r.Why})
	}
	sort.Slice(rej, func(i, j int) bool { return rej[i]["name"] < rej[j]["name"] })
	st["rejected"] = rej
	unpaired := 0
	if s.pairPriv != nil {
		for _, c := range s.clients {
			if !c.paired {
				unpaired++
			}
		}
	}
	st["unpaired"] = unpaired
	return st
}

var errPaused = errors.New("paused")

// captureForBroadcast grabs the whole screen, or only the window the
// teacher chose (v2.7). A closed window falls back to the whole screen; a
// minimized one pauses the picture until it is opened again.
func (s *server) captureForBroadcast() (*common.Shot, error) {
	s.mu.Lock()
	h, title := s.bcastWin, s.bcastWinTitle
	s.mu.Unlock()
	if h == 0 {
		return common.CaptureScreen(false)
	}
	shot, err := common.CaptureWindow(h)
	switch {
	case errors.Is(err, common.ErrWindowGone):
		s.mu.Lock()
		if s.bcastWin == h {
			s.bcastWin, s.bcastWinTitle = 0, ""
			s.winNote = "「" + title + "」已經關閉，已改回廣播整個螢幕。"
		}
		s.mu.Unlock()
		log.Printf("[廣播] 視窗「%s」已關閉，改回整個螢幕", title)
		return common.CaptureScreen(false)
	case errors.Is(err, common.ErrWindowMinimized):
		s.mu.Lock()
		s.winNote = "「" + title + "」縮到最小了，學生畫面先停在最後一張；把視窗打開就會繼續。"
		s.mu.Unlock()
		return nil, errPaused
	}
	s.mu.Lock()
	if s.bcastWin == h {
		s.winNote = ""
	}
	s.mu.Unlock()
	return shot, err
}

// quit ends the teacher program: students are released first.
func (s *server) quit() {
	quitting.Store(true)
	s.setNet(common.NetOff, nil)
	s.release(nil)
	time.Sleep(1500 * time.Millisecond)
	os.Exit(0)
}

func runningVersion(webURL string) string {
	cl := &http.Client{Timeout: 2 * time.Second}
	r, err := cl.Get(webURL + "api/version")
	if err != nil {
		return ""
	}
	defer r.Body.Close()
	var v struct {
		Version string `json:"version"`
	}
	if r.StatusCode != 200 || json.NewDecoder(r.Body).Decode(&v) != nil {
		return "" // versions before 1.6 have no /api/version
	}
	return v.Version
}

// replaceOld asks the old teacher program to quit (students are released
// from broadcast / black screen) and waits until its ports are free.
func replaceOld(webURL string) bool {
	cl := &http.Client{Timeout: 3 * time.Second}
	if r, err := cl.Post(webURL+"api/quit", "application/json", nil); err == nil {
		r.Body.Close()
	}
	for i := 0; i < 40; i++ {
		time.Sleep(250 * time.Millisecond)
		c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", common.WebPort), 300*time.Millisecond)
		if err != nil {
			time.Sleep(500 * time.Millisecond) // let the UDP/TCP ports go too
			return true
		}
		c.Close()
	}
	return false
}

func setupLog() { common.SetupLog("teacher") }

func (s *server) answerDiscovery(udp *net.UDPConn) {
	buf := make([]byte, 256)
	reply := common.TeacherPacket(s.channel, common.TCPPort)
	for {
		n, from, err := udp.ReadFromUDP(buf)
		if err != nil {
			time.Sleep(100 * time.Millisecond)
			continue
		}
		if ch, sid, ok := common.ParseCursorRegister(buf[:n]); ok {
			if ch == s.channel {
				s.registerCursor(sid, from)
			}
			continue
		}
		kind, ch, _, ok := common.ParsePacket(buf[:n])
		if ok && kind == "HELLO" && ch == s.channel {
			udp.WriteToUDP(reply, from)
		}
	}
}

func (s *server) acceptLoop(ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			time.Sleep(100 * time.Millisecond)
			continue
		}
		go s.handle(c)
	}
}

func (s *server) handle(c net.Conn) {
	defer c.Close()
	if tc, ok := c.(*net.TCPConn); ok {
		tc.SetKeepAlive(true)
		tc.SetKeepAlivePeriod(10 * time.Second)
		tc.SetNoDelay(true)
	}
	r := bufio.NewReaderSize(c, 64<<10)
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	t, p, err := common.ReadMsg(r)
	if err != nil || t != common.MsgHello {
		return
	}
	var h common.Hello
	if json.Unmarshal(p, &h) != nil || h.Channel != s.channel {
		return
	}
	if h.Name == "" {
		return
	}
	// Pairing key: a student with a key only talks to the teacher that can
	// sign its nonce; prove it first, before anything else is sent.
	s.mu.Lock()
	priv := s.pairPriv
	s.mu.Unlock()
	myFP := ""
	if priv != nil {
		myFP = common.Fingerprint(priv.Public().(ed25519.PublicKey))
	}
	if h.KeyFP != "" && h.KeyFP != myFP {
		why := "學生端有配對金鑰，但老師端沒有啟用"
		if myFP != "" {
			why = "配對金鑰不符（學生端 " + h.KeyFP + "，老師端 " + myFP + "）"
		}
		s.noteRejected(h.Name, why)
		return
	}
	if priv != nil && h.Nonce != "" {
		c.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if common.WriteMsg(c, common.MsgAuth, ed25519.Sign(priv, common.AuthMessage(s.channel, h.Nonce))) != nil {
			return
		}
		c.SetWriteDeadline(time.Time{})
	}
	s.mu.Lock()
	delete(s.rejected, h.Name)
	s.mu.Unlock()
	s.layout.ensure(h.Name)
	s.layout.setMAC(h.Name, h.MAC)
	ip, _, _ := net.SplitHostPort(c.RemoteAddr().String())
	cl := &client{paired: h.KeyFP != "", guarded: h.Guarded, ver: h.Version, sid: h.ID, scrW: h.ScreenW, scrH: h.ScreenH, name: h.Name, user: h.User, ip: ip, conn: c,
		ctrl: make(chan outMsg, 64), frameSig: make(chan struct{}, 1), cursorSig: make(chan struct{}, 1)}

	s.mu.Lock()
	// Same student program reconnecting? Drop its stale connection.
	for _, old := range s.clients {
		if cl.sid != "" && old.sid == cl.sid {
			old.conn.Close()
		}
	}
	// Two PCs with the same computer name (cloned disks are common in
	// classrooms): the panel shows one card per name, so the second PC
	// would look as if it never connected. Give it its own name.
	for _, old := range s.clients {
		if old.sid != cl.sid && strings.EqualFold(old.name, cl.name) {
			orig := cl.name
			suffix := ip
			if i := strings.LastIndex(ip, "."); i >= 0 {
				suffix = ip[i:]
			}
			cl.name = orig + " (" + suffix + ")"
			s.dupNames[strings.ToLower(orig)] = time.Now()
			log.Printf("電腦名稱重複：%s（%s 和 %s），這台改顯示為 %s", orig, old.ip, ip, cl.name)
			break
		}
	}
	s.nextID++
	cl.id = s.nextID
	s.clients[cl.id] = cl
	// Bring a late-joiner into the current state.
	if s.net.Mode != "" && s.net.Mode != common.NetOff {
		nb, _ := json.Marshal(s.net)
		cl.ctrl <- outMsg{common.MsgNet, nb}
	}
	if s.bcast && s.bcastAll {
		cl.watching = true
		cl.ctrl <- outMsg{common.MsgBcastStart, s.bcastPayloadLocked()}
	} else if s.lockAll {
		cl.locked = true
		cl.ctrl <- outMsg{common.MsgLock, []byte(s.opts.LockText)}
	}
	if left, label, all := s.countdownLeft(); all && left > 0 {
		cb, _ := json.Marshal(common.Countdown{Seconds: left, Label: label})
		cl.ctrl <- outMsg{common.MsgCountdown, cb}
	}
	s.mu.Unlock()
	log.Printf("學生連線 %s (%s) %s", cl.name, cl.user, ip)
	if cl.guarded {
		s.noteGuarded(s.displayName(cl))
	}

	done := make(chan struct{})
	go s.writer(cl, done)
	defer func() {
		close(done)
		s.mu.Lock()
		if s.clients[cl.id] == cl {
			delete(s.clients, cl.id)
		}
		demoGone := s.bcast && s.bcastSrc == cl.id
		s.mu.Unlock()
		if demoGone {
			go s.setBroadcast(false, false, nil, 0, false)
		}
		log.Printf("學生離線 %s", cl.name)
	}()

	for {
		c.SetReadDeadline(time.Now().Add(3 * time.Minute)) // a hand-in can be big; dead links are caught by keepalive
		t, p, err := common.ReadMsg(r)
		if err != nil {
			return
		}
		if t == common.MsgStreamFrame {
			s.relayDemo(cl, p)
			continue
		}
		if t == common.MsgOpenResult {
			s.receiveOpenResult(cl, p)
			continue
		}
		if t == common.MsgCtrlNote {
			cl.ctrlNote.Store(string(p))
			if len(p) > 0 {
				log.Printf("[操控] %s：%s", cl.name, p)
			}
			continue
		}
		if t == common.MsgAppList {
			s.receiveApps(cl, p)
			continue
		}
		if t == common.MsgSnapData {
			go s.receiveSnapshot(cl, p)
			continue
		}
		if t == common.MsgHomework {
			go s.receiveHomework(cl, p)
			continue
		}
		if t == common.MsgMcastState {
			ok := len(p) > 0 && p[0] == 1
			if cl.mcast.Swap(ok) != ok {
				log.Printf("%s 群播接收：%v", cl.name, ok)
				if !ok { // back to TCP tiles: send it the whole picture
					cl.tileReset.Store(true)
					cl.poke()
				}
			}
			continue
		}
		if t == common.MsgThumb {
			cl.thumbMu.Lock()
			cl.thumb = p
			cl.thumbVer++
			cl.thumbMu.Unlock()
		}
	}
}

// writer is the only goroutine that writes to a student's connection.
// Broadcast frames go through a one-slot mailbox so a slow PC just skips
// frames instead of slowing everyone down.
func (s *server) writer(cl *client, done chan struct{}) {
	ping := time.NewTicker(5 * time.Second)
	defer ping.Stop()
	write := func(t byte, p []byte) bool {
		timeout := 15 * time.Second
		if t == common.MsgFile || len(p) > 1<<20 {
			timeout = 10 * time.Minute
		}
		cl.conn.SetWriteDeadline(time.Now().Add(timeout))
		if err := common.WriteMsg(cl.conn, t, p); err != nil {
			cl.conn.Close()
			return false
		}
		return true
	}
	for {
		select {
		case <-done:
			return
		case m := <-cl.ctrl:
			if !write(m.t, m.p) {
				return
			}
		case <-cl.cursorSig:
			cl.cursorMu.Lock()
			m := cl.cursor
			cl.cursor = nil
			cl.cursorMu.Unlock()
			if m != nil && !write(common.MsgCursor, m) {
				return
			}
		case <-cl.frameSig:
			// Commands first: a picture must never overtake the "start
			// broadcast" that came before it.
			for drained := false; !drained; {
				select {
				case m := <-cl.ctrl:
					if !write(m.t, m.p) {
						return
					}
				default:
					drained = true
				}
			}
			cl.frameMu.Lock()
			f := cl.frame
			cl.frame = nil
			cl.frameMu.Unlock()
			if f != nil && !write(common.MsgBcastFrame, f) {
				return
			}
			if cl.tileReset.Swap(false) {
				cl.tiles = common.TileState{}
			}
			if s.wantsTiles(cl) {
				// Only what this PC is missing; big updates go in pieces so
				// commands and the mouse are not held up behind them.
				if t := s.board.Build(&cl.tiles, 1<<20); t != nil {
					first := len(t) > 4 && t[4]&1 != 0
					if !write(common.MsgBcastTiles, t) {
						log.Printf("[廣播] 送畫面給 %s 失敗，連線中斷", cl.name)
						return
					}
					if first {
						log.Printf("[廣播] 已送出完整畫面給 %s（%d KB）", cl.name, len(t)>>10)
					}
					if s.board.Pending(&cl.tiles) {
						cl.poke()
					}
				}
			}
		case <-ping.C:
			if !write(common.MsgPing, nil) {
				return
			}
		}
	}
}

// sendCtrl queues a command without blocking, so commands keep their
// order. A student whose queue is full is hopelessly stuck: drop it and
// let it reconnect.
func (cl *client) sendCtrl(t byte, p []byte) {
	select {
	case cl.ctrl <- outMsg{t, p}:
	default:
		cl.conn.Close()
	}
}

// poke asks the writer to look for new tiles.
func (cl *client) poke() {
	select {
	case cl.frameSig <- struct{}{}:
	default:
	}
}

func tileCapable(c *client) bool { return !common.VersionLess(c.ver, "2.5.1") }

// wantsTiles: a v2.5 student watching the teacher's screen over TCP.
func (s *server) wantsTiles(c *client) bool {
	if !tileCapable(c) {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.bcast || s.bcastSrc != 0 || !c.watching {
		return false
	}
	return !(s.opts.Mcast && c.mcast.Load())
}

func (cl *client) offerFrame(f []byte) {
	cl.frameMu.Lock()
	cl.frame = f
	cl.frameMu.Unlock()
	select {
	case cl.frameSig <- struct{}{}:
	default:
	}
}

// offerCursor keeps only the newest mouse position (never queues up).
func (cl *client) offerCursor(m []byte) {
	cl.cursorMu.Lock()
	cl.cursor = m
	cl.cursorMu.Unlock()
	select {
	case cl.cursorSig <- struct{}{}:
	default:
	}
}

func (s *server) snapshot() []*client {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*client, 0, len(s.clients))
	for _, c := range s.clients {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].name), strings.ToLower(out[j].name)
		if a != b {
			return naturalLess(a, b)
		}
		return out[i].id < out[j].id
	})
	return out
}

func (s *server) toAll(t byte, p []byte) {
	for _, c := range s.snapshot() {
		c.sendCtrl(t, p)
	}
}

// bcastPayloadLocked: [window mode, fill screen]. Caller holds s.mu.
func (s *server) bcastPayloadLocked() []byte {
	b := []byte{0, 0, 0}
	if s.opts.Mcast && s.bcastSrc == 0 {
		b[2] = 1 // v2.5 students: also listen for multicast
	}
	if s.bcastW {
		b[0] = 1
	}
	if s.opts.Fit == "stretch" {
		b[1] = 1
	}
	return b
}

// targetWidth picks how wide the broadcast picture is sent.
// "auto": as wide as the widest student screen (never wider than the
// teacher's), so it is sharp without wasting network.
func (s *server) targetWidth(teacherW int) int {
	s.mu.Lock()
	q := s.opts.Quality
	maxStu := 0
	for _, c := range s.clients {
		if c.scrW > maxStu {
			maxStu = c.scrW
		}
	}
	s.mu.Unlock()
	w := 1600
	switch q {
	case "1280":
		w = 1280
	case "1600":
		w = 1600
	case "full":
		w = teacherW
	default: // auto
		if maxStu > 0 {
			w = maxStu
		}
	}
	if w > teacherW {
		w = teacherW
	}
	if w < 640 {
		w = 640
	}
	return w
}

// setOptions changes picture quality / fit; applies immediately.
// setNet limits (or frees) the internet on every student PC.
func (s *server) setNet(mode string, sites []string) error {
	switch mode {
	case common.NetOff, common.NetBlock, common.NetAllow, common.NetDeny:
	default:
		return fmt.Errorf("不明的模式")
	}
	sites = common.NormalizeSites(sites)
	if mode == common.NetAllow && len(sites) == 0 {
		return fmt.Errorf("請至少輸入一個允許的網站")
	}
	if mode == common.NetDeny && len(sites) == 0 {
		return fmt.Errorf("請至少輸入一個要禁止的網站")
	}
	s.cmd.Lock()
	defer s.cmd.Unlock()
	cmd := common.NetCmd{Mode: mode}
	if mode == common.NetAllow || mode == common.NetDeny {
		cmd.Sites = sites
	}
	s.mu.Lock()
	s.net = cmd
	switch mode { // remember the lists for next time
	case common.NetAllow:
		s.opts.AllowSites = sites
	case common.NetDeny:
		s.opts.DenySites = sites
	}
	saveOptions(s.channel, s.opts)
	s.mu.Unlock()
	b, _ := json.Marshal(cmd)
	s.toAll(common.MsgNet, b)
	log.Printf("網路管制：%s %v", mode, cmd.Sites)
	return nil
}

func (s *server) setOptions(o options) {
	s.cmd.Lock()
	defer s.cmd.Unlock()
	s.mu.Lock()
	s.opts.Quality, s.opts.Fit, s.opts.Mcast = o.Quality, o.Fit, o.Mcast // homework folder is set separately
	s.opts = s.opts.normalized()
	saveOptions(s.channel, s.opts)
	on := s.bcast
	payload := s.bcastPayloadLocked()
	w := s.watchersLocked()
	s.mu.Unlock()
	if on {
		for _, c := range w {
			c.mcast.Store(false)
			c.tileReset.Store(true)
			c.sendCtrl(common.MsgBcastStart, payload)
			c.poke()
		}
	}
}

// resolveLocked: the given students, or everyone when ids is empty.
func (s *server) resolveLocked(ids []int) []*client {
	var out []*client
	if len(ids) == 0 {
		for _, c := range s.clients {
			out = append(out, c)
		}
		return out
	}
	for _, id := range ids {
		if c := s.clients[id]; c != nil {
			out = append(out, c)
		}
	}
	return out
}

// watchersLocked: students currently receiving the broadcast.
func (s *server) watchersLocked() []*client {
	var out []*client
	for _, c := range s.clients {
		if c.watching && c.id != s.bcastSrc {
			out = append(out, c)
		}
	}
	return out
}

func (s *server) watchers() []*client {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.watchersLocked()
}

// setBroadcast starts or stops a broadcast.
//
//	ids:  who watches (empty = whole class)
//	src:  0 = teacher's screen, else a student's screen (demo)
//	keep: only switch full screen <-> window, same students and source
func (s *server) setBroadcast(on, windowed bool, ids []int, src int, keep bool) {
	s.cmd.Lock()
	defer s.cmd.Unlock()
	s.mu.Lock()
	oldSrc := s.bcastSrc
	if !on {
		var stop []*client
		for _, c := range s.clients {
			if c.watching {
				stop = append(stop, c)
				c.watching = false
			}
		}
		srcC := s.clients[oldSrc]
		s.bcast, s.bcastSrc, s.bcastAll = false, 0, false
		s.mu.Unlock()
		for _, c := range stop {
			c.mcast.Store(false)
			c.sendCtrl(common.MsgBcastStop, nil)
		}
		if srcC != nil {
			srcC.sendCtrl(common.MsgStreamStop, nil)
		}
		return
	}
	wasOn := s.bcast
	var start, stop []*client
	if keep && wasOn {
		start = s.watchersLocked()
		src = oldSrc
	} else {
		want := map[int]bool{}
		for _, c := range s.resolveLocked(ids) {
			if c.id != src {
				want[c.id] = true
			}
		}
		for _, c := range s.clients {
			switch {
			case want[c.id]:
				c.watching, c.locked = true, false
				start = append(start, c)
			case c.watching:
				c.watching = false
				stop = append(stop, c)
			}
		}
		s.bcastAll = len(ids) == 0
		s.lockAll = false
	}
	s.bcast, s.bcastW, s.bcastSrc = true, windowed, src
	if c := s.clients[src]; c != nil && src != 0 {
		c.watching, c.locked = false, false
	}
	payload := s.bcastPayloadLocked()
	oldSrcC, newSrcC := s.clients[oldSrc], s.clients[src]
	s.mu.Unlock()

	for _, c := range stop {
		c.mcast.Store(false)
		c.sendCtrl(common.MsgBcastStop, nil)
	}
	for _, c := range start {
		c.mcast.Store(false) // TCP picture until it reports multicast is fine again
		c.tileReset.Store(true)
		c.sendCtrl(common.MsgBcastStart, payload)
		c.poke() // the whole picture follows right away
	}
	if src != oldSrc {
		if oldSrcC != nil {
			oldSrcC.sendCtrl(common.MsgStreamStop, nil)
		}
		if newSrcC != nil {
			newSrcC.sendCtrl(common.MsgUnlock, nil)
			newSrcC.sendCtrl(common.MsgStreamStart, nil)
		}
	}
	if !wasOn {
		select {
		case s.bcastOn <- struct{}{}:
		default:
		}
	}
}

// setLock turns the black screen on or off for some students (ids) or the
// whole class (empty ids).
func (s *server) setLock(on bool, ids []int) {
	s.cmd.Lock()
	defer s.cmd.Unlock()
	s.mu.Lock()
	var targets []*client
	if on {
		targets = s.resolveLocked(ids)
		for _, c := range targets {
			c.locked, c.watching = true, false
		}
		if len(ids) == 0 {
			s.lockAll = true
			s.bcastAll = false
		}
		// nobody left watching: the broadcast is over
		if s.bcast && len(s.watchersLocked()) == 0 && !s.bcastAll {
			if srcC := s.clients[s.bcastSrc]; srcC != nil && s.bcastSrc != 0 {
				defer srcC.sendCtrl(common.MsgStreamStop, nil)
			}
			s.bcast, s.bcastSrc = false, 0
		}
	} else {
		for _, c := range s.resolveLocked(ids) {
			if c.locked {
				c.locked = false
				targets = append(targets, c)
			}
		}
		if len(ids) == 0 {
			s.lockAll = false
		}
	}
	text := []byte(s.opts.LockText)
	s.mu.Unlock()
	for _, c := range targets {
		if on {
			c.sendCtrl(common.MsgLock, text)
		} else {
			c.sendCtrl(common.MsgUnlock, nil)
		}
	}
}

// release frees some students (or everyone) from broadcast and black
// screen, e.g. before shutting down so they can see the warning.
func (s *server) release(ids []int) {
	if len(ids) == 0 {
		s.setBroadcast(false, false, nil, 0, false)
		s.setLock(false, nil)
		return
	}
	s.setLock(false, ids)
	s.mu.Lock()
	var stop []*client
	for _, c := range s.resolveLocked(ids) {
		if c.watching {
			c.watching = false
			stop = append(stop, c)
		}
	}
	s.mu.Unlock()
	for _, c := range stop {
		c.sendCtrl(common.MsgBcastStop, nil)
	}
}

func (s *server) broadcasting() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bcast
}

func (s *server) demoSource() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bcastSrc
}

func (s *server) broadcastLoop() {
	for {
		<-s.bcastOn
		go s.cursorLoop()
		ts := common.NewTileSender(s.channel, mcastBudget)
		s.board.Reset()
		var lastSum uint32
		var lastOld time.Time
		capFails, frames := 0, 0
		started := time.Now()
		s.capErr.Store("")
		{
			ws := s.watchers()
			nOld := 0
			for _, c := range ws {
				if !tileCapable(c) {
					nOld++
				}
			}
			tw, th := common.ScreenSize()
			s.mu.Lock()
			mc := s.opts.Mcast
			s.mu.Unlock()
			log.Printf("[廣播] 開始：老師螢幕 %dx%d，傳送寬度 %d，觀看 %d 台（舊版 %d 台），群播=%v",
				tw, th, s.targetWidth(tw), len(ws), nOld, mc)
		}
		for s.broadcasting() {
			if s.demoSource() != 0 { // a student's screen is being shown (as JPEG frames)
				time.Sleep(200 * time.Millisecond)
				lastSum = 0
				continue
			}
			start := time.Now()
			shot, err := s.captureForBroadcast() // students draw the mouse themselves
			if errors.Is(err, errPaused) {
				time.Sleep(tileInterval) // the chosen window is minimized: keep the last picture
				continue
			}
			if err != nil {
				capFails++
				if capFails == 1 || capFails%250 == 0 {
					log.Printf("[廣播] 抓不到老師畫面（第 %d 次）：%v", capFails, err)
				}
				if capFails >= 25 { // about a second
					s.capErr.Store(err.Error())
				}
			} else if capFails > 0 {
				log.Printf("[廣播] 又抓得到老師畫面了（之前失敗 %d 次）", capFails)
				capFails = 0
				s.capErr.Store("")
			}
			if err == nil {
				frames++
				if frames == 1 {
					log.Printf("[廣播] 第一張畫面：%dx%d（%v 後）", shot.W, shot.H, time.Since(started).Round(time.Millisecond))
				}
				img := shot.Scaled(s.targetWidth(shot.W))
				changed := s.board.Update(img)
				s.mu.Lock()
				mcastOn := s.opts.Mcast
				s.mu.Unlock()
				var old []*client
				ips := map[string]bool{}
				for _, c := range s.watchers() {
					if !tileCapable(c) {
						old = append(old, c)
						continue
					}
					if mcastOn {
						if a, ok := c.conn.LocalAddr().(*net.TCPAddr); ok {
							ips[a.IP.String()] = true
						}
					}
					if len(changed) > 0 {
						c.poke() // its writer sends the tiles it is missing
					}
				}
				if mcastOn && len(ips) > 0 {
					list := make([]string, 0, len(ips))
					for ip := range ips {
						list = append(list, ip)
					}
					ts.Send(s.board, list, int(2*time.Second/tileInterval)) // whole screen again about every 2 s
				}
				// Students older than v2.5: whole JPEG pictures, changed
				// screens up to 10 per second, else every 2 s.
				if len(old) > 0 && time.Since(lastOld) >= bcastInterval {
					sum := crc32.ChecksumIEEE(img.Pix)
					if sum != lastSum || time.Since(lastOld) > 2*time.Second {
						lastSum, lastOld = sum, time.Now()
						f := common.EncodeJPEG(img, bcastQuality)
						for _, c := range old {
							c.offerFrame(f)
						}
					}
				}
			}
			if d := tileInterval - time.Since(start); d > 0 {
				time.Sleep(d)
			}
		}
		ts.Close()
	}
}

// relayDemo passes a demo student's screen on to the watchers.
func (s *server) relayDemo(cl *client, frame []byte) {
	s.mu.Lock()
	ok := s.bcast && s.bcastSrc == cl.id
	w := s.watchersLocked()
	s.mu.Unlock()
	if !ok {
		return
	}
	for _, c := range w {
		c.offerFrame(frame)
	}
}

func (s *server) registerCursor(sid string, from *net.UDPAddr) {
	fromIP := from.IP.String()
	for _, c := range s.snapshot() {
		if c.sid == sid && c.ip == fromIP {
			a := *from
			c.udpAddr.Store(&a)
			c.udpSeen.Store(time.Now().UnixMilli())
			return
		}
	}
}

// cursorLoop streams the teacher's mouse separately from the picture, so
// it moves smoothly on the students' screens.
func (s *server) cursorLoop() {
	lastX, lastY, lastVis := -1, -1, false
	lastSent := time.Time{}
	var seq uint32
	tick := time.NewTicker(cursorInterval)
	defer tick.Stop()
	for s.broadcasting() {
		x, y, vis := common.CursorPos()
		if s.demoSource() != 0 {
			vis = false // the demo student's own mouse is in the picture
		}
		if x != lastX || y != lastY || vis != lastVis || time.Since(lastSent) > 500*time.Millisecond {
			lastX, lastY, lastVis, lastSent = x, y, vis, time.Now()
			w, h := common.ScreenSize()
			s.mu.Lock()
			win := s.bcastWin
			s.mu.Unlock()
			if win != 0 { // only one window is shown: the mouse relative to it
				if bx, by, bw, bh, err := common.WindowBounds(win); err == nil && bw > 0 && bh > 0 {
					x, y, w, h = x-bx, y-by, bw, bh
					vis = vis && x >= 0 && y >= 0 && x < bw && y < bh
				}
			}
			m := common.EncodeCursor(x, y, w, h, vis)
			seq++
			dg := common.CursorDatagram(seq, m)
			now := time.Now().UnixMilli()
			for _, c := range s.watchers() {
				// UDP when the student's mouse channel is alive, else TCP.
				if a := c.udpAddr.Load(); a != nil && now-c.udpSeen.Load() < 6000 {
					s.udp.WriteToUDP(dg, a)
				} else {
					c.offerCursor(m)
				}
			}
		}
		<-tick.C
	}
}

// focusLoop tells a student to send big, fast thumbnails while the
// teacher has that student enlarged in the panel.
func (s *server) focusLoop() {
	for range time.Tick(500 * time.Millisecond) {
		now := time.Now().UnixMilli()
		for _, c := range s.snapshot() {
			want := c.focusUntil.Load() > now
			if want != c.focusSent.Load() {
				c.focusSent.Store(want)
				b := byte(0)
				if want {
					b = 1
				}
				c.sendCtrl(common.MsgFocus, []byte{b})
			}
		}
	}
}

// naturalLess sorts "pc2" before "pc10".
func naturalLess(a, b string) bool {
	for a != "" && b != "" {
		da, db := isDigit(a[0]), isDigit(b[0])
		if da && db {
			i, j := 0, 0
			for i < len(a) && isDigit(a[i]) {
				i++
			}
			for j < len(b) && isDigit(b[j]) {
				j++
			}
			na, nb := strings.TrimLeft(a[:i], "0"), strings.TrimLeft(b[:j], "0")
			if len(na) != len(nb) {
				return len(na) < len(nb)
			}
			if na != nb {
				return na < nb
			}
			a, b = a[i:], b[j:]
			continue
		}
		if a[0] != b[0] {
			return a[0] < b[0]
		}
		a, b = a[1:], b[1:]
	}
	return len(a) < len(b)
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }
