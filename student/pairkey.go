// ClassLite 電腦教室 v2.6.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

package main

import (
	"crypto/ed25519"
	"os"

	"classlite/common"
)

// loadPairKey reads this PC's pairing key (nil = none: any teacher on the
// channel may connect, as before v2.6).
func loadPairKey() ed25519.PublicKey {
	p := pairKeyPath()
	if p == "" {
		return nil
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	pub, remove, err := common.ParseKeyFile(b)
	if err != nil || remove {
		return nil
	}
	return pub
}
