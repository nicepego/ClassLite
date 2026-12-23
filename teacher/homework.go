// ClassLite 電腦教室 v2.6.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"classlite/common"
)

// One "收作業" round. Each student gets a folder named after their seat
// name, e.g. "05 王小明 (PC05)". The manifest remembers which folder
// belongs to which computer, so "發回" sends every student only their own
// folder.

const manifestName = "_ClassLite.json"

// allFolder holds a copy of every hand-in in one place, named
// "05 王小明 - 檔名.docx", so the teacher can look through the whole
// class without opening each student's folder. "個別分派" still uses the
// student folders and skips this one.
const allFolder = "_全部作業（一次看完）"
const noReplyAfter = 90 * time.Second

type hwEntry struct {
	Host    string   `json:"host"`
	Name    string   `json:"name"`
	Folder  string   `json:"folder"`
	State   string   `json:"state"` // waiting | done | empty | offline
	Files   int      `json:"files"`
	Skipped []string `json:"skipped,omitempty"`
}

type hwBatch struct {
	ID      string              `json:"batch"`
	Created time.Time           `json:"created"`
	Entries map[string]*hwEntry `json:"entries"` // key: lower-case host
}

type homework struct {
	mu      sync.Mutex
	base    string
	current *hwBatch
	lastErr string // shown in the panel
}

// newHomework picks where hand-ins are stored: Documents\ClassLite作業,
// or, if Windows will not let us write there (e.g. "受控資料夾存取"
// ransomware protection), a folder next to the teacher program.
func newHomework(channel int, custom string) *homework {
	if custom != "" {
		if writable(custom) {
			log.Printf("作業存放位置（老師指定）：%s", custom)
			return &homework{base: custom}
		}
		log.Printf("老師指定的作業位置無法寫入：%s，改用預設位置", custom)
	}
	var cands []string
	if docs := common.DocumentsDir(); docs != "" {
		cands = append(cands, filepath.Join(docs, "ClassLite作業"))
	}
	if exe, err := os.Executable(); err == nil {
		cands = append(cands, filepath.Join(filepath.Dir(exe), "ClassLite作業"))
	}
	cands = append(cands, filepath.Join(common.LogDir(), "作業"))
	sub := fmt.Sprintf("教室%d", channel)
	for _, c := range cands {
		d := filepath.Join(c, sub)
		if writable(d) {
			log.Printf("作業存放位置：%s", d)
			return &homework{base: d}
		}
		log.Printf("無法寫入 %s，改用下一個位置", d)
	}
	d := filepath.Join(cands[0], sub)
	return &homework{base: d, lastErr: "沒有可以寫入的資料夾來存作業：" + d}
}

func writable(dir string) bool {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false
	}
	t := filepath.Join(dir, ".classlite-test")
	if err := os.WriteFile(t, []byte("ok"), 0o644); err != nil {
		return false
	}
	os.Remove(t)
	return true
}

func (hw *homework) dir(batch string) string { return filepath.Join(hw.base, common.SafeName(batch)) }

func (hw *homework) baseDir() string {
	hw.mu.Lock()
	defer hw.mu.Unlock()
	return hw.base
}

// setHomeworkDir changes where hand-ins are stored (teacher's choice).
func (s *server) setHomeworkDir(dir string) error {
	dir = strings.TrimSpace(dir)
	if dir == "" || !filepath.IsAbs(dir) {
		return fmt.Errorf("請選擇一個完整的資料夾路徑")
	}
	if !writable(dir) {
		return fmt.Errorf("這個資料夾無法寫入，請換一個：%s", dir)
	}
	s.hw.mu.Lock()
	s.hw.base = dir
	s.hw.mu.Unlock()
	s.mu.Lock()
	s.opts.HomeworkDir = dir
	saveOptions(s.channel, s.opts)
	s.mu.Unlock()
	log.Printf("作業存放位置改為：%s", dir)
	return nil
}

// uniqueBatch makes the folder name unique: "第三課作業", "第三課作業 (2)" ...
func (hw *homework) uniqueBatch(name string) string {
	name = common.SafeName(strings.TrimSpace(name))
	try := name
	for i := 2; i < 1000; i++ {
		if _, err := os.Stat(hw.dir(try)); os.IsNotExist(err) {
			return try
		}
		try = fmt.Sprintf("%s (%d)", name, i)
	}
	return try
}

// prepareFolders makes one empty folder per student (named like a
// hand-in) so the teacher can put a different file in each before
// handing it out.
func (s *server) prepareFolders(name string) (string, int, error) {
	defer common.Recover("建立學生資料夾")
	if strings.TrimSpace(name) == "" {
		name = "分派 " + time.Now().Format("2006-01-02 15時04分")
	}
	s.hw.mu.Lock()
	batch := s.hw.uniqueBatch(name)
	b := &hwBatch{ID: batch, Created: time.Now(), Entries: map[string]*hwEntry{}}
	s.hw.mu.Unlock()
	for _, c := range s.snapshot() {
		s.layout.ensure(c.name)
	}
	for _, seat := range s.layout.all() {
		disp := seat.Name
		if disp == "" {
			disp = seat.Host
		}
		b.Entries[strings.ToLower(seat.Host)] = &hwEntry{Host: seat.Host, Name: disp, Folder: folderName(disp, seat.Host), State: "prepared"}
	}
	s.hw.mu.Lock()
	defer s.hw.mu.Unlock()
	dir := s.hw.dir(batch)
	for _, e := range b.Entries {
		if err := os.MkdirAll(filepath.Join(dir, e.Folder), 0o755); err != nil {
			return "", 0, fmt.Errorf("無法建立資料夾：%v", err)
		}
	}
	s.hw.saveLocked(b)
	return dir, len(b.Entries), nil
}

func (hw *homework) saveLocked(b *hwBatch) {
	d := hw.dir(b.ID)
	if err := os.MkdirAll(d, 0o755); err != nil {
		hw.lastErr = "無法建立作業資料夾：" + err.Error()
		log.Print(hw.lastErr)
		return
	}
	data, _ := json.MarshalIndent(b, "", "  ")
	if err := os.WriteFile(filepath.Join(d, manifestName), data, 0o644); err != nil {
		hw.lastErr = "無法寫入作業資料夾：" + err.Error()
		log.Print(hw.lastErr)
	}
}

func folderName(display, host string) string {
	if display == "" || strings.EqualFold(display, host) {
		return common.SafeName(host)
	}
	return common.SafeName(display + " (" + host + ")")
}

// startCollect asks every connected student for the files in their
// desktop "繳交作業" folder.
func (s *server) startCollect(name string, ids []int) (string, int) {
	defer common.Recover("收作業")
	if strings.TrimSpace(name) == "" {
		name = time.Now().Format("2006-01-02 15時04分")
	}
	s.hw.mu.Lock()
	batch := s.hw.uniqueBatch(name)
	s.hw.mu.Unlock()
	b := &hwBatch{ID: batch, Created: time.Now(), Entries: map[string]*hwEntry{}}
	online := s.targets(ids)
	s.hw.mu.Lock()
	s.hw.lastErr = ""
	s.hw.mu.Unlock()
	if len(ids) == 0 {
		for _, seat := range s.layout.all() {
			name := seat.Name
			if name == "" {
				name = seat.Host
			}
			b.Entries[strings.ToLower(seat.Host)] = &hwEntry{Host: seat.Host, Name: name, Folder: folderName(name, seat.Host), State: "offline"}
		}
	}
	for _, c := range online {
		seat := s.layout.get(c.name)
		name := seat.Name
		if name == "" {
			name = c.name
		}
		b.Entries[strings.ToLower(c.name)] = &hwEntry{Host: c.name, Name: name, Folder: folderName(name, c.name), State: "waiting"}
	}
	s.hw.mu.Lock()
	s.hw.current = b
	s.hw.saveLocked(b)
	writeHandInList(b, filepath.Join(s.hw.dir(b.ID), allFolder))
	s.hw.mu.Unlock()
	hb, _ := json.Marshal(common.HomeworkHeader{Batch: batch})
	for _, c := range online {
		c.sendCtrl(common.MsgCollect, hb)
	}
	log.Printf("收作業 %s：%d 台", batch, len(online))
	return batch, len(online)
}

// receiveHomework stores one student's hand-in.
func (s *server) receiveHomework(cl *client, p []byte) {
	defer common.Recover("收到作業")
	h, zipData, err := common.UnpackHeader(p)
	if err != nil {
		return
	}
	key := strings.ToLower(cl.name)
	s.hw.mu.Lock()
	b := s.hw.current
	if b == nil || b.ID != h.Batch {
		s.hw.mu.Unlock()
		return // an old round; ignore
	}
	e := b.Entries[key]
	if e == nil {
		name := s.layout.get(cl.name).Name
		if name == "" {
			name = cl.name
		}
		e = &hwEntry{Host: cl.name, Name: name, Folder: folderName(name, cl.name)}
		b.Entries[key] = e
	}
	dir := filepath.Join(s.hw.dir(b.ID), e.Folder)
	s.hw.mu.Unlock()

	// even when empty, so the teacher can put files in it to send back
	if err := os.MkdirAll(dir, 0o755); err != nil {
		s.hw.mu.Lock()
		s.hw.lastErr = "無法建立 " + e.Folder + " 的資料夾：" + err.Error()
		s.hw.mu.Unlock()
		log.Print(err)
	}
	n := 0
	if len(zipData) > 0 {
		var uerr error
		n, uerr = common.Unzip(zipData, dir)
		if uerr != nil {
			log.Printf("解壓 %s 的作業失敗: %v", e.Folder, uerr)
			s.hw.mu.Lock()
			s.hw.lastErr = "存 " + e.Folder + " 的作業時失敗：" + uerr.Error()
			s.hw.mu.Unlock()
		}
	}

	if n > 0 {
		if err := copyToAll(dir, filepath.Join(s.hw.dir(b.ID), allFolder), e.Name); err != nil {
			log.Printf("複製到全部作業失敗: %v", err)
		}
	}

	s.hw.mu.Lock()
	e.Files, e.Skipped = n, h.Skipped
	e.State = "done"
	if n == 0 {
		e.State = "empty"
	}
	s.hw.saveLocked(b)
	writeHandInList(b, filepath.Join(s.hw.dir(b.ID), allFolder))
	s.hw.mu.Unlock()
	log.Printf("收到作業 %s：%d 個檔案", e.Name, n)
}

type collectSummary struct {
	Batch   string `json:"batch"`
	Total   int    `json:"total"`   // students asked
	Done    int    `json:"done"`    // handed in files
	Empty   int    `json:"empty"`   // folder was empty
	Waiting int    `json:"waiting"` // still uploading
	NoReply int    `json:"noReply"` // waited too long
	Offline int    `json:"offline"` // seat known but PC off
	Files   int    `json:"files"`
	Skipped int    `json:"skipped"` // students with files that could not be read
	Error   string `json:"error,omitempty"`
	Folder  string `json:"folder"`
}

// hwStatus returns the round summary and per-host state for the panel.
func (s *server) hwStatus() (*collectSummary, map[string]*hwEntry) {
	s.hw.mu.Lock()
	defer s.hw.mu.Unlock()
	b := s.hw.current
	if b == nil {
		return nil, nil
	}
	sum := &collectSummary{Batch: b.ID, Error: s.hw.lastErr, Folder: s.hw.dir(b.ID)}
	out := map[string]*hwEntry{}
	late := time.Since(b.Created) > noReplyAfter
	for k, e := range b.Entries {
		c := *e
		if c.State == "waiting" && late {
			c.State = "noreply"
		}
		out[k] = &c
		switch c.State {
		case "done":
			sum.Done++
		case "empty":
			sum.Empty++
		case "waiting":
			sum.Waiting++
		case "noreply":
			sum.NoReply++
		case "offline":
			sum.Offline++
		}
		if c.State != "offline" {
			sum.Total++
		}
		sum.Files += c.Files
		if len(c.Skipped) > 0 {
			sum.Skipped++
		}
	}
	return sum, out
}

type batchInfo struct {
	Batch    string `json:"batch"`
	Path     string `json:"path"`
	Students int    `json:"students"`
}

// batches lists past rounds in the storage folder, newest first.
func (s *server) batches() []batchInfo {
	base := s.hw.baseDir()
	ents, _ := os.ReadDir(base)
	type withTime struct {
		batchInfo
		t time.Time
	}
	var list []withTime
	for _, d := range ents {
		if !d.IsDir() {
			continue
		}
		folders := 0
		sub, _ := os.ReadDir(filepath.Join(base, d.Name()))
		for _, f := range sub {
			if f.IsDir() && f.Name() != allFolder {
				folders++
			}
		}
		info, _ := d.Info()
		t := time.Time{}
		if info != nil {
			t = info.ModTime()
		}
		list = append(list, withTime{batchInfo{Batch: d.Name(), Path: filepath.Join(base, d.Name()), Students: folders}, t})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].t.After(list[j].t) })
	out := []batchInfo{}
	for _, x := range list {
		out = append(out, x.batchInfo)
	}
	return out
}

var hostInParens = regexp.MustCompile(`\(([^()]+)\)\s*$`)

type returnResult struct {
	Sent    []string `json:"sent"`
	Offline []string `json:"offline"`
	Empty   []string `json:"empty"`
	Unknown []string `json:"unknown"` // folders that match no computer
	Files   int      `json:"files"`
}

// returnBatch sends each student only the files in their own folder of
// that round (whatever the teacher put there: graded work, a different
// test version ...).
func (s *server) returnBatch(dir string) (res *returnResult, err error) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("!!! 發回作業發生錯誤: %v", r)
			res, err = nil, fmt.Errorf("發回作業時發生錯誤：%v", r)
		}
	}()
	batch := filepath.Base(dir)
	sub, rerr := os.ReadDir(dir)
	if rerr != nil {
		return nil, fmt.Errorf("找不到這個資料夾：%s", dir)
	}
	folderHost := map[string]string{}
	if data, err := os.ReadFile(filepath.Join(dir, manifestName)); err == nil {
		var b hwBatch
		if json.Unmarshal(data, &b) == nil {
			for _, e := range b.Entries {
				folderHost[strings.ToLower(e.Folder)] = e.Host
			}
		}
	}
	// also accept folders named after the seat name or computer name
	seatHost := map[string]string{}
	for _, seat := range s.layout.all() {
		seatHost[strings.ToLower(seat.Host)] = seat.Host
		if seat.Name != "" {
			seatHost[strings.ToLower(common.SafeName(seat.Name))] = seat.Host
		}
	}
	online := map[string]*client{}
	for _, c := range s.snapshot() {
		online[strings.ToLower(c.name)] = c
	}

	res = &returnResult{Sent: []string{}, Offline: []string{}, Empty: []string{}, Unknown: []string{}}
	for _, f := range sub {
		if !f.IsDir() {
			continue
		}
		name := f.Name()
		if name == allFolder {
			continue
		}
		host := folderHost[strings.ToLower(name)]
		if host == "" {
			if m := hostInParens.FindStringSubmatch(name); m != nil {
				host = m[1]
			} else {
				host = seatHost[strings.ToLower(name)]
			}
		}
		if host == "" {
			res.Unknown = append(res.Unknown, name)
			continue
		}
		c := online[strings.ToLower(host)]
		if c == nil {
			res.Offline = append(res.Offline, name)
			continue
		}
		data, n, _, zerr := common.ZipDir(filepath.Join(dir, name), common.MaxHomework)
		if zerr != nil || n == 0 {
			res.Empty = append(res.Empty, name)
			continue
		}
		c.sendCtrl(common.MsgReturn, common.PackHeader(common.HomeworkHeader{Batch: batch, Files: n}, data))
		res.Sent = append(res.Sent, name)
		res.Files += n
	}
	log.Printf("發回作業 %s：%d 位", batch, len(res.Sent))
	return res, nil
}

// copyToAll copies one student's hand-in into the class-wide folder as
// "<name> - <file>" (sub-folders become " - " too).
func copyToAll(studentDir, all, name string) error {
	if err := os.MkdirAll(all, 0o755); err != nil {
		return err
	}
	prefix := common.SafeName(name)
	return filepath.WalkDir(studentDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		rel, rerr := filepath.Rel(studentDir, path)
		if rerr != nil {
			return nil
		}
		flat := strings.Join(strings.Split(filepath.ToSlash(rel), "/"), " - ")
		return copyFile(path, filepath.Join(all, common.SafeName(prefix+" - "+flat)))
	})
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// writeHandInList keeps "_繳交名單.txt" in the class-wide folder, so the
// teacher sees who has not handed in without leaving that folder.
func writeHandInList(b *hwBatch, all string) {
	var done, empty, missing []string
	for _, e := range b.Entries {
		switch e.State {
		case "done":
			done = append(done, fmt.Sprintf("%s（%d 個檔案）", e.Name, e.Files))
		case "empty":
			empty = append(empty, e.Name)
		default:
			missing = append(missing, e.Name)
		}
	}
	sort.Strings(done)
	sort.Strings(empty)
	sort.Strings(missing)
	var sb strings.Builder
	fmt.Fprintf(&sb, "收作業：%s\r\n更新時間：%s\r\n\r\n", b.ID, time.Now().Format("2006-01-02 15:04"))
	section := func(title string, list []string) {
		fmt.Fprintf(&sb, "【%s】%d 人\r\n", title, len(list))
		for _, x := range list {
			sb.WriteString("  " + x + "\r\n")
		}
		sb.WriteString("\r\n")
	}
	section("已交", done)
	section("資料夾是空的（沒放檔案）", empty)
	section("沒交到（沒開機、沒連線或還在傳）", missing)
	sb.WriteString("要發回批改後的檔案，請放到上一層「每位學生自己的資料夾」裡，再按「個別分派」。\r\n")
	os.MkdirAll(all, 0o755)
	os.WriteFile(filepath.Join(all, "_繳交名單.txt"), append([]byte("\ufeff"), sb.String()...), 0o644)
}
