// ClassLite 電腦教室 v2.6.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

package main

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"classlite/common"
)

// ---- targets: everyone, or one student ----

// targets: the selected students, or everyone when ids is empty.
func (s *server) targets(ids []int) []*client {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.resolveLocked(ids)
}

func (s *server) sendJSON(ids []int, t byte, v any) int {
	b, _ := json.Marshal(v)
	list := s.targets(ids)
	for _, c := range list {
		c.sendCtrl(t, b)
	}
	return len(list)
}

// ---- ⏻ power ----

func (s *server) power(ids []int, action string, delay int) (int, error) {
	switch action {
	case "shutdown", "restart", "logoff", "abort":
	default:
		return 0, fmt.Errorf("不明的動作")
	}
	if delay < 0 || delay > 600 {
		delay = 0
	}
	if action != "abort" {
		s.release(ids) // a black / broadcast screen would hide the warning
	}
	n := s.sendJSON(ids, common.MsgPower, common.PowerCmd{Action: action, Delay: delay})
	log.Printf("電源 %s %d 秒 → %d 台", action, delay, n)
	return n, nil
}

// ---- 🌐 open ----

func normalizeTarget(t string) string {
	t = strings.TrimSpace(strings.Trim(strings.TrimSpace(t), `"`))
	low := strings.ToLower(t)
	if strings.HasPrefix(low, "www.") {
		return "https://" + t
	}
	return t
}

type openRound struct {
	mu      sync.Mutex
	id      int
	asked   map[int]string // client id -> display name
	results map[int]common.OpenResult
	old     []string // too old to understand "open"
}

func (s *server) displayName(c *client) string {
	if n := s.layout.get(c.name).Name; n != "" {
		return n
	}
	return c.name
}

func studentTooOld(c *client) bool {
	return c.ver == "" || common.VersionLess(c.ver, common.MinStudentVersion)
}

func (s *server) openOnStudents(ids []int, target, args string) (int, error) {
	target = normalizeTarget(target)
	if target == "" {
		return 0, fmt.Errorf("請輸入網址或程式")
	}
	list := s.targets(ids)
	s.opens.mu.Lock()
	s.opens.id++
	rid := s.opens.id
	s.opens.asked = map[int]string{}
	s.opens.results = map[int]common.OpenResult{}
	s.opens.old = nil
	for _, c := range list {
		if c.ver == "" { // before 2.0 there was no "open" at all
			s.opens.old = append(s.opens.old, s.displayName(c))
			continue
		}
		s.opens.asked[c.id] = s.displayName(c)
	}
	s.opens.mu.Unlock()
	b, _ := json.Marshal(common.OpenCmd{ID: rid, Target: target, Args: strings.TrimSpace(args)})
	for _, c := range list {
		c.sendCtrl(common.MsgOpen, b)
	}
	n := len(list)
	c := loadConf()
	entry := target
	if args != "" {
		entry = target + " ||| " + strings.TrimSpace(args)
	}
	recent := []string{entry}
	for _, r := range c.Recent {
		if r != entry && len(recent) < 10 {
			recent = append(recent, r)
		}
	}
	c.Recent = recent
	saveConf(c)
	log.Printf("開啟 %s → %d 台", target, n)
	return n, nil
}

func (s *server) receiveOpenResult(cl *client, p []byte) {
	var r common.OpenResult
	if json.Unmarshal(p, &r) != nil {
		return
	}
	s.opens.mu.Lock()
	defer s.opens.mu.Unlock()
	if r.ID == s.opens.id && s.opens.results != nil {
		s.opens.results[cl.id] = r
	}
}

type failInfo struct {
	Name  string `json:"name"`
	Error string `json:"error"`
}

func (s *server) openResult() map[string]any {
	s.opens.mu.Lock()
	defer s.opens.mu.Unlock()
	ok := 0
	failed := []failInfo{}
	noReply := []string{}
	for id, name := range s.opens.asked {
		r, got := s.opens.results[id]
		switch {
		case !got:
			noReply = append(noReply, name)
		case r.OK:
			ok++
		default:
			failed = append(failed, failInfo{name, r.Error})
		}
	}
	sort.Strings(noReply)
	sort.Slice(failed, func(i, j int) bool { return failed[i].Name < failed[j].Name })
	old := append([]string{}, s.opens.old...)
	sort.Strings(old)
	return map[string]any{"ok": ok, "failed": failed, "noReply": noReply, "old": old}
}

// ---- ✖ programs ----

type appScan struct {
	mu      sync.Mutex
	started time.Time
	asked   int
	results map[int][]common.AppInfo // client id -> windows
	names   map[int]string
}

func (s *server) scanApps(ids []int) int {
	s.apps.mu.Lock()
	s.apps.started = time.Now()
	s.apps.results = map[int][]common.AppInfo{}
	s.apps.names = map[int]string{}
	list := s.targets(ids)
	s.apps.asked = len(list)
	s.apps.mu.Unlock()
	for _, c := range list {
		c.sendCtrl(common.MsgListApps, nil)
	}
	return len(list)
}

func (s *server) receiveApps(cl *client, p []byte) {
	var list []common.AppInfo
	if json.Unmarshal(p, &list) != nil {
		return
	}
	name := s.layout.get(cl.name).Name
	if name == "" {
		name = cl.name
	}
	s.apps.mu.Lock()
	if s.apps.results != nil {
		s.apps.results[cl.id] = list
		s.apps.names[cl.id] = name
	}
	s.apps.mu.Unlock()
}

type appRow struct {
	Exe      string   `json:"exe"`
	Count    int      `json:"count"`    // how many PCs have it open
	Titles   []string `json:"titles"`   // a few window titles
	Students []string `json:"students"` // who has it open
}

func (s *server) appSummary() map[string]any {
	s.apps.mu.Lock()
	defer s.apps.mu.Unlock()
	rows := map[string]*appRow{}
	for id, list := range s.apps.results {
		seen := map[string]bool{}
		for _, a := range list {
			k := strings.ToLower(a.Exe)
			r := rows[k]
			if r == nil {
				r = &appRow{Exe: a.Exe}
				rows[k] = r
			}
			if !seen[k] {
				seen[k] = true
				r.Count++
				r.Students = append(r.Students, s.apps.names[id])
			}
			if len(r.Titles) < 4 && a.Title != "" {
				dup := false
				for _, t := range r.Titles {
					dup = dup || t == a.Title
				}
				if !dup {
					r.Titles = append(r.Titles, a.Title)
				}
			}
		}
	}
	out := []*appRow{}
	for _, r := range rows {
		sort.Strings(r.Students)
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return strings.ToLower(out[i].Exe) < strings.ToLower(out[j].Exe)
	})
	return map[string]any{"apps": out, "asked": s.apps.asked, "answered": len(s.apps.results)}
}

func (s *server) closeOnStudents(ids []int, exes []string, force bool) int {
	var ok []string
	for _, e := range exes {
		e = strings.TrimSpace(e)
		if e == "" {
			continue
		}
		if !strings.HasSuffix(strings.ToLower(e), ".exe") {
			e += ".exe"
		}
		if !common.IsProtectedExe(e) {
			ok = append(ok, e)
		}
	}
	if len(ok) == 0 {
		return 0
	}
	n := s.sendJSON(ids, common.MsgCloseApps, common.CloseCmd{Exes: ok, Force: force})
	log.Printf("關閉程式 %v 強制=%v → %d 台", ok, force, n)
	return n
}

// ---- 📷 screenshots ----

type snapRound struct {
	mu       sync.Mutex
	batch    string
	dir      string
	asked    int
	received int
	started  time.Time
}

func (s *server) snapBase() string {
	docs := common.DocumentsDir()
	cands := []string{}
	if docs != "" {
		cands = append(cands, filepath.Join(docs, "ClassLite截圖"))
	}
	if exe, err := os.Executable(); err == nil {
		cands = append(cands, filepath.Join(filepath.Dir(exe), "ClassLite截圖"))
	}
	cands = append(cands, filepath.Join(common.LogDir(), "截圖"))
	sub := fmt.Sprintf("頻道%d", s.channel)
	for _, c := range cands {
		if d := filepath.Join(c, sub); writable(d) {
			return d
		}
	}
	return filepath.Join(cands[0], sub)
}

func (s *server) takeSnapshots(ids []int) (string, int) {
	batch := time.Now().Format("2006-01-02 15時04分05秒")
	dir := filepath.Join(s.snapBase(), batch)
	os.MkdirAll(dir, 0o755)
	s.snap.mu.Lock()
	s.snap.batch, s.snap.dir, s.snap.received, s.snap.started = batch, dir, 0, time.Now()
	s.snap.mu.Unlock()
	n := s.sendJSON(ids, common.MsgSnapReq, common.SnapReq{Batch: batch})
	s.snap.mu.Lock()
	s.snap.asked = n
	s.snap.mu.Unlock()
	log.Printf("截圖 %s → %d 台", batch, n)
	return dir, n
}

func (s *server) receiveSnapshot(cl *client, p []byte) {
	defer common.Recover("存截圖")
	h, img, err := common.UnpackHeader(p)
	if err != nil || len(img) == 0 {
		return
	}
	s.snap.mu.Lock()
	dir, batch := s.snap.dir, s.snap.batch
	s.snap.mu.Unlock()
	if h.Batch != batch || dir == "" {
		return
	}
	name := s.layout.get(cl.name).Name
	file := folderName(name, cl.name) + ".jpg"
	if err := os.WriteFile(filepath.Join(dir, file), img, 0o644); err != nil {
		log.Printf("存截圖失敗 %s: %v", file, err)
		return
	}
	s.snap.mu.Lock()
	if s.snap.batch == batch {
		s.snap.received++
	}
	s.snap.mu.Unlock()
}

func (s *server) snapStatus() map[string]any {
	s.snap.mu.Lock()
	defer s.snap.mu.Unlock()
	return map[string]any{"batch": s.snap.batch, "dir": s.snap.dir, "asked": s.snap.asked, "received": s.snap.received}
}
