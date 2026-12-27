// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"testing"
	"testing/synctest"

	"crychic/internal/hicli"
	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/matrix/roomstate"

	"go.mau.fi/util/ptr"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestConvertStateEventAndPreview(t *testing.T) {
	t.Parallel()
	rid := id.RoomID("!status:example.org")
	s := &Service{
		roomState: testRoomState(map[id.RoomID]map[id.UserID]roomstate.Member{
			rid: {
				"@alice:example.org": {DisplayName: "Alice", Membership: "join"},
				"@bob:example.org":   {DisplayName: "Bob", Membership: "invite"},
			},
		}),
	}

	// 1. m.room.create
	createMsg := s.convertEvent(&database.Event{
		ID:       "$create",
		RoomID:   rid,
		Sender:   "@alice:example.org",
		Type:     event.StateCreate.Type,
		StateKey: ptr.Ptr(""),
		Content:  []byte(`{"room_version":"11"}`),
	})
	if createMsg == nil || !createMsg.IsStatus || createMsg.StatusKind != state.StatusRoomCreated || createMsg.SenderName != "Alice" {
		t.Fatalf("unexpected create status: %+v", createMsg)
	}

	// 2. m.room.member invite (has actor + target)
	invMsg := s.convertEvent(&database.Event{
		ID:       "$inv",
		RoomID:   rid,
		Sender:   "@alice:example.org",
		Type:     event.StateMember.Type,
		StateKey: ptr.Ptr("@bob:example.org"),
		Content:  []byte(`{"membership":"invite","displayname":"Bob"}`),
	})
	if invMsg == nil || !invMsg.IsStatus || invMsg.StatusKind != state.StatusMemberInvited || invMsg.StatusTarget != "@bob:example.org" || invMsg.StatusTargetName != "Bob" {
		t.Fatalf("unexpected invite status: %+v", invMsg)
	}
	// Sidebar preview carries the structured status event without a redundant sender prefix.
	preview := BuildMessagePreview(invMsg, "@alice:example.org", true)
	if preview.Kind != state.PreviewStatus || preview.SenderSelf || preview.SenderName != "" || preview.Status != invMsg {
		t.Fatalf("unexpected status preview: %+v", preview)
	}

	// 3. m.room.member avatar-only change is skipped.
	avatarOnly := s.convertEvent(&database.Event{
		ID:       "$av",
		RoomID:   rid,
		Sender:   "@alice:example.org",
		Type:     event.StateMember.Type,
		StateKey: ptr.Ptr("@alice:example.org"),
		Content:  []byte(`{"membership":"join","displayname":"Alice","avatar_url":"mxc://example.org/new"}`),
		Unsigned: []byte(`{"prev_content":{"membership":"join","displayname":"Alice","avatar_url":"mxc://example.org/old"}}`),
	})
	if avatarOnly != nil {
		t.Fatalf("expected member avatar-only update to be skipped, got %+v", avatarOnly)
	}

	// 4. m.room.member display name change is shown.
	renameMsg := s.convertEvent(&database.Event{
		ID:       "$ren",
		RoomID:   rid,
		Sender:   "@alice:example.org",
		Type:     event.StateMember.Type,
		StateKey: ptr.Ptr("@alice:example.org"),
		Content:  []byte(`{"membership":"join","displayname":"Alicia"}`),
		Unsigned: []byte(`{"prev_content":{"membership":"join","displayname":"Alice"}}`),
	})
	if renameMsg == nil || !renameMsg.IsStatus || renameMsg.StatusKind != state.StatusDisplayNameChanged || renameMsg.StatusPrevValue != "Alice" || renameMsg.StatusValue != "Alicia" {
		t.Fatalf("unexpected rename status: %+v", renameMsg)
	}

	// 5. m.room.encryption
	encMsg := s.convertEvent(&database.Event{
		ID:       "$enc",
		RoomID:   rid,
		Sender:   "@alice:example.org",
		Type:     event.StateEncryption.Type,
		StateKey: ptr.Ptr(""),
		Content:  []byte(`{"algorithm":"m.megolm.v1.aes-sha2"}`),
	})
	if encMsg == nil || !encMsg.IsStatus || encMsg.StatusKind != state.StatusEncryptionEnabled {
		t.Fatalf("unexpected encryption status: %+v", encMsg)
	}

	// 6. room banner (both unstable and stable MSC4221 types)
	for _, typ := range []string{"page.codeberg.everypizza.room.banner", "m.room.banner"} {
		setMsg := s.convertEvent(&database.Event{
			ID:       id.EventID("$ban-set-" + typ),
			RoomID:   rid,
			Sender:   "@alice:example.org",
			Type:     typ,
			StateKey: ptr.Ptr(""),
			Content:  []byte(`{"url":"mxc://example.org/banner"}`),
		})
		if setMsg == nil || !setMsg.IsStatus || setMsg.StatusKind != state.StatusBannerChanged {
			t.Fatalf("unexpected banner set status for %s: %+v", typ, setMsg)
		}
		rmMsg := s.convertEvent(&database.Event{
			ID:       id.EventID("$ban-rm-" + typ),
			RoomID:   rid,
			Sender:   "@alice:example.org",
			Type:     typ,
			StateKey: ptr.Ptr(""),
			Content:  []byte(`{}`),
		})
		if rmMsg == nil || !rmMsg.IsStatus || rmMsg.StatusKind != state.StatusBannerRemoved {
			t.Fatalf("unexpected banner remove status for %s: %+v", typ, rmMsg)
		}
	}

	// 7. room image pack (MSC2545 m.room.image_pack and legacy im.ponies.room_emotes)
	for _, typ := range []string{stateImagePack.Type, stateRoomEmotes.Type} {
		updMsg := s.convertEvent(&database.Event{
			ID:       id.EventID("$pack-upd-" + typ),
			RoomID:   rid,
			Sender:   "@alice:example.org",
			Type:     typ,
			StateKey: ptr.Ptr("cats"),
			Content:  []byte(`{"pack":{"display_name":"Cats"},"images":{"meow":{"url":"mxc://example.org/meow"}}}`),
		})
		if updMsg == nil || !updMsg.IsStatus || updMsg.StatusKind != state.StatusImagePackUpdated || updMsg.StatusValue != "Cats" {
			t.Fatalf("unexpected image pack update status for %s: %+v", typ, updMsg)
		}
		rmMsg := s.convertEvent(&database.Event{
			ID:       id.EventID("$pack-rm-" + typ),
			RoomID:   rid,
			Sender:   "@alice:example.org",
			Type:     typ,
			StateKey: ptr.Ptr("cats"),
			Content:  []byte(`{"images":{}}`),
			Unsigned: []byte(`{"prev_content":{"pack":{"display_name":"Cats"}}}`),
		})
		if rmMsg == nil || !rmMsg.IsStatus || rmMsg.StatusKind != state.StatusImagePackRemoved || rmMsg.StatusValue != "Cats" {
			t.Fatalf("unexpected image pack remove status for %s: %+v", typ, rmMsg)
		}
	}
}

func TestRoomPreviewFilters(t *testing.T) {
	t.Parallel()
	const rid id.RoomID = "!room:example.org"
	join := &state.Message{EventID: "$join", IsStatus: true, StatusKind: state.StatusMemberJoined}
	st := state.NewStore()
	room := &state.Room{ID: rid}
	st.Rooms[rid] = room
	st.Timelines[rid] = []*state.Message{
		{EventID: "$hello", Body: "hello"}, join, {EventID: "$deleted", IsRedacted: true},
	}
	s := &Service{store: st}
	updateRoomPreviewFromTimelineLocked(st, rid)
	if room.Preview.Kind != state.PreviewRedacted {
		t.Fatalf("default preview = %+v, want deleted", room.Preview)
	}
	s.SetPreviewFilters(false, true)
	if room.Preview.Status != join {
		t.Fatalf("deleted hidden = %+v, want join", room.Preview)
	}
	s.SetPreviewFilters(true, true)
	if room.Preview.Text != "hello" {
		t.Fatalf("both hidden = %+v, want hello", room.Preview)
	}
	s.SetPreviewFilters(false, true)
	if room.Preview.Status != join {
		t.Fatalf("joins restored = %+v, want join", room.Preview)
	}
	s.SetPreviewFilters(false, false)
	if room.Preview.Kind != state.PreviewRedacted {
		t.Fatalf("deleted restored = %+v, want deleted", room.Preview)
	}
}

func TestHideDeletedMessagesWithoutLoadedTimeline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const rid id.RoomID = "!a:example.org"
		sqlDB, db := openSearchDB(t)
		older := storeMessage(t, db, rid, 1, "hello")
		deleted := storeThreadEvent(t, db, "$deleted", "@alice:example.org", "", 2000, true)
		if _, err := db.Timeline.Append(t.Context(), rid, []database.EventRowID{older, deleted}); err != nil {
			t.Fatal(err)
		}
		events, err := db.Event.GetByRowIDs(t.Context(), deleted)
		if err != nil {
			t.Fatal(err)
		}
		st := state.NewStore()
		room := &state.Room{ID: rid}
		st.Rooms[rid] = room
		s := &Service{store: st, roomState: testRoomState(nil), sqlDB: sqlDB, client: &hicli.HiClient{DB: db}}
		sr := &jsoncmd.SyncRoom{Meta: &database.Room{ID: rid, PreviewEventRowID: deleted}, Events: events}
		syncPreview := func() {
			s.applySyncTimelineLocked(st, rid, sr, s.syncDecoder(sr), 50, newSyncTimelines())
			s.refreshUnreadCounts(t.Context(), []id.RoomID{rid})
		}
		syncPreview()
		s.SetPreviewFilters(false, true)
		synctest.Wait()
		if room.Preview.Text != "hello" {
			t.Fatalf("after hiding = %+v, want hello", room.Preview)
		}
		syncPreview()
		if room.Preview.Text != "hello" {
			t.Fatalf("after sync = %+v, want hello", room.Preview)
		}
		s.SetPreviewFilters(false, false)
		synctest.Wait()
		if room.Preview.Kind != state.PreviewRedacted {
			t.Fatalf("after showing = %+v, want deleted", room.Preview)
		}
	})
}
