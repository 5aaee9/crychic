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
	"sync"
	"testing"

	"crychic/internal/hicli"
	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/matrix/roomstate"

	"go.mau.fi/util/ptr"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestRoomV12CreatorHasFullSettingsAndModerationCaps(t *testing.T) {
	t.Parallel()
	rid := id.RoomID("!L42uoIR1BIvVmmpOrk2K-b0Dtta4pJY_z0Z3e61Wy_o")
	creator := id.UserID("@aleksana:example.org")
	other := id.UserID("@bob:example.org")

	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.UserID = creator
	})
	svc := &Service{
		store:     st,
		roomState: testRoomState(nil),
	}

	// Room v12: creator is NOT in m.room.power_levels.users; only in m.room.create.
	svc.roomState.Put(rid, &database.Event{
		ID:       "$pl",
		RoomID:   rid,
		Sender:   creator,
		Type:     event.StatePowerLevels.Type,
		StateKey: ptr.Ptr(""),
		Content:  []byte(`{"state_default":50,"users":{},"users_default":0,"events":{"m.room.tombstone":100}}`),
	})
	svc.roomState.Put(rid, &database.Event{
		ID:       "$create",
		RoomID:   rid,
		Sender:   creator,
		Type:     event.StateCreate.Type,
		StateKey: ptr.Ptr(""),
		Content:  []byte(`{"room_version":"12"}`),
	})

	caps := svc.GetRoomSettingsCaps(context.Background(), rid)
	if !caps.CanEditName || !caps.CanEditTopic || !caps.CanEditAvatar || !caps.CanEditJoinRule || !caps.CanEditAliases || !caps.CanUpgrade {
		t.Fatalf("expected room v12 creator to have all settings caps, got %+v", caps)
	}
	mod := svc.GetRoomModerationCaps(context.Background(), rid)
	if !mod.CanInvite || !mod.CanKick || !mod.CanBan || !mod.CanChangePowerLevels {
		t.Fatalf("expected room v12 creator to have all moderation caps, got %+v", mod)
	}

	// A regular user in the same room v12 room must NOT have edit caps.
	st.WithLock(func(s *state.Store) {
		s.Account.UserID = other
	})
	otherCaps := svc.GetRoomSettingsCaps(context.Background(), rid)
	if otherCaps.CanEditAny() {
		t.Fatalf("expected regular member in room v12 not to have settings caps, got %+v", otherCaps)
	}
}

func TestModerationCapsCanNotifyRoom(t *testing.T) {
	t.Parallel()
	rid := id.RoomID("!notify:example.org")
	self := id.UserID("@me:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) { s.Account.UserID = self })
	for _, tc := range []struct {
		name  string
		level int
		room  *int
		want  bool
	}{
		{"default below", 49, nil, false},
		{"default reached", 50, nil, true},
		{"custom below", 10, ptr.Ptr(20), false},
		{"custom reached", 0, ptr.Ptr(0), true},
	} {
		svc := &Service{store: st, roomState: testRoomState(nil)}
		svc.roomState.SetPowerLevels(rid, &event.PowerLevelsEventContent{
			Users:         map[id.UserID]int{self: tc.level},
			Notifications: &event.NotificationPowerLevels{RoomPtr: tc.room},
		}, false)
		if got := svc.GetRoomModerationCaps(context.Background(), rid).CanNotifyRoom; got != tc.want {
			t.Errorf("%s: CanNotifyRoom = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestGetUserDetailsInRoomAndHasRoomRole(t *testing.T) {
	t.Parallel()
	rid := id.RoomID("!room:example.org")
	joined := id.UserID("@bob:example.org")
	left := id.UserID("@carol:example.org")
	banned := id.UserID("@dave:example.org")
	outsider := id.UserID("@eve:example.org")

	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Room"}
		s.Members[rid] = []state.Member{{UserID: joined, DisplayName: "Bob", PowerLevel: 50}}
	})
	svc := &Service{
		store: st,
		roomState: testRoomState(map[id.RoomID]map[id.UserID]roomstate.Member{
			rid: {
				joined: {DisplayName: "Bob", Membership: string(event.MembershipJoin)},
				left:   {DisplayName: "Carol", Membership: string(event.MembershipLeave)},
				banned: {DisplayName: "Dave", Membership: string(event.MembershipBan)},
			},
		}),
	}
	svc.roomState.SetPowerLevels(rid, &event.PowerLevelsEventContent{Users: map[id.UserID]int{"@me:example.org": 100, joined: 50}}, false)

	if got := svc.RoomMembership(rid, joined); got != event.MembershipJoin {
		t.Fatalf("joined membership = %q, want join", got)
	}
	if got := svc.RoomMembership(rid, left); got != event.MembershipLeave {
		t.Fatalf("left membership = %q, want leave", got)
	}
	if got := svc.RoomMembership(rid, banned); got != event.MembershipBan {
		t.Fatalf("banned membership = %q, want ban", got)
	}
	if got := svc.RoomMembership(rid, outsider); got != "" {
		t.Fatalf("outsider membership = %q, want empty", got)
	}

	inDetails := svc.GetUserDetails(context.Background(), joined, rid)
	if !inDetails.InRoom || inDetails.IsBanned || !inDetails.HasRoomRole || inDetails.PowerLevel != 50 {
		t.Fatalf("joined user details = %+v, want InRoom=true IsBanned=false HasRoomRole=true PowerLevel=50", inDetails)
	}

	leftDetails := svc.GetUserDetails(context.Background(), left, rid)
	if leftDetails.InRoom || leftDetails.IsBanned || leftDetails.HasRoomRole {
		t.Fatalf("left user details = %+v, want InRoom=false IsBanned=false HasRoomRole=false", leftDetails)
	}

	bannedDetails := svc.GetUserDetails(context.Background(), banned, rid)
	if bannedDetails.InRoom || !bannedDetails.IsBanned || bannedDetails.HasRoomRole {
		t.Fatalf("banned user details = %+v, want InRoom=false IsBanned=true HasRoomRole=false", bannedDetails)
	}

	outDetails := svc.GetUserDetails(context.Background(), outsider, rid)
	if outDetails.InRoom || outDetails.IsBanned || outDetails.HasRoomRole {
		t.Fatalf("outsider details = %+v, want InRoom=false IsBanned=false HasRoomRole=false", outDetails)
	}
}

func TestSyncMemberJoinUpdatesMemberListCache(t *testing.T) {
	t.Parallel()
	rid := id.RoomID("!join-sync:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Test", MemberCount: 1}
		s.Members[rid] = []state.Member{{UserID: "@alice:example.org", DisplayName: "Alice"}}
		s.MembersRev[rid] = 1
	})
	svc := &Service{
		store: st,
		roomState: testRoomState(map[id.RoomID]map[id.UserID]roomstate.Member{
			rid: {"@alice:example.org": {DisplayName: "Alice", Membership: "join"}},
		}),
	}

	svc.applySyncComplete(&jsoncmd.SyncComplete{
		Rooms: map[id.RoomID]*jsoncmd.SyncRoom{
			rid: {
				State: map[event.Type]map[string]database.EventRowID{event.StateMember: {"@bob:example.org": 42}},
				Events: []*database.Event{
					{
						ID:       "$join-bob",
						RowID:    42,
						RoomID:   rid,
						Sender:   "@bob:example.org",
						Type:     event.StateMember.Type,
						StateKey: ptr.Ptr("@bob:example.org"),
						Content:  []byte(`{"membership":"join","displayname":"Bob"}`),
					},
				},
			},
		},
	})

	st.WithRLock(func(s *state.Store) {
		if len(s.Members[rid]) != 2 {
			t.Fatalf("expected 2 members after join sync event, got %d (%+v)", len(s.Members[rid]), s.Members[rid])
		}
		if s.MembersRev[rid] != 2 {
			t.Fatalf("expected MembersRev to increment to 2, got %d", s.MembersRev[rid])
		}
		if s.Rooms[rid].MemberCount != 2 {
			t.Fatalf("expected room MemberCount=2, got %d", s.Rooms[rid].MemberCount)
		}
	})
}
func newPowerLevelTestHarness(t *testing.T, initialJSON string, encrypted bool, createEvt *event.Event, self id.UserID) (
	*Service,
	id.RoomID,
	*string,
	*int,
	*bool,
) {
	t.Helper()
	rid := id.RoomID("!pl-test:example.org")

	var mu sync.Mutex
	currentJSON := initialJSON
	putCount := 0
	notified := false

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case http.MethodGet:
			if currentJSON == "FAIL_500" {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"errcode":"M_UNKNOWN","error":"boom"}`))
				return
			}
			if currentJSON == "NOT_FOUND" {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"errcode":"M_NOT_FOUND","error":"missing"}`))
				return
			}
			_, _ = w.Write([]byte(currentJSON))
		case http.MethodPut:
			putCount++
			if currentJSON == "FAIL_PUT_403" {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"errcode":"M_FORBIDDEN","error":"denied"}`))
				return
			}
			body, err := io.ReadAll(r.Body)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			currentJSON = string(body)
			_, _ = w.Write([]byte(`{"event_id":"$ev1"}`))
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(srv.Close)

	mc, err := mautrix.NewClient(srv.URL, self, "test-token")
	if err != nil {
		t.Fatalf("mautrix.NewClient: %v", err)
	}
	mc.Client = srv.Client()

	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.UserID = self
		s.Rooms[rid] = &state.Room{ID: rid, Name: "PL Room", IsEncrypted: encrypted}
	})

	svc := &Service{
		store:     st,
		client:    &hicli.HiClient{Client: mc},
		roomState: testRoomState(nil),
		onChange:  func() { notified = true },
	}

	if createEvt != nil {
		content, err := json.Marshal(createEvt.Content.AsCreate())
		if err != nil {
			t.Fatal(err)
		}
		key := ""
		svc.roomState.Put(rid, &database.Event{ID: createEvt.ID, Sender: createEvt.Sender, Type: event.StateCreate.Type, StateKey: &key, Content: content})
	}
	if initialJSON != "" && initialJSON != "FAIL_500" && initialJSON != "NOT_FOUND" && initialJSON != "FAIL_PUT_403" {
		var pl event.PowerLevelsEventContent
		if err := json.Unmarshal([]byte(initialJSON), &pl); err == nil {
			pl.CreateEvent = createEvt
			svc.roomState.SetPowerLevels(rid, &pl, false)
		}
	}

	return svc, rid, &currentJSON, &putCount, &notified
}

func TestPowerLevelsPreservesUnknownKeysAndUpdatesMembers(t *testing.T) {
	t.Parallel()
	admin := id.UserID("@admin:example.org")
	bob := id.UserID("@bob:example.org")
	initial := `{
		"users": {"@admin:example.org": 100, "@bob:example.org": 0},
		"users_default": 0,
		"events_default": 0,
		"state_default": 50,
		"invite": 0,
		"kick": 50,
		"ban": 50,
		"redact": 50,
		"notifications": {"room": 50, "custom_ping": 75},
		"events": {"m.room.power_levels": 100, "m.room.name": 50},
		"com.example.custom": {"keep": true}
	}`

	svc, rid, rawJSON, putCount, notified := newPowerLevelTestHarness(t, initial, false, nil, admin)
	svc.roomState.SetMember(rid, admin, roomstate.Member{DisplayName: "Admin", Membership: "join"}, false)
	svc.roomState.SetMember(rid, bob, roomstate.Member{DisplayName: "Bob", Membership: "join"}, false)
	svc.store.WithLock(func(s *state.Store) {
		s.Members[rid] = svc.roomState.Members(rid, false)
		s.MembersRev[rid] = 1
	})

	// Mute Bob -> level -1.
	if err := svc.MuteMember(context.Background(), rid, bob); err != nil {
		t.Fatalf("MuteMember: %v", err)
	}
	if *putCount != 1 || !*notified {
		t.Fatalf("expected 1 PUT and notify, got puts=%d notified=%v", *putCount, *notified)
	}
	if !svc.IsMemberMuted(context.Background(), rid, bob) {
		t.Fatal("expected bob to be muted")
	}
	if got := svc.GetMemberPowerLevel(context.Background(), rid, bob); got != -1 {
		t.Fatalf("bob power level = %d, want -1", got)
	}

	// Verify unknown top-level and notification keys survived.
	var wire map[string]any
	if err := json.Unmarshal([]byte(*rawJSON), &wire); err != nil {
		t.Fatalf("unmarshal sent json: %v", err)
	}
	if _, ok := wire["com.example.custom"]; !ok {
		t.Fatalf("unknown top-level key dropped: %s", *rawJSON)
	}
	notifs, _ := wire["notifications"].(map[string]any)
	if notifs["custom_ping"] != float64(75) {
		t.Fatalf("unknown notifications key dropped: %v", notifs)
	}

	// Verify member store reflects IsMuted and incremented MembersRev.
	svc.store.WithRLock(func(s *state.Store) {
		if s.MembersRev[rid] != 2 {
			t.Fatalf("MembersRev = %d, want 2", s.MembersRev[rid])
		}
		var foundBob *state.Member
		for i := range s.Members[rid] {
			if s.Members[rid][i].UserID == bob {
				foundBob = &s.Members[rid][i]
			}
		}
		if foundBob == nil || !foundBob.IsMuted || foundBob.PowerLevel != -1 {
			t.Fatalf("unexpected bob member entry: %+v", foundBob)
		}
	})

	// Unmute Bob -> users_default (0) >= threshold (0), so explicit override is removed.
	if err := svc.UnmuteMember(context.Background(), rid, bob); err != nil {
		t.Fatalf("UnmuteMember: %v", err)
	}
	if svc.IsMemberMuted(context.Background(), rid, bob) {
		t.Fatal("expected bob to be unmuted")
	}
	var afterUnmute map[string]any
	_ = json.Unmarshal([]byte(*rawJSON), &afterUnmute)
	usersMap, _ := afterUnmute["users"].(map[string]any)
	if _, stillExplicit := usersMap[string(bob)]; stillExplicit {
		t.Fatalf("expected bob override removed on unmute when users_default>=threshold, got %v", usersMap)
	}
}

func TestMuteUnmuteEncryptedAndReadOnlyRooms(t *testing.T) {
	t.Parallel()
	admin := id.UserID("@admin:example.org")
	bob := id.UserID("@bob:example.org")

	// Encrypted room where m.room.encrypted is 50 and m.room.message is 0.
	initial := `{
		"users": {"@admin:example.org": 100, "@bob:example.org": 50},
		"users_default": 0,
		"events_default": 0,
		"events": {"m.room.encrypted": 50, "m.room.power_levels": 100}
	}`
	svc, rid, _, _, _ := newPowerLevelTestHarness(t, initial, true, nil, admin)

	if got := svc.SendMessagePowerLevel(context.Background(), rid); got != 50 {
		t.Fatalf("SendMessagePowerLevel = %d, want 50", got)
	}
	if svc.IsMemberMuted(context.Background(), rid, bob) {
		t.Fatal("bob at 50 should not be muted")
	}

	// Mute bob -> min(0, 50) - 1 = -1 so bob cannot send encrypted OR plaintext messages.
	if err := svc.MuteMember(context.Background(), rid, bob); err != nil {
		t.Fatalf("MuteMember: %v", err)
	}
	if got := svc.GetMemberPowerLevel(context.Background(), rid, bob); got != -1 {
		t.Fatalf("muted bob level = %d, want -1", got)
	}
	if !svc.IsMemberMuted(context.Background(), rid, bob) {
		t.Fatal("bob should be muted")
	}

	// Unmute bob -> users_default (0) < threshold (50), so bob is explicitly set to 50.
	if err := svc.UnmuteMember(context.Background(), rid, bob); err != nil {
		t.Fatalf("UnmuteMember: %v", err)
	}
	if got := svc.GetMemberPowerLevel(context.Background(), rid, bob); got != 50 {
		t.Fatalf("unmuted bob level = %d, want 50", got)
	}
	if svc.IsMemberMuted(context.Background(), rid, bob) {
		t.Fatal("bob should be unmuted after restore to threshold 50")
	}
}

func TestPowerLevelsFailedGetFailsClosed(t *testing.T) {
	t.Parallel()
	admin := id.UserID("@admin:example.org")
	bob := id.UserID("@bob:example.org")
	initial := `{"users":{"@admin:example.org":100},"events":{"m.room.power_levels":100}}`
	svc, rid, rawJSON, putCount, _ := newPowerLevelTestHarness(t, initial, false, nil, admin)

	*rawJSON = "FAIL_500"
	if err := svc.SetMemberPowerLevel(context.Background(), rid, bob, 25); err == nil {
		t.Fatal("expected error when GET fails")
	}
	if *putCount != 0 {
		t.Fatalf("expected 0 PUTs when GET fails, got %d", *putCount)
	}
	if got := svc.GetMemberPowerLevel(context.Background(), rid, bob); got != 0 {
		t.Fatalf("bob cached level mutated on GET failure: %d", got)
	}
}

func TestPowerLevelsFailedPutLeavesCacheUnchanged(t *testing.T) {
	t.Parallel()
	admin := id.UserID("@admin:example.org")
	bob := id.UserID("@bob:example.org")
	rid := id.RoomID("!putfail:example.org")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"users":{"@admin:example.org":100},"events":{"m.room.power_levels":100}}`))
			return
		}
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"errcode":"M_FORBIDDEN","error":"nope"}`))
	}))
	t.Cleanup(srv.Close)

	mc, err := mautrix.NewClient(srv.URL, admin, "tok")
	if err != nil {
		t.Fatal(err)
	}
	mc.Client = srv.Client()

	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.UserID = admin
		s.Members[rid] = []state.Member{{UserID: bob, PowerLevel: 0}}
		s.MembersRev[rid] = 1
	})
	svc := &Service{
		store:     st,
		client:    &hicli.HiClient{Client: mc},
		roomState: testRoomState(nil),
	}
	svc.roomState.SetPowerLevels(rid, &event.PowerLevelsEventContent{Users: map[id.UserID]int{admin: 100}}, false)

	if err := svc.SetMemberPowerLevel(context.Background(), rid, bob, 50); err == nil {
		t.Fatal("expected PUT 403 error")
	}
	if got := svc.GetMemberPowerLevel(context.Background(), rid, bob); got != 0 {
		t.Fatalf("cached power level changed after failed PUT: %d", got)
	}
	st.WithRLock(func(s *state.Store) {
		if s.MembersRev[rid] != 1 {
			t.Fatalf("MembersRev incremented on failed PUT: %d", s.MembersRev[rid])
		}
	})
}

func TestUpdateRoomPowerLevelsAtomicZeroAndV12Creators(t *testing.T) {
	t.Parallel()
	creator := id.UserID("@creator:example.org")
	coCreator := id.UserID("@co:example.org")
	admin := id.UserID("@admin:example.org")
	bob := id.UserID("@bob:example.org")

	createEvt := &event.Event{
		Sender: creator,
		Type:   event.StateCreate,
		Content: event.Content{
			Parsed: &event.CreateEventContent{
				RoomVersion:        "12",
				AdditionalCreators: []id.UserID{coCreator},
			},
		},
	}

	initial := `{
		"users": {"@admin:example.org": 100},
		"users_default": 0,
		"events_default": 0,
		"state_default": 50,
		"invite": 50,
		"kick": 50,
		"ban": 50,
		"redact": 50,
		"notifications": {"room": 50, "extra": 25},
		"events": {"m.room.name": 50},
		"org.example.keep": 123
	}`
	svc, rid, rawJSON, putCount, _ := newPowerLevelTestHarness(t, initial, false, createEvt, creator)

	// Cannot mute or modify a v12 creator.
	if err := svc.MuteMember(context.Background(), rid, coCreator); !errors.Is(err, ErrCannotModifyCreator) {
		t.Fatalf("MuteMember(coCreator) = %v, want ErrCannotModifyCreator", err)
	}
	if err := svc.SetMemberPowerLevel(context.Background(), rid, creator, 0); !errors.Is(err, ErrCannotModifyCreator) {
		t.Fatalf("SetMemberPowerLevel(creator) = %v, want ErrCannotModifyCreator", err)
	}

	// Creator can demote a regular PL 100 admin, set pointer-backed scalars explicitly to 0,
	// add event override, and preserve untouched keys.
	patch := RoomPowerLevelsPatch{
		UsersDefault:  0,
		EventsDefault: 10,
		StateDefault:  0,
		Invite:        0,
		Kick:          0,
		Ban:           50,
		Redact:        50,
		NotifyRoom:    0,
		Events: map[string]int{
			"m.room.name":     50,
			"m.room.reaction": 0,
		},
		Users: map[id.UserID]int{
			admin: 50,
			bob:   10,
		},
	}
	if err := svc.UpdateRoomPowerLevels(context.Background(), rid, patch); err != nil {
		t.Fatalf("UpdateRoomPowerLevels: %v", err)
	}
	if *putCount != 1 {
		t.Fatalf("putCount = %d, want 1", *putCount)
	}

	snap := svc.GetRoomPowerLevels(context.Background(), rid)
	if snap.StateDefault != 0 || snap.Invite != 0 || snap.Kick != 0 || snap.NotifyRoom != 0 || snap.EventsDefault != 10 {
		t.Fatalf("snapshot scalars mismatch: %+v", snap)
	}
	if snap.Events["m.room.reaction"] != 0 || snap.Users[admin] != 50 || snap.Users[bob] != 10 {
		t.Fatalf("snapshot maps mismatch: events=%v users=%v", snap.Events, snap.Users)
	}
	if !snap.IsCreator(creator) || !snap.IsCreator(coCreator) || snap.IsMuted(creator) {
		t.Fatalf("creators mismatch: %+v", snap.Creators)
	}
	if snap.IsMuted(bob) {
		t.Fatalf("bob at 10 should not be muted when events_default=10")
	}

	var wire map[string]any
	if err := json.Unmarshal([]byte(*rawJSON), &wire); err != nil {
		t.Fatal(err)
	}
	if wire["org.example.keep"] != float64(123) {
		t.Fatalf("unknown key lost: %s", *rawJSON)
	}
	notifs := wire["notifications"].(map[string]any)
	if notifs["room"] != float64(0) || notifs["extra"] != float64(25) {
		t.Fatalf("notifications mismatch: %v", notifs)
	}
	usersMap := wire["users"].(map[string]any)
	if _, hasCreator := usersMap[string(creator)]; hasCreator {
		t.Fatalf("v12 creator must never be serialized in users: %v", usersMap)
	}
}

func TestCanSendMessagesFollowsOwnSendThreshold(t *testing.T) {
	t.Parallel()
	rid := id.RoomID("!send:example.org")
	self := id.UserID("@self:example.org")
	creator := id.UserID("@creator:example.org")

	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.UserID = self
		s.Rooms[rid] = &state.Room{ID: rid}
	})
	svc := &Service{store: st, roomState: testRoomState(nil)}
	putPL := func(content string) {
		svc.roomState.Put(rid, &database.Event{
			ID:       id.EventID("$pl-" + content),
			RoomID:   rid,
			Sender:   creator,
			Type:     event.StatePowerLevels.Type,
			StateKey: ptr.Ptr(""),
			Content:  []byte(content),
		})
	}

	if !svc.CanSendMessages(context.Background(), rid) {
		t.Fatal("unknown power levels should not block sending")
	}

	putPL(`{"users_default":0,"events_default":0}`)
	if !svc.CanSendMessages(context.Background(), rid) {
		t.Fatal("default member should be able to send at events_default 0")
	}

	putPL(`{"users_default":0,"events_default":50}`)
	if svc.CanSendMessages(context.Background(), rid) {
		t.Fatal("member below events_default should not be able to send")
	}

	putPL(`{"users_default":0,"events_default":0,"events":{"m.room.encrypted":50}}`)
	if !svc.CanSendMessages(context.Background(), rid) {
		t.Fatal("m.room.encrypted level should not matter in an unencrypted room")
	}
	st.WithLock(func(s *state.Store) { s.Rooms[rid].IsEncrypted = true })
	if svc.CanSendMessages(context.Background(), rid) {
		t.Fatal("member below the m.room.encrypted level should not send in an encrypted room")
	}

	st.WithLock(func(s *state.Store) { s.Account.UserID = "" })
	if !svc.CanSendMessages(context.Background(), rid) {
		t.Fatal("unknown identity should not block sending")
	}
}
