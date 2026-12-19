// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func TestRoomProfileSubpageEditAvatarAndReset(t *testing.T) {
	const (
		self = id.UserID("@alice:example.org")
		room = id.RoomID("!profile:example.org")
	)
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = self
		s.Account.DisplayName = "Alice"
		s.Account.AvatarMXC = "mxc://example.org/account"
		s.Rooms[room] = &state.Room{ID: room, Name: "Lounge", Abbr: "L"}
	})

	var mu sync.Mutex
	cur := matrix.OwnRoomProfile{
		UserID:             self,
		DisplayName:        "Alice",
		AvatarMXC:          "mxc://example.org/account",
		AccountDisplayName: "Alice",
		AccountAvatarMXC:   "mxc://example.org/account",
	}
	var savedNames []string
	var avatarUploads int
	var avatarClears int
	var resets int

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.roomProfileHooks = &roomProfileTestHooks{
		getProfile: func(id.RoomID) matrix.OwnRoomProfile {
			mu.Lock()
			defer mu.Unlock()
			return cur
		},
		setDisplayName: func(_ context.Context, _ id.RoomID, name string) error {
			mu.Lock()
			cur.DisplayName = name
			savedNames = append(savedNames, name)
			mu.Unlock()
			a.NotifyStateChanged()
			return nil
		},
		setAvatar: func(_ context.Context, _ id.RoomID, _, _, _ string) (id.ContentURIString, error) {
			mu.Lock()
			cur.AvatarMXC = "mxc://example.org/custom"
			avatarUploads++
			mu.Unlock()
			a.NotifyStateChanged()
			return "mxc://example.org/custom", nil
		},
		clearAvatar: func(_ context.Context, _ id.RoomID) error {
			mu.Lock()
			cur.AvatarMXC = ""
			avatarClears++
			mu.Unlock()
			a.NotifyStateChanged()
			return nil
		},
		resetProfile: func(_ context.Context, _ id.RoomID) (matrix.OwnRoomProfile, error) {
			mu.Lock()
			cur.DisplayName = cur.AccountDisplayName
			cur.AvatarMXC = cur.AccountAvatarMXC
			resets++
			out := cur
			mu.Unlock()
			a.NotifyStateChanged()
			return out, nil
		},
		pickFile: func(cb func([]core.File, error)) {
			cb([]core.File{{Path: "/tmp/avatar.png", Name: "avatar.png", MIME: "image/png"}}, nil)
		},
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 700), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	app.Advance(0)

	a.postToRoot(func(cx *core.Scope) {
		a.openDetailsPage(cx, room, detailsPageMain)
		a.detailsData.Set(&matrix.RoomDetails{ID: room, Name: "Lounge", Abbr: "L"})
	})
	app.Settle()

	// Main details page exposes Your Profile navigation row with current room display name.
	app.Find("role:dialog >> text:Your Profile")
	app.Find("role:dialog >> text:Alice")
	app.Press("role:dialog >> text:Your Profile")
	app.Settle()

	// Initially matches account profile: Apply button hidden.
	app.Find("role:dialog >> text:Matches your account")
	if app.Exists("role:dialog >> text:Apply") {
		t.Fatal("Apply button shown when room profile already matches account")
	}

	// Edit display name and save inline.
	app.Type("role:dialog >> role:textbox >> nth=0", " Work")
	app.Settle()
	app.Press("id:room-profile-save-name")
	waitUntil(t, app, "room display name saved", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(savedNames) == 1 && savedNames[0] == "Alice Work" && len(app.Query("id:room-profile-save-name")) == 0
	})
	// Apply button now visible because room profile differs from account.
	app.Find("role:dialog >> text:Apply")

	// Remove avatar, then upload a new room avatar.
	app.Press("role:dialog >> label:Remove avatar")
	waitUntil(t, app, "room avatar removed", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return avatarClears == 1 && !app.Exists("role:dialog >> label:Remove avatar")
	})

	app.Press("role:dialog >> label:Change avatar")
	waitUntil(t, app, "room avatar uploaded", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return avatarUploads == 1 && app.Exists("role:dialog >> label:Remove avatar")
	})

	// Apply account profile resets both display name and avatar.
	app.Press("role:dialog >> text:Apply")
	waitUntil(t, app, "room profile reset", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return resets == 1 && app.Exists("role:dialog >> text:Matches your account") && !app.Exists("role:dialog >> text:Apply")
	})
	if box := app.Find("role:dialog >> role:textbox >> nth=0"); box.Text != "Alice" {
		t.Fatalf("display name input after reset = %q, want %q", box.Text, "Alice")
	}
}
