// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestPerMessageProfileRowsGroupByProfileID(t *testing.T) {
	t0 := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	rid := id.RoomID("!pmp-ui:example.org")
	sender := id.UserID("@alice:example.org")
	profile := func(id string) *state.PerMessageProfile {
		return &state.PerMessageProfile{ID: id, DisplayName: "persona-" + id}
	}
	raw := []*state.Message{
		{EventID: "$1", RoomID: rid, Sender: sender, Timestamp: t0, PerMessageProfile: profile("a")},
		{EventID: "$2", RoomID: rid, Sender: sender, Timestamp: t0.Add(10 * time.Second), PerMessageProfile: profile("a")},
		{EventID: "$3", RoomID: rid, Sender: sender, Timestamp: t0.Add(20 * time.Second), PerMessageProfile: profile("b")},
		{EventID: "$4", RoomID: rid, Sender: sender, Timestamp: t0.Add(30 * time.Second)},
		{EventID: "$5", RoomID: rid, Sender: sender, Timestamp: t0.Add(40 * time.Second)},
	}
	model := buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: raw})
	wantCompact := []bool{false, true, false, false, true}
	wantHead := []int{0, 0, 2, 3, 3}
	for i, row := range model.Rows {
		if row.Compact != wantCompact[i] || row.GroupHead != wantHead[i] {
			t.Fatalf("row %d compact=%v head=%d, want %v %d", i, row.Compact, row.GroupHead, wantCompact[i], wantHead[i])
		}
	}
}

func TestPerMessageProfileDoesNotOverwriteAccountInBackfill(t *testing.T) {
	rid := id.RoomID("!pmp-backfill:example.org")
	sender := id.UserID("@alice:example.org")
	msg := &state.Message{
		EventID: "$m", RoomID: rid, Sender: sender, Timestamp: time.Now(),
		MsgType: string(event.MsgText), Body: "hi",
	}
	msg.SenderName = "Alice"
	msg.SenderAbbr = "A"
	msg.SenderAvatarMXC = "mxc://example.org/alice"
	msg.PerMessageProfile = &state.PerMessageProfile{
		ID: "persona", DisplayName: "persona", AvatarSet: true, AvatarMXC: "mxc://example.org/persona",
	}
	if msg.DisplayAccount().DisplayName() != "persona" || msg.DisplayAccount().Avatar() != "mxc://example.org/persona" {
		t.Fatalf("profile not applied: %q %q", msg.DisplayAccount().DisplayName(), msg.DisplayAccount().Avatar())
	}
	if msg.SenderName != "Alice" || msg.SenderAvatarMXC != "mxc://example.org/alice" {
		t.Fatalf("raw account overwritten: %q %q", msg.SenderName, msg.SenderAvatarMXC)
	}
	msg.SenderName = "Alice Renamed"
	msg.SenderAbbr = "A"
	msg.SenderAvatarMXC = "mxc://example.org/alice2"
	if msg.DisplayAccount().DisplayName() != "persona" || msg.DisplayName() != "Alice Renamed" || msg.DisplayAccount().Avatar() != "mxc://example.org/persona" {
		t.Fatalf("account update broke profile: %+v", msg)
	}
}

func TestPerMessageProfileRowShowsOriginalAccountName(t *testing.T) {
	t0 := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	rid := id.RoomID("!pmp-row:example.org")
	msg := &state.Message{
		EventID: "$pmp", RoomID: rid, Sender: "@alice:example.org",
		Timestamp: t0, MsgType: string(event.MsgText), Body: "Persona: hello",
	}
	msg.SenderName = "Alice"
	msg.SenderAbbr = "A"
	msg.SenderAvatarMXC = "mxc://example.org/account"
	msg.PerMessageProfile = &state.PerMessageProfile{
		ID: "persona", DisplayName: "Persona", AvatarSet: true, AvatarMXC: "mxc://example.org/profile", HasFallback: true,
	}
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "PMP"}
		s.UpsertMessageLocked(rid, msg)
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	if got := len(app.Query("text:Persona")); got != 1 {
		t.Fatalf("profile name = %d matches, want 1", got)
	}
	if got := len(app.Query("text:Alice")); got != 1 {
		t.Fatalf("original account name = %d matches, want 1", got)
	}
	if got := len(app.Query("text:hello")); got != 1 {
		t.Fatalf("body = %d matches, want 1", got)
	}
	if got := len(app.Query("id:pmp-original-avatar")); got != 1 {
		t.Fatalf("original account avatar badge = %d matches, want 1", got)
	}
}
