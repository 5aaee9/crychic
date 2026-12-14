// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

// The Storage page lists every kind of cached media, even with none, and
// opens the chats page from its Chats row.
func TestStoragePageListsKindsAndChats(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{Initialized: true, LoggedIn: true, Verified: true, UserID: "@me:example.org"}
		s.Rooms["!here:example.org"] = &state.Room{ID: "!here:example.org", Name: "Here"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.matrix = matrix.NewLocalService(st)
	t.Cleanup(func() { a.matrix = nil })
	a.SetInitialRoom("!here:example.org")
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 720), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	app.Settle()

	a.openSettingsTab("storage")
	waitUntil(t, app, "the cache summary", func() bool {
		return slices.Contains(app.Texts(), "0 B of 1 GB")
	})
	requireTexts(t, app, "Cached Media", "Clear All", "Photos", "Videos", "Audio", "Files", "Stickers & Emoji", "Avatars", "Other", "Chats", "No items")
	app.Find("id:storage-usage-bar")
	for _, key := range []string{"kind-photos", "kind-videos", "kind-audio", "kind-files", "kind-stickers", "kind-avatars", "kind-other"} {
		app.Find("id:storage-clear-" + key)
	}

	app.Press("id:storage-chats-row")
	app.Settle()
	app.Find("id:storage-chats-page")
	requireTexts(t, app, "No cached media from chats")
}
