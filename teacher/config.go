// ClassLite 電腦教室 v2.6.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"sync"
)

// teacherConf is this teacher PC's own memory: which channel it was on
// last time, and a name for each channel (e.g. 3 = "301 電腦教室").
type teacherConf struct {
	Channel int               `json:"channel"`
	Names   map[string]string `json:"names"`
	Recent  []string          `json:"recent,omitempty"`  // websites / programs opened lately
	PairKey string            `json:"pairKey,omitempty"` // v2.6: private pairing key ("" = not used)
}

var confMu sync.Mutex

func confPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, "ClassLite", "老師端.json")
}

func loadConf() teacherConf {
	confMu.Lock()
	defer confMu.Unlock()
	var c teacherConf
	if b, err := os.ReadFile(confPath()); err == nil {
		json.Unmarshal(b, &c)
	}
	if c.Names == nil {
		c.Names = map[string]string{}
	}
	return c
}

func saveConf(c teacherConf) error {
	confMu.Lock()
	defer confMu.Unlock()
	os.MkdirAll(filepath.Dir(confPath()), 0o755)
	b, _ := json.MarshalIndent(c, "", "  ")
	return os.WriteFile(confPath(), b, 0o644)
}

func channelName(c teacherConf, ch int) string { return c.Names[strconv.Itoa(ch)] }
