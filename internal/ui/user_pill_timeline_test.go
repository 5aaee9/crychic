// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func newUserPillTimelineApp(t *testing.T, msgs ...*state.Message) (*App, *nsgotest.App) {
	t.Helper()
	rid := id.RoomID("!pills:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Pills"}
		s.Members[rid] = []state.Member{
			{UserID: "@alice:example.org", DisplayName: "Alice", Abbr: "A"},
			{UserID: "@bob:example.org", DisplayName: "Bob", Abbr: "B"},
		}
		for _, m := range msgs {
			m.RoomID = rid
		}
		s.Timelines[rid] = msgs
		s.TimelineRev[rid] = 1
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 760))
	app.Advance(0)
	return a, app
}

func TestTimelineSelfDeletedMessageHasNoPill(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	_, app := newUserPillTimelineApp(t,
		&state.Message{
			EventID: "$self", Sender: "@alice:example.org", SenderName: "Alice", Timestamp: t0,
			IsRedacted: true, RedactedBySender: "@alice:example.org", RedactedByName: "Alice",
		},
	)

	texts := app.Texts()
	if !slices.Contains(texts, "Message deleted") {
		t.Fatalf("%q missing from %q", "Message deleted", texts)
	}
	if slices.Contains(texts, "\uFFFC deleted a message") {
		t.Fatalf("self-deletion still names the sender as a pill: %q", texts)
	}
}

func TestTimelineNamesUsersWithPills(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	a, app := newUserPillTimelineApp(t,
		&state.Message{
			EventID: "$del", Sender: "@alice:example.org", SenderName: "Alice", Timestamp: t0,
			IsRedacted: true, RedactedBySender: "@bob:example.org", RedactedByName: "Bob",
		},
		&state.Message{
			EventID: "$loc", Sender: "@alice:example.org", SenderName: "Alice", Timestamp: t0.Add(time.Hour),
			MsgType: "m.location", Location: &state.Location{Latitude: 1, Longitude: 2, Self: true},
		},
	)

	texts := app.Texts()
	for _, want := range []string{"\uFFFC deleted \uFFFC's message", "\uFFFC's location"} {
		if !slices.Contains(texts, want) {
			t.Fatalf("%q missing from %q", want, texts)
		}
	}
	app.Press("id:location-sender-pill")
	app.Advance(0)
	if got := a.userDetailsID.Get(); got != "@alice:example.org" {
		t.Fatalf("location pill opened details for %q", got)
	}
}

func TestUnconfirmedMessageBadgeOpensSender(t *testing.T) {
	msg := &state.Message{EventID: "$restored", Sender: "@alice:example.org", SenderName: "Alice", SenderTrustWarning: state.UnconfirmedAuthenticity, MsgType: "m.text", Body: "History"}
	a, app := newUserPillTimelineApp(t, msg)
	app.Press("label:This device can’t confirm the authenticity of this message.")
	app.Advance(0)
	if got := a.userDetailsID.Get(); got != msg.Sender {
		t.Fatalf("badge opened %q", got)
	}
}

func TestSharedKeySenderOpensDetails(t *testing.T) {
	msg := &state.Message{EventID: "$shared", Sender: "@alice:example.org", SenderName: "Alice", KeySharedBy: "@bob:example.org", MsgType: "m.text", Body: "History"}
	a, app := newUserPillTimelineApp(t, msg)
	app.Press("label:Keys shared by Bob (@bob:example.org)")
	app.Advance(0)
	if got := a.userDetailsID.Get(); got != msg.KeySharedBy {
		t.Fatalf("badge opened %q", got)
	}
	app.Key("escape")
	app.Advance(0)
	a.openMessageProperties(msg)
	app.Advance(0)
	app.Press("id:msg-props-key-sharer-pill")
	app.Advance(0)
	if got := a.userDetailsID.Get(); got != msg.KeySharedBy {
		t.Fatalf("properties opened %q", got)
	}
}

func TestLightboxSenderPillOpensDetailsAboveViewer(t *testing.T) {
	img := &state.Message{EventID: "$img", Sender: "@bob:example.org", SenderName: "Bob", MsgType: "m.image", MediaMXC: "mxc://ex/1", Body: "a.png"}
	a, app := newUserPillTimelineApp(t, img)
	a.lightbox.Set(lightboxTargetFromMessage(img))
	app.Advance(0)

	app.Press("id:lightbox-sender-pill")
	app.Advance(0)
	if got := a.userDetailsID.Get(); got != "@bob:example.org" {
		t.Fatalf("lightbox pill opened details for %q", got)
	}
	// Details open above the viewer; closing them returns to the viewer.
	app.Key("escape")
	app.Advance(0)
	if a.userDetailsID.Get() != "" || a.lightbox.Get() == nil {
		t.Fatalf("escape: details=%q viewer open=%v, want details closed and viewer open", a.userDetailsID.Get(), a.lightbox.Get() != nil)
	}
}
