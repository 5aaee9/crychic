// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestUndecryptableMessageRerequestKeyUIAndMenu(t *testing.T) {
	rid := id.RoomID("!enc:example.org")
	const sessID = id.SessionID("AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA")
	now := time.Now()

	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Encrypted", Abbr: "EN", SortingTimestamp: now}
		s.Timelines[rid] = []*state.Message{
			{
				EventID:         "$missing-sess",
				RoomID:          rid,
				Sender:          "@bob:example.org",
				SenderName:      "Bob",
				SenderAbbr:      "B",
				Timestamp:       now.Add(-time.Minute),
				DecryptionError: "missing session",
			},
			{
				EventID:         "$retryable",
				RoomID:          rid,
				Sender:          "@bob:example.org",
				SenderName:      "Bob",
				SenderAbbr:      "B",
				Timestamp:       now,
				DecryptionError: "missing session",
				MegolmSessionID: sessID,
			},
		}
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)

	type call struct {
		room    id.RoomID
		session id.SessionID
		sender  id.UserID
	}
	calls := make(chan call, 2)
	var nextErr error
	a.rerequestSessionFn = func(_ context.Context, roomID id.RoomID, sessionID id.SessionID, sender id.UserID) error {
		calls <- call{room: roomID, session: sessionID, sender: sender}
		return nextErr
	}

	// Context menu exposes rerequest-key only when MegolmSessionID is present.
	var noSessMsg, retryMsg *state.Message
	st.WithRLock(func(s *state.Store) {
		noSessMsg = s.Timelines[rid][0]
		retryMsg = s.Timelines[rid][1]
	})
	if got := menuLayout(a.buildMessageMenuSections(messageMenuTarget{Message: func() *state.Message { return noSessMsg }})); strings.Contains(got, "rerequest-key") {
		t.Fatalf("message without MegolmSessionID unexpectedly showed rerequest-key: %s", got)
	}
	if got := menuLayout(a.buildMessageMenuSections(messageMenuTarget{Message: func() *state.Message { return retryMsg }})); !strings.HasPrefix(got, "decrypt:rerequest-key / ") {
		t.Fatalf("retryable undecryptable menu = %q, want leading decrypt:rerequest-key", got)
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	app.Advance(0)

	// Only the message with a MegolmSessionID renders the inline Request key chip.
	if n := len(app.Query("id:message-rerequest-key")); n != 1 {
		t.Fatalf("inline request-key chips = %d, want 1", n)
	}

	app.Press("id:message-rerequest-key")
	select {
	case got := <-calls:
		if got.room != rid || got.session != sessID || got.sender != "@bob:example.org" {
			t.Fatalf("rerequestSession args = %+v, want room=%s session=%s sender=@bob:example.org", got, rid, sessID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for rerequestSession")
	}
	for range 10 {
		app.Advance(10 * time.Millisecond)
		if a.toastText.Get() == "Key requested" {
			break
		}
	}
	if got := a.toastText.Get(); got != "Key requested" {
		t.Fatalf("success toast = %q, want %q", got, "Key requested")
	}

	nextErr = errors.New("db locked")
	app.Press("id:message-rerequest-key")
	select {
	case <-calls:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for error rerequestSession")
	}
	for range 10 {
		app.Advance(10 * time.Millisecond)
		if strings.Contains(a.toastText.Get(), "db locked") {
			break
		}
	}
	if got := a.toastText.Get(); !strings.Contains(got, "Failed to request key: db locked") {
		t.Fatalf("error toast = %q, want failure message", got)
	}
}
