// ClassLite 電腦教室 v2.6.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// options are the teacher's broadcast picture settings, saved per classroom.
type options struct {
	Quality string `json:"quality"` // auto | 1280 | 1600 | full
	Fit     string `json:"fit"`     // fit (keep shape, black bars) | stretch (fill screen)
	// Mcast: send the picture by multicast (only for a classroom network
	// of its own; off by default because on a flat network the switches
	// copy multicast to every port, Wi-Fi access points included).
	Mcast bool `json:"mcast"`
	// HomeworkDir is where hand-ins are stored; empty = Documents\ClassLite作業\教室N
	HomeworkDir string `json:"homeworkDir,omitempty"`
	// site lists for 網路管制
	AllowSites []string `json:"allowSites,omitempty"`
	DenySites  []string `json:"denySites,omitempty"`
	LockText   string   `json:"lockText,omitempty"` // shown on the black screen
}

func (o options) normalized() options {
	switch o.Quality {
	case "auto", "1280", "1600", "full":
	default:
		o.Quality = "auto"
	}
	if o.Fit != "stretch" {
		o.Fit = "fit"
	}
	return o
}

func optionsPath(channel int) string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, "ClassLite", fmt.Sprintf("設定-教室%d.json", channel))
}

func loadOptions(channel int) options {
	var o options
	if b, err := os.ReadFile(optionsPath(channel)); err == nil {
		json.Unmarshal(b, &o)
	}
	return o.normalized()
}

func saveOptions(channel int, o options) {
	p := optionsPath(channel)
	os.MkdirAll(filepath.Dir(p), 0o755)
	b, _ := json.MarshalIndent(o, "", "  ")
	os.WriteFile(p, b, 0o644)
}
