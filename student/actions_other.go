//go:build !windows

// ClassLite 電腦教室 v2.6.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

package main

import (
	"errors"
	"log"
	"os"

	"classlite/common"
)

// Linux stand-ins for tests.

func doPower(c common.PowerCmd) { log.Printf("[電源] %s 延遲 %d 秒", c.Action, c.Delay) }

func openTarget(c common.OpenCmd) error {
	log.Printf("[開啟] %s %s", c.Target, c.Args)
	if c.Target == "notexist.exe" {
		return errors.New("找不到這個檔案或程式")
	}
	return nil
}

func listApps() []common.AppInfo {
	apps := []common.AppInfo{{Exe: "chrome.exe", Title: "YouTube - Google Chrome"}, {Exe: "Scratch 3.exe", Title: "Scratch 3"}}
	if os.Getenv("CLASSLITE_NAME") == "PC02" {
		apps = append(apps, common.AppInfo{Exe: "game.exe", Title: "小遊戲"})
	}
	return apps
}

func closeApps(c common.CloseCmd) {
	for _, e := range c.Exes {
		if common.IsProtectedExe(e) {
			log.Printf("[關閉程式] 略過受保護的 %s", e)
			continue
		}
		log.Printf("[關閉程式] %s 強制=%v", e, c.Force)
	}
}
