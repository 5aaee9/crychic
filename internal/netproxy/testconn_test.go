// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package netproxy

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"crychic/internal/config"
)

func manual(addr net.Addr) config.ProxyPrefs {
	return config.ProxyPrefs{Mode: "manual", Scheme: "http", Host: "127.0.0.1", Port: addr.(*net.TCPAddr).Port, Username: "alice"}
}

func TestHTTPProxy(t *testing.T) {
	const password = "a@b:/?#%"
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte("alice:"+password)) {
			w.WriteHeader(407)
			return
		}
		w.WriteHeader(204)
	}))
	defer proxy.Close()
	p := manual(proxy.Listener.Addr())
	run := func(pass string) TestResult {
		return TestConnection(t.Context(), p, pass, "http://matrix.invalid", isolated()...)
	}
	if got := run(password); !got.OK || got.StatusCode != 204 || got.Latency <= 0 || got.Route.Host != proxy.Listener.Addr().String() {
		t.Fatal(got)
	}
	if got := run("wrong"); got.OK || got.ErrKind != TestErrProxyAuth || got.StatusCode != 407 || strings.Contains(got.Err.Error(), "wrong") {
		t.Fatal(got)
	}
	if got := TestConnection(t.Context(), p, "wrong", "", isolated()...); got.ErrKind != TestErrProxyAuth || got.StatusCode != 407 {
		t.Fatal(got)
	}
	proxy.Close()
	if got := run(password); got.ErrKind != TestErrProxyConnect || strings.Contains(got.Err.Error(), password) {
		t.Fatal(got)
	}
}

func TestDirectConnection(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) }))
	defer srv.Close()
	if got := TestConnection(t.Context(), config.ProxyPrefs{Mode: "manual"}, "", srv.URL, isolated()...); got.ErrKind != TestErrInvalidConfig {
		t.Fatal(got)
	}
	run := func() TestResult {
		return TestConnection(t.Context(), config.ProxyPrefs{Mode: "off"}, "", srv.URL, isolated()...)
	}
	if got := run(); got.ErrKind != TestErrUnreachable || got.StatusCode != 503 {
		t.Fatal(got)
	}
	srv.Close()
	if got := run(); got.ErrKind != TestErrUnreachable || got.Err == nil {
		t.Fatal(got)
	}
}

func TestSOCKS5(t *testing.T) {
	for _, tc := range []struct {
		name, pass string
		want       TestErrorKind
	}{{"anonymous", "", TestErrNone}, {"authenticated", "good", TestErrNone}, {"rejected", "wrong", TestErrProxyAuth}} {
		t.Run(tc.name, func(t *testing.T) {
			l, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			go serveSOCKS(l, tc.pass != "")
			p := manual(l.Addr())
			p.Scheme = "socks5"
			if tc.pass == "" {
				p.Username = ""
			}
			got := TestConnection(t.Context(), p, tc.pass, "http://matrix.invalid", isolated()...)
			if got.ErrKind != tc.want || got.OK != (tc.want == TestErrNone) {
				t.Fatal(got)
			}
		})
	}
}

// Terminate the tunnel locally so the test never needs DNS or an upstream server.
func serveSOCKS(l net.Listener, auth bool) {
	c, err := l.Accept()
	if err != nil {
		return
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	r := bufio.NewReader(c)
	field := func() string { n, _ := r.ReadByte(); buf := make([]byte, n); io.ReadFull(r, buf); return string(buf) }
	if v, _ := r.ReadByte(); v != 5 {
		return
	}
	methods := field()
	if auth {
		if !strings.ContainsRune(methods, 2) {
			return
		}
		c.Write([]byte{5, 2})
		if v, _ := r.ReadByte(); v != 1 || field() != "alice" || field() != "good" {
			c.Write([]byte{1, 1})
			return
		}
		c.Write([]byte{1, 0})
	} else {
		c.Write([]byte{5, 0})
	}
	r.Discard(4)
	if field() != "matrix.invalid" {
		return
	}
	r.Discard(2)
	c.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 80})
	if _, err := http.ReadRequest(r); err == nil {
		io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n")
	}
}

func TestErrors(t *testing.T) {
	for _, err := range []error{
		&net.OpError{Op: "proxyconnect", Net: "tcp", Err: io.EOF},
		&net.OpError{Op: "socks connect", Err: io.EOF},
		errors.New("Proxy Authentication Required"), errors.New("HTTP 407"),
		errors.New("SOCKS5: authentication failed"),
	} {
		if !IsProxyError(err) {
			t.Error(err)
		}
	}
	if classify(context.DeadlineExceeded) != TestErrTimeout || classify(tls.RecordHeaderError{}) != TestErrTLS || IsProxyError(nil) {
		t.Fatal("classification")
	}
}
