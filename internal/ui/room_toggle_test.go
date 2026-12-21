// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestRoomMenuToggleClearsPending(t *testing.T) {
	for _, tt := range []struct {
		name      string
		remoteErr error
		toast     string
	}{
		{"success", nil, "Marked as read"},
		{"failure", errors.New("boom"), "Could not update read state: boom"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			const room = id.RoomID("!lobby:example.org")
			st := state.NewStore()
			st.WithLock(func(s *state.Store) {
				s.Account.LoggedIn = true
				s.Account.Verified = true
				s.Account.UserID = "@me:example.org"
				s.Rooms[room] = &state.Room{ID: room, Name: "Lobby", UnreadMessages: 1}
				s.RebuildSpacesLocked()
			})
			a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
			called := make(chan struct{}, 1)
			release := make(chan struct{})
			a.roomToggleRemoteFn = func(_ context.Context, roomID id.RoomID, _ roomToggle, on bool) error {
				if roomID != room || on {
					t.Fatalf("toggle = %s on=%v, want %s off", roomID, on, room)
				}
				called <- struct{}{}
				<-release
				if tt.remoteErr == nil {
					st.WithLock(func(s *state.Store) { s.Rooms[room].UnreadMessages = 0 })
					a.NotifyStateChanged()
				}
				return tt.remoteErr
			}
			app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 700))
			app.Settle()

			app.RightClick(`text:"Lobby"`)
			app.Settle()
			app.Press("label:Mark as Read")
			app.Settle()
			waitUntil(t, app, "toggle request", func() bool { return len(called) == 1 })
			if len(app.Query("id:room-sidebar-list >> role:progressbar")) == 0 {
				t.Fatal("no progress while the room change is running")
			}

			close(release)
			waitUntil(t, app, "pending cleared", func() bool {
				return !a.roomUpdating(room) && len(app.Query("id:room-sidebar-list >> role:progressbar")) == 0
			})
			waitUntil(t, app, "toggle toast", func() bool {
				return app.Exists("text:" + tt.toast)
			})
		})
	}
}
