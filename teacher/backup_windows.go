//go:build windows

// ClassLite 電腦教室 v2.6.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

package main

import (
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"classlite/common"
)

var (
	k32               = syscall.NewLazyDLL("kernel32.dll")
	pGetLogicalDrives = k32.NewProc("GetLogicalDrives")
	pGetDriveTypeW    = k32.NewProc("GetDriveTypeW")
	pGetVolumeInfoW   = k32.NewProc("GetVolumeInformationW")
)

const driveFixed = 3

// backupCandidates: X:\ClassLite備份 on each fixed drive other than the
// Windows drive (D: first), then Documents\ClassLite備份 as a last resort.
func backupCandidates() []string {
	sys := strings.ToUpper(filepath.VolumeName(os.Getenv("SystemRoot")))
	if sys == "" {
		sys = "C:"
	}
	var out []string
	mask, _, _ := pGetLogicalDrives.Call()
	for i := 0; i < 26; i++ {
		if mask&(1<<uint(i)) == 0 {
			continue
		}
		root := string(rune('A'+i)) + ":\\"
		if strings.EqualFold(root[:2], sys) {
			continue
		}
		p, _ := syscall.UTF16PtrFromString(root)
		t, _, _ := pGetDriveTypeW.Call(uintptr(unsafe.Pointer(p)))
		if t != driveFixed {
			continue
		}
		// Skip drives that are not ready (e.g. an empty card reader).
		if r, _, _ := pGetVolumeInfoW.Call(uintptr(unsafe.Pointer(p)), 0, 0, 0, 0, 0, 0, 0); r == 0 {
			continue
		}
		out = append(out, filepath.Join(root, backupFolderName))
	}
	if home, err := os.UserHomeDir(); err == nil {
		out = append(out, filepath.Join(home, "Documents", backupFolderName))
	}
	return out
}

// protectFolder lets only this teacher account, administrators and the
// system open the backup (D: is readable by every account by default).
func protectFolder(dir string) {
	args := []string{dir, "/inheritance:r",
		"/grant:r", "*S-1-5-18:(OI)(CI)F", // SYSTEM
		"/grant:r", "*S-1-5-32-544:(OI)(CI)F"} // Administrators
	if u, err := user.Current(); err == nil && u.Uid != "" {
		args = append(args, "/grant:r", "*"+u.Uid+":(OI)(CI)F")
	}
	common.HiddenCmd("icacls", args...).Run()
}
