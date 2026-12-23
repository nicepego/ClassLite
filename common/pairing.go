// ClassLite 電腦教室 v2.6.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

package common

// Pairing key (optional, v2.6).
//
// Without it, any teacher program on the same channel can control the
// students. With it, students only obey the teacher PC that holds the
// matching private key.
//
// The teacher PC keeps an Ed25519 private key. Students get only the
// public half (classlite-key.txt, next to the student installer). On each
// connection the student sends a random nonce and the teacher signs it; a
// student that has a key drops any teacher whose signature does not check
// out. The public key can be read by anyone on a student PC without harm:
// it cannot be used to sign, so it cannot be used to act as the teacher.

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// MsgAuth: teacher -> student, the very first message when the teacher has
// a pairing key: Ed25519 signature of AuthMessage(channel, nonce).
const MsgAuth byte = 42

// KeyFileName is the file put next to the student installer.
const KeyFileName = "classlite-key.txt"

const keyPrefix = "KEY:"

// NewPairKey makes a new private key (returned as text for the config).
func NewPairKey() (string, error) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(priv.Seed()), nil
}

// PrivFromText turns the stored text back into a key (nil = none / bad).
func PrivFromText(s string) ed25519.PrivateKey {
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil
	}
	return ed25519.NewKeyFromSeed(seed)
}

// Fingerprint is a short code to compare keys by eye, e.g. "7F3A-91C2".
func Fingerprint(pub ed25519.PublicKey) string {
	if len(pub) != ed25519.PublicKeySize {
		return ""
	}
	h := sha256.Sum256(pub)
	x := strings.ToUpper(hex.EncodeToString(h[:4]))
	return x[:4] + "-" + x[4:]
}

// KeyFileText is the content of classlite-key.txt for students.
func KeyFileText(pub ed25519.PublicKey) string {
	return "ClassLite 電腦教室 配對金鑰（學生端用）\r\n" +
		"指紋：" + Fingerprint(pub) + "\r\n\r\n" +
		"把這個檔案放在「ClassLite學生端.exe」的同一個資料夾，再執行學生端安裝，\r\n" +
		"這台學生機就只會聽從這位老師的老師端。\r\n" +
		"這個檔案可以公開，別人拿到也無法冒充老師。\r\n\r\n" +
		keyPrefix + base64.StdEncoding.EncodeToString(pub) + "\r\n"
}

// UnpairFileText is a classlite-key.txt that removes the key from a student.
func UnpairFileText() string {
	return "ClassLite 電腦教室 解除配對金鑰\r\n\r\n" +
		"把這個檔案放在「ClassLite學生端.exe」的同一個資料夾，再執行學生端安裝，\r\n" +
		"這台學生機就會取消配對金鑰（任何同頻道的老師端都能連線）。\r\n\r\n" +
		keyPrefix + "NONE\r\n"
}

// ParseKeyFile reads classlite-key.txt. remove=true means "take the key off".
func ParseKeyFile(b []byte) (pub ed25519.PublicKey, remove bool, err error) {
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(line, "\uFEFF"))
		if !strings.HasPrefix(line, keyPrefix) {
			continue
		}
		v := strings.TrimSpace(line[len(keyPrefix):])
		if strings.EqualFold(v, "NONE") {
			return nil, true, nil
		}
		k, err := base64.StdEncoding.DecodeString(v)
		if err != nil || len(k) != ed25519.PublicKeySize {
			return nil, false, errors.New("配對金鑰檔的內容不正確")
		}
		return ed25519.PublicKey(k), false, nil
	}
	return nil, false, errors.New("配對金鑰檔裡找不到金鑰")
}

// AuthMessage is what the teacher signs for one connection.
func AuthMessage(channel int, nonce string) []byte {
	return []byte(fmt.Sprintf("ClassLite-auth-v1|%d|%s", channel, nonce))
}

// NewNonce is a fresh random value for one connection.
func NewNonce() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}
