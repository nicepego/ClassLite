//go:build !windows

package main

import (
	"log"

	"classlite/common"
)

// Linux test stand-in: log what would be played.
func playInput(evs []common.InputEvent, pressed map[string]bool) {
	for _, e := range evs {
		if e.T == "k" {
			if _, _, ok := vkFor(e.C); !ok {
				continue
			}
			if e.Down {
				pressed[e.C] = true
			} else {
				delete(pressed, e.C)
			}
		}
	}
	log.Printf("[操控] 播放 %d 個輸入事件（按住 %d 個鍵）", len(evs), len(pressed))
}

func releaseKeys(pressed map[string]bool) {
	if len(pressed) > 0 {
		log.Printf("[操控] 放開 %d 個還按著的鍵", len(pressed))
	}
	for c := range pressed {
		delete(pressed, c)
	}
}
