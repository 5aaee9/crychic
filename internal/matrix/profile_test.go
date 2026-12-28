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
	"sync/atomic"
	"testing"

	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix/mxerr"
	"crychic/internal/matrix/roomstate"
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

func TestGetAndCachedUserProfile(t *testing.T) {
	t.Parallel()
	const (
		bob = id.UserID("@bob:example.org")
		rid = id.RoomID("!room:example.org")
	)
	var hits atomic.Int32
	svc, _ := tzTestService(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = io.WriteString(w, "{"+
			"\"displayname\": \"Bob\","+
			"\"avatar_url\": \"mxc://example.org/face\","+
			"\"m.tz\": \"Asia/Tokyo\","+
			"\"m.banner_url\": \"mxc://example.org/banner\","+
			"\"gay.fomx.biography\": {\"m.text\": [{\"body\": \"Hello\"}]},"+
			"\"com.girlkisserwx.pronouns\": {\"summary\": \"they/them\"}"+
			"}")
	}, nil)
	svc.roomState = testRoomState(map[id.RoomID]map[id.UserID]roomstate.Member{
		rid: {bob: {DisplayName: "Bob", Pronouns: "he/him"}},
	})

	if cached, fresh := svc.CachedUserProfile(bob, rid); fresh || cached.Pronouns != "he/him" {
		t.Fatalf("before fetch: cached=%+v fresh=%v, want room pronouns only and fresh=false", cached, fresh)
	}

	got, err := svc.GetUserProfile(context.Background(), bob, rid)
	if err != nil {
		t.Fatalf("GetUserProfile failed: %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("HTTP hits = %d, want 1", hits.Load())
	}
	if got.DisplayName != "Bob" ||
		got.AvatarMXC != "mxc://example.org/face" ||
		got.BannerMXC != "mxc://example.org/banner" ||
		got.TimeZone != "Asia/Tokyo" ||
		got.Bio.PlainText != "Hello" ||
		got.Pronouns != "he/him" {
		t.Fatalf("GetUserProfile = %+v", got)
	}

	// CachedUserProfile hits TTL cache; room override only applies when roomID matches.
	cachedRoom, fresh := svc.CachedUserProfile(bob, rid)
	if !fresh || cachedRoom.Pronouns != "he/him" || cachedRoom.TimeZone != "Asia/Tokyo" {
		t.Fatalf("CachedUserProfile(room) = %+v fresh=%v", cachedRoom, fresh)
	}
	cachedGlobal, fresh := svc.CachedUserProfile(bob, "")
	if !fresh || cachedGlobal.Pronouns != "they/them" {
		t.Fatalf("CachedUserProfile(global) = %+v fresh=%v", cachedGlobal, fresh)
	}

	// Second GetUserProfile hits cache with zero extra HTTP requests.
	if _, err := svc.GetUserProfile(context.Background(), bob, ""); err != nil {
		t.Fatalf("cached GetUserProfile failed: %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("HTTP hits after cache = %d, want 1", hits.Load())
	}

	// Clearing TTL profile cache keeps the long-lived banner cache and marks fresh=false.
	svc.profiles.clear()
	stale, fresh := svc.CachedUserProfile(bob, "")
	if fresh || stale.BannerMXC != "mxc://example.org/banner" {
		t.Fatalf("after clear: stale=%+v fresh=%v, want banner preserved and fresh=false", stale, fresh)
	}
}
