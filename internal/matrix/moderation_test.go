// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json/v2"
	"io"
	"net/http"
	"testing"
)

func TestBanUserRedactionHint(t *testing.T) {
	t.Parallel()
	var body map[string]any
	svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/_matrix/client/v3/rooms/!r:example.org/ban" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		}
		body = nil
		if err := json.UnmarshalRead(r.Body, &body); err != nil {
			t.Error(err)
		}
		_, _ = io.WriteString(w, "{}")
	}))
	const field = "org.matrix.msc4293.redact_events"
	const room, user = "!r:example.org", "@bob:example.org"
	if err := svc.BanUserWithOptions(t.Context(), room, user, " spam ", true); err != nil {
		t.Fatal(err)
	}
	if body[field] != true || body["user_id"] != user || body["reason"] != "spam" {
		t.Fatalf("ban with redaction hint: %v", body)
	}
	if err := svc.BanUser(t.Context(), room, user, ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := body[field]; ok || body["user_id"] != user {
		t.Fatalf("ordinary ban: %v", body)
	}
}
