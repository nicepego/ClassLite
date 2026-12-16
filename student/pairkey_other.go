//go:build !windows

package main

import "os"

// For testing on Linux: CLASSLITE_PAIRKEY points at a classlite-key.txt.
func pairKeyPath() string { return os.Getenv("CLASSLITE_PAIRKEY") }
