//go:build windows

// ClassLite 電腦教室 v2.6.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"classlite/common"
)

const (
	exeName = "ClassLiteStudent.exe"
	runKey  = `HKLM\Software\Microsoft\Windows\CurrentVersion\Run`
	runName = "ClassLiteStudent"
	title   = "ClassLite 學生端"
	credit  = "\n\n──────────\nClassLite 電腦教室 v2.5\n© 2026 斗六國中資訊組 王富昌"
)

func installDir() string {
	pf := os.Getenv("ProgramFiles")
	if pf == "" {
		pf = `C:\Program Files`
	}
	return filepath.Join(pf, "ClassLite")
}

func installedExe() string { return filepath.Join(installDir(), exeName) }

// pairKeyPath is where the installed pairing key (public half) is kept.
func pairKeyPath() string { return filepath.Join(installDir(), common.KeyFileName) }

// installPairKey copies classlite-key.txt from next to the installer, if
// there is one. A "解除配對" file removes the key; no file keeps whatever
// this PC already has (so a plain reinstall/update keeps its pairing).
// Returns a line for the "done" message.
func installPairKey() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	src := filepath.Join(filepath.Dir(exe), common.KeyFileName)
	b, err := os.ReadFile(src)
	if err != nil {
		if pub := loadPairKey(); pub != nil {
			return "\n\n🔑 配對金鑰：沿用原本的設定（指紋 " + common.Fingerprint(pub) + "）"
		}
		return ""
	}
	pub, remove, err := common.ParseKeyFile(b)
	if err != nil {
		common.MessageBox(title, "旁邊的 "+common.KeyFileName+" 無法使用："+err.Error()+"\n\n這次不會變更配對金鑰的設定。", common.MB_OK|common.MB_ICONERROR)
		return ""
	}
	if remove {
		os.Remove(pairKeyPath())
		return "\n\n🔑 已取消配對金鑰：同頻道的老師端都能連線。"
	}
	if err := os.WriteFile(pairKeyPath(), []byte(common.KeyFileText(pub)), 0o644); err != nil {
		common.MessageBox(title, "無法寫入配對金鑰："+err.Error(), common.MB_OK|common.MB_ICONERROR)
		return ""
	}
	return "\n\n🔑 已設定配對金鑰（指紋 " + common.Fingerprint(pub) + "）：只會聽從這位老師的老師端。"
}

// handleInstall returns true when this run was an install/uninstall run
// (the caller should then exit).
func handleInstall() bool {
	self, err := os.Executable()
	if err != nil {
		return false
	}
	if len(os.Args) > 1 {
		switch strings.ToLower(os.Args[1]) {
		case "/install":
			ch := common.LoadChannel()
			if len(os.Args) > 2 {
				if n, err := strconv.Atoi(os.Args[2]); err == nil && n >= 1 && n <= 999 {
					ch = n
				}
			}
			doInstall(self, ch)
			return true
		case "/uninstall":
			doUninstall()
			return true
		}
	}
	if strings.EqualFold(filepath.Clean(self), filepath.Clean(installedExe())) {
		return false // normal start from the install folder
	}

	// Started from a download / USB stick: ask what to do.
	def := common.LoadChannel()
	if _, err := os.Stat(installedExe()); err == nil {
		cur := installedChannel()
		r := common.MessageBox(title, fmt.Sprintf("這台電腦已經安裝過學生端（目前是第 %d 間教室／頻道 %d）。\n\n", cur, cur)+
			"「是」：重新安裝（更新版本，或改成別的教室）\n「否」：解除安裝\n「取消」：不做任何事",
			common.MB_YESNOCANCEL|common.MB_ICONQUESTION)
		switch r {
		case common.IDYES:
			if _, fixed := common.ChannelOverride(); !fixed {
				def = cur // keep the current classroom unless the file name says otherwise
			}
			if ch := askChannel("這台電腦屬於第幾間電腦教室（頻道）？\n\n請輸入 1～999 的數字，\n要和這間教室老師端選的頻道一樣。", def); ch > 0 {
				elevate(self, fmt.Sprintf("/install %d", ch))
			}
		case common.IDNO:
			elevate(self, "/uninstall")
		}
		return true
	}
	ch := askChannel("要把這台電腦設定成學生機。\n這台電腦屬於第幾間電腦教室（頻道）？\n請輸入 1～999，要和這間教室老師端的頻道一樣。\n按「確定」後 Windows 會詢問是否允許，請按「是」。", def)
	if ch > 0 {
		elevate(self, fmt.Sprintf("/install %d", ch))
	}
	return true
}

func installedChannel() int {
	b, err := os.ReadFile(filepath.Join(installDir(), "channel.txt"))
	if err != nil {
		return 1
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		return 1
	}
	return n
}

func elevate(self, arg string) {
	if !common.RunElevated(self, arg) {
		common.MessageBox(title, "沒有取得系統管理員權限，未進行任何變更。", common.MB_OK|common.MB_ICONERROR)
	}
}

func killOthers() {
	common.HiddenCmd("taskkill", "/f", "/fi", "IMAGENAME eq "+exeName, "/fi", fmt.Sprintf("PID ne %d", os.Getpid())).Run()
	time.Sleep(800 * time.Millisecond)
}

func doInstall(self string, ch int) {
	removeGuard() // stop the old guard first, or it restarts what we close
	killOthers()
	if err := os.MkdirAll(installDir(), 0o755); err != nil {
		fail(err)
		return
	}
	var err error
	for i := 0; i < 10; i++ { // the old copy may need a moment to let go of the file
		if err = copyFile(self, installedExe()); err == nil {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if err != nil {
		fail(err)
		return
	}
	// The installed copy has a fixed file name, so the classroom number
	// is saved next to it.
	if err := os.WriteFile(filepath.Join(installDir(), "channel.txt"), []byte(strconv.Itoa(ch)), 0o644); err != nil {
		fail(err)
		return
	}
	keyNote := installPairKey()
	err = common.HiddenCmd("reg", "add", runKey, "/v", runName, "/t", "REG_SZ",
		"/d", `"`+installedExe()+`"`, "/f").Run()
	if err != nil {
		fail(err)
		return
	}
	// Let the multicast broadcast picture (v2.5) in. Without this rule the
	// student simply keeps getting the picture over TCP as before.
	common.HiddenCmd("netsh", "advfirewall", "firewall", "delete", "rule", "name=ClassLite-Student").Run()
	common.HiddenCmd("netsh", "advfirewall", "firewall", "add", "rule", "name=ClassLite-Student",
		"dir=in", "action=allow", "program="+installedExe(), "profile=any").Run()
	// explorer.exe starts it as the normal (non-admin) user right away.
	common.HiddenCmd("explorer.exe", installedExe()).Start()
	guardNote := "\n已啟用守護功能：學生關掉學生端時，幾秒內會自動重新啟動。"
	if err := installGuard(installedExe()); err != nil {
		guardNote = "\n（守護功能沒有啟用成功：" + err.Error() + "）"
	}
	common.MessageBox(title, fmt.Sprintf("安裝完成！這台電腦屬於【第 %d 間電腦教室（頻道 %d）】。\n\n學生端已在背景執行", ch, ch)+"，之後每次開機也會自動啟動。\n老師打開老師端就會看到這台電腦。"+guardNote+keyNote+credit,
		common.MB_OK|common.MB_ICONINFO)
}

func doUninstall() {
	removeGuard()
	killOthers()
	sysProxyRestore() // never leave this user without internet
	common.HiddenCmd("reg", "delete", runKey, "/v", runName, "/f").Run()
	common.HiddenCmd("netsh", "advfirewall", "firewall", "delete", "rule", "name=ClassLite-Student").Run()
	var err error
	for i := 0; i < 10; i++ {
		if err = os.RemoveAll(installDir()); err == nil {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if err != nil {
		fail(err)
		return
	}
	common.MessageBox(title, "已解除安裝。", common.MB_OK|common.MB_ICONINFO)
}

func fail(err error) {
	common.MessageBox(title, "發生錯誤：\n"+err.Error(), common.MB_OK|common.MB_ICONERROR)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".new"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

func openFolder(dir string) {
	common.OpenURL(dir)
}
