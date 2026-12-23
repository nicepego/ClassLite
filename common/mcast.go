// ClassLite 電腦教室 v2.6.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

package common

// Multicast broadcast (v2.5, optional; off by default).
//
// The teacher sends the broadcast tiles once to a multicast group per
// channel; the switch copies them to every student. Only tiles that
// changed are sent, plus a few unchanged ones each frame so the whole
// screen is refreshed about every 2 s (this repairs lost packets and lets
// late joiners catch up). Only for a classroom network of its own: on a
// flat network without IGMP snooping the switches copy it everywhere.
//
// A student switches from the old TCP picture to multicast only after it
// has received every tile; if multicast goes quiet it reports so and the
// teacher sends it the TCP picture again. Nothing needs to be configured.

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/draw"
	"image/jpeg"
	"net"
	"sync"
	"time"
)

const (
	McastPort  = 47802
	TileSize   = 128
	chunkMax   = 1400 // keeps every datagram inside one Ethernet frame
	mcastHdr   = 23
	flagEnd    = 1 // end-of-frame marker (no tile data)
	endTileIdx = 0xFFFF
)

// Message types for the student's multicast state (student -> teacher).
const (
	MsgMcastState byte = 40 // 1 byte: 1 = receiving multicast fine, 0 = not
)

var mcastMagic = []byte("CL5T")

// McastGroup is the multicast address for a channel (1-999):
// 239.78.<hi>.<lo>, an organisation-local address that stays inside the
// classroom network (TTL 1).
func McastGroup(channel int) *net.UDPAddr {
	return &net.UDPAddr{IP: net.IPv4(239, 78, byte(channel>>8), byte(channel)), Port: McastPort}
}

type tileHdr struct {
	channel uint16
	stream  uint32
	seq     uint32
	w, h    uint16
	tile    uint16
	chunk   uint8
	chunks  uint8
	flags   uint8
}

func (h *tileHdr) put(b []byte) []byte {
	b = append(b, mcastMagic...)
	b = binary.BigEndian.AppendUint16(b, h.channel)
	b = binary.BigEndian.AppendUint32(b, h.stream)
	b = binary.BigEndian.AppendUint32(b, h.seq)
	b = binary.BigEndian.AppendUint16(b, h.w)
	b = binary.BigEndian.AppendUint16(b, h.h)
	b = binary.BigEndian.AppendUint16(b, h.tile)
	return append(b, h.chunk, h.chunks, h.flags)
}

func parseTileHdr(b []byte) (h tileHdr, payload []byte, ok bool) {
	if len(b) < mcastHdr || !bytes.Equal(b[:4], mcastMagic) {
		return h, nil, false
	}
	h.channel = binary.BigEndian.Uint16(b[4:])
	h.stream = binary.BigEndian.Uint32(b[6:])
	h.seq = binary.BigEndian.Uint32(b[10:])
	h.w = binary.BigEndian.Uint16(b[14:])
	h.h = binary.BigEndian.Uint16(b[16:])
	h.tile = binary.BigEndian.Uint16(b[18:])
	h.chunk, h.chunks, h.flags = b[20], b[21], b[22]
	if h.w == 0 || h.h == 0 || (h.flags&flagEnd == 0 && (h.chunks == 0 || h.chunk >= h.chunks)) {
		return h, nil, false
	}
	return h, b[mcastHdr:], true
}

func tilesFor(w, h int) (cols, rows int) {
	return (w + TileSize - 1) / TileSize, (h + TileSize - 1) / TileSize
}

func tileRect(i, w, h int) image.Rectangle {
	cols, _ := tilesFor(w, h)
	x, y := (i%cols)*TileSize, (i/cols)*TileSize
	return image.Rect(x, y, min(x+TileSize, w), min(y+TileSize, h))
}

// ---------------------------------------------------------------- teacher

// TileSender multicasts the tiles of a TileBoard (optional, see the
// teacher's 傳送方式 setting). It keeps its own record of what it sent,
// and a byte budget so a video cannot flood the network.
type TileSender struct {
	Channel   int
	MaxBytesS int // average bytes per second at most (0 = no limit)

	stream  uint32
	seq     uint32
	sent    TileState
	refresh int
	tokens  float64
	last    time.Time

	mu    sync.Mutex
	conns map[string]*net.UDPConn // one socket per teacher network card
	group *net.UDPAddr
}

func NewTileSender(channel, maxBytesPerSec int) *TileSender {
	return &TileSender{Channel: channel, MaxBytesS: maxBytesPerSec,
		stream: uint32(time.Now().UnixNano()), conns: map[string]*net.UDPConn{}, group: McastGroup(channel)}
}

// Close closes all sockets.
func (t *TileSender) Close() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for k, c := range t.conns {
		c.Close()
		delete(t.conns, k)
	}
}

// conn returns a socket that sends multicast out of the network card that
// owns localIP (the address students reached the teacher on).
func (t *TileSender) conn(localIP string) *net.UDPConn {
	t.mu.Lock()
	defer t.mu.Unlock()
	if c := t.conns[localIP]; c != nil {
		return c
	}
	ip := net.ParseIP(localIP).To4()
	if ip == nil {
		return nil
	}
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ip})
	if err != nil {
		return nil
	}
	c.SetWriteBuffer(4 << 20)
	if rc, err := c.SyscallConn(); err == nil {
		rc.Control(func(fd uintptr) { setMcastIF(fd, [4]byte(ip)) })
	}
	t.conns[localIP] = c
	return c
}

// Send multicasts the tiles that changed since the last Send, plus a few
// unchanged ones so the whole picture is repeated about every
// refreshEvery calls. Over budget, it sends nothing this time (the
// changes wait for the next call). Returns the bytes sent.
func (t *TileSender) Send(b *TileBoard, localIPs []string, refreshEvery int) int {
	now := time.Now()
	if t.MaxBytesS > 0 {
		if !t.last.IsZero() {
			t.tokens += now.Sub(t.last).Seconds() * float64(t.MaxBytesS)
		}
		t.last = now
		if lim := float64(t.MaxBytesS) / 2; t.tokens > lim {
			t.tokens = lim
		}
		if t.tokens < 0 {
			return 0
		}
	}
	b.mu.RLock()
	if b.ver == nil {
		b.mu.RUnlock()
		return 0
	}
	if t.sent.gen != b.gen || len(t.sent.ver) != len(b.ver) {
		t.sent.gen = b.gen
		t.sent.ver = make([]uint32, len(b.ver))
		t.refresh = 0
	}
	n := len(b.ver)
	send := make([]bool, n)
	for i, v := range b.ver {
		send[i] = t.sent.ver[i] != v
	}
	if refreshEvery < 1 {
		refreshEvery = 1
	}
	for k := 0; k < (n+refreshEvery-1)/refreshEvery; k++ {
		t.refresh = (t.refresh + 1) % n
		send[t.refresh] = true
	}
	t.seq++
	hd := tileHdr{channel: uint16(t.Channel), stream: t.stream, seq: t.seq, w: uint16(b.w), h: uint16(b.h)}
	var pkts [][]byte
	for i, ok := range send {
		data := b.data[i]
		if !ok || data == nil {
			continue
		}
		t.sent.ver[i] = b.ver[i]
		chunks := (len(data) + chunkMax - 1) / chunkMax
		if chunks > 255 {
			continue // cannot happen with 128x128 tiles
		}
		for c := 0; c < chunks; c++ {
			hd.tile, hd.chunk, hd.chunks, hd.flags = uint16(i), uint8(c), uint8(chunks), 0
			end := min((c+1)*chunkMax, len(data))
			p := hd.put(make([]byte, 0, mcastHdr+end-c*chunkMax))
			pkts = append(pkts, append(p, data[c*chunkMax:end]...))
		}
	}
	b.mu.RUnlock()
	hd.tile, hd.chunk, hd.chunks, hd.flags = endTileIdx, 0, 0, flagEnd
	pkts = append(pkts, hd.put(nil))

	total := 0
	for _, p := range pkts {
		total += len(p)
	}
	t.tokens -= float64(total)
	var cw sync.WaitGroup
	for _, ip := range localIPs {
		c := t.conn(ip)
		if c == nil {
			continue
		}
		cw.Add(1)
		go func() {
			defer cw.Done()
			paceSend(c, t.group, pkts)
		}()
	}
	cw.Wait()
	return total
}

// paceSend keeps a big burst (a whole new screen) to about 400 Mbit/s so
// small switch buffers and student network cards are not overrun.
func paceSend(c *net.UDPConn, dst *net.UDPAddr, pkts [][]byte) {
	const perMs = 50 << 10 // bytes per millisecond
	start := time.Now()
	sent := 0
	for i, p := range pkts {
		c.WriteToUDP(p, dst)
		sent += len(p)
		if i%32 == 31 {
			if ahead := time.Duration(sent/perMs)*time.Millisecond - time.Since(start); ahead > 0 {
				time.Sleep(ahead)
			}
		}
	}
}

func tileChanged(a, b *image.RGBA, r image.Rectangle) bool {
	for y := r.Min.Y; y < r.Max.Y; y++ {
		i, j := a.PixOffset(r.Min.X, y), b.PixOffset(r.Min.X, y)
		n := r.Dx() * 4
		if !bytes.Equal(a.Pix[i:i+n], b.Pix[j:j+n]) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------- student

// TileReceiver joins the channel's multicast group and rebuilds the
// teacher's screen. OnFrame gets a fresh BGRA copy after each complete
// frame once every tile has arrived at least once; OnState reports when
// multicast starts or stops working.
type TileReceiver struct {
	Channel int
	Teacher net.IP
	LocalIP net.IP // this PC's address on the teacher's network
	OnFrame func(pix []byte, w, h int)
	OnState func(ok bool)

	stop chan struct{}
	once sync.Once
}

func (r *TileReceiver) Stop() { r.once.Do(func() { close(r.stop) }) }

func (r *TileReceiver) Start() {
	r.stop = make(chan struct{})
	go r.run()
}

type tileAsm struct {
	seq    uint32
	chunks [][]byte
	got    int
}

func (r *TileReceiver) listen() *net.UDPConn {
	c, err := net.ListenMulticastUDP("udp4", interfaceFor(r.LocalIP), McastGroup(r.Channel))
	if err != nil {
		return nil
	}
	c.SetReadBuffer(8 << 20)
	return c
}

func (r *TileReceiver) run() {
	pkts := make(chan []byte, 8192)
	var conn *net.UDPConn
	var connMu sync.Mutex
	open := func() {
		connMu.Lock()
		defer connMu.Unlock()
		if conn != nil {
			conn.Close()
		}
		conn = r.listen()
		if conn == nil {
			return
		}
		c := conn
		go func() {
			for {
				buf := make([]byte, 2048)
				n, from, err := c.ReadFromUDP(buf)
				if err != nil {
					return
				}
				if r.Teacher != nil && !from.IP.Equal(r.Teacher) {
					continue
				}
				select {
				case pkts <- buf[:n]:
				default: // too far behind; the rolling refresh repairs it
				}
			}
		}()
	}
	open()
	defer func() {
		connMu.Lock()
		if conn != nil {
			conn.Close()
		}
		connMu.Unlock()
	}()

	var (
		stream   uint32
		w, h     int
		canvas   *image.RGBA
		filled   []bool
		nFilled  int
		tileSeq  []uint32
		asm      = map[uint16]*tileAsm{}
		ready    bool
		lastPkt  = time.Now()
		reported = -1
		dirty    bool
	)
	report := func(ok bool) {
		v := 0
		if ok {
			v = 1
		}
		if v != reported && r.OnState != nil {
			reported = v
			r.OnState(ok)
		}
	}
	reset := func(nw, nh int) {
		w, h = nw, nh
		canvas = image.NewRGBA(image.Rect(0, 0, w, h))
		cols, rows := tilesFor(w, h)
		filled = make([]bool, cols*rows)
		tileSeq = make([]uint32, cols*rows)
		nFilled = 0
		asm = map[uint16]*tileAsm{}
		ready = false
	}
	flush := func() {
		if !ready || !dirty || r.OnFrame == nil {
			return
		}
		dirty = false
		src := canvas.Pix
		out := make([]byte, len(src))
		for i := 0; i+3 < len(src); i += 4 {
			out[i], out[i+1], out[i+2], out[i+3] = src[i+2], src[i+1], src[i], 255
		}
		r.OnFrame(out, w, h)
	}
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-r.stop:
			return
		case <-tick.C:
			if time.Since(lastPkt) > 1500*time.Millisecond {
				// Quiet: maybe the switch stopped forwarding, or the teacher
				// is showing a student's screen. Go back to TCP pictures
				// and join the group again (this re-announces us to
				// switches that filter multicast).
				if ready || reported != 0 {
					ready = false
					if filled != nil {
						for i := range filled {
							filled[i] = false
						}
						nFilled = 0
					}
					report(false)
				}
				open()
				lastPkt = time.Now()
			}
		case b := <-pkts:
			hd, payload, ok := parseTileHdr(b)
			if !ok || int(hd.channel) != r.Channel {
				continue
			}
			lastPkt = time.Now()
			if hd.stream != stream || int(hd.w) != w || int(hd.h) != h {
				stream = hd.stream
				reset(int(hd.w), int(hd.h))
			}
			if hd.flags&flagEnd != 0 {
				flush()
				continue
			}
			ti := int(hd.tile)
			if ti >= len(filled) {
				continue
			}
			a := asm[hd.tile]
			if a == nil || a.seq != hd.seq || len(a.chunks) != int(hd.chunks) {
				a = &tileAsm{seq: hd.seq, chunks: make([][]byte, hd.chunks)}
				asm[hd.tile] = a
			}
			if a.chunks[hd.chunk] == nil {
				a.chunks[hd.chunk] = payload
				a.got++
			}
			if a.got < len(a.chunks) {
				continue
			}
			delete(asm, hd.tile)
			if filled[ti] && int32(hd.seq-tileSeq[ti]) < 0 {
				continue // older than what we have
			}
			img, err := jpeg.Decode(bytes.NewReader(bytes.Join(a.chunks, nil)))
			if err != nil {
				continue
			}
			rect := tileRect(ti, w, h)
			draw.Draw(canvas, rect, img, img.Bounds().Min, draw.Src)
			tileSeq[ti] = hd.seq
			dirty = true
			if !filled[ti] {
				filled[ti] = true
				nFilled++
				if nFilled == len(filled) {
					ready = true
					report(true)
				}
			}
		}
	}
}

// interfaceFor finds the network card that owns ip (nil = let Windows pick).
func interfaceFor(ip net.IP) *net.Interface {
	if ip == nil {
		return nil
	}
	ifs, _ := net.Interfaces()
	for i := range ifs {
		addrs, _ := ifs[i].Addrs()
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.IP.Equal(ip) {
				return &ifs[i]
			}
		}
	}
	return nil
}
