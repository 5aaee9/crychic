// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"syscall"
	"time"

	"maunium.net/go/mautrix/federation"

	"crychic/internal/netproxy"
)

// newPublicHTTPClient connects only to public addresses, checked on every
// connection so redirects and DNS answers cannot reach the local network.
// A proxy the user configured is trusted, and it makes the connections
// itself.
func newPublicHTTPClient(r *netproxy.Router) *http.Client {
	return newPolicyHTTPClient(r, federation.DefaultAllowIP)
}

func newPolicyHTTPClient(r *netproxy.Router, allowIP func(net.IP) bool) *http.Client {
	if r == nil {
		r = netproxy.Default()
	}
	transport := netproxy.CloneDefaultTransport()
	transport.Proxy = r.Proxy
	direct := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	if allowIP != nil {
		filtered := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second, Control: ipFilterControl(allowIP)}
		transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			if r.IsActiveProxyDialAddr(addr) {
				return direct.DialContext(ctx, network, addr)
			}
			return filtered.DialContext(ctx, network, addr)
		}
	} else {
		transport.DialContext = direct.DialContext
	}
	return &http.Client{Transport: transport}
}

func ipFilterControl(allowIP func(net.IP) bool) func(network, address string, _ syscall.RawConn) error {
	return func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		if ip := net.ParseIP(host); ip == nil || !allowIP(ip) {
			return fmt.Errorf("%w to %s", federation.ErrIPFiltered, host)
		}
		return nil
	}
}
