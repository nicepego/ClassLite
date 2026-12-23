//go:build windows

// ClassLite 電腦教室 v2.6.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

package main

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"classlite/common"
)

// The Windows proxy setting of the signed-in user (no admin rights needed):
// HKCU\Software\Microsoft\Windows\CurrentVersion\Internet Settings

const inetKey = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`

var (
	advapi32           = syscall.NewLazyDLL("advapi32.dll")
	pRegSetValueExW    = advapi32.NewProc("RegSetValueExW")
	pRegDeleteValueW   = advapi32.NewProc("RegDeleteValueW")
	pInternetSetOption = syscall.NewLazyDLL("wininet.dll").NewProc("InternetSetOptionW")
)

type proxyBackup struct {
	Enable     *uint32 `json:"enable"`
	Server     *string `json:"server"`
	Override   *string `json:"override"`
	AutoConfig *string `json:"autoConfig"`
}

func backupPath() string { return filepath.Join(common.LogDir(), "proxy-backup.json") }

func openInet() (syscall.Handle, error) {
	var h syscall.Handle
	p, _ := syscall.UTF16PtrFromString(inetKey)
	err := syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, p, 0, syscall.KEY_READ|syscall.KEY_WRITE, &h)
	return h, err
}

func regString(h syscall.Handle, name string) *string {
	n, _ := syscall.UTF16PtrFromString(name)
	var typ, size uint32
	if syscall.RegQueryValueEx(h, n, nil, &typ, nil, &size) != nil || size == 0 {
		return nil
	}
	buf := make([]uint16, size/2+1)
	if syscall.RegQueryValueEx(h, n, nil, &typ, (*byte)(unsafe.Pointer(&buf[0])), &size) != nil {
		return nil
	}
	s := syscall.UTF16ToString(buf)
	return &s
}

func regDword(h syscall.Handle, name string) *uint32 {
	n, _ := syscall.UTF16PtrFromString(name)
	var typ, v uint32
	size := uint32(4)
	if syscall.RegQueryValueEx(h, n, nil, &typ, (*byte)(unsafe.Pointer(&v)), &size) != nil {
		return nil
	}
	return &v
}

func setString(h syscall.Handle, name, val string) {
	n, _ := syscall.UTF16PtrFromString(name)
	v, _ := syscall.UTF16FromString(val)
	pRegSetValueExW.Call(uintptr(h), uintptr(unsafe.Pointer(n)), 0, 1 /*REG_SZ*/, uintptr(unsafe.Pointer(&v[0])), uintptr(len(v)*2))
}

func setDword(h syscall.Handle, name string, val uint32) {
	n, _ := syscall.UTF16PtrFromString(name)
	pRegSetValueExW.Call(uintptr(h), uintptr(unsafe.Pointer(n)), 0, 4 /*REG_DWORD*/, uintptr(unsafe.Pointer(&val)), 4)
}

func delValue(h syscall.Handle, name string) {
	n, _ := syscall.UTF16PtrFromString(name)
	pRegDeleteValueW.Call(uintptr(h), uintptr(unsafe.Pointer(n)))
}

// refresh tells browsers the proxy setting changed.
func refreshInet() {
	pInternetSetOption.Call(0, 39 /*SETTINGS_CHANGED*/, 0, 0)
	pInternetSetOption.Call(0, 37 /*REFRESH*/, 0, 0)
}

func ourServer(port int) string { return fmt.Sprintf("127.0.0.1:%d", port) }

// parseUpstream picks the https (or http, or single) proxy from a
// ProxyServer value like "proxy:8080" or "http=a:80;https=b:443".
func parseUpstream(v string) string {
	v = strings.TrimSpace(v)
	if !strings.Contains(v, "=") {
		return v
	}
	var httpP string
	for _, part := range strings.Split(v, ";") {
		kv := strings.SplitN(part, "=", 2)
		if len(kv) != 2 {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(kv[0])) {
		case "https":
			return strings.TrimSpace(kv[1])
		case "http":
			httpP = strings.TrimSpace(kv[1])
		}
	}
	return httpP
}

// sysProxyApply saves the user's own setting (once) and points Windows at
// our filter. Returns the school's own proxy to chain to, if any.
func sysProxyApply(port int, teacherIP string) string {
	h, err := openInet()
	if err != nil {
		log.Printf("無法讀取上網設定: %v", err)
		return ""
	}
	defer syscall.RegCloseKey(h)
	var b proxyBackup
	if data, err := os.ReadFile(backupPath()); err == nil {
		json.Unmarshal(data, &b) // still active from before: keep the original backup
	} else {
		b = proxyBackup{Enable: regDword(h, "ProxyEnable"), Server: regString(h, "ProxyServer"),
			Override: regString(h, "ProxyOverride"), AutoConfig: regString(h, "AutoConfigURL")}
		data, _ := json.Marshal(b)
		os.WriteFile(backupPath(), data, 0o644)
	}
	upstream := ""
	if b.Enable != nil && *b.Enable == 1 && b.Server != nil && !strings.HasPrefix(*b.Server, "127.0.0.1:") {
		upstream = parseUpstream(*b.Server)
	}
	setDword(h, "ProxyEnable", 1)
	setString(h, "ProxyServer", ourServer(port))
	setString(h, "ProxyOverride", bypassList(teacherIP))
	delValue(h, "AutoConfigURL") // a PAC script would win over our setting
	refreshInet()
	return upstream
}

// sysProxyEnsure re-applies our setting if someone changed it.
func sysProxyEnsure(port int, teacherIP string) {
	h, err := openInet()
	if err != nil {
		return
	}
	defer syscall.RegCloseKey(h)
	en, srv, pac := regDword(h, "ProxyEnable"), regString(h, "ProxyServer"), regString(h, "AutoConfigURL")
	if en != nil && *en == 1 && srv != nil && *srv == ourServer(port) && pac == nil {
		return
	}
	log.Printf("上網設定被改掉了，改回來")
	setDword(h, "ProxyEnable", 1)
	setString(h, "ProxyServer", ourServer(port))
	setString(h, "ProxyOverride", bypassList(teacherIP))
	delValue(h, "AutoConfigURL")
	refreshInet()
}

// sysProxyRestore puts back exactly what the user had before.
func sysProxyRestore() {
	data, err := os.ReadFile(backupPath())
	if err != nil {
		return
	}
	var b proxyBackup
	if json.Unmarshal(data, &b) != nil {
		os.Remove(backupPath())
		return
	}
	h, err := openInet()
	if err != nil {
		return
	}
	defer syscall.RegCloseKey(h)
	if b.Enable != nil {
		setDword(h, "ProxyEnable", *b.Enable)
	} else {
		setDword(h, "ProxyEnable", 0)
	}
	for name, v := range map[string]*string{"ProxyServer": b.Server, "ProxyOverride": b.Override, "AutoConfigURL": b.AutoConfig} {
		if v != nil {
			setString(h, name, *v)
		} else {
			delValue(h, name)
		}
	}
	refreshInet()
	os.Remove(backupPath())
	log.Printf("上網設定已還原")
}
