// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix/roomstate"
	"crychic/internal/state"
)

func TestGetUserPronounsReadsMSC4592AndMSC4247(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	hits := map[string]int{}
	svc, _ := tzTestService(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits[r.URL.EscapedPath()]++
		mu.Unlock()
		switch r.URL.EscapedPath() {
		case "/_matrix/client/v3/profile/@stable:example.org":
			_, _ = io.WriteString(w, `{"m.pronouns":{"summary":"she/her"}}`)
		case "/_matrix/client/v3/profile/@stable-legacy:example.org":
			_, _ = io.WriteString(w, `{"m.pronouns":[{"language":"en","summary":"she/her"}]}`)
		case "/_matrix/client/v3/profile/@unstable:example.org":
			_, _ = io.WriteString(w, `{"com.girlkisserwx.pronouns":{"summary":"they/them"}}`)
		case "/_matrix/client/v3/profile/@legacy:example.org":
			_, _ = io.WriteString(w, `{"io.fsky.nyx.pronouns":[{"language":"en","summary":"it/its"},{"language":"en","summary":"she/her"}]}`)
		case "/_matrix/client/v3/profile/@both:example.org":
			_, _ = io.WriteString(w, `{"io.fsky.nyx.pronouns":[{"summary":"old"}],"com.girlkisserwx.pronouns":{"summary":"new"}}`)
		case "/_matrix/client/v3/profile/@long:example.org":
			_, _ = io.WriteString(w, `{"com.girlkisserwx.pronouns":{"summary":"`+strings.Repeat("x", 50)+`"}}`)
		case "/_matrix/client/v3/profile/@none:example.org":
			_, _ = io.WriteString(w, `{}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"errcode":"M_NOT_FOUND"}`)
		}
	}, nil)

	ctx := context.Background()
	for _, tc := range []struct {
		uid  id.UserID
		want string
	}{
		{"@stable:example.org", ""},
		{"@stable-legacy:example.org", ""},
		{"@unstable:example.org", "they/them"},
		{"@legacy:example.org", "it/its she/her"},
		{"@both:example.org", "new"},
		{"@long:example.org", strings.Repeat("x", MaxPronounsLength)},
	} {
		got, err := svc.GetUserPronouns(ctx, tc.uid, "")
		if err != nil || got != tc.want {
			t.Fatalf("GetUserPronouns(%s) = %q, %v; want %q", tc.uid, got, err, tc.want)
		}
	}
	path := "/_matrix/client/v3/profile/@unstable:example.org"
	if _, err := svc.GetUserPronouns(ctx, "@unstable:example.org", ""); err != nil {
		t.Fatal(err)
	}
	if hits[path] != 1 {
		t.Fatalf("profile hits = %d, want cached single fetch", hits[path])
	}

	svc.profiles.clear()
	if got, err := svc.GetUserPronouns(ctx, "@none:example.org", ""); err != nil || got != "" {
		t.Fatalf("GetUserPronouns(unset) = %q, %v", got, err)
	}
}

func TestSetOwnPronounsWritesMSC4592AndClearsOld(t *testing.T) {
	t.Parallel()
	const prefix = "/_matrix/client/v3/profile/@alice:example.org/"
	var mu sync.Mutex
	var requests []string
	putBodies := map[string]map[string]any{}
	svc, st := tzTestService(t, func(w http.ResponseWriter, r *http.Request) {
		field := strings.TrimSuffix(strings.TrimPrefix(r.URL.EscapedPath(), prefix), "/")
		mu.Lock()
		requests = append(requests, r.Method+" "+field)
		mu.Unlock()
		if r.Method == http.MethodPut {
			var body map[string]any
			if err := json.UnmarshalRead(r.Body, &body); err != nil {
				t.Error(err)
			}
			mu.Lock()
			putBodies[field] = body
			mu.Unlock()
		}
		_, _ = io.WriteString(w, "{}")
	}, nil)
	ctx := context.Background()

	if err := svc.SetOwnPronouns(ctx, "  she/they  "); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	gotBodies := maps.Clone(putBodies)
	gotRequests := slices.Clone(requests)
	mu.Unlock()
	value, ok := gotBodies["com.girlkisserwx.pronouns"]["com.girlkisserwx.pronouns"].(map[string]any)
	if !ok || value["summary"] != "she/they" || len(value) != 1 {
		t.Fatalf("MSC4592 PUT value = %v, want summary object", gotBodies["com.girlkisserwx.pronouns"])
	}
	legacyValue, ok := gotBodies["io.fsky.nyx.pronouns"]["io.fsky.nyx.pronouns"].([]any)
	if !ok || len(legacyValue) != 1 {
		t.Fatalf("MSC4247 PUT value = %v, want single-entry array", gotBodies["io.fsky.nyx.pronouns"])
	}
	legacyEntry, _ := legacyValue[0].(map[string]any)
	if legacyEntry["language"] != "en" || legacyEntry["summary"] != "she/they" || len(legacyEntry) != 2 {
		t.Fatalf("MSC4247 PUT entry = %v, want en summary", legacyEntry)
	}
	want := []string{
		"PUT com.girlkisserwx.pronouns",
		"PUT io.fsky.nyx.pronouns",
	}
	if !slices.Equal(gotRequests, want) {
		t.Fatalf("requests = %q, want %q", gotRequests, want)
	}
	st.WithRLock(func(s *state.Store) {
		if s.Account.Pronouns != "she/they" {
			t.Errorf("account pronouns = %q", s.Account.Pronouns)
		}
	})

	requests = nil
	if err := svc.SetOwnPronouns(ctx, " \n "); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	gotRequests = slices.Clone(requests)
	mu.Unlock()
	want = []string{
		"DELETE com.girlkisserwx.pronouns",
		"DELETE io.fsky.nyx.pronouns",
	}
	if !slices.Equal(gotRequests, want) {
		t.Fatalf("clear requests = %q, want %q", gotRequests, want)
	}
	st.WithRLock(func(s *state.Store) {
		if s.Account.Pronouns != "" {
			t.Errorf("cleared account pronouns = %q", s.Account.Pronouns)
		}
	})
}

func TestPronounsLegacyConversionOnEdit(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var requests []string
	svc, st := tzTestService(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.EscapedPath() == "/_matrix/client/v3/profile/@alice:example.org" {
			_, _ = io.WriteString(w, `{"io.fsky.nyx.pronouns":[{"language":"en","summary":"old/old"}]}`)
			return
		}
		mu.Lock()
		requests = append(requests, r.Method+" "+r.URL.EscapedPath())
		mu.Unlock()
		_, _ = io.WriteString(w, "{}")
	}, nil)
	ctx := context.Background()
	got, err := svc.GetOwnPronouns(ctx)
	if err != nil || got != "old/old" {
		t.Fatalf("GetOwnPronouns = %q, %v", got, err)
	}
	// Saving the same summary still rewrites it in the MSC4592 shape.
	if err := svc.SetOwnPronouns(ctx, got); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	gotRequests := slices.Clone(requests)
	mu.Unlock()
	wantRequests := []string{
		"PUT /_matrix/client/v3/profile/@alice:example.org/com.girlkisserwx.pronouns",
		"PUT /_matrix/client/v3/profile/@alice:example.org/io.fsky.nyx.pronouns",
	}
	if !slices.Equal(gotRequests, wantRequests) {
		t.Fatalf("conversion requests = %q, want %q", gotRequests, wantRequests)
	}
	st.WithRLock(func(s *state.Store) {
		if s.Account.Pronouns != "old/old" {
			t.Errorf("converted account = %q", s.Account.Pronouns)
		}
	})
}

func TestSetOwnPronounsValidationAndErrors(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var requests int
	svc, st := tzTestService(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests++
		mu.Unlock()
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"errcode":"M_UNRECOGNIZED"}`)
	}, nil)
	ctx := context.Background()
	if err := svc.SetOwnPronouns(ctx, strings.Repeat("a", MaxPronounsLength+1)); !errors.Is(err, ErrPronounsTooLong) {
		t.Fatalf("too long error = %v", err)
	}
	mu.Lock()
	gotRequests := requests
	mu.Unlock()
	if gotRequests != 0 {
		t.Fatalf("invalid input made %d requests", gotRequests)
	}
	if err := svc.SetOwnPronouns(ctx, "she/her"); !errors.Is(err, ErrPronounsUnsupported) {
		t.Fatalf("unsupported error = %v", err)
	}
	st.WithRLock(func(s *state.Store) {
		if s.Account.Pronouns != "" {
			t.Fatalf("failed set changed account pronouns to %q", s.Account.Pronouns)
		}
	})

	var nilSvc *Service
	if _, err := nilSvc.GetOwnPronouns(ctx); err == nil {
		t.Fatal("nil service GetOwnPronouns returned nil error")
	}
	if err := nilSvc.SetOwnPronouns(ctx, "she/her"); err == nil {
		t.Fatal("nil service SetOwnPronouns returned nil error")
	}
}

func TestSetOwnPronounsCleansControlCharacters(t *testing.T) {
	t.Parallel()
	const prefix = "/_matrix/client/v3/profile/@alice:example.org/"
	var mu sync.Mutex
	putBodies := map[string]map[string]any{}
	svc, _ := tzTestService(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			field := strings.TrimSuffix(strings.TrimPrefix(r.URL.EscapedPath(), prefix), "/")
			var body map[string]any
			if err := json.UnmarshalRead(r.Body, &body); err != nil {
				t.Error(err)
			}
			mu.Lock()
			putBodies[field] = body
			mu.Unlock()
		}
		_, _ = io.WriteString(w, "{}")
	}, nil)
	if err := svc.SetOwnPronouns(t.Context(), "she\nher\t"); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	got := maps.Clone(putBodies)
	mu.Unlock()
	newValue, _ := got["com.girlkisserwx.pronouns"]["com.girlkisserwx.pronouns"].(map[string]any)
	if newValue["summary"] != "she her" {
		t.Fatalf("MSC4592 PUT value = %v, want sanitized summary", got["com.girlkisserwx.pronouns"])
	}
	legacyValue, _ := got["io.fsky.nyx.pronouns"]["io.fsky.nyx.pronouns"].([]any)
	if len(legacyValue) != 1 {
		t.Fatalf("MSC4247 PUT value = %v, want single-entry array", got["io.fsky.nyx.pronouns"])
	}
	legacyEntry, _ := legacyValue[0].(map[string]any)
	if legacyEntry["language"] != "en" || legacyEntry["summary"] != "she her" {
		t.Fatalf("MSC4247 PUT entry = %v, want sanitized summary", legacyEntry)
	}
}

func TestPronounsProfileCapability(t *testing.T) {
	t.Parallel()
	versions := &mautrix.RespVersions{Versions: []mautrix.SpecVersion{mautrix.SpecV116}}
	for _, tc := range []struct {
		caps string
		want bool
	}{
		{`{"capabilities":{}}`, true},
		{`{"capabilities":{"m.profile_fields":{"enabled":true,"allowed":["m.tz"]}}}`, false},
		{`{"capabilities":{"m.profile_fields":{"enabled":true,"allowed":["com.girlkisserwx.pronouns"]}}}`, true},
		{`{"capabilities":{"m.profile_fields":{"enabled":false}}}`, false},
	} {
		if got := parseServerCapabilities(parseCapsJSON(t, tc.caps), nil, versions).CanSetPronouns; got != tc.want {
			t.Errorf("CanSetPronouns = %v for %s", got, tc.caps)
		}
	}
}

func TestGetUserPronounsRoomOverride(t *testing.T) {
	t.Parallel()
	const (
		bob = id.UserID("@bob:example.org")
		rid = id.RoomID("!room:example.org")
	)
	svc := &Service{
		store: state.NewStore(),
		roomState: testRoomState(map[id.RoomID]map[id.UserID]roomstate.Member{
			rid: {bob: {DisplayName: "Bob", Pronouns: "he/him"}},
		}),
	}
	bobPronouns := "she/her"
	svc.profiles.merge(bob, userProfile{pronouns: &bobPronouns})

	if got, err := svc.GetUserPronouns(context.Background(), bob, rid); err != nil || got != "he/him" {
		t.Fatalf("GetUserPronouns in room = %q, %v; want he/him", got, err)
	}
	if got, err := svc.GetUserPronouns(context.Background(), bob, ""); err != nil || got != "she/her" {
		t.Fatalf("GetUserPronouns out of room = %q, %v; want she/her", got, err)
	}
}
