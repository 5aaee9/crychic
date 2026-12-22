// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix/mxerr"
)

func TestGetUserProperties(t *testing.T) {
	t.Parallel()
	svc, _ := tzTestService(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/_matrix/client/v3/profile/@bob:example.org" {
			t.Errorf("unexpected request: %s", r.URL)
		}
		_, _ = io.WriteString(w, `{
			"displayname": "Bob",
			"avatar_url": "mxc://example.org/face",
			"m.tz": "Asia/Tokyo",
			"gay.fomx.biography": {"m.text": [{"body": "Hi"}]}
		}`)
	}, nil)

	got, err := svc.GetUserProperties(context.Background(), "@bob:example.org")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "\n  \"displayname\": \"Bob\"") {
		t.Fatalf("source is not pretty-printed: %s", got)
	}
	var profile map[string]any
	if err := json.Unmarshal([]byte(got), &profile); err != nil {
		t.Fatalf("invalid JSON source: %v\n%s", err, got)
	}
	if profile["displayname"] != "Bob" || profile["avatar_url"] != "mxc://example.org/face" || profile["m.tz"] != "Asia/Tokyo" {
		t.Fatalf("profile = %+v, want displayname, avatar_url and extension fields", profile)
	}
	if _, ok := profile["gay.fomx.biography"]; !ok {
		t.Fatalf("profile = %+v, want biography extension", profile)
	}
}

func TestGetUserPropertiesErrors(t *testing.T) {
	t.Parallel()
	svc, _ := tzTestService(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"errcode":"M_NOT_FOUND","error":"Not found"}`)
	}, nil)
	if _, err := svc.GetUserProperties(context.Background(), "@bob:example.org"); err == nil {
		t.Fatal("GetUserProperties returned nil error for 404")
	}

	var nilService *Service
	if _, err := nilService.GetUserProperties(context.Background(), "@bob:example.org"); !errors.Is(err, mxerr.ErrClientUnavailable) {
		t.Fatalf("nil service error = %v, want ErrClientUnavailable", err)
	}
	if _, err := svc.GetUserProperties(context.Background(), id.UserID("")); !errors.Is(err, mxerr.ErrClientUnavailable) {
		t.Fatalf("empty user error = %v, want ErrClientUnavailable", err)
	}
}
