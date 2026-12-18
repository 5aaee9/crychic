// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package connstate names what the user sees of an account's connection
// and works out which of those a sync error means. It knows nothing of how
// the client connects, so the matrix and UI packages can share it.
package connstate

import (
	"strings"

	"crychic/internal/netproxy"
)

// State is the account's connection as the user sees it.
type State uint8

const (
	Initializing State = iota
	Connecting
	CatchingUp
	Online
	Offline
	ServerError
	AccountError
	LocalError
)

// Trouble reports whether the state needs the user's attention.
func (c State) Trouble() bool {
	return c == Offline || c == ServerError || c == AccountError || c == LocalError
}

// Problem narrows a failing state down to its cause.
type Problem uint8

const (
	ProblemNone Problem = iota
	ProblemNoNetwork
	ProblemTimeout
	ProblemCertificate
	ProblemRateLimited
	ProblemServerDown
	ProblemSessionEnded
	ProblemAccountLocked
	ProblemAccountSuspended
	ProblemUnknown
	// ProblemCaptivePortal: the network wants the user to sign in first.
	ProblemCaptivePortal
	ProblemProxy
	ProblemLocal
)

// Classify maps a sync error to the state and cause the user cares
// about. The sync status event carries the error only as text, so the
// error codes and the standard library's messages are matched in it.
func Classify(text string) (State, Problem) {
	has := func(subs ...string) bool {
		for _, sub := range subs {
			if strings.Contains(text, sub) {
				return true
			}
		}
		return false
	}
	switch {
	case has("M_UNKNOWN_TOKEN", "M_MISSING_TOKEN", "invalid_grant"):
		return AccountError, ProblemSessionEnded
	case has("M_USER_LOCKED"):
		return AccountError, ProblemAccountLocked
	case has("M_USER_SUSPENDED", "M_USER_DEACTIVATED"):
		return AccountError, ProblemAccountSuspended
	case has("M_LIMIT_EXCEEDED", "HTTP 429"):
		return ServerError, ProblemRateLimited
	case netproxy.IsProxyErrorText(text):
		return Offline, ProblemProxy
	case has("x509:", "tls: failed to verify", "certificate"):
		return ServerError, ProblemCertificate
	case has("Client.Timeout", "timeout awaiting", "i/o timeout", "deadline exceeded", "TLS handshake timeout"):
		return Offline, ProblemTimeout
	case has("no such host", "connection refused", "network is unreachable", "no route to host",
		"connection reset", "dial tcp", "dial udp", "EOF", "server misbehaving", "broken pipe"):
		return Offline, ProblemNoNetwork
	case has("sql:", "SQLITE_", "sqlite:", "database is locked", "database is full",
		"database disk image is malformed", "disk I/O error", "no space left on device",
		"failed to process joined room", "failed to process invited room", "failed to process left room",
		"failed to save ", "failed to begin transaction", "failed to commit transaction",
		"failed to mark changed device lists"):
		return LocalError, ProblemLocal
	case has("HTTP 5", "M_UNKNOWN", "invalid character", "failed to parse", "unexpected end of JSON"):
		return ServerError, ProblemServerDown
	}
	return ServerError, ProblemUnknown
}
