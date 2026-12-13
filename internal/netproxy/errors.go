// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package netproxy

import (
	"crypto/tls"
	"errors"
	"net"
	"strings"
)

func IsProxyError(err error) bool { return err != nil && IsProxyErrorText(err.Error()) }

func proxyAuth(s string) bool {
	for _, part := range []string{"proxy auth", "proxy-auth", "http 407", "407 proxy", "socks authentication", "username/password authentication failed", "no acceptable authentication"} {
		if strings.Contains(s, part) {
			return true
		}
	}
	return false
}

func IsProxyErrorText(text string) bool {
	s := strings.ToLower(text)
	return proxyAuth(s) || strings.Contains(s, "proxyconnect") || strings.Contains(s, "socks connect") || strings.Contains(s, "socks5") || strings.Contains(s, "proxy connection")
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
