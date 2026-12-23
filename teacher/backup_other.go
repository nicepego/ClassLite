//go:build !windows

package main

import (
	"os"
	"path/filepath"
)

// For testing on Linux: CLASSLITE_BACKUP or ~/ClassLite備份.
func backupCandidates() []string {
	if d := os.Getenv("CLASSLITE_BACKUP"); d != "" {
		return []string{d}
	}
	home, _ := os.UserHomeDir()
	return []string{filepath.Join(home, backupFolderName)}
}

func protectFolder(dir string) {}
