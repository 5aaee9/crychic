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
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = r.Proxy
	direct := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	public := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second, Control: rejectNonPublicIP}
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if r.IsActiveProxyDialAddr(addr) {
			return direct.DialContext(ctx, network, addr)
		}
		return public.DialContext(ctx, network, addr)
	}
	return &http.Client{Transport: transport}
}

func rejectNonPublicIP(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	if ip := net.ParseIP(host); ip == nil || !federation.DefaultAllowIP(ip) {
		return fmt.Errorf("%w to %s", federation.ErrIPFiltered, host)
	}
	return nil
}
