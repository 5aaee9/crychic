// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package connstate

import "testing"

func TestClassify(t *testing.T) {
	cases := []struct {
		text    string
		state   State
		problem Problem
	}{
		{`Get "https://example.org/_matrix/client/v3/sync": dial tcp: lookup example.org: no such host`, Offline, ProblemNoNetwork},
		{`Get "https://example.org/_matrix/client/v3/sync": dial tcp 192.0.2.1:443: connect: connection refused`, Offline, ProblemNoNetwork},
		{`Get "https://example.org/_matrix/client/v3/sync": net/http: timeout awaiting response headers`, Offline, ProblemTimeout},
		{`Get "https://example.org/_matrix/client/v3/sync": tls: failed to verify certificate: x509: certificate signed by unknown authority`, ServerError, ProblemCertificate},
		{"HTTP 407", Offline, ProblemProxy},
		{"proxyconnect tcp: i/o timeout", Offline, ProblemProxy},
		{"socks connect tcp: connection refused", Offline, ProblemProxy},
		{"SOCKS5: username/password authentication failed", Offline, ProblemProxy},
		{`M_LIMIT_EXCEEDED (HTTP 429): Too Many Requests`, ServerError, ProblemRateLimited},
		{`failed to GET /_matrix/client/v3/sync (HTTP 502): Bad Gateway`, ServerError, ProblemServerDown},
		{`M_UNKNOWN_TOKEN (HTTP 401): Invalid access token`, AccountError, ProblemSessionEnded},
		{`failed to refresh access token: failed to POST /oauth2/token (HTTP 502)`, ServerError, ProblemServerDown},
		{`failed to refresh access token: invalid_grant (HTTP 400): token revoked`, AccountError, ProblemSessionEnded},
		{`M_USER_LOCKED (HTTP 401): This account has been locked`, AccountError, ProblemAccountLocked},
		{`M_USER_SUSPENDED (HTTP 403): This account has been suspended`, AccountError, ProblemAccountSuspended},
		{`failed to process joined room !guWgGxaUbfqJsBtwTr:gnome.org: failed to save event $7fT9aaahMsPIyl6KpI2-Aqs_YezB2qKYVbhBvUVwtm4: sql: converting argument $11 type: jsontext: invalid UTF-8 within "/preview_text" after offset 3288`, LocalError, ProblemLocal},
		{`failed to save next_batch: sqlite: database is locked`, LocalError, ProblemLocal},
		{`failed to save room data: no space left on device`, LocalError, ProblemLocal},
		{`something nobody has seen before`, ServerError, ProblemUnknown},
	}
	for _, c := range cases {
		state, problem := Classify(c.text)
		if state != c.state || problem != c.problem {
			t.Errorf("Classify(%q) = %v, %v; want %v, %v", c.text, state, problem, c.state, c.problem)
		}
	}
	if !LocalError.Trouble() {
		t.Error("LocalError.Trouble() = false, want true")
	}
}
