// ClassLite 電腦教室 v2.6.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

package common

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// Homework messages.
const (
	MsgCollect  byte = 18 // teacher -> student: JSON HomeworkHeader, "please hand in"
	MsgHomework byte = 19 // student -> teacher: header + zip of the hand-in folder
	MsgReturn   byte = 20 // teacher -> student: header + zip of this student's own files
)

const (
	HandInFolder   = "繳交作業"    // on the student's desktop
	ReturnedFolder = "老師發回的作業" // on the student's desktop
	MaxHomework    = 500 << 20 // per student
)

type HomeworkHeader struct {
	Batch   string   `json:"batch"`             // e.g. "2026-12-08 11-20"
	Files   int      `json:"files,omitempty"`   // number of files in the zip
	Skipped []string `json:"skipped,omitempty"` // files that could not be read (open in Word, too big...)
}

// PackHeader puts a JSON header in front of a zip: uint32 length, JSON, zip.
func PackHeader(h HomeworkHeader, zipData []byte) []byte {
	hb, _ := json.Marshal(h)
	out := make([]byte, 4, 4+len(hb)+len(zipData))
	binary.BigEndian.PutUint32(out, uint32(len(hb)))
	out = append(out, hb...)
	return append(out, zipData...)
}

func UnpackHeader(p []byte) (HomeworkHeader, []byte, error) {
	var h HomeworkHeader
	if len(p) < 4 {
		return h, nil, errors.New("bad homework message")
	}
	n := int(binary.BigEndian.Uint32(p))
	if len(p) < 4+n {
		return h, nil, errors.New("bad homework message")
	}
	if err := json.Unmarshal(p[4:4+n], &h); err != nil {
		return h, nil, err
	}
	return h, p[4+n:], nil
}

// ZipDir packs every file under dir (sub-folders kept). Files that cannot
// be read are listed in skipped instead of failing the whole hand-in.
func ZipDir(dir string, maxBytes int64) (data []byte, files int, skipped []string, err error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	var total int64
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		rel, rerr := filepath.Rel(dir, p)
		if rerr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		base := strings.ToLower(path.Base(rel))
		if strings.HasPrefix(base, "~$") || base == "desktop.ini" || base == "thumbs.db" {
			return nil // Office lock files and Windows clutter
		}
		info, ierr := d.Info()
		if ierr != nil || !info.Mode().IsRegular() {
			return nil
		}
		if total+info.Size() > maxBytes {
			skipped = append(skipped, rel+"（超過大小上限）")
			return nil
		}
		f, oerr := os.Open(p)
		if oerr != nil {
			skipped = append(skipped, rel+"（檔案開著或無法讀取）")
			return nil
		}
		defer f.Close()
		hdr := &zip.FileHeader{Name: rel, Method: zip.Deflate, Modified: info.ModTime()}
		w, cerr := zw.CreateHeader(hdr)
		if cerr != nil {
			return cerr
		}
		n, cerr := io.Copy(w, f)
		if cerr != nil {
			skipped = append(skipped, rel+"（讀取失敗）")
			return nil
		}
		total += n
		files++
		return nil
	})
	if cerr := zw.Close(); err == nil {
		err = cerr
	}
	return buf.Bytes(), files, skipped, err
}

// safeRel turns a name from a zip into a safe relative path (no "..",
// no drive letters, no characters Windows rejects).
func safeRel(name string) (string, bool) {
	name = strings.ReplaceAll(name, `\`, "/")
	var parts []string
	for _, seg := range strings.Split(name, "/") {
		seg = strings.TrimSpace(seg)
		if seg == "" || seg == "." {
			continue
		}
		if seg == ".." {
			return "", false
		}
		seg = SafeName(seg)
		parts = append(parts, seg)
	}
	if len(parts) == 0 {
		return "", false
	}
	return filepath.Join(parts...), true
}

// SafeName makes one file or folder name safe for Windows.
func SafeName(s string) string {
	s = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"/\|?*`, r) || r < 32 {
			return '_'
		}
		return r
	}, s)
	s = strings.TrimRight(s, ". ")
	if s == "" {
		s = "_"
	}
	return s
}

// Unzip extracts into dir. Existing files are kept: a new copy gets " (2)".
func Unzip(data []byte, dir string) (int, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return 0, err
	}
	n := 0
	for _, f := range zr.File {
		if strings.HasSuffix(f.Name, "/") {
			continue
		}
		rel, ok := safeRel(f.Name)
		if !ok {
			continue
		}
		dst := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return n, err
		}
		dst = uniquePath(dst)
		rc, err := f.Open()
		if err != nil {
			continue
		}
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err != nil {
			rc.Close()
			continue
		}
		_, cerr := io.Copy(out, rc)
		rc.Close()
		out.Close()
		if cerr == nil {
			if !f.Modified.IsZero() {
				os.Chtimes(dst, time.Now(), f.Modified)
			}
			n++
		}
	}
	return n, nil
}

func uniquePath(p string) string {
	if _, err := os.Stat(p); os.IsNotExist(err) {
		return p
	}
	ext := filepath.Ext(p)
	base := strings.TrimSuffix(p, ext)
	for i := 2; i < 10000; i++ {
		c := base + " (" + itoa(i) + ")" + ext
		if _, err := os.Stat(c); os.IsNotExist(err) {
			return c
		}
	}
	return p
}

func itoa(i int) string {
	var b [20]byte
	n := len(b)
	for i > 0 || n == len(b) {
		n--
		b[n] = byte('0' + i%10)
		i /= 10
	}
	return string(b[n:])
}
