// ClassLite 電腦教室 v2.6.2
// 著作權所有 © 2026 斗六國中資訊組 王富昌。免費使用、可轉傳（請保留本宣告），不得販售。

package main

import (
	"bufio"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"classlite/common"
)

// webFilter is a tiny proxy on 127.0.0.1. While the teacher limits the
// internet, the student's Windows proxy setting points here, and each
// website is let through or refused by name.
type webFilter struct {
	mu       sync.Mutex
	cmd      common.NetCmd
	ln       net.Listener
	port     int
	upstream string // the school's own proxy, if the PC had one
	active   bool
	stopG    chan struct{}
}

var filter = &webFilter{cmd: common.NetCmd{Mode: common.NetOff}}

const proxyPort = 47810

func (f *webFilter) allowed(host string) bool {
	f.mu.Lock()
	c := f.cmd
	f.mu.Unlock()
	return common.NetAllowed(c, host)
}

func (f *webFilter) listen() error {
	if f.ln != nil {
		return nil
	}
	ln, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", proxyPort))
	if err != nil { // e.g. another user signed in on this PC: any free port
		ln, err = net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			return err
		}
	}
	f.ln = ln
	f.port = ln.Addr().(*net.TCPAddr).Port
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	return nil
}

// Apply switches the limit on or off. teacherIP stays reachable directly.
func (f *webFilter) Apply(cmd common.NetCmd, teacherIP string) {
	cmd.Sites = common.NormalizeSites(cmd.Sites)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cmd = cmd
	if cmd.Mode == common.NetOff || cmd.Mode == "" {
		if f.active {
			close(f.stopG)
			f.active = false
			sysProxyRestore()
			log.Printf("網路管制解除")
		}
		return
	}
	if err := f.listen(); err != nil {
		log.Printf("網路管制無法啟動: %v", err)
		return
	}
	if !f.active {
		f.upstream = sysProxyApply(f.port, teacherIP)
		f.active = true
		f.stopG = make(chan struct{})
		go f.guard(f.stopG, teacherIP)
	}
	log.Printf("網路管制：%s %v（上游 %q）", cmd.Mode, cmd.Sites, f.upstream)
}

// guard puts the proxy setting back if a student changes it.
func (f *webFilter) guard(stop chan struct{}, teacherIP string) {
	t := time.NewTicker(3 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			sysProxyEnsure(f.port, teacherIP)
		}
	}
}

var transport = &http.Transport{
	Proxy: func(r *http.Request) (*url.URL, error) {
		filter.mu.Lock()
		up := filter.upstream
		filter.mu.Unlock()
		if up == "" {
			return nil, nil
		}
		return url.Parse("http://" + up)
	},
	DisableCompression:  true,
	MaxIdleConnsPerHost: 8,
	IdleConnTimeout:     60 * time.Second,
	TLSHandshakeTimeout: 15 * time.Second,
}

const blockPage = `<!DOCTYPE html><html lang="zh-Hant"><meta charset="utf-8"><title>網站已被限制</title>
<body style="font-family:'Microsoft JhengHei UI',sans-serif;text-align:center;padding-top:15vh;color:#333">
<div style="font-size:64px">🚫</div><h1>老師目前限制了這個網站</h1><p>上課中請使用老師指定的網站。</p></body></html>`

func (f *webFilter) serve(c net.Conn) {
	defer common.Recover("網路過濾")
	defer c.Close()
	br := bufio.NewReader(c)
	for {
		c.SetReadDeadline(time.Now().Add(2 * time.Minute))
		req, err := http.ReadRequest(br)
		if err != nil {
			return
		}
		c.SetReadDeadline(time.Time{})
		if req.Method == http.MethodConnect {
			f.tunnel(c, br, req)
			return
		}
		host := req.URL.Host
		if host == "" {
			host = req.Host
		}
		if !f.allowed(host) {
			body := blockPage
			fmt.Fprintf(c, "HTTP/1.1 403 Forbidden\r\nContent-Type: text/html; charset=utf-8\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(body), body)
			return
		}
		if req.URL.Scheme == "" {
			req.URL.Scheme = "http"
		}
		if req.URL.Host == "" {
			req.URL.Host = host
		}
		req.RequestURI = ""
		req.Header.Del("Proxy-Connection")
		req.Header.Del("Proxy-Authorization")
		resp, err := transport.RoundTrip(req)
		if err != nil {
			fmt.Fprintf(c, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
			return
		}
		werr := resp.Write(c)
		resp.Body.Close()
		if werr != nil || req.Close || resp.Close {
			return
		}
	}
}

// tunnel handles HTTPS: the browser asks "CONNECT host:443"; only the
// host name is checked, the encrypted content is passed through untouched.
func (f *webFilter) tunnel(c net.Conn, br *bufio.Reader, req *http.Request) {
	target := req.Host
	if !f.allowed(target) {
		fmt.Fprintf(c, "HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
		return
	}
	f.mu.Lock()
	up := f.upstream
	f.mu.Unlock()
	var remote net.Conn
	var rr io.Reader
	var err error
	if up != "" {
		remote, err = net.DialTimeout("tcp", up, 10*time.Second)
		if err == nil {
			fmt.Fprintf(remote, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target)
			ubr := bufio.NewReader(remote)
			resp, rerr := http.ReadResponse(ubr, req)
			if rerr != nil || resp.StatusCode != 200 {
				remote.Close()
				fmt.Fprintf(c, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
				return
			}
			rr = ubr
		}
	} else {
		remote, err = net.DialTimeout("tcp", target, 10*time.Second)
		rr = remote
	}
	if err != nil {
		fmt.Fprintf(c, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
		return
	}
	defer remote.Close()
	fmt.Fprintf(c, "HTTP/1.1 200 Connection Established\r\n\r\n")
	done := make(chan struct{}, 2)
	go func() {
		io.Copy(remote, br)
		if cw, ok := remote.(interface{ CloseWrite() error }); ok {
			cw.CloseWrite()
		}
		done <- struct{}{}
	}()
	go func() { io.Copy(c, rr); done <- struct{}{} }()
	<-done
}

// bypassList: addresses that never go through the filter.
func bypassList(teacherIP string) string {
	parts := []string{"<local>", "localhost", "127.*", "10.*", "192.168.*", "169.254.*"}
	for i := 16; i <= 31; i++ {
		parts = append(parts, fmt.Sprintf("172.%d.*", i))
	}
	if teacherIP != "" {
		parts = append(parts, teacherIP)
	}
	return strings.Join(parts, ";")
}
