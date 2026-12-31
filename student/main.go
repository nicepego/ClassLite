// ClassLite 電腦教室 v2.8.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

// 學生端：開機自動執行，自動找老師、送縮圖、接收廣播/黑屏/檔案。
package main

import (
	"bufio"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"log"
	"math/rand/v2"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"classlite/common"
)

var sessionID string

// startedByGuard: the guard started us because the student program had
// been closed; the teacher is told once.
var startedByGuard bool

const (
	modeNormal    = 0
	modeLock      = 1
	modeBroadcast = 2 // full screen, keyboard and mouse locked
	modeWindow    = 3 // teacher's screen in a normal window the student can resize
)

func isBroadcast(m int) bool { return m == modeBroadcast || m == modeWindow }

// screenUI is the full-screen window used for broadcast and black screen.
type screenUI interface {
	SetMode(mode int)
	SetFrame(jpeg []byte)
	SetBGRA(pix []byte, w, h int) // a decoded picture (multicast); pix is not reused by the caller
	SetCursor(x, y, screenW, screenH int, visible bool)
	SetStretch(fill bool) // true: fill the whole screen even if it distorts
	SetLockText(text string)
	SetCountdown(seconds int, label string) // seconds <= 0: hide
	SetControlled(on bool)                  // v2.8: show "teacher is remote-controlling this PC"
}

func main() {
	common.MakeDPIAware()
	if handleInstall() { // install / uninstall flow when run from a download
		return
	}
	for _, a := range os.Args[1:] {
		if a == "--guarded" {
			startedByGuard = true
		}
		if a == "--guard" {
			runGuard() // the SYSTEM helper that restarts us if closed
			return
		}
	}
	if !common.SingleInstance("Local\\ClassLiteStudent") {
		return
	}
	setupLog()
	sysProxyRestore() // if the last run ended while the internet was limited
	channel := common.LoadChannel()
	sessionID = fmt.Sprintf("%x", rand.Uint64())
	ui := newScreenUI()
	// When the teacher goes away (closed without releasing us, crashed,
	// network gone), the black screen / broadcast / internet limits stay
	// for a short grace period, so a network blip or a pulled cable does
	// not free the class at once, and are then lifted: nobody is left stuck.
	release := func() {
		ui.SetMode(modeNormal)
		filter.Apply(common.NetCmd{Mode: common.NetOff}, "")
	}
	var grace *time.Timer
	skip := map[string]time.Time{} // teachers that failed the pairing-key check
	for {
		addr := discover(channel, skip)
		log.Printf("找到老師 %s", addr)
		// Only once this teacher has passed the pairing-key check (if we
		// have a key) do we start clean; the teacher then puts back what
		// is still on. A fake teacher cannot lift a black screen.
		hadTeacher := false
		accepted := func() {
			if grace != nil {
				grace.Stop()
			}
			release()
			hadTeacher = true
		}
		err := session(addr, channel, ui, accepted)
		log.Printf("連線結束: %v", err)
		if errors.Is(err, errNotOurTeacher) {
			skip[addr] = time.Now().Add(time.Minute) // look for the real one
		}
		if !hadTeacher {
			time.Sleep(2 * time.Second) // never got going: the earlier grace (if any) keeps running
			continue
		}
		grace = time.AfterFunc(teacherGrace, func() {
			log.Printf("老師端斷線超過 %v，自動解除黑屏、廣播與網路限制", teacherGrace)
			release()
		})
		time.Sleep(2 * time.Second)
	}
}

// errNotOurTeacher: the teacher failed the pairing-key check.
var errNotOurTeacher = errors.New("not our teacher")

const (
	teacherSilence = 20 * time.Second // the teacher pings every 5 s; this long without a byte = gone
	teacherGrace   = 40 * time.Second // then keep the restrictions this long while looking for it again
)

// activityReader notes when bytes last came from the teacher.
type activityReader struct {
	r    io.Reader
	last *atomic.Int64
}

func (a activityReader) Read(p []byte) (int, error) {
	n, err := a.r.Read(p)
	if n > 0 {
		a.last.Store(time.Now().UnixMilli())
	}
	return n, err
}

func setupLog() { common.SetupLog("student") }

// discover shouts on the LAN until a teacher on our channel answers.
func discover(channel int, skip map[string]time.Time) string {
	for {
		conn, err := net.ListenUDP("udp4", &net.UDPAddr{})
		if err != nil {
			time.Sleep(3 * time.Second)
			continue
		}
		pkt := common.HelloPacket(channel)
		for i := 0; i < 15; i++ {
			for _, a := range common.BroadcastAddrs(common.DiscoveryPort) {
				conn.WriteToUDP(pkt, a)
			}
			// Also try loopback so teacher and student can share one PC for testing.
			conn.WriteToUDP(pkt, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: common.DiscoveryPort})
			deadline := time.Now().Add(2 * time.Second)
			buf := make([]byte, 256)
			for time.Now().Before(deadline) {
				conn.SetReadDeadline(deadline)
				n, from, err := conn.ReadFromUDP(buf)
				if err != nil {
					break
				}
				kind, ch, port, ok := common.ParsePacket(buf[:n])
				if ok && kind == "TEACHER" && ch == channel {
					a := net.JoinHostPort(from.IP.String(), fmt.Sprint(port))
					if until, bad := skip[a]; bad && time.Now().Before(until) {
						continue // failed the pairing key a moment ago
					}
					delete(skip, a)
					conn.Close()
					return a
				}
			}
		}
		conn.Close() // fresh socket now and then, in case the network changed
	}
}

func session(addr string, channel int, ui screenUI, accepted func()) error {
	c, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return err
	}
	defer c.Close()
	if tc, ok := c.(*net.TCPConn); ok {
		tc.SetKeepAlive(true)
		tc.SetKeepAlivePeriod(10 * time.Second)
		tc.SetNoDelay(true)
	}
	var wmu sync.Mutex
	send := func(t byte, p []byte) error {
		wmu.Lock()
		defer wmu.Unlock()
		d := 30 * time.Second
		if len(p) > 1<<20 {
			d = 10 * time.Minute // a big hand-in on a busy network
		}
		c.SetWriteDeadline(time.Now().Add(d))
		return common.WriteMsg(c, t, p)
	}
	handInDir() // make sure the hand-in folder is on the desktop

	host, _ := os.Hostname()
	if n := os.Getenv("CLASSLITE_NAME"); n != "" { // for testing several students on one PC
		host = n
	}
	uname := ""
	if u, err := user.Current(); err == nil {
		uname = u.Username
		if i := strings.LastIndex(uname, `\`); i >= 0 {
			uname = uname[i+1:]
		}
	}
	sw, sh := common.ScreenSize()
	pub := loadPairKey() // read each time: a reinstall may have changed it
	nonce := common.NewNonce()
	hb, _ := json.Marshal(common.Hello{ID: sessionID, Name: host, User: uname, Channel: channel, ScreenW: sw, ScreenH: sh,
		Version: common.Version, MAC: macFor(c.LocalAddr()), Guarded: startedByGuard,
		Nonce: nonce, KeyFP: common.Fingerprint(pub)})
	startedByGuard = false // only report it once
	if err := send(common.MsgHello, hb); err != nil {
		return err
	}

	var focused atomic.Bool
	// Remote control (v2.8): on while the teacher keeps saying so.
	var controlUntil atomic.Int64 // unix ms; 0 = not controlled
	var ctrlMu sync.Mutex
	pressed := map[string]bool{} // keys the teacher holds down (guarded by ctrlMu)
	ctrlNote := ""               // last reason sent to the teacher why input is blocked
	stopControl := func(why string) {
		ctrlMu.Lock()
		defer ctrlMu.Unlock()
		if controlUntil.Swap(0) == 0 {
			return
		}
		releaseKeys(pressed)
		ui.SetControlled(false)
		log.Printf("[操控] 結束（%s）", why)
	}
	controlling := func() bool { return controlUntil.Load() > time.Now().UnixMilli() }
	done := make(chan struct{})
	defer close(done)
	defer stopControl("連線結束")
	go cursorChannel(c.RemoteAddr().(*net.TCPAddr).IP, channel, ui, done)
	go func() { // thumbnails (also act as heartbeat)
		for {
			big := focused.Load()
			w, q, wait := 400, 55, 2*time.Second
			if big {
				w, q, wait = 1280, 65, 700*time.Millisecond
			}
			if u := controlUntil.Load(); u != 0 {
				if time.Now().UnixMilli() > u {
					stopControl("老師端沒有回應") // the panel was closed or the teacher program stopped
				} else {
					w, q, wait = 1440, 60, 120*time.Millisecond // smooth enough to work on
				}
			}
			if img, err := common.CaptureJPEG(w, q, true); err == nil {
				if send(common.MsgThumb, img) != nil {
					c.Close()
					return
				}
			} else if send(common.MsgPing, nil) != nil {
				c.Close()
				return
			}
			select {
			case <-done:
				return
			case <-time.After(wait):
			}
		}
	}()

	// Multicast picture (v2.5): runs while the teacher's screen is shown.
	var rx *common.TileReceiver
	var lastTCPFrame atomic.Int64
	var canvas common.TileCanvas // the teacher's picture from TCP tiles
	var bcastSince time.Time     // when the current broadcast started (diagnostics)
	gotPicture, waitWarned := false, false
	inputBlocked := false // black screen or broadcast: no remote control
	teacherIP := c.RemoteAddr().(*net.TCPAddr).IP
	localIP := c.LocalAddr().(*net.TCPAddr).IP
	stopRx := func() {
		if rx != nil {
			rx.Stop()
			rx = nil
		}
	}
	startRx := func() {
		stopRx()
		send(common.MsgMcastState, []byte{0})
		rx = &common.TileReceiver{Channel: channel, Teacher: teacherIP, LocalIP: localIP,
			OnFrame: func(pix []byte, w, h int) {
				// A TCP picture (a student's demo, or the switch-over) wins.
				if time.Now().UnixMilli()-lastTCPFrame.Load() > 300 {
					ui.SetBGRA(pix, w, h)
				}
			},
			OnState: func(ok bool) {
				b := byte(0)
				if ok {
					b = 1
				}
				log.Printf("群播接收：%v", ok)
				send(common.MsgMcastState, []byte{b})
			}}
		rx.Start()
	}

	var streamStop chan struct{} // demo: sending this screen to the teacher
	defer func() {
		stopRx()
		if streamStop != nil {
			close(streamStop)
		}
		ui.SetCountdown(0, "")
	}()
	// A teacher that vanished without closing the connection (crash,
	// cable, power) is noticed after teacherSilence instead of minutes.
	var lastRecv atomic.Int64
	lastRecv.Store(time.Now().UnixMilli())
	watchDone := make(chan struct{})
	defer close(watchDone)
	go func() {
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-watchDone:
				return
			case <-t.C:
				if time.Since(time.UnixMilli(lastRecv.Load())) > teacherSilence {
					log.Printf("超過 %v 沒有收到老師端的資料，視為斷線", teacherSilence)
					c.Close()
					return
				}
			}
		}
	}()
	r := bufio.NewReaderSize(activityReader{c, &lastRecv}, 256<<10)

	// Pairing key: the teacher's first message must be its signature of
	// our nonce. Otherwise this is not our teacher: obey nothing from it.
	if pub != nil {
		c.SetReadDeadline(time.Now().Add(10 * time.Second))
		t, p, err := common.ReadMsg(r)
		if err != nil {
			return errNotOurTeacher
		}
		if t != common.MsgAuth || !ed25519.Verify(pub, common.AuthMessage(channel, nonce), p) {
			log.Printf("老師端 %s 沒有通過配對金鑰驗證，不接受它的指令", addr)
			return errNotOurTeacher
		}
		log.Printf("配對金鑰驗證成功（%s）", common.Fingerprint(pub))
	}
	accepted()
	lastOpen := time.Time{}
	for {
		c.SetReadDeadline(time.Now().Add(3 * time.Minute)) // big files may take a while; dead links are caught by keepalive
		t, p, err := common.ReadMsg(r)
		if err != nil {
			return err
		}
		if !bcastSince.IsZero() && !gotPicture && !waitWarned && time.Since(bcastSince) > 5*time.Second {
			waitWarned = true
			log.Printf("[廣播] 已經 %v 還沒收到任何畫面（連線正常，指令收得到）", time.Since(bcastSince).Round(time.Second))
		}
		switch t {
		case common.MsgControl:
			if len(p) > 0 && p[0] == 1 {
				ctrlMu.Lock()
				if controlUntil.Swap(time.Now().Add(12*time.Second).UnixMilli()) == 0 {
					ui.SetControlled(true)
					log.Printf("[操控] 老師開始遠端操控這台電腦")
				}
				ctrlMu.Unlock()
			} else {
				stopControl("老師停止操控")
			}
		case common.MsgInput:
			if !controlling() || inputBlocked {
				continue // black screen or broadcast on: the keyboard and mouse are locked anyway
			}
			var evs []common.InputEvent
			if json.Unmarshal(p, &evs) == nil {
				ctrlMu.Lock()
				note := playInput(evs, pressed)
				ctrlMu.Unlock()
				if note != ctrlNote { // tell the teacher why clicks don't get through (or that they do again)
					ctrlNote = note
					if note != "" {
						log.Printf("[操控] %s", note)
					}
					send(common.MsgCtrlNote, []byte(note))
				}
			}
		case common.MsgAuth:
			// a keyed teacher signs every connection; nothing to do when we have no key
		case common.MsgBcastStart:
			inputBlocked = true
			bcastSince, gotPicture, waitWarned = time.Now(), false, false
			log.Printf("[廣播] 老師開始廣播（視窗=%v，群播=%v）", len(p) > 0 && p[0] == 1, len(p) > 2 && p[2] == 1)
			ui.SetStretch(len(p) > 1 && p[1] == 1)
			if len(p) > 0 && p[0] == 1 {
				ui.SetMode(modeWindow)
			} else {
				ui.SetMode(modeBroadcast)
			}
			if len(p) > 2 && p[2] == 1 { // teacher chose multicast
				startRx()
			} else {
				stopRx()
			}
		case common.MsgBcastTiles:
			pix, w, h, err := canvas.Apply(p)
			if err != nil {
				log.Printf("畫面資料錯誤：%v", err)
				continue
			}
			if !gotPicture {
				gotPicture = true
				log.Printf("[廣播] 收到第一張畫面 %dx%d（%d KB，開始後 %v）", w, h, len(p)>>10, time.Since(bcastSince).Round(time.Millisecond))
			}
			lastTCPFrame.Store(time.Now().UnixMilli())
			ui.SetBGRA(pix, w, h)
		case common.MsgBcastFrame:
			if !gotPicture {
				gotPicture = true
				log.Printf("[廣播] 收到第一張畫面（JPEG %d KB，開始後 %v）", len(p)>>10, time.Since(bcastSince).Round(time.Millisecond))
			}
			lastTCPFrame.Store(time.Now().UnixMilli())
			ui.SetFrame(p)
		case common.MsgCursor:
			if x, y, w, h, vis, ok := common.DecodeCursor(p); ok {
				ui.SetCursor(x, y, w, h, vis)
			}
		case common.MsgBcastStop, common.MsgUnlock:
			inputBlocked = false
			bcastSince = time.Time{}
			stopRx()
			ui.SetMode(modeNormal)
		case common.MsgLock:
			inputBlocked = true
			stopRx()
			ui.SetLockText(string(p))
			ui.SetMode(modeLock)
		case common.MsgNotice:
			var n common.Notice
			if json.Unmarshal(p, &n) == nil && n.Text != "" {
				log.Printf("老師的訊息：%s", n.Text)
				go showNotice(n.Text)
			}
		case common.MsgCountdown:
			var cd common.Countdown
			if json.Unmarshal(p, &cd) == nil {
				ui.SetCountdown(cd.Seconds, cd.Label)
			}
		case common.MsgStreamStart:
			if streamStop == nil {
				streamStop = make(chan struct{})
				go streamScreen(send, streamStop)
			}
		case common.MsgStreamStop:
			if streamStop != nil {
				close(streamStop)
				streamStop = nil
			}
		case common.MsgFocus:
			focused.Store(len(p) > 0 && p[0] == 1)
		case common.MsgNet:
			var nc common.NetCmd
			if json.Unmarshal(p, &nc) == nil {
				filter.Apply(nc, c.RemoteAddr().(*net.TCPAddr).IP.String())
			}
		case common.MsgPower:
			var pc common.PowerCmd
			if json.Unmarshal(p, &pc) == nil {
				log.Printf("老師：%s（%d 秒）", pc.Action, pc.Delay)
				go doPower(pc)
			}
		case common.MsgOpen:
			var oc common.OpenCmd
			if json.Unmarshal(p, &oc) == nil && oc.Target != "" {
				go func() {
					defer common.Recover("開啟")
					res := common.OpenResult{ID: oc.ID, OK: true}
					if err := openTarget(oc); err != nil {
						res.OK, res.Error = false, err.Error()
					}
					log.Printf("開啟 %s：%v %s", oc.Target, res.OK, res.Error)
					b, _ := json.Marshal(res)
					send(common.MsgOpenResult, b)
				}()
			}
		case common.MsgListApps:
			go func() {
				defer common.Recover("列出程式")
				b, _ := json.Marshal(listApps())
				send(common.MsgAppList, b)
			}()
		case common.MsgCloseApps:
			var cc common.CloseCmd
			if json.Unmarshal(p, &cc) == nil {
				log.Printf("老師：關閉 %v（強制=%v）", cc.Exes, cc.Force)
				go closeApps(cc)
			}
		case common.MsgSnapReq:
			var sr common.SnapReq
			json.Unmarshal(p, &sr)
			go func() {
				defer common.Recover("截圖")
				sw, _ := common.ScreenSize()
				img, err := common.CaptureJPEG(sw, 85, true)
				if err != nil {
					return
				}
				send(common.MsgSnapData, common.PackHeader(common.HomeworkHeader{Batch: sr.Batch}, img))
			}()
		case common.MsgCollect:
			var h common.HomeworkHeader
			json.Unmarshal(p, &h)
			go func() {
				defer common.Recover("交作業")
				data, n, skipped, err := common.ZipDir(handInDir(), common.MaxHomework)
				if err != nil {
					log.Printf("收作業打包失敗: %v", err)
					skipped = append(skipped, "打包失敗："+err.Error())
					data, n = nil, 0
				}
				h.Files, h.Skipped = n, skipped
				log.Printf("交作業 %s：%d 個檔案", h.Batch, n)
				send(common.MsgHomework, common.PackHeader(h, data))
			}()
		case common.MsgReturn:
			h, data, err := common.UnpackHeader(p)
			if err != nil {
				continue
			}
			dir := filepath.Join(desktopDir(), common.ReturnedFolder, common.SafeName(h.Batch))
			n, err := common.Unzip(data, dir)
			log.Printf("收到發回的作業 %s：%d 個檔案 %v", h.Batch, n, err)
			if n > 0 {
				openFolder(dir)
			}
		case common.MsgFile:
			name, data, err := common.DecodeFile(p)
			if err != nil {
				continue
			}
			dir, path, err := saveFile(name, data)
			if err != nil {
				log.Printf("存檔失敗 %s: %v", name, err)
				continue
			}
			log.Printf("收到檔案 %s", path)
			if time.Since(lastOpen) > 10*time.Second {
				lastOpen = time.Now()
				openFolder(dir)
			}
		}
	}
}

// macFor finds the network card used to reach the teacher (for remote
// wake-up).
func macFor(a net.Addr) string {
	ta, ok := a.(*net.TCPAddr)
	if !ok {
		return ""
	}
	ifs, _ := net.Interfaces()
	for _, ifc := range ifs {
		addrs, _ := ifc.Addrs()
		for _, ad := range addrs {
			if ipn, ok := ad.(*net.IPNet); ok && ipn.IP.Equal(ta.IP) && len(ifc.HardwareAddr) == 6 {
				return ifc.HardwareAddr.String()
			}
		}
	}
	return ""
}

// streamScreen sends this screen to the teacher for a demo (about 8
// pictures a second, skipping unchanged ones).
func streamScreen(send func(byte, []byte) error, stop chan struct{}) {
	defer common.Recover("示範")
	log.Printf("開始示範畫面")
	var last uint32
	lastSent := time.Time{}
	for {
		select {
		case <-stop:
			log.Printf("停止示範畫面")
			return
		default:
		}
		start := time.Now()
		if shot, err := common.CaptureScreen(true); err == nil {
			sum := crc32.ChecksumIEEE(shot.Pix)
			if sum != last || time.Since(lastSent) > 2*time.Second {
				last, lastSent = sum, time.Now()
				w := shot.W
				if w > 1600 {
					w = 1600
				}
				if send(common.MsgStreamFrame, common.EncodeJPEG(shot.Scaled(w), 65)) != nil {
					return
				}
			}
		}
		if d := 125*time.Millisecond - time.Since(start); d > 0 {
			time.Sleep(d)
		}
	}
}

// cursorChannel receives the teacher's mouse over UDP. Every 2 s it tells
// the teacher where to send (this also keeps the firewall path open).
func cursorChannel(teacher net.IP, channel int, ui screenUI, done chan struct{}) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{})
	if err != nil {
		return
	}
	go func() { <-done; conn.Close() }()
	dst := &net.UDPAddr{IP: teacher, Port: common.DiscoveryPort}
	reg := common.CursorRegisterPacket(channel, sessionID)
	go func() {
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		for {
			conn.WriteToUDP(reg, dst)
			select {
			case <-done:
				return
			case <-t.C:
			}
		}
	}()
	buf := make([]byte, 128)
	var last uint32
	for {
		n, from, err := conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		if !from.IP.Equal(teacher) {
			continue
		}
		seq, m, ok := common.ParseCursorDatagram(buf[:n])
		if !ok || (last != 0 && int32(seq-last) <= 0 && seq > 100) {
			continue // late or duplicate packet
		}
		last = seq
		if x, y, w, h, vis, ok := common.DecodeCursor(m); ok {
			ui.SetCursor(x, y, w, h, vis)
		}
	}
}

func desktopDir() string {
	desk := common.DesktopDir()
	if desk == "" {
		h, _ := os.UserHomeDir()
		desk = filepath.Join(h, "Desktop")
	}
	return desk
}

// handInDir is Desktop\繳交作業, where students put their homework.
func handInDir() string {
	d := filepath.Join(desktopDir(), common.HandInFolder)
	os.MkdirAll(d, 0o755)
	return d
}

// saveFile stores a file in Desktop\老師傳來的檔案, never overwriting.
func saveFile(name string, data []byte) (string, string, error) {
	name = filepath.Base(strings.ReplaceAll(name, `\`, "/"))
	name = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"/\|?*`, r) || r < 32 {
			return '_'
		}
		return r
	}, name)
	if name == "" || name == "." || name == ".." {
		name = "檔案"
	}
	dir := filepath.Join(desktopDir(), "老師傳來的檔案")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", "", err
	}
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	p := filepath.Join(dir, name)
	for i := 2; ; i++ {
		f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			_, werr := f.Write(data)
			cerr := f.Close()
			if werr != nil {
				return "", "", werr
			}
			return dir, p, cerr
		}
		if !os.IsExist(err) || i > 999 {
			return "", "", err
		}
		p = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", base, i, ext))
	}
}
