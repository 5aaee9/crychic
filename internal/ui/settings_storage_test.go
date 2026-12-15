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
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 720), nsgotest.Environment(core.Environment{Locale: "en-US", OS: core.OSLinux, Idiom: core.IdiomDesktop}))
	app.Settle()

	a.openSettingsTab("storage")
	waitUntil(t, app, "the cache summary", func() bool {
		return slices.Contains(app.Texts(), "0 B of 1 GB")
	})
	requireTexts(t, app, "Cached Media", "Cache Retention", "30 days", "Clear All", "Photos", "Videos", "Audio", "Files", "Stickers & Emoji", "Avatars", "Other", "Chats", "No items")
	app.Find("id:storage-usage-bar")

	// The cache limit slider applies its last stop only once it rests.
	app.Focus("id:storage-cache-limit-thumb")
	app.Key("end")
	app.Settle()
	requireTexts(t, app, "No Limit")
	if got := a.mediaCacheMB.GetUntracked(); got != 1024 {
		t.Fatalf("limit applied mid-drag: %d", got)
	}
	app.Advance(mediaCacheLimitSettle)
	app.Settle()
	if got := a.mediaCacheMB.GetUntracked(); got != config.MediaCacheUnlimited {
		t.Fatalf("limit = %d, want unlimited", got)
	}
	waitUntil(t, app, "the unlimited cache summary", func() bool {
		return slices.Contains(app.Texts(), "0 B used")
	})

	app.Press("id:storage-cache-retention")
	app.Settle()
	app.Press("role:menu >> text:7 days")
	app.Settle()
	if got := a.mediaCacheMaxAgeDays.GetUntracked(); got != 7 {
		t.Fatalf("retention = %d, want 7", got)
	}
	if got := a.prefsStore.Get().MediaCacheMaxAgeDays; got != 7 {
		t.Fatalf("saved retention = %d, want 7", got)
	}
	requireTexts(t, app, "7 days")

	app.Press("id:storage-cache-retention")
	app.Settle()
	app.Press("role:menu >> text:Forever")
	app.Settle()
	if got := a.mediaCacheMaxAgeDays.GetUntracked(); got != config.MediaCacheAgeUnlimited {
		t.Fatalf("retention = %d, want unlimited", got)
	}
	requireTexts(t, app, "Forever")
	for _, key := range []string{"kind-photos", "kind-videos", "kind-audio", "kind-files", "kind-stickers", "kind-avatars", "kind-other"} {
		app.Find("id:storage-clear-" + key)
	}

	app.Press("id:storage-chats-row")
	app.Settle()
	app.Find("id:storage-chats-page")
	requireTexts(t, app, "No cached media from chats")
}
