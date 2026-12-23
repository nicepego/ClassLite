// ClassLite 電腦教室 v2.6.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

package common

// Tile pictures over TCP (v2.5.1, the default).
//
// The teacher's screen is cut into 128x128 tiles. Each tile that changes
// is JPEG-encoded once and gets a new version number. Every student
// connection remembers which version of each tile it already has, and
// is sent only the tiles it is missing. A slow PC simply gets the
// changes of several frames in one go, so nobody holds anybody up, and
// nothing ever leaves the teacher -> student connections (safe on a flat
// school network).

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/draw"
	"image/jpeg"
	"runtime"
	"sync"
)

// MsgBcastTiles carries changed tiles (teacher -> student, v2.5+):
// uint16 w, uint16 h, uint8 flags (1 = start from a blank picture),
// uint16 count, then per tile: uint16 index, uint32 length, JPEG.
const MsgBcastTiles byte = 41

// TileBoard is the teacher's current broadcast picture as tiles.
type TileBoard struct {
	Quality int

	mu   sync.RWMutex
	gen  uint32 // changes when the picture size changes
	w, h int
	prev *image.RGBA
	ver  []uint32
	data [][]byte
}

// TileState is what one receiver already has.
type TileState struct {
	gen uint32
	ver []uint32
}

// Update takes a new frame, re-encodes the tiles that changed and returns
// their indexes.
func (b *TileBoard) Update(img *image.RGBA) []int {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	if w <= 0 || h <= 0 || w > 0xFFFF || h > 0xFFFF {
		return nil
	}
	cols, rows := tilesFor(w, h)
	n := cols * rows
	b.mu.RLock()
	fresh := b.prev == nil || b.w != w || b.h != h
	prev := b.prev
	b.mu.RUnlock()
	var changed []int
	for i := 0; i < n; i++ {
		if fresh || tileChanged(prev, img, tileRect(i, w, h)) {
			changed = append(changed, i)
		}
	}
	enc := encodeTiles(img, changed, b.Quality)
	b.mu.Lock()
	if fresh {
		b.gen++
		b.w, b.h = w, h
		b.ver = make([]uint32, n)
		b.data = make([][]byte, n)
	}
	for k, i := range changed {
		b.ver[i]++
		b.data[i] = enc[k]
	}
	b.prev = img
	b.mu.Unlock()
	return changed
}

// Reset makes the next Update re-encode everything.
func (b *TileBoard) Reset() {
	b.mu.Lock()
	b.prev = nil
	b.mu.Unlock()
}

// Build returns the tiles st is missing (nil when it is up to date) and
// records them as sent. maxBytes > 0 stops early once that much is in the
// message; the rest follows in the next one.
func (b *TileBoard) Build(st *TileState, maxBytes int) []byte {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.ver == nil {
		return nil
	}
	var flags byte
	if st.gen != b.gen || len(st.ver) != len(b.ver) {
		st.gen = b.gen
		st.ver = make([]uint32, len(b.ver))
		flags = 1
	}
	out := make([]byte, 7, 64<<10)
	binary.BigEndian.PutUint16(out[0:], uint16(b.w))
	binary.BigEndian.PutUint16(out[2:], uint16(b.h))
	out[4] = flags
	count := 0
	for i, v := range b.ver {
		if st.ver[i] == v || b.data[i] == nil {
			continue
		}
		if maxBytes > 0 && count > 0 && len(out) > maxBytes {
			break
		}
		out = binary.BigEndian.AppendUint16(out, uint16(i))
		out = binary.BigEndian.AppendUint32(out, uint32(len(b.data[i])))
		out = append(out, b.data[i]...)
		st.ver[i] = v
		count++
	}
	if count == 0 && flags == 0 {
		return nil
	}
	binary.BigEndian.PutUint16(out[5:], uint16(count))
	return out
}

// Pending reports whether st is missing anything.
func (b *TileBoard) Pending(st *TileState) bool {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.ver == nil {
		return false
	}
	if st.gen != b.gen || len(st.ver) != len(b.ver) {
		return true
	}
	for i, v := range b.ver {
		if st.ver[i] != v {
			return true
		}
	}
	return false
}

func encodeTiles(img *image.RGBA, idx []int, quality int) [][]byte {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	enc := make([][]byte, len(idx))
	next := make(chan int, len(idx))
	for k := range idx {
		next <- k
	}
	close(next)
	var wg sync.WaitGroup
	for g := 0; g < max(1, min(len(idx), runtime.NumCPU()-1)); g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var buf bytes.Buffer
			for k := range next {
				buf.Reset()
				jpeg.Encode(&buf, img.SubImage(tileRect(idx[k], w, h)), &jpeg.Options{Quality: quality})
				enc[k] = append([]byte(nil), buf.Bytes()...)
			}
		}()
	}
	wg.Wait()
	return enc
}

// TileCanvas is the student's copy of the teacher's picture.
type TileCanvas struct {
	w, h int
	img  *image.RGBA
}

// Apply draws a MsgBcastTiles message and returns a fresh BGRA copy of
// the whole picture.
func (c *TileCanvas) Apply(p []byte) (pix []byte, w, h int, err error) {
	if len(p) < 7 {
		return nil, 0, 0, errors.New("short tiles message")
	}
	w, h = int(binary.BigEndian.Uint16(p[0:])), int(binary.BigEndian.Uint16(p[2:]))
	flags, count := p[4], int(binary.BigEndian.Uint16(p[5:]))
	if w <= 0 || h <= 0 {
		return nil, 0, 0, errors.New("bad size")
	}
	if flags&1 != 0 || c.img == nil || c.w != w || c.h != h {
		c.w, c.h = w, h
		c.img = image.NewRGBA(image.Rect(0, 0, w, h))
	}
	cols, rows := tilesFor(w, h)
	type job struct {
		idx  int
		data []byte
	}
	jobs := make([]job, 0, count)
	o := 7
	for k := 0; k < count; k++ {
		if o+6 > len(p) {
			return nil, 0, 0, errors.New("bad tiles message")
		}
		i := int(binary.BigEndian.Uint16(p[o:]))
		n := int(binary.BigEndian.Uint32(p[o+2:]))
		o += 6
		if o+n > len(p) || i >= cols*rows {
			return nil, 0, 0, errors.New("bad tiles message")
		}
		jobs = append(jobs, job{i, p[o : o+n]})
		o += n
	}
	// Decode in parallel; tiles never overlap.
	next := make(chan job, len(jobs))
	for _, j := range jobs {
		next <- j
	}
	close(next)
	var wg sync.WaitGroup
	for g := 0; g < max(1, min(len(jobs), runtime.NumCPU())); g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range next {
				t, err := jpeg.Decode(bytes.NewReader(j.data))
				if err != nil {
					continue
				}
				draw.Draw(c.img, tileRect(j.idx, w, h), t, t.Bounds().Min, draw.Src)
			}
		}()
	}
	wg.Wait()
	return ToBGRA(c.img), w, h, nil
}

// ToBGRA returns a BGRA copy of img (what the student window draws).
func ToBGRA(img *image.RGBA) []byte {
	src := img.Pix
	out := make([]byte, len(src))
	parallelRows(img.Bounds().Dy(), func(y0, y1 int) {
		for i := y0 * img.Stride; i < y1*img.Stride && i+3 < len(src); i += 4 {
			out[i], out[i+1], out[i+2], out[i+3] = src[i+2], src[i+1], src[i], 255
		}
	})
	return out
}
