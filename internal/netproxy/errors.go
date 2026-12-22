// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package netproxy

import (
	"crypto/tls"
	"errors"
	"net"
	"strings"
)

var (
	ErrConnection     = errors.New("proxy connection failed")
	ErrAuthentication = errors.New("proxy authentication failed")
)

func IsProxyError(err error) bool {
	if errors.Is(err, ErrConnection) || errors.Is(err, ErrAuthentication) {
		return true
	}
	var op *net.OpError
	if errors.As(err, &op) && (op.Op == "proxyconnect" || op.Op == "socks connect") {
		return true
	}
	// Some transports expose only a plain CONNECT or SOCKS error. Ignore wrapper text.
	for err != nil {
		cause := errors.Unwrap(err)
		if cause == nil {
			s := strings.ToLower(err.Error())
			return proxyAuth(s) || strings.HasPrefix(s, "socks5:") ||
				strings.HasPrefix(s, "proxyconnect ") || strings.HasPrefix(s, "socks connect ")
		}
		err = cause
	}
	return false
}

func proxyAuth(s string) bool {
	for _, part := range []string{"proxy auth", "proxy-auth", "http 407", "407 proxy", "socks authentication", "username/password authentication failed", "no acceptable authentication"} {
		if strings.Contains(s, part) {
			return true
		}
	}
	return false
}

func classify(err error) TestErrorKind {
	var n net.Error
	var cert *tls.CertificateVerificationError
	var record tls.RecordHeaderError
	switch {
	case proxyAuth(strings.ToLower(err.Error())):
		return TestErrProxyAuth
	case errors.As(err, &n) && n.Timeout():
		return TestErrTimeout
	case errors.As(err, &cert) || errors.As(err, &record) || strings.Contains(err.Error(), "tls:"):
		return TestErrTLS
	case IsProxyError(err):
		return TestErrProxyConnect
	default:
		return TestErrUnreachable
	}
}
