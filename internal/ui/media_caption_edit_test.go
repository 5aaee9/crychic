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

func TestEditMediaCaptionContextMenu(t *testing.T) {
	t0 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!editcaption:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "EditCaption"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID: "$cap", RoomID: rid, Sender: "@me:example.org", SenderName: "Me",
			Body: "Media caption", MsgType: string(event.MsgImage), MediaMXC: "mxc://example.org/img",
			MediaFilename: "photo.png", Timestamp: t0,
		})
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	app.RightClick("text:Media caption")
	app.Advance(0)
	if len(app.Query("label:Edit")) != 1 {
		t.Fatalf("expected Edit item on captioned media")
	}
	app.Press("label:Edit")
	app.Advance(0)
	if e := a.composer.editing.Get(); e == nil || e.EventID != "$cap" || !e.IsMediaCaption {
		t.Fatalf("expected media caption edit state, got %+v", e)
	}
	if got := a.composer.text.Get(); got != "Media caption" {
		t.Fatalf("expected composer populated with caption, got %q", got)
	}
	if len(app.Query("label:Jump to edited message >> text:Media caption")) != 1 {
		t.Fatalf("expected Editing caption banner above composer")
	}
	a.composer.text.Set("")
	app.Advance(0)
	if !a.composerCanSend(a.composer) {
		t.Fatal("expected empty media caption edit to be sendable")
	}
	app.Press("label:Cancel edit")
	app.Advance(0)
	if a.composer.editing.Get() != nil || a.composer.text.Get() != "" {
		t.Fatalf("expected Cancel edit to clear media caption edit")
	}
}

func TestMediaCaptionEditableBy(t *testing.T) {
	me := id.UserID("@me:example.org")
	other := id.UserID("@other:example.org")
	base := state.Message{
		EventID: "$evt", RoomID: "!room:example.org", Sender: me, SenderName: "Me",
		MsgType: string(event.MsgImage), MediaMXC: "mxc://example.org/img",
		MediaFilename: "photo.png",
	}
	cases := []struct {
		name   string
		edit   func(*state.Message)
		sender id.UserID
		want   bool
	}{
		{"captioned image", func(m *state.Message) { m.Body = "look" }, me, true},
		{"uncaptioned image", func(m *state.Message) { m.Body = "photo.png" }, me, true},
		{"empty caption", func(m *state.Message) { m.Body = " " }, me, true},
		{"legacy uncaptioned image", func(m *state.Message) { m.MediaFilename = ""; m.Body = "photo.png" }, me, true},
		{"image without attachment", func(m *state.Message) { m.Body = "photo.png"; m.MediaMXC = "" }, me, false},
		{"other sender", func(m *state.Message) { m.Body = "look" }, other, false},
		{"sticker", func(m *state.Message) { m.IsSticker = true; m.Body = "sticker" }, me, false},
		{"location", func(m *state.Message) { m.Location = &state.Location{}; m.Body = "place" }, me, false},
		{"captioned video", func(m *state.Message) { m.MsgType = string(event.MsgVideo); m.Body = "clip" }, me, true},
		{"uncaptioned video", func(m *state.Message) { m.MsgType = string(event.MsgVideo); m.Body = "photo.png" }, me, true},
		{"captioned audio", func(m *state.Message) { m.MsgType = string(event.MsgAudio); m.Body = "clip" }, me, true},
		{"captioned file", func(m *state.Message) { m.MsgType = string(event.MsgFile); m.Body = "pdf" }, me, true},
		{"gallery without item", func(m *state.Message) { m.MsgType = "dm.filament.gallery"; m.Body = "trip" }, me, false},
		{"uncaptioned gallery", func(m *state.Message) {
			m.MsgType = "dm.filament.gallery"
			m.Body = ""
			m.Gallery = []state.MediaItem{{Type: event.MsgImage, Body: "one.png", MXC: "mxc://example.org/one"}}
		}, me, true},
		{"captioned gallery", func(m *state.Message) {
			m.MsgType = "dm.filament.gallery"
			m.Body = "trip"
			m.Gallery = []state.MediaItem{{Type: event.MsgImage, Body: "one.png", MXC: "mxc://example.org/one"}}
		}, me, true},
		{"pending", func(m *state.Message) { m.Body = "look"; m.IsPending = true }, me, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			msg := base
			tc.edit(&msg)
			if got := messageEditableBy(&msg, tc.sender); got != tc.want {
				t.Fatalf("messageEditableBy = %v, want %v", got, tc.want)
			}
		})
	}
}
