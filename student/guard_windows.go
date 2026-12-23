//go:build windows

// ClassLite 電腦教室 v2.6.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

package main

import (
	"log"
	"os"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"classlite/common"
)

// The guard runs as a Windows scheduled task under the SYSTEM account
// (created when the student program is installed). Students cannot stop
// it. Every few seconds it checks each signed-in user: if the student
// program is not running there, it starts it again in that user's session
// and tells it to report the restart to the teacher.

const guardTask = "ClassLite Guard"

var (
	wtsapi32                 = syscall.NewLazyDLL("wtsapi32.dll")
	userenv                  = syscall.NewLazyDLL("userenv.dll")
	pWTSEnumerateSessionsW   = wtsapi32.NewProc("WTSEnumerateSessionsW")
	pWTSFreeMemory           = wtsapi32.NewProc("WTSFreeMemory")
	pWTSQueryUserToken       = wtsapi32.NewProc("WTSQueryUserToken")
	pCreateEnvironmentBlock  = userenv.NewProc("CreateEnvironmentBlock")
	pDestroyEnvironmentBlock = userenv.NewProc("DestroyEnvironmentBlock")
	pCreateToolhelp32Snap    = kernel32.NewProc("CreateToolhelp32Snapshot")
	pProcess32FirstW         = kernel32.NewProc("Process32FirstW")
	pProcess32NextW          = kernel32.NewProc("Process32NextW")
	pProcessIdToSessionId    = kernel32.NewProc("ProcessIdToSessionId")
)

type wtsSessionInfo struct {
	SessionID uint32
	Station   *uint16
	State     int32
}

type processEntry struct {
	Size          uint32
	Usage         uint32
	PID           uint32
	DefaultHeapID uintptr
	ModuleID      uint32
	Threads       uint32
	ParentPID     uint32
	PriClassBase  int32
	Flags         uint32
	ExeFile       [260]uint16
}

// processesBySession: session id -> set of lower-case exe names.
func processesBySession() map[uint32]map[string]bool {
	out := map[uint32]map[string]bool{}
	snap, _, _ := pCreateToolhelp32Snap.Call(2 /*TH32CS_SNAPPROCESS*/, 0)
	if snap == uintptr(syscall.InvalidHandle) {
		return out
	}
	defer syscall.CloseHandle(syscall.Handle(snap))
	var pe processEntry
	pe.Size = uint32(unsafe.Sizeof(pe))
	for r, _, _ := pProcess32FirstW.Call(snap, uintptr(unsafe.Pointer(&pe))); r != 0; r, _, _ = pProcess32NextW.Call(snap, uintptr(unsafe.Pointer(&pe))) {
		var sid uint32
		if ok, _, _ := pProcessIdToSessionId.Call(uintptr(pe.PID), uintptr(unsafe.Pointer(&sid))); ok == 0 {
			continue
		}
		if out[sid] == nil {
			out[sid] = map[string]bool{}
		}
		out[sid][strings.ToLower(syscall.UTF16ToString(pe.ExeFile[:]))] = true
	}
	return out
}

func activeSessions() []uint32 {
	var p *wtsSessionInfo
	var n uint32
	r, _, _ := pWTSEnumerateSessionsW.Call(0, 0, 1, uintptr(unsafe.Pointer(&p)), uintptr(unsafe.Pointer(&n)))
	if r == 0 || p == nil {
		return nil
	}
	defer pWTSFreeMemory.Call(uintptr(unsafe.Pointer(p)))
	var out []uint32
	for _, si := range unsafe.Slice(p, n) {
		if si.State == 0 /*WTSActive*/ && si.SessionID != 0 {
			out = append(out, si.SessionID)
		}
	}
	return out
}

// startInSession starts the student program as the user of that session.
func startInSession(session uint32, exe string) error {
	var token syscall.Token
	if r, _, err := pWTSQueryUserToken.Call(uintptr(session), uintptr(unsafe.Pointer(&token))); r == 0 {
		return err
	}
	defer token.Close()
	var env *uint16
	pCreateEnvironmentBlock.Call(uintptr(unsafe.Pointer(&env)), uintptr(token), 0)
	flags := uint32(0)
	if env != nil {
		defer pDestroyEnvironmentBlock.Call(uintptr(unsafe.Pointer(env)))
		flags = 0x00000400 // CREATE_UNICODE_ENVIRONMENT
	}
	cmd, _ := syscall.UTF16PtrFromString(`"` + exe + `" --guarded`)
	app, _ := syscall.UTF16PtrFromString(exe)
	desk, _ := syscall.UTF16PtrFromString(`winsta0\default`)
	si := syscall.StartupInfo{Desktop: desk}
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi syscall.ProcessInformation
	err := syscall.CreateProcessAsUser(token, app, cmd, nil, nil, false, flags, env, nil, &si, &pi)
	if err != nil {
		return err
	}
	syscall.CloseHandle(pi.Thread)
	syscall.CloseHandle(pi.Process)
	return nil
}

func runGuard() {
	common.SetupLog("guard")
	if !common.SingleInstance(`Global\ClassLiteGuard`) {
		return
	}
	exe, _ := os.Executable()
	me := strings.ToLower(exeName)
	desktopSince := map[uint32]time.Time{} // when explorer (the desktop) appeared
	lastStart := map[uint32]time.Time{}
	log.Printf("守護程式啟動：%s", exe)
	for {
		procs := processesBySession()
		now := time.Now()
		for _, sid := range activeSessions() {
			p := procs[sid]
			if p == nil || !p["explorer.exe"] {
				delete(desktopSince, sid) // not signed in to a desktop yet
				continue
			}
			if _, ok := desktopSince[sid]; !ok {
				desktopSince[sid] = now
			}
			if p[me] {
				continue
			}
			// Give the normal start at sign-in 20 s, and don't retry too fast.
			if now.Sub(desktopSince[sid]) < 20*time.Second || now.Sub(lastStart[sid]) < 10*time.Second {
				continue
			}
			lastStart[sid] = now
			if err := startInSession(sid, exe); err != nil {
				log.Printf("無法在工作階段 %d 重新啟動學生端: %v", sid, err)
			} else {
				log.Printf("工作階段 %d 的學生端不在了，已重新啟動", sid)
			}
		}
		time.Sleep(3 * time.Second)
	}
}

// ---- install / remove the scheduled task (run by the elevated installer) ----

func xmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
	return r.Replace(s)
}

func installGuard(exe string) error {
	xml := `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo><Description>ClassLite：學生端被關閉時自動重新啟動</Description></RegistrationInfo>
  <Triggers><BootTrigger><Enabled>true</Enabled></BootTrigger></Triggers>
  <Principals><Principal id="Author"><UserId>S-1-5-18</UserId><RunLevel>HighestAvailable</RunLevel></Principal></Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <RestartOnFailure><Interval>PT1M</Interval><Count>999</Count></RestartOnFailure>
    <AllowStartOnDemand>true</AllowStartOnDemand>
    <Enabled>true</Enabled>
  </Settings>
  <Actions Context="Author"><Exec><Command>` + xmlEscape(exe) + `</Command><Arguments>--guard</Arguments></Exec></Actions>
</Task>`
	u := syscall.StringToUTF16(xml)
	buf := []byte{0xFF, 0xFE} // UTF-16LE BOM
	for _, c := range u[:len(u)-1] {
		buf = append(buf, byte(c), byte(c>>8))
	}
	tmp := os.TempDir() + `\classlite-guard.xml`
	if err := os.WriteFile(tmp, buf, 0o644); err != nil {
		return err
	}
	defer os.Remove(tmp)
	if out, err := common.HiddenCmd("schtasks", "/create", "/tn", guardTask, "/xml", tmp, "/f").CombinedOutput(); err != nil {
		log.Printf("建立守護排程失敗: %v %s", err, out)
		return err
	}
	common.HiddenCmd("schtasks", "/run", "/tn", guardTask).Run()
	return nil
}

func removeGuard() {
	common.HiddenCmd("schtasks", "/end", "/tn", guardTask).Run()
	common.HiddenCmd("schtasks", "/delete", "/tn", guardTask, "/f").Run()
}
