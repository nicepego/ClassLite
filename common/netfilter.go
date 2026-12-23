// ClassLite 電腦教室 v2.6.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

package common

import (
	"net"
	"strings"
)

// MsgNet: teacher -> student, JSON NetCmd.
const MsgNet byte = 28

// NetCmd modes.
const (
	NetOff   = "off"   // no limits
	NetBlock = "block" // no internet (local network still works)
	NetAllow = "allow" // only the listed sites
	NetDeny  = "deny"  // everything except the listed sites
)

type NetCmd struct {
	Mode  string   `json:"mode"`
	Sites []string `json:"sites,omitempty"`
}

// NormalizeSite turns "https://www.YouTube.com/watch?v=1" into "youtube.com".
func NormalizeSite(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if i := strings.Index(s, "://"); i >= 0 {
		s = s[i+3:]
	}
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	if i := strings.LastIndex(s, "@"); i >= 0 {
		s = s[i+1:]
	}
	if h, _, err := net.SplitHostPort(s); err == nil {
		s = h
	}
	s = strings.TrimPrefix(s, "*.")
	s = strings.TrimPrefix(s, ".")
	s = strings.TrimPrefix(s, "www.")
	return strings.Trim(s, ". ")
}

func NormalizeSites(list []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range list {
		for _, part := range strings.FieldsFunc(s, func(r rune) bool {
			return r == ',' || r == ' ' || r == '\n' || r == '\r' || r == '\t' || r == '，' || r == '、'
		}) {
			n := NormalizeSite(part)
			if n != "" && !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	return out
}

// hostMatches: "cdn.scratch.mit.edu" matches "scratch.mit.edu" and "mit.edu".
func hostMatches(host string, sites []string) bool {
	for _, s := range sites {
		if host == s || strings.HasSuffix(host, "."+s) {
			return true
		}
	}
	return false
}

// IsLocalHost: the school's own network and this PC are never blocked.
func IsLocalHost(host string) bool {
	if host == "localhost" || !strings.Contains(host, ".") {
		return true // single-label names are intranet names
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
}

// NetAllowed decides whether host may be reached under cmd.
func NetAllowed(cmd NetCmd, host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if IsLocalHost(host) {
		return true
	}
	switch cmd.Mode {
	case NetBlock:
		return false
	case NetAllow:
		return hostMatches(host, cmd.Sites)
	case NetDeny:
		return !hostMatches(host, cmd.Sites)
	}
	return true
}
