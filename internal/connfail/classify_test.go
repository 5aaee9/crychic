// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package connfail

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"syscall"
	"testing"

	"github.com/liustack/sqlite"
	"maunium.net/go/mautrix"

	"crychic/internal/connstate"
)

func TestClassify(t *testing.T) {
	get := func(err error) error {
		return &url.Error{Op: "Get", URL: "https://example.org/_matrix/client/v3/sync", Err: err}
	}
	response := func(status int, resp *mautrix.RespError) error {
		return mautrix.HTTPError{Response: &http.Response{StatusCode: status}, RespError: resp}
	}
	refresh := func(err error) error { return fmt.Errorf("failed to refresh access token: %w", err) }
	badJSON := json.Unmarshal([]byte("!"), new(any))
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	scanErr := db.QueryRowContext(t.Context(), "SELECT 'alice'").Scan(new(int))
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	closedErr := db.PingContext(t.Context())
	cases := []struct {
		err     error
		state   connstate.State
		problem connstate.Problem
	}{
		{get(&net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Err: "no such host", Name: "example.org"}}), connstate.Offline, connstate.ProblemNoNetwork},
		{get(&net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}), connstate.Offline, connstate.ProblemNoNetwork},
		{get(context.DeadlineExceeded), connstate.Offline, connstate.ProblemTimeout},
		{get(&tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{}}), connstate.ServerError, connstate.ProblemCertificate},
		{get(&net.OpError{Op: "remote error", Err: tls.AlertError(42)}), connstate.ServerError, connstate.ProblemCertificate},
		{get(&net.OpError{Op: "remote error", Err: tls.AlertError(40)}), connstate.ServerError, connstate.ProblemUnknown},
		{get(&net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}), connstate.Offline, connstate.ProblemNoNetwork},
		{response(407, nil), connstate.Offline, connstate.ProblemProxy},
		{&net.OpError{Op: "proxyconnect", Net: "tcp", Err: context.DeadlineExceeded}, connstate.Offline, connstate.ProblemProxy},
		{&net.OpError{Op: "socks connect", Net: "tcp", Err: syscall.ECONNREFUSED}, connstate.Offline, connstate.ProblemProxy},
		{errors.New("SOCKS5: username/password authentication failed"), connstate.Offline, connstate.ProblemProxy},
		{response(429, &mautrix.MLimitExceeded), connstate.ServerError, connstate.ProblemRateLimited},
		{response(429, nil), connstate.ServerError, connstate.ProblemRateLimited},
		{response(502, nil), connstate.ServerError, connstate.ProblemServerDown},
		{response(401, &mautrix.MUnknownToken), connstate.AccountError, connstate.ProblemSessionEnded},
		{refresh(response(502, nil)), connstate.ServerError, connstate.ProblemServerDown},
		{refresh(response(400, &mautrix.ErrOAuthInvalidGrant)), connstate.AccountError, connstate.ProblemSessionEnded},
		{response(401, &mautrix.RespError{ErrCode: "M_USER_LOCKED"}), connstate.AccountError, connstate.ProblemAccountLocked},
		{response(403, &mautrix.RespError{ErrCode: "M_USER_SUSPENDED"}), connstate.AccountError, connstate.ProblemAccountSuspended},
		{&ApplyError{Err: fmt.Errorf("failed to process joined room !room:example.org: %w", badJSON)}, connstate.LocalError, connstate.ProblemLocal},
		{&ApplyError{Err: errors.New("failed to save next_batch: sqlite: database is locked")}, connstate.LocalError, connstate.ProblemLocal},
		{fmt.Errorf("failed to save room data: %w", syscall.ENOSPC), connstate.LocalError, connstate.ProblemLocal},
		{&ApplyError{Err: errors.New("renamed operation")}, connstate.LocalError, connstate.ProblemLocal},
		{sql.ErrNoRows, connstate.LocalError, connstate.ProblemLocal},
		{sql.ErrTxDone, connstate.LocalError, connstate.ProblemLocal},
		{sql.ErrConnDone, connstate.LocalError, connstate.ProblemLocal},
		{closedErr, connstate.LocalError, connstate.ProblemLocal},
		{scanErr, connstate.LocalError, connstate.ProblemLocal},
		{json.Unmarshal([]byte("{"), new(any)), connstate.Offline, connstate.ProblemNoNetwork},
		{badJSON, connstate.ServerError, connstate.ProblemServerDown},
		{errors.New("something nobody has seen before"), connstate.ServerError, connstate.ProblemUnknown},
		{errors.New("failed to process joined room: M_UNKNOWN_TOKEN"), connstate.ServerError, connstate.ProblemUnknown},
	}
	for _, c := range cases {
		err := fmt.Errorf("sync: %w", c.err)
		if got := Classify(err); got != (connstate.Failure{State: c.state, Problem: c.problem}) {
			t.Errorf("Classify(%v) = %+v; want %v, %v", err, got, c.state, c.problem)
		}
	}
	if !connstate.LocalError.Trouble() {
		t.Error("connstate.LocalError.Trouble() = false, want true")
	}
}
