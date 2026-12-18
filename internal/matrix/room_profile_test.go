// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"crychic/internal/hicli"
	"crychic/internal/hicli/database"
	"crychic/internal/state"
	"go.mau.fi/util/ptr"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

type recordedMemberState struct {
	RoomID   id.RoomID
	StateKey string
	Body     map[string]any
}

func newRoomProfileTestService(t *testing.T, self id.UserID, rid id.RoomID, accountName string, accountAvatar id.ContentURIString) (*Service, *[]recordedMemberState, *sync.Mutex) {
	t.Helper()
	var mu sync.Mutex
	var sent []recordedMemberState

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/state/m.room.member/"):
			raw, _ := io.ReadAll(r.Body)
			var body map[string]any
			if err := json.Unmarshal(raw, &body); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			parts := strings.Split(r.URL.Path, "/")
			roomPart, _ := url.PathUnescape(parts[len(parts)-4])
			keyPart, _ := url.PathUnescape(parts[len(parts)-1])
			mu.Lock()
			sent = append(sent, recordedMemberState{
				RoomID:   id.RoomID(roomPart),
				StateKey: keyPart,
				Body:     body,
			})
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"event_id":"$evt1"}`))
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/profile/"):
			w.Header().Set("Content-Type", "application/json")
			resp := map[string]string{}
			if accountName != "" {
				resp["displayname"] = accountName
			}
			if accountAvatar != "" {
				resp["avatar_url"] = string(accountAvatar)
			}
			b, _ := json.Marshal(resp)
			_, _ = w.Write(b)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	cli, err := mautrix.NewClient(srv.URL, self, "tok")
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.UserID = self
		if accountName != "" {
			s.Account.DisplayName = accountName
		} else {
			s.Account.DisplayName = string(self)
		}
		s.Account.AvatarMXC = accountAvatar
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Test Room"}
		s.Timelines[rid] = []*state.Message{
			{EventID: "$m1", RoomID: rid, Sender: self, SenderName: "OldNick", SenderAvatarMXC: "mxc://example.org/old"},
		}
	})

	svc := &Service{
		store:       st,
		client:      &hicli.HiClient{Client: cli},
		memberNames: make(map[id.RoomID]map[id.UserID]memberMeta),
	}
	return svc, &sent, &mu
}

func TestOwnRoomProfileUpdateClearAndReset(t *testing.T) {
	t.Parallel()
	const (
		self = id.UserID("@alice:example.org")
		rid  = id.RoomID("!room:example.org")
	)
	svc, sent, mu := newRoomProfileTestService(t, self, rid, "Alice Account", "mxc://example.org/account")

	svc.mu.Lock()
	svc.cacheStateEventLocked(rid, &database.Event{
		ID:       "$join",
		RoomID:   rid,
		Sender:   self,
		Type:     event.StateMember.Type,
		StateKey: ptr.Ptr(string(self)),
		Content:  []byte(`{"membership":"join","displayname":"OldNick","avatar_url":"mxc://example.org/old","join_authorised_via_users_server":"@mod:example.org"}`),
	})
	svc.mu.Unlock()

	// 1. Update display name preserves avatar and drops join_authorised_via_users_server.
	if err := svc.SetOwnRoomDisplayName(context.Background(), rid, "Room Alice"); err != nil {
		t.Fatalf("SetOwnRoomDisplayName: %v", err)
	}
	mu.Lock()
	last := (*sent)[len(*sent)-1]
	mu.Unlock()
	if last.Body["membership"] != "join" || last.Body["displayname"] != "Room Alice" || last.Body["avatar_url"] != "mxc://example.org/old" {
		t.Fatalf("unexpected displayname state payload: %+v", last.Body)
	}
	if _, leaked := last.Body["join_authorised_via_users_server"]; leaked {
		t.Fatalf("join_authorised_via_users_server leaked: %+v", last.Body)
	}

	// Local cache and timeline updated immediately.
	got := svc.GetOwnRoomProfile(context.Background(), rid)
	if got.DisplayName != "Room Alice" || got.AvatarMXC != "mxc://example.org/old" || got.MatchesAccount() {
		t.Fatalf("GetOwnRoomProfile after rename = %+v", got)
	}
	svc.store.WithRLock(func(st *state.Store) {
		msg := st.Timelines[rid][0]
		if msg.SenderName != "Room Alice" || msg.SenderAvatarMXC != "mxc://example.org/old" {
			t.Fatalf("timeline not updated: %+v", msg)
		}
	})

	// 2. Clear room avatar sends null so homeservers do not restore the account avatar.
	if err := svc.ClearOwnRoomAvatar(context.Background(), rid); err != nil {
		t.Fatalf("ClearOwnRoomAvatar: %v", err)
	}
	mu.Lock()
	last = (*sent)[len(*sent)-1]
	mu.Unlock()
	if avatar, hasAvatar := last.Body["avatar_url"]; !hasAvatar || avatar != nil {
		t.Fatalf("expected avatar_url null on clear, got %+v", last.Body)
	}
	if last.Body["displayname"] != "Room Alice" {
		t.Fatalf("clearing avatar clobbered displayname: %+v", last.Body)
	}
	svc.store.WithRLock(func(st *state.Store) {
		msg := st.Timelines[rid][0]
		if msg.SenderAvatarMXC != "" {
			t.Fatalf("timeline avatar not cleared: %q", msg.SenderAvatarMXC)
		}
	})

	// 3. Set room avatar via MXC preserves displayname.
	if err := svc.SetOwnRoomAvatarURL(context.Background(), rid, "mxc://example.org/new"); err != nil {
		t.Fatalf("SetOwnRoomAvatarURL: %v", err)
	}
	mu.Lock()
	last = (*sent)[len(*sent)-1]
	mu.Unlock()
	if last.Body["avatar_url"] != "mxc://example.org/new" || last.Body["displayname"] != "Room Alice" {
		t.Fatalf("unexpected avatar state payload: %+v", last.Body)
	}

	if err := svc.SetOwnRoomDisplayName(t.Context(), rid, ""); err != nil {
		t.Fatal(err)
	}
	if err := svc.ClearOwnRoomAvatar(t.Context(), rid); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	last = (*sent)[len(*sent)-1]
	mu.Unlock()
	for _, key := range []string{"displayname", "avatar_url"} {
		if v, ok := last.Body[key]; !ok || v != nil {
			t.Fatalf("expected explicit null for %s: %v", key, last.Body)
		}
	}
	// 4. Reset to account profile copies account displayname and avatar_url.
	reset, err := svc.ResetOwnRoomProfile(context.Background(), rid)
	if err != nil {
		t.Fatalf("ResetOwnRoomProfile: %v", err)
	}
	if reset.DisplayName != "Alice Account" || reset.AvatarMXC != "mxc://example.org/account" || !reset.MatchesAccount() {
		t.Fatalf("ResetOwnRoomProfile = %+v", reset)
	}
	mu.Lock()
	last = (*sent)[len(*sent)-1]
	mu.Unlock()
	if last.Body["displayname"] != "Alice Account" || last.Body["avatar_url"] != "mxc://example.org/account" {
		t.Fatalf("reset state payload = %+v", last.Body)
	}
}

func TestCacheStateEventJoinedClearsEmptyProfileWhileLeavePreserves(t *testing.T) {
	t.Parallel()
	const (
		alice = id.UserID("@alice:example.org")
		bob   = id.UserID("@bob:example.org")
		rid   = id.RoomID("!cache:example.org")
	)
	svc := &Service{memberNames: make(map[id.RoomID]map[id.UserID]memberMeta)}
	svc.mu.Lock()
	defer svc.mu.Unlock()

	svc.cacheStateEventLocked(rid, &database.Event{
		Type: event.StateMember.Type, StateKey: ptr.Ptr(string(alice)),
		Content: []byte(`{"membership":"join","displayname":"Alice","avatar_url":"mxc://example.org/a"}`),
	})
	svc.cacheStateEventLocked(rid, &database.Event{
		Type: event.StateMember.Type, StateKey: ptr.Ptr(string(alice)),
		Content: []byte(`{"membership":"join","displayname":"Alice"}`),
	})
	if got := svc.memberNames[rid][alice]; got.AvatarMXC != "" || got.DisplayName != "Alice" {
		t.Fatalf("joined member did not clear removed avatar: %+v", got)
	}

	svc.cacheStateEventLocked(rid, &database.Event{
		Type: event.StateMember.Type, StateKey: ptr.Ptr(string(bob)),
		Content: []byte(`{"membership":"join","displayname":"Bob","avatar_url":"mxc://example.org/b"}`),
	})
	svc.cacheStateEventLocked(rid, &database.Event{
		Type: event.StateMember.Type, StateKey: ptr.Ptr(string(bob)),
		Content: []byte(`{"membership":"leave"}`),
	})
	if got := svc.memberNames[rid][bob]; got.DisplayName != "Bob" || got.AvatarMXC != "mxc://example.org/b" || got.Membership != "leave" {
		t.Fatalf("left member did not preserve historical profile: %+v", got)
	}
}

func TestSlashMyRoomNickAndMyRoomAvatar(t *testing.T) {
	t.Parallel()
	const (
		self = id.UserID("@alice:example.org")
		rid  = id.RoomID("!cmd:example.org")
	)
	svc, sent, mu := newRoomProfileTestService(t, self, rid, "Alice", "mxc://example.org/acc")

	// Empty roomID rejected for both commands.
	for _, cmd := range []string{"/myroomnick Alice", "/myroomavatar", "/myroomavatar mxc://example.org/a"} {
		if _, err := svc.PrepareSlashCommand("", cmd, Relation{}); !errors.Is(err, ErrNoRoomSelected) {
			t.Fatalf("PrepareSlashCommand(%q) err = %v, want ErrNoRoomSelected", cmd, err)
		}
	}

	// Invalid arguments return CmdErrUsage.
	for _, bad := range []string{"/myroomnick", "/myroomavatar https://example.org/a.png", "/myroomavatar mxc://bad", "/myroomavatar mxc://example.org/a extra"} {
		var cmdErr *CommandError
		if _, err := svc.PrepareSlashCommand(rid, bad, Relation{}); !errors.As(err, &cmdErr) || cmdErr.Kind != CmdErrUsage {
			t.Fatalf("PrepareSlashCommand(%q) err = %v, want CmdErrUsage", bad, err)
		}
	}

	// /myroomavatar with no args requests the UI file picker.
	res, err := svc.ExecuteSlashCommand(context.Background(), rid, "/myroomavatar", Relation{})
	if err != nil || !res.Handled || !res.PickRoomAvatar {
		t.Fatalf("/myroomavatar result = (%+v, %v), want PickRoomAvatar=true", res, err)
	}

	// /myroomnick updates display name.
	res, err = svc.ExecuteSlashCommand(context.Background(), rid, "/myroomnick Room Name", Relation{})
	if err != nil || !res.Handled || res.FeedbackKind != CmdFeedbackRoomDisplayNameUpdated {
		t.Fatalf("/myroomnick result = (%+v, %v)", res, err)
	}

	// /myroomavatar with mxc:// sets avatar while preserving displayname.
	res, err = svc.ExecuteSlashCommand(context.Background(), rid, "/myroomavatar mxc://example.org/pic", Relation{})
	if err != nil || !res.Handled || res.FeedbackKind != CmdFeedbackRoomAvatarUpdated {
		t.Fatalf("/myroomavatar mxc result = (%+v, %v)", res, err)
	}
	mu.Lock()
	last := (*sent)[len(*sent)-1]
	mu.Unlock()
	if last.Body["displayname"] != "Room Name" || last.Body["avatar_url"] != "mxc://example.org/pic" {
		t.Fatalf("unexpected member payload after slash commands: %+v", last.Body)
	}
}
