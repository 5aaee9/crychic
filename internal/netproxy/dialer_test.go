// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package netproxy

import (
	"bufio"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"

	"crychic/internal/config"
)

func TestTCPDialerHTTPConnectAndAuth(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	gotTarget := make(chan string, 1)
	gotAuth := make(chan string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		req, err := http.ReadRequest(bufio.NewReader(conn))
		if err != nil {
			return
		}
		gotTarget <- req.Host
		gotAuth <- req.Header.Get("Proxy-Authorization")
		// Write response and initial tunnel payload together to exercise bufferedConn.
		_, _ = io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\nhello-turn")
	}()

	addr := ln.Addr().(*net.TCPAddr)
	r := NewRouter(isolated()...)
	r.Apply(config.ProxyPrefs{
		Mode:     config.ProxyModeManual,
		Scheme:   config.ProxySchemeHTTP,
		Host:     "127.0.0.1",
		Port:     addr.Port,
		Username: "alice",
		Bypass:   []string{"bypass.invalid"},
	}, "secret")
	if !r.HasActiveProxy() {
		t.Fatal("HasActiveProxy = false, want true")
	}

	// Pass tcp6 + unresolvable hostname to confirm proxy dials over tcp without local DNS.
	conn, err := r.TCPDialer().Dial("tcp6", "turn.unresolvable.invalid:443")
	if err != nil {
		t.Fatalf("Dial via HTTP CONNECT: %v", err)
	}
	defer conn.Close()
	if _, ok := conn.LocalAddr().(*net.TCPAddr); !ok {
		t.Fatalf("LocalAddr = %T, want *net.TCPAddr", conn.LocalAddr())
	}
	data, err := io.ReadAll(conn)
	if err != nil || string(data) != "hello-turn" {
		t.Fatalf("tunnel payload = %q, err = %v", data, err)
	}
	if target := <-gotTarget; target != "turn.unresolvable.invalid:443" {
		t.Fatalf("CONNECT target = %q", target)
	}
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("alice:secret"))
	if auth := <-gotAuth; auth != wantAuth {
		t.Fatalf("Proxy-Authorization = %q, want %q", auth, wantAuth)
	}
}

func TestTCPDialerSOCKS5Domain(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	gotHost := make(chan string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		buf := make([]byte, 256)
		if _, err := io.ReadFull(conn, buf[:3]); err != nil {
			return
		}
		// No-auth method selected.
		_, _ = conn.Write([]byte{0x05, 0x00})
		// Request: VER CMD RSV ATYP
		if _, err := io.ReadFull(conn, buf[:4]); err != nil {
			return
		}
		if buf[3] != 0x03 { // domain name
			gotHost <- "not-domain"
			return
		}
		if _, err := io.ReadFull(conn, buf[:1]); err != nil {
			return
		}
		n := int(buf[0])
		hostBuf := make([]byte, n+2)
		if _, err := io.ReadFull(conn, hostBuf); err != nil {
			return
		}
		gotHost <- string(hostBuf[:n])
		_, _ = conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 0})
		_, _ = io.WriteString(conn, "ok-socks")
	}()

	addr := ln.Addr().(*net.TCPAddr)
	r := NewRouter(isolated()...)
	r.Apply(config.ProxyPrefs{
		Mode:   config.ProxyModeManual,
		Scheme: config.ProxySchemeSOCKS5,
		Host:   "127.0.0.1",
		Port:   addr.Port,
	}, "")

	conn, err := r.TCPDialer().Dial("tcp6", "turn.unresolvable.invalid:443")
	if err != nil {
		t.Fatalf("Dial via SOCKS5: %v", err)
	}
	defer conn.Close()
	if _, ok := conn.LocalAddr().(*net.TCPAddr); !ok {
		t.Fatalf("LocalAddr = %T, want *net.TCPAddr", conn.LocalAddr())
	}
	data, err := io.ReadAll(conn)
	if err != nil || string(data) != "ok-socks" {
		t.Fatalf("socks payload = %q, err = %v", data, err)
	}
	if host := <-gotHost; host != "turn.unresolvable.invalid" {
		t.Fatalf("SOCKS5 domain = %q", host)
	}
}

func TestTCPDialerBypassDirect(t *testing.T) {
	direct, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer direct.Close()
	go func() {
		conn, err := direct.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = io.WriteString(conn, "direct-ok")
	}()

	r := NewRouter(isolated()...)
	r.Apply(config.ProxyPrefs{
		Mode:   config.ProxyModeManual,
		Scheme: config.ProxySchemeHTTP,
		Host:   "127.0.0.1",
		Port:   1, // unreachable proxy if not bypassed
		Bypass: []string{"127.0.0.1"},
	}, "")

	conn, err := r.TCPDialer().Dial("tcp", direct.Addr().String())
	if err != nil {
		t.Fatalf("bypassed dial failed: %v", err)
	}
	defer conn.Close()
	data, err := io.ReadAll(conn)
	if err != nil || strings.TrimSpace(string(data)) != "direct-ok" {
		t.Fatalf("direct payload = %q, err = %v", data, err)
	}
}
