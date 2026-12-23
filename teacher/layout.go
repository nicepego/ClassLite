// ClassLite 電腦教室 v2.6.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// Seat is what the teacher set for one student PC (keyed by computer
// name): a display name and a grid position. Saved on the teacher PC.
type Seat struct {
	Host string `json:"host"` // original computer name
	Name string `json:"name"` // display name; empty = use computer name
	X    int    `json:"x"`
	Y    int    `json:"y"`
	MAC  string `json:"mac,omitempty"` // for remote wake-up
}

const autoCols = 8 // new PCs fill rows of 8

type layout struct {
	mu    sync.Mutex
	path  string
	seats map[string]*Seat // key: lower-case host
}

func loadLayout(channel int) *layout {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	l := &layout{
		path:  filepath.Join(dir, "ClassLite", fmt.Sprintf("座位-教室%d.json", channel)),
		seats: map[string]*Seat{},
	}
	if b, err := os.ReadFile(l.path); err == nil {
		var list []*Seat
		if json.Unmarshal(b, &list) == nil {
			for _, s := range list {
				if s.Host != "" {
					l.seats[strings.ToLower(s.Host)] = s
				}
			}
		}
	}
	return l
}

func (l *layout) saveLocked() {
	list := make([]*Seat, 0, len(l.seats))
	for _, s := range l.seats {
		list = append(list, s)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Y != list[j].Y {
			return list[i].Y < list[j].Y
		}
		return list[i].X < list[j].X
	})
	b, _ := json.MarshalIndent(list, "", "  ")
	os.MkdirAll(filepath.Dir(l.path), 0o755)
	tmp := l.path + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		os.Rename(tmp, l.path)
	}
}

func (l *layout) occupied() map[[2]int]string {
	m := map[[2]int]string{}
	for k, s := range l.seats {
		m[[2]int{s.X, s.Y}] = k
	}
	return m
}

// ensure gives a newly seen PC a seat in the first free cell.
func (l *layout) ensure(host string) {
	k := strings.ToLower(host)
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.seats[k]; ok {
		return
	}
	occ := l.occupied()
	for i := 0; ; i++ {
		x, y := i%autoCols, i/autoCols
		if _, taken := occ[[2]int{x, y}]; !taken {
			l.seats[k] = &Seat{Host: host, X: x, Y: y}
			break
		}
	}
	l.saveLocked()
}

func (l *layout) get(host string) Seat {
	l.mu.Lock()
	defer l.mu.Unlock()
	if s, ok := l.seats[strings.ToLower(host)]; ok {
		return *s
	}
	return Seat{Host: host, X: -1, Y: -1}
}

func (l *layout) all() []Seat {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]Seat, 0, len(l.seats))
	for _, s := range l.seats {
		out = append(out, *s)
	}
	return out
}

func (l *layout) setMAC(host, mac string) {
	if mac == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if s, ok := l.seats[strings.ToLower(host)]; ok && s.MAC != mac {
		s.MAC = mac
		l.saveLocked()
	}
}

func (l *layout) rename(host, name string) {
	name = strings.TrimSpace(name)
	if len([]rune(name)) > 40 {
		name = string([]rune(name)[:40])
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if s, ok := l.seats[strings.ToLower(host)]; ok {
		if strings.EqualFold(name, s.Host) {
			name = ""
		}
		s.Name = name
		l.saveLocked()
	}
}

// move puts a PC on a cell; whoever sat there swaps to the old cell.
func (l *layout) move(host string, x, y int) {
	if x < 0 || y < 0 || x > 60 || y > 60 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	k := strings.ToLower(host)
	s, ok := l.seats[k]
	if !ok {
		return
	}
	if other, taken := l.occupied()[[2]int{x, y}]; taken && other != k {
		l.seats[other].X, l.seats[other].Y = s.X, s.Y
	}
	s.X, s.Y = x, y
	l.saveLocked()
}

func (l *layout) forget(host string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.seats, strings.ToLower(host))
	l.saveLocked()
}

// autoArrange re-seats everyone in name order, rows of 8. Names stay.
func (l *layout) autoArrange() {
	l.mu.Lock()
	defer l.mu.Unlock()
	keys := make([]string, 0, len(l.seats))
	for k := range l.seats {
		keys = append(keys, k)
	}
	disp := func(k string) string {
		s := l.seats[k]
		if s.Name != "" {
			return strings.ToLower(s.Name)
		}
		return k
	}
	sort.Slice(keys, func(i, j int) bool { return naturalLess(disp(keys[i]), disp(keys[j])) })
	for i, k := range keys {
		l.seats[k].X, l.seats[k].Y = i%autoCols, i/autoCols
	}
	l.saveLocked()
}
