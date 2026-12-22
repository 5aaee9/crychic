// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package connstate names what the user sees of an account's connection
// and works out which of those a sync error means. It knows nothing of how
// the client connects, so the matrix and UI packages can share it.
package connstate

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	legacyjson "encoding/json"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"net"
	"net/http"
	"syscall"

	"github.com/liustack/sqlite"
	"maunium.net/go/mautrix"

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
	ProblemProxy
	ProblemLocal
)

// Failure keeps the connection state and cause together across sync events.
type Failure struct {
	State   State
	Problem Problem
}

// ApplyError marks errors from applying a sync batch to the local database.
type ApplyError struct{ Err error }

func (e *ApplyError) Error() string { return e.Err.Error() }
func (e *ApplyError) Unwrap() error { return e.Err }

func Classify(err error) Failure {
	var httpErr mautrix.HTTPError
	var resp mautrix.RespError
	var cert *tls.CertificateVerificationError
	var authority x509.UnknownAuthorityError
	var invalid x509.CertificateInvalidError
	var hostname x509.HostnameError
	var op *net.OpError
	var dns *net.DNSError
	var network net.Error
	var apply *ApplyError
	var db *sqlite.Error
	var syntax *jsontext.SyntacticError
	var semantic *json.SemanticError
	var legacySyntax *legacyjson.SyntaxError
	hasResponse := errors.As(err, &resp)
	status := resp.StatusCode
	if errors.As(err, &httpErr) && httpErr.Response != nil {
		status = httpErr.Response.StatusCode
	}
	switch {
	case errors.Is(err, mautrix.MUnknownToken), errors.Is(err, mautrix.MMissingToken), errors.Is(err, mautrix.ErrOAuthInvalidGrant):
		return Failure{AccountError, ProblemSessionEnded}
	case errors.Is(err, mautrix.RespError{ErrCode: "M_USER_LOCKED"}):
		return Failure{AccountError, ProblemAccountLocked}
	case errors.Is(err, mautrix.RespError{ErrCode: "M_USER_SUSPENDED"}), errors.Is(err, mautrix.MUserDeactivated):
		return Failure{AccountError, ProblemAccountSuspended}
	case errors.Is(err, mautrix.MLimitExceeded), status == http.StatusTooManyRequests:
		return Failure{ServerError, ProblemRateLimited}
	case status == http.StatusProxyAuthRequired, !hasResponse && netproxy.IsProxyError(err):
		return Failure{Offline, ProblemProxy}
	case errors.As(err, &cert), errors.As(err, &authority), errors.As(err, &invalid), errors.As(err, &hostname):
		return Failure{ServerError, ProblemCertificate}
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &network) && network.Timeout():
		return Failure{Offline, ProblemTimeout}
	case errors.As(err, &dns), errors.As(err, &op),
		errors.Is(err, syscall.ECONNREFUSED), errors.Is(err, syscall.ENETUNREACH), errors.Is(err, syscall.EHOSTUNREACH),
		errors.Is(err, syscall.ECONNRESET), errors.Is(err, syscall.EPIPE):
		return Failure{Offline, ProblemNoNetwork}
	case errors.As(err, &apply), errors.As(err, &db), errors.Is(err, syscall.ENOSPC):
		return Failure{LocalError, ProblemLocal}
	case status >= 500 && status < 600, resp.ErrCode == mautrix.MUnknown.ErrCode,
		errors.As(err, &syntax), errors.As(err, &semantic), errors.As(err, &legacySyntax):
		return Failure{ServerError, ProblemServerDown}
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return Failure{Offline, ProblemNoNetwork}
	default:
		return Failure{ServerError, ProblemUnknown}
	}
}
