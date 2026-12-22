// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package connstate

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
		state   State
		problem Problem
	}{
		{get(&net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Err: "no such host", Name: "example.org"}}), Offline, ProblemNoNetwork},
		{get(&net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}), Offline, ProblemNoNetwork},
		{get(context.DeadlineExceeded), Offline, ProblemTimeout},
		{get(&tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{}}), ServerError, ProblemCertificate},
		{get(&net.OpError{Op: "remote error", Err: tls.AlertError(42)}), ServerError, ProblemCertificate},
		{get(&net.OpError{Op: "remote error", Err: tls.AlertError(40)}), ServerError, ProblemUnknown},
		{get(&net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}), Offline, ProblemNoNetwork},
		{response(407, nil), Offline, ProblemProxy},
		{&net.OpError{Op: "proxyconnect", Net: "tcp", Err: context.DeadlineExceeded}, Offline, ProblemProxy},
		{&net.OpError{Op: "socks connect", Net: "tcp", Err: syscall.ECONNREFUSED}, Offline, ProblemProxy},
		{errors.New("SOCKS5: username/password authentication failed"), Offline, ProblemProxy},
		{response(429, &mautrix.MLimitExceeded), ServerError, ProblemRateLimited},
		{response(429, nil), ServerError, ProblemRateLimited},
		{response(502, nil), ServerError, ProblemServerDown},
		{response(401, &mautrix.MUnknownToken), AccountError, ProblemSessionEnded},
		{refresh(response(502, nil)), ServerError, ProblemServerDown},
		{refresh(response(400, &mautrix.ErrOAuthInvalidGrant)), AccountError, ProblemSessionEnded},
		{response(401, &mautrix.RespError{ErrCode: "M_USER_LOCKED"}), AccountError, ProblemAccountLocked},
		{response(403, &mautrix.RespError{ErrCode: "M_USER_SUSPENDED"}), AccountError, ProblemAccountSuspended},
		{&ApplyError{Err: fmt.Errorf("failed to process joined room !room:example.org: %w", badJSON)}, LocalError, ProblemLocal},
		{&ApplyError{Err: errors.New("failed to save next_batch: sqlite: database is locked")}, LocalError, ProblemLocal},
		{fmt.Errorf("failed to save room data: %w", syscall.ENOSPC), LocalError, ProblemLocal},
		{&ApplyError{Err: errors.New("renamed operation")}, LocalError, ProblemLocal},
		{sql.ErrNoRows, LocalError, ProblemLocal},
		{sql.ErrTxDone, LocalError, ProblemLocal},
		{sql.ErrConnDone, LocalError, ProblemLocal},
		{closedErr, LocalError, ProblemLocal},
		{scanErr, LocalError, ProblemLocal},
		{json.Unmarshal([]byte("{"), new(any)), Offline, ProblemNoNetwork},
		{badJSON, ServerError, ProblemServerDown},
		{errors.New("something nobody has seen before"), ServerError, ProblemUnknown},
		{errors.New("failed to process joined room: M_UNKNOWN_TOKEN"), ServerError, ProblemUnknown},
	}
	for _, c := range cases {
		err := fmt.Errorf("sync: %w", c.err)
		if got := Classify(err); got != (Failure{c.state, c.problem}) {
			t.Errorf("Classify(%v) = %+v; want %v, %v", err, got, c.state, c.problem)
		}
	}
	if !LocalError.Trouble() {
		t.Error("LocalError.Trouble() = false, want true")
	}
}
