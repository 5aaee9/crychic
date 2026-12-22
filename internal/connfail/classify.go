// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package connfail classifies connection errors for sync, startup and calls.
package connfail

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

	"crychic/internal/connstate"
	"crychic/internal/netproxy"
)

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

func Classify(err error) connstate.Failure {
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
		return connstate.Failure{State: connstate.AccountError, Problem: connstate.ProblemSessionEnded}
	case errors.Is(err, mautrix.RespError{ErrCode: "M_USER_LOCKED"}):
		return connstate.Failure{State: connstate.AccountError, Problem: connstate.ProblemAccountLocked}
	case errors.Is(err, mautrix.RespError{ErrCode: "M_USER_SUSPENDED"}), errors.Is(err, mautrix.MUserDeactivated):
		return connstate.Failure{State: connstate.AccountError, Problem: connstate.ProblemAccountSuspended}
	case errors.Is(err, mautrix.MLimitExceeded), status == http.StatusTooManyRequests:
		return connstate.Failure{State: connstate.ServerError, Problem: connstate.ProblemRateLimited}
	case status == http.StatusProxyAuthRequired, !hasResponse && netproxy.IsProxyError(err):
		return connstate.Failure{State: connstate.Offline, Problem: connstate.ProblemProxy}
	case certificateAlert(op), errors.As(err, &cert), errors.As(err, &authority), errors.As(err, &invalid), errors.As(err, &hostname):
		return connstate.Failure{State: connstate.ServerError, Problem: connstate.ProblemCertificate}
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &network) && network.Timeout():
		return connstate.Failure{State: connstate.Offline, Problem: connstate.ProblemTimeout}
	case errors.As(err, &dns), op != nil && op.Op == "dial" && (strings.HasPrefix(op.Net, "tcp") || strings.HasPrefix(op.Net, "udp")),
		errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF),
		errors.Is(err, syscall.ECONNREFUSED), errors.Is(err, syscall.ENETUNREACH), errors.Is(err, syscall.EHOSTUNREACH),
		errors.Is(err, syscall.ECONNRESET), errors.Is(err, syscall.EPIPE):
		return connstate.Failure{State: connstate.Offline, Problem: connstate.ProblemNoNetwork}
	case errors.As(err, &apply), errors.As(err, &db), errors.Is(err, syscall.ENOSPC), sqlError(err):
		return connstate.Failure{State: connstate.LocalError, Problem: connstate.ProblemLocal}
	case errors.Is(err, ErrParseBackupKey), status >= 500 && status < 600, resp.ErrCode == mautrix.MUnknown.ErrCode,
		errors.As(err, &syntax), errors.As(err, &semantic), errors.As(err, &legacySyntax):
		return connstate.Failure{State: connstate.ServerError, Problem: connstate.ProblemServerDown}
	default:
		return connstate.Failure{State: connstate.ServerError, Problem: connstate.ProblemUnknown}
	}
}
