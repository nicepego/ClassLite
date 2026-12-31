// ClassLite 電腦教室 v2.8.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

package main

import (
	"crypto/ed25519"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"time"

	"classlite/common"
)

//go:embed index.html
var indexHTML []byte

const maxFileSize = 500 << 20

func (s *server) routes(fwOK *bool) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(indexHTML)
	})

	mux.HandleFunc("/api/version", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]string{"version": common.Version})
	})

	mux.HandleFunc("/api/state", func(w http.ResponseWriter, r *http.Request) {
		type stu struct {
			ID       int      `json:"id"` // 0 = not connected
			Host     string   `json:"host"`
			Name     string   `json:"name"`
			User     string   `json:"user"`
			IP       string   `json:"ip"`
			Ver      int64    `json:"ver"`
			Online   bool     `json:"online"`
			HW       *hwEntry `json:"hw,omitempty"`
			Locked   bool     `json:"locked"`
			Watch    bool     `json:"watching"`
			Demo     bool     `json:"demo"`
			CtrlNote string   `json:"ctrlNote,omitempty"`
			HasMAC   bool     `json:"hasMac"`
			X        int      `json:"x"`
			Y        int      `json:"y"`
		}
		online := map[string]*client{}
		oldStudents := []string{}
		for _, c := range s.snapshot() {
			if studentTooOld(c) {
				v := c.ver
				if v == "" {
					v = "2.1 以前"
				}
				oldStudents = append(oldStudents, s.displayName(c)+"（v"+v+"）")
			}
			k := strings.ToLower(c.name)
			if online[k] == nil {
				online[k] = c
			}
		}
		for _, c := range online {
			s.layout.ensure(c.name) // e.g. a seat removed while the PC was on
		}
		collect, hwState := s.hwStatus()
		list := []stu{}
		for _, seat := range s.layout.all() {
			e := stu{Host: seat.Host, Name: seat.Name, X: seat.X, Y: seat.Y, HW: hwState[strings.ToLower(seat.Host)], HasMAC: seat.MAC != ""}
			if e.Name == "" {
				e.Name = seat.Host
			}
			if c := online[strings.ToLower(seat.Host)]; c != nil {
				c.thumbMu.Lock()
				e.Ver = c.thumbVer
				c.thumbMu.Unlock()
				e.ID, e.User, e.IP, e.Online = c.id, c.user, c.ip, true
				if n, _ := c.ctrlNote.Load().(string); n != "" && c.controlling.Load() {
					e.CtrlNote = n
				}
			}
			list = append(list, e)
		}
		conf := loadConf()
		_, channelFixed := common.ChannelOverride()
		tw, th := common.ScreenSize()
		// most common student resolutions, e.g. "1920×1080 ×30"
		count := map[string]int{}
		for _, c := range s.snapshot() {
			if c.scrW > 0 {
				count[fmt.Sprintf("%d×%d", c.scrW, c.scrH)]++
			}
		}
		screens := []map[string]any{}
		for k, n := range count {
			screens = append(screens, map[string]any{"size": k, "count": n})
		}
		sort.Slice(screens, func(i, j int) bool { return screens[i]["count"].(int) > screens[j]["count"].(int) })
		s.mu.Lock()
		locked, watching, mcast, oldStu, demoName := 0, 0, 0, 0, ""
		for i := range list {
			if c := s.clients[list[i].ID]; c != nil {
				list[i].Locked, list[i].Watch = c.locked, c.watching && c.id != s.bcastSrc
				list[i].Demo = s.bcast && c.id == s.bcastSrc
				if c.locked {
					locked++
				}
				if list[i].Watch {
					watching++
					if c.mcast.Load() && s.opts.Mcast {
						mcast++
					}
					if !tileCapable(c) {
						oldStu++
					}
				}
				if list[i].Demo {
					demoName = list[i].Name
				}
			}
		}
		out := map[string]any{
			"channel":        s.channel,
			"version":        common.Version,
			"channelName":    channelName(conf, s.channel),
			"channelNames":   conf.Names,
			"net":            s.net,
			"oldStudents":    oldStudents,
			"minStudent":     common.MinStudentVersion,
			"allowSites":     s.opts.AllowSites,
			"denySites":      s.opts.DenySites,
			"channelChosen":  conf.Channel > 0 || channelFixed,
			"collect":        collect,
			"broadcasting":   s.bcast,
			"windowed":       s.bcastW,
			"quality":        s.opts.Quality,
			"mcast":          s.opts.Mcast,
			"fit":            s.opts.Fit,
			"teacherScreen":  fmt.Sprintf("%d×%d", tw, th),
			"studentScreens": screens,
			"locked":         locked > 0,
			"lockedCount":    locked,
			"lockAll":        s.lockAll,
			"watchingCount":  watching,
			"mcastCount":     mcast,
			"oldCount":       oldStu,
			"bcastAll":       s.bcastAll,
			"demoName":       demoName,
			"lockText":       s.opts.LockText,
			"countdown":      s.countdownState(),
			"guarded":        s.guardEvents(),
			"firewallOK":     *fwOK,
			"online":         len(s.clients),
			"students":       list,
		}
		s.mu.Unlock()
		s.mu.Lock()
		dups := []string{}
		for n, t := range s.dupNames {
			still := 0
			for _, c := range s.clients {
				if strings.EqualFold(c.name, n) || strings.HasPrefix(strings.ToLower(c.name), n+" (") {
					still++
				}
			}
			if still < 2 && time.Since(t) > time.Minute {
				delete(s.dupNames, n)
				continue
			}
			dups = append(dups, n)
		}
		s.mu.Unlock()
		sort.Strings(dups)
		out["dupNames"] = dups
		s.mu.Lock()
		out["bcastWindow"] = s.bcastWinTitle
		out["bcastWindowHwnd"] = s.bcastWin
		out["windowNote"] = s.winNote
		s.mu.Unlock()
		out["pairing"] = s.pairState()
		out["backup"] = backupStatus()
		ce, _ := s.capErr.Load().(string)
		out["captureError"] = ce
		writeJSON(w, out)
	})

	mux.HandleFunc("/api/thumb", func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.URL.Query().Get("id"))
		s.mu.Lock()
		c := s.clients[id]
		s.mu.Unlock()
		if c == nil {
			http.NotFound(w, r)
			return
		}
		c.thumbMu.Lock()
		img := c.thumb
		c.thumbMu.Unlock()
		if img == nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(img)
	})

	post := func(path string, h func(w http.ResponseWriter, r *http.Request)) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || !sameOrigin(r) {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			h(w, r)
		})
	}

	type seatReq struct {
		Host string `json:"host"`
		Name string `json:"name"`
		X    int    `json:"x"`
		Y    int    `json:"y"`
	}
	readSeat := func(r *http.Request) (seatReq, bool) {
		var q seatReq
		err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&q)
		return q, err == nil && q.Host != ""
	}
	post("/api/options", func(w http.ResponseWriter, r *http.Request) {
		var o options
		if json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&o) == nil {
			s.setOptions(o)
		}
		writeJSON(w, map[string]bool{"ok": true})
	})
	type actReq struct {
		ID      int      `json:"id"`  // one student (from the enlarged view)
		IDs     []int    `json:"ids"` // selected students; empty = whole class
		Action  string   `json:"action"`
		Delay   int      `json:"delay"`
		Target  string   `json:"target"`
		Args    string   `json:"args"`
		Exes    []string `json:"exes"`
		Force   bool     `json:"force"`
		Text    string   `json:"text"`
		Seconds int      `json:"seconds"`
		Label   string   `json:"label"`
		Hosts   []string `json:"hosts"` // wake-up: seats by computer name
	}
	readAct := func(r *http.Request) actReq {
		var q actReq
		json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&q)
		if q.ID > 0 {
			q.IDs = []int{q.ID}
		}
		return q
	}
	post("/api/net", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Mode  string   `json:"mode"`
			Sites []string `json:"sites"`
		}
		json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&q)
		if err := s.setNet(q.Mode, q.Sites); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, map[string]int{"students": len(s.snapshot())})
	})
	post("/api/notice", func(w http.ResponseWriter, r *http.Request) {
		q := readAct(r)
		n, err := s.notice(q.IDs, q.Text)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, map[string]int{"students": n})
	})
	post("/api/locktext", func(w http.ResponseWriter, r *http.Request) {
		q := readAct(r)
		s.setLockText(q.Text)
		writeJSON(w, map[string]bool{"ok": true})
	})
	post("/api/countdown", func(w http.ResponseWriter, r *http.Request) {
		q := readAct(r)
		n, err := s.startCountdown(q.IDs, q.Seconds, q.Label)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, map[string]int{"students": n})
	})
	post("/api/wake", func(w http.ResponseWriter, r *http.Request) {
		q := readAct(r)
		res, err := s.wake(q.Hosts)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, res)
	})
	post("/api/guard/clear", func(w http.ResponseWriter, r *http.Request) {
		s.clearGuardEvents()
		writeJSON(w, map[string]bool{"ok": true})
	})
	post("/api/power", func(w http.ResponseWriter, r *http.Request) {
		q := readAct(r)
		n, err := s.power(q.IDs, q.Action, q.Delay)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, map[string]int{"students": n})
	})
	post("/api/open", func(w http.ResponseWriter, r *http.Request) {
		q := readAct(r)
		n, err := s.openOnStudents(q.IDs, q.Target, q.Args)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, map[string]int{"students": n})
	})
	mux.HandleFunc("/api/open/result", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, s.openResult())
	})
	mux.HandleFunc("/api/open/recent", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"recent": loadConf().Recent})
	})
	post("/api/apps/scan", func(w http.ResponseWriter, r *http.Request) {
		q := readAct(r)
		writeJSON(w, map[string]int{"students": s.scanApps(q.IDs)})
	})
	mux.HandleFunc("/api/apps", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, s.appSummary())
	})
	post("/api/apps/close", func(w http.ResponseWriter, r *http.Request) {
		q := readAct(r)
		writeJSON(w, map[string]int{"students": s.closeOnStudents(q.IDs, q.Exes, q.Force)})
	})
	mux.HandleFunc("/api/browsers", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"exes": common.Browsers})
	})
	post("/api/snapshot", func(w http.ResponseWriter, r *http.Request) {
		q := readAct(r)
		dir, n := s.takeSnapshots(q.IDs)
		writeJSON(w, map[string]any{"students": n, "dir": dir})
	})
	mux.HandleFunc("/api/snapshot/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, s.snapStatus())
	})
	post("/api/channel", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Channel int    `json:"channel"`
			Name    string `json:"name"`
		}
		json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&q)
		if q.Channel < 1 || q.Channel > 999 {
			http.Error(w, "頻道要是 1～999 的數字", http.StatusBadRequest)
			return
		}
		c := loadConf()
		c.Channel = q.Channel // remembered even when it is the current one
		key := strconv.Itoa(q.Channel)
		if name := strings.TrimSpace(q.Name); name != "" {
			c.Names[key] = name
		} else {
			delete(c.Names, key)
		}
		saveConf(c)
		s.mu.Lock()
		same := q.Channel == s.channel
		s.mu.Unlock()
		writeJSON(w, map[string]any{"restart": !same})
		if !same {
			go s.switchChannel(q.Channel)
		}
	})
	post("/api/homework/gather", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Name string `json:"name"`
			IDs  []int  `json:"ids"`
		}
		json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&q)
		batch, n := s.startCollect(q.Name, q.IDs)
		writeJSON(w, map[string]any{"batch": batch, "students": n})
	})
	post("/api/homework/dismiss", func(w http.ResponseWriter, r *http.Request) {
		s.hw.mu.Lock()
		s.hw.current = nil
		s.hw.mu.Unlock()
		writeJSON(w, map[string]bool{"ok": true})
	})
	mux.HandleFunc("/api/batches", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"batches": s.batches(), "folder": s.hw.baseDir()})
	})
	post("/api/return", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Path string `json:"path"`
		}
		json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&q)
		if q.Path == "" || !filepath.IsAbs(q.Path) {
			http.Error(w, "請先選擇要分派的資料夾", http.StatusBadRequest)
			return
		}
		res, err := s.returnBatch(q.Path)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, res)
	})
	post("/api/pick-folder", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Title   string `json:"title"`
			Initial string `json:"initial"`
		}
		json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&q)
		if q.Initial == "" {
			q.Initial = s.hw.baseDir()
		}
		p, ok := pickFolder(q.Title, q.Initial)
		writeJSON(w, map[string]any{"path": p, "ok": ok})
	})
	post("/api/homework/location", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Path string `json:"path"`
		}
		json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&q)
		if err := s.setHomeworkDir(q.Path); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, map[string]any{"path": s.hw.baseDir()})
	})
	post("/api/homework/prepare", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Name string `json:"name"`
		}
		json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&q)
		dir, n, err := s.prepareFolders(q.Name)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		common.OpenURL(dir)
		writeJSON(w, map[string]any{"path": dir, "students": n})
	})
	post("/api/open-folder", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Batch string `json:"batch"`
			Path  string `json:"path"`
			All   bool   `json:"all"` // the class-wide "全部作業" folder
		}
		json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&q)
		d := s.hw.baseDir()
		if q.Path != "" && filepath.IsAbs(q.Path) {
			d = q.Path
		} else if q.Batch != "" {
			d = s.hw.dir(q.Batch)
			if q.All {
				d = filepath.Join(d, allFolder)
			}
		}
		os.MkdirAll(d, 0o755)
		common.OpenURL(d)
		writeJSON(w, map[string]bool{"ok": true})
	})
	post("/api/rename", func(w http.ResponseWriter, r *http.Request) {
		if q, ok := readSeat(r); ok {
			s.layout.rename(q.Host, q.Name)
		}
		writeJSON(w, map[string]bool{"ok": true})
	})
	post("/api/move", func(w http.ResponseWriter, r *http.Request) {
		if q, ok := readSeat(r); ok {
			s.layout.move(q.Host, q.X, q.Y)
		}
		writeJSON(w, map[string]bool{"ok": true})
	})
	post("/api/forget", func(w http.ResponseWriter, r *http.Request) {
		if q, ok := readSeat(r); ok {
			s.layout.forget(q.Host)
		}
		writeJSON(w, map[string]bool{"ok": true})
	})
	post("/api/arrange", func(w http.ResponseWriter, r *http.Request) {
		s.layout.autoArrange()
		writeJSON(w, map[string]bool{"ok": true})
	})

	post("/api/broadcast", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			IDs  []int `json:"ids"`
			Src  int   `json:"src"`  // demo: show this student's screen
			Keep bool  `json:"keep"` // only switch full screen / window
		}
		json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&q)
		s.setBroadcast(r.URL.Query().Get("on") == "1", r.URL.Query().Get("win") == "1", q.IDs, q.Src, q.Keep)
		writeJSON(w, map[string]bool{"ok": true})
	})

	post("/api/lock", func(w http.ResponseWriter, r *http.Request) {
		q := readAct(r)
		s.setLock(r.URL.Query().Get("on") == "1", q.IDs)
		writeJSON(w, map[string]bool{"ok": true})
	})

	post("/api/focus", func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.URL.Query().Get("id"))
		s.mu.Lock()
		c := s.clients[id]
		s.mu.Unlock()
		if c != nil {
			c.focusUntil.Store(time.Now().Add(3 * time.Second).UnixMilli())
		}
		writeJSON(w, map[string]bool{"ok": c != nil})
	})

	// Remote control (v2.8). The panel repeats on=true every few seconds
	// while it controls a student; the student stops by itself if that ends.
	post("/api/control", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			ID int  `json:"id"`
			On bool `json:"on"`
		}
		if json.NewDecoder(r.Body).Decode(&q) != nil {
			http.Error(w, "bad request", 400)
			return
		}
		s.mu.Lock()
		c := s.clients[q.ID]
		locked, watching := false, false
		if c != nil {
			locked, watching = c.locked, c.watching
		}
		s.mu.Unlock()
		if c == nil {
			http.Error(w, "這台學生機已離線", 404)
			return
		}
		if q.On && common.VersionLess(c.ver, "2.8") {
			http.Error(w, "這台學生端是 v"+c.ver+"，要更新到 v2.8 以後才能遠端操控", 400)
			return
		}
		if q.On && (locked || watching) {
			http.Error(w, "這台正在黑屏或看廣播，鍵盤滑鼠是鎖住的，請先解除再操控", 400)
			return
		}
		b := byte(0)
		if q.On {
			b = 1
			c.focusUntil.Store(time.Now().Add(3 * time.Second).UnixMilli())
		}
		if !q.On {
			c.ctrlNote.Store("")
		}
		if c.controlling.Swap(q.On) != q.On {
			if q.On {
				log.Printf("[操控] 開始遠端操控 %s", c.name)
			} else {
				log.Printf("[操控] 停止遠端操控 %s", c.name)
			}
		}
		c.sendCtrl(common.MsgControl, []byte{b})
		writeJSON(w, map[string]bool{"ok": true})
	})
	post("/api/input", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		var q struct {
			ID     int                 `json:"id"`
			Events []common.InputEvent `json:"events"`
		}
		if json.NewDecoder(r.Body).Decode(&q) != nil || len(q.Events) == 0 {
			http.Error(w, "bad request", 400)
			return
		}
		s.mu.Lock()
		c := s.clients[q.ID]
		s.mu.Unlock()
		if c == nil || !c.controlling.Load() {
			http.Error(w, "沒有在操控這台", 409)
			return
		}
		b, _ := json.Marshal(q.Events)
		c.sendCtrl(common.MsgInput, b)
		writeJSON(w, map[string]bool{"ok": true})
	})

	post("/api/send", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 2*maxFileSize)
		// ?id=N or ?ids=1,2,3: only these students
		var only []*client
		var want []int
		for _, part := range strings.Split(r.URL.Query().Get("ids")+","+r.URL.Query().Get("id"), ",") {
			if id, err := strconv.Atoi(strings.TrimSpace(part)); err == nil && id > 0 {
				want = append(want, id)
			}
		}
		if len(want) > 0 {
			only = s.targets(want)
			if len(only) == 0 {
				http.Error(w, "選取的學生機都已離線", http.StatusNotFound)
				return
			}
		}
		mr, err := r.MultipartReader()
		if err != nil {
			http.Error(w, "bad upload", http.StatusBadRequest)
			return
		}
		files := 0
		var names []string
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				http.Error(w, "上傳中斷", http.StatusBadRequest)
				return
			}
			if part.FileName() == "" {
				continue
			}
			data, err := io.ReadAll(io.LimitReader(part, maxFileSize+1))
			if err != nil {
				http.Error(w, "上傳中斷", http.StatusBadRequest)
				return
			}
			if len(data) > maxFileSize {
				http.Error(w, part.FileName()+" 超過 500 MB", http.StatusRequestEntityTooLarge)
				return
			}
			if only != nil {
				fb := common.EncodeFile(part.FileName(), data)
				for _, c := range only {
					c.sendCtrl(common.MsgFile, fb)
				}
			} else {
				s.toAll(common.MsgFile, common.EncodeFile(part.FileName(), data))
			}
			files++
			names = append(names, part.FileName())
		}
		n := len(s.snapshot())
		if only != nil {
			n = len(only)
		}
		writeJSON(w, map[string]any{"files": files, "students": n, "names": names})
	})

	post("/api/firewall", func(w http.ResponseWriter, r *http.Request) {
		*fwOK = ensureFirewall()
		writeJSON(w, map[string]bool{"ok": *fwOK})
	})

	// Pairing key (optional): turn on/off, and write the file for students.
	post("/api/pairkey", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Action string `json:"action"` // on | off | file | unpair-file
		}
		if json.NewDecoder(r.Body).Decode(&q) != nil {
			http.Error(w, "bad request", 400)
			return
		}
		writeKeyFile := func(text string) (string, error) {
			dir := filepath.Join(common.DesktopDir(), "ClassLite配對金鑰")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return "", err
			}
			p := filepath.Join(dir, common.KeyFileName)
			if err := os.WriteFile(p, append([]byte("\uFEFF"), text...), 0o644); err != nil {
				return "", err
			}
			common.OpenURL(dir)
			return p, nil
		}
		switch q.Action {
		case "on":
			k, err := common.NewPairKey()
			if err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
			c := loadConf()
			c.PairKey = k
			if err := saveConf(c); err != nil {
				http.Error(w, "無法儲存："+err.Error(), 500)
				return
			}
			priv := common.PrivFromText(k)
			s.mu.Lock()
			s.pairPriv = priv
			s.mu.Unlock()
			log.Printf("啟用配對金鑰 %s", common.Fingerprint(priv.Public().(ed25519.PublicKey)))
			p, err := writeKeyFile(common.KeyFileText(priv.Public().(ed25519.PublicKey)))
			if err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
			writeJSON(w, map[string]any{"ok": true, "path": p})
		case "off":
			c := loadConf()
			c.PairKey = ""
			if err := saveConf(c); err != nil {
				http.Error(w, "無法儲存："+err.Error(), 500)
				return
			}
			s.mu.Lock()
			s.pairPriv = nil
			s.mu.Unlock()
			log.Printf("停用配對金鑰")
			writeJSON(w, map[string]any{"ok": true})
		case "file":
			s.mu.Lock()
			priv := s.pairPriv
			s.mu.Unlock()
			if priv == nil {
				http.Error(w, "還沒有啟用配對金鑰", 400)
				return
			}
			p, err := writeKeyFile(common.KeyFileText(priv.Public().(ed25519.PublicKey)))
			if err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
			writeJSON(w, map[string]any{"ok": true, "path": p})
		case "unpair-file":
			p, err := writeKeyFile(common.UnpairFileText())
			if err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
			writeJSON(w, map[string]any{"ok": true, "path": p})
		default:
			http.Error(w, "bad action", 400)
		}
	})

	// Broadcast one window (v2.7): list windows, and choose one (hwnd 0 = whole screen).
	mux.HandleFunc("/api/windows", func(w http.ResponseWriter, r *http.Request) {
		skip := []uint32{}
		if p := panelPID.Load(); p > 0 {
			skip = append(skip, uint32(p))
		}
		list := common.ListWindows(skip...)
		out := make([]common.WindowInfo, 0, len(list))
		for _, x := range list {
			if strings.HasPrefix(x.Title, "ClassLite") { // the control panel itself
				continue
			}
			out = append(out, x)
		}
		writeJSON(w, out)
	})
	post("/api/bcast-window", func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Hwnd  uint64 `json:"hwnd"`
			Title string `json:"title"`
		}
		if json.NewDecoder(r.Body).Decode(&q) != nil {
			http.Error(w, "bad request", 400)
			return
		}
		if q.Hwnd != 0 {
			if _, _, _, _, err := common.WindowBounds(uintptr(q.Hwnd)); err != nil {
				http.Error(w, "這個視窗已經關閉了，請重新選擇", 400)
				return
			}
		}
		s.mu.Lock()
		s.bcastWin, s.bcastWinTitle, s.winNote = uintptr(q.Hwnd), q.Title, ""
		if q.Hwnd == 0 {
			s.bcastWinTitle = ""
		}
		s.mu.Unlock()
		if q.Hwnd == 0 {
			log.Printf("[廣播] 範圍：整個螢幕")
		} else {
			log.Printf("[廣播] 範圍：視窗「%s」", q.Title)
		}
		writeJSON(w, map[string]any{"ok": true})
	})

	// Settings backup: back up now and show the folder.
	post("/api/backup", func(w http.ResponseWriter, r *http.Request) {
		backupOnce()
		d := backupDir()
		if d == "" {
			http.Error(w, "找不到可以備份的位置", 500)
			return
		}
		common.OpenURL(d)
		writeJSON(w, map[string]any{"ok": true, "dir": d})
	})

	post("/api/quit", func(w http.ResponseWriter, r *http.Request) {
		quitting.Store(true)
		s.setNet(common.NetOff, nil)
		s.release(nil)
		writeJSON(w, map[string]bool{"ok": true})
		go func() {
			time.Sleep(1500 * time.Millisecond)
			closePanel()
			os.Exit(0)
		}()
	})

	// Only answer requests addressed to this PC itself (blocks DNS rebinding).
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := r.Host
		if i := strings.LastIndex(h, ":"); i >= 0 {
			h = h[:i]
		}
		if h != "127.0.0.1" && h != "localhost" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		defer func() {
			if rec := recover(); rec != nil {
				log.Printf("!!! %s 發生錯誤: %v\n%s", r.URL.Path, rec, debug.Stack())
				http.Error(w, fmt.Sprintf("老師端內部錯誤：%v", rec), http.StatusInternalServerError)
			}
		}()
		mux.ServeHTTP(w, r)
	})
}

// sameOrigin blocks other web pages from poking the panel.
func sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return true
	}
	return strings.HasPrefix(o, "http://127.0.0.1:") || strings.HasPrefix(o, "http://localhost:")
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}
