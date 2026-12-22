// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package netproxy

import (
	"bufio"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"time"

	"golang.org/x/net/proxy"
)

const proxyDialTimeout = 10 * time.Second

// TCPDialer returns a proxy.Dialer that tunnels TCP connections according to
// this router's active proxy policy without resolving target hostnames locally.
// Returned connections preserve a *net.TCPAddr LocalAddr for WebRTC ICE TURN.
func (r *Router) TCPDialer() proxy.Dialer { return &routerTCPDialer{router: r} }

type routerTCPDialer struct{ router *Router }

func (d *routerTCPDialer) Dial(network, addr string) (net.Conn, error) {
	u, _ := d.router.Proxy(&http.Request{URL: &url.URL{Scheme: "https", Host: addr}})
	if u == nil {
		return (&net.Dialer{Timeout: proxyDialTimeout}).Dial(network, addr)
	}
	switch u.Scheme {
	case "http", "https":
		return dialHTTPConnect(u, addr)
	case "socks5", "socks5h":
		var auth *proxy.Auth
		if u.User != nil {
			pw, _ := u.User.Password()
			auth = &proxy.Auth{User: u.User.Username(), Password: pw}
		}
		sd, err := proxy.SOCKS5("tcp", ProxyDialAddr(u), auth, &net.Dialer{Timeout: proxyDialTimeout})
		if err != nil {
			return nil, err
		}
		return sd.Dial("tcp", addr)
	default:
		return (&net.Dialer{Timeout: proxyDialTimeout}).Dial(network, addr)
	}
}

func dialHTTPConnect(proxyURL *url.URL, targetAddr string) (net.Conn, error) {
	deadline := time.Now().Add(proxyDialTimeout)
	raw, err := (&net.Dialer{Timeout: proxyDialTimeout}).Dial("tcp", ProxyDialAddr(proxyURL))
	if err != nil {
		return nil, &net.OpError{Op: "proxyconnect", Net: "tcp", Err: err}
	}
	_ = raw.SetDeadline(deadline)
	conn := raw
	if proxyURL.Scheme == "https" {
		tlsConn := tls.Client(raw, &tls.Config{ServerName: proxyURL.Hostname()})
		if err := tlsConn.Handshake(); err != nil {
			_ = raw.Close()
			return nil, &net.OpError{Op: "proxyconnect", Net: "tcp", Err: err}
		}
		conn = tlsConn
	}
	hdr := make(http.Header)
	if proxyURL.User != nil {
		pw, _ := proxyURL.User.Password()
		cred := base64.StdEncoding.EncodeToString([]byte(proxyURL.User.Username() + ":" + pw))
		hdr.Set("Proxy-Authorization", "Basic "+cred)
	}
	req := &http.Request{
		Method: http.MethodConnect,
		URL:    &url.URL{Opaque: targetAddr},
		Host:   targetAddr,
		Header: hdr,
	}
	if err := req.Write(conn); err != nil {
		_ = conn.Close()
		return nil, &net.OpError{Op: "proxyconnect", Net: "tcp", Err: err}
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		_ = conn.Close()
		return nil, &net.OpError{Op: "proxyconnect", Net: "tcp", Err: err}
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_ = conn.Close()
		return nil, &net.OpError{Op: "proxyconnect", Net: "tcp", Err: fmt.Errorf("HTTP %d %s", resp.StatusCode, resp.Status)}
	}
	_ = conn.SetDeadline(time.Time{})
	if br.Buffered() > 0 {
		return &bufferedConn{Conn: conn, br: br}, nil
	}
	return conn, nil
}

type bufferedConn struct {
	net.Conn
	br *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) {
	if c.br.Buffered() > 0 {
		return c.br.Read(p)
	}
	return c.Conn.Read(p)
}
