// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"crychic/internal/hicli"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/state"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func TestUpdateAccountData(t *testing.T) {
	t.Parallel()
	var getStatus int
	var getBody, putBody string
	puts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			w.WriteHeader(getStatus)
			_, _ = io.WriteString(w, getBody)
		case http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			putBody = string(body)
			puts++
			_, _ = io.WriteString(w, "{}")
		}
	}))
	t.Cleanup(srv.Close)
	cli, err := mautrix.NewClient(srv.URL, "@me:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{client: &hicli.HiClient{Client: cli}}
	ctx := context.Background()

	getStatus, getBody = http.StatusNotFound, `{"errcode":"M_NOT_FOUND"}`
	var seen jsontext.Value
	err = svc.updateAccountData(ctx, "x.test", func(existing jsontext.Value) (any, bool, error) {
		seen = existing
		return map[string]int{"n": 1}, true, nil
	})
	if err != nil || seen != nil || puts != 1 || putBody != `{"n":1}` {
		t.Fatalf("missing event: err=%v seen=%q puts=%d body=%q", err, seen, puts, putBody)
	}

	getStatus, getBody = http.StatusOK, `{"n":1}`
	err = svc.updateAccountData(ctx, "x.test", func(existing jsontext.Value) (any, bool, error) {
		seen = existing
		return nil, false, nil
	})
	if err != nil || string(seen) != `{"n":1}` || puts != 1 {
		t.Fatalf("skip write: err=%v seen=%q puts=%d", err, seen, puts)
	}

	getStatus, getBody = http.StatusForbidden, `{"errcode":"M_FORBIDDEN"}`
	called := false
	err = svc.updateAccountData(ctx, "x.test", func(jsontext.Value) (any, bool, error) {
		called = true
		return nil, true, nil
	})
	if err == nil || called || puts != 1 {
		t.Fatalf("get error: err=%v called=%v puts=%d", err, called, puts)
	}
}

func TestGetAccountDataSource(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, db := openMatrixTestDB(t, filepath.Join(t.TempDir(), "matrix.db"))
	const me = id.UserID("@me:example.org")
	const room = id.RoomID("!room:example.org")

	put := func(user id.UserID, typ, content string) {
		t.Helper()
		if _, err := db.AccountData.Put(ctx, user, event.Type{Type: typ, Class: event.AccountDataEventType}, jsontext.Value(content)); err != nil {
			t.Fatalf("put global %s: %v", typ, err)
		}
	}
	put(me, "im.ponies.emote_rooms", `{"rooms":{"!room:example.org":{}}}`)
	put(me, "m.direct", `{"@bob:example.org":["!dm:example.org"]}`)
	put("@other:example.org", "m.ignored_user_list", `{}`)
	if err := db.Room.CreateRow(ctx, room); err != nil {
		t.Fatalf("create room row: %v", err)
	}
	if _, err := db.AccountData.PutRoom(ctx, me, room, event.Type{Type: "m.fully_read", Class: event.AccountDataEventType}, jsontext.Value(`{"event_id":"$read"}`)); err != nil {
		t.Fatalf("put room data: %v", err)
	}

	st := state.NewStore()
	st.WithLock(func(s *state.Store) { s.Account.UserID = me })
	svc := &Service{store: st, client: &hicli.HiClient{DB: db}}
	src, err := svc.GetAccountDataSource(ctx)
	if err != nil {
		t.Fatalf("GetAccountDataSource: %v", err)
	}
	if len(src.Entries) != 2 {
		t.Fatalf("entries = %+v, want the two global events of %s", src.Entries, me)
	}
	if src.Entries[0].Type != "im.ponies.emote_rooms" || src.Entries[1].Type != "m.direct" {
		t.Fatalf("types = %q, %q, want sorted global types", src.Entries[0].Type, src.Entries[1].Type)
	}
	if want := "{\n  \"rooms\": {\n    \"!room:example.org\": {}\n  }\n}"; src.Entries[0].Content != want {
		t.Fatalf("emote_rooms content = %q, want %q", src.Entries[0].Content, want)
	}
	if want := "{\n  \"@bob:example.org\": [\n    \"!dm:example.org\"\n  ]\n}"; src.Entries[1].Content != want {
		t.Fatalf("direct content = %q, want %q", src.Entries[1].Content, want)
	}

	if _, err := (&Service{}).GetAccountDataSource(ctx); !errors.Is(err, mxerr.ErrClientUnavailable) {
		t.Fatalf("unavailable service error = %v, want ErrClientUnavailable", err)
	}
}
