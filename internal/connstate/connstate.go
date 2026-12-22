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
	"database/sql"
	legacyjson "encoding/json"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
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

// ApplyError marks errors from persisting sync or account data.
type ApplyError struct{ Err error }

func (e *ApplyError) Error() string { return e.Err.Error() }
func (e *ApplyError) Unwrap() error { return e.Err }

// crypto/tls wraps its private alert type in a net.OpError.
func certificateAlert(op *net.OpError) bool {
	if op == nil || (op.Op != "remote error" && op.Op != "local error") {
		return false
	}
	msg := op.Err.Error()
	return strings.HasPrefix(msg, "tls: ") && strings.Contains(msg, "certificate")
}

func sqlError(err error) bool {
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, sql.ErrTxDone) || errors.Is(err, sql.ErrConnDone) {
		return true
	}
	// database/sql exports no sentinel for a closed database or Scan and argument conversion failures.
	for ; err != nil; err = errors.Unwrap(err) {
		if strings.HasPrefix(err.Error(), "sql: ") {
			return true
		}
	}
	return false
}

var ErrParseBackupKey = errors.New("failed to parse megolm backup key")

func Classify(err error) Failure {
	var httpErr mautrix.HTTPError
	var resp mautrix.RespError
	var cert *tls.CertificateVerificationError
	var authority x509.UnknownAuthorityError
	var invalid x509.CertificateInvalidError
	var hostname x509.HostnameError
	op, _ := errors.AsType[*net.OpError](err)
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
	case certificateAlert(op), errors.As(err, &cert), errors.As(err, &authority), errors.As(err, &invalid), errors.As(err, &hostname):
		return Failure{ServerError, ProblemCertificate}
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &network) && network.Timeout():
		return Failure{Offline, ProblemTimeout}
	case errors.As(err, &dns), op != nil && op.Op == "dial" && (strings.HasPrefix(op.Net, "tcp") || strings.HasPrefix(op.Net, "udp")),
		errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF),
		errors.Is(err, syscall.ECONNREFUSED), errors.Is(err, syscall.ENETUNREACH), errors.Is(err, syscall.EHOSTUNREACH),
		errors.Is(err, syscall.ECONNRESET), errors.Is(err, syscall.EPIPE):
		return Failure{Offline, ProblemNoNetwork}
	case errors.As(err, &apply), errors.As(err, &db), errors.Is(err, syscall.ENOSPC), sqlError(err):
		return Failure{LocalError, ProblemLocal}
	case errors.Is(err, ErrParseBackupKey), status >= 500 && status < 600, resp.ErrCode == mautrix.MUnknown.ErrCode,
		errors.As(err, &syntax), errors.As(err, &semantic), errors.As(err, &legacySyntax):
		return Failure{ServerError, ProblemServerDown}
	default:
		return Failure{ServerError, ProblemUnknown}
	}
}
