// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/liustack/sqlite"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/rs/zerolog"

	"crychic/internal/config"
	"crychic/internal/hicli/database"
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
	requireTexts(t, app, "Cached Media", "Cache Retention", "30 days", "Message History", "Cached Messages", "History Retention", "Forever", "No messages", "Clear All", "Photos", "Videos", "Audio", "Files", "Stickers & Emoji", "Avatars", "Other", "Chats", "No items")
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

	app.Press("id:storage-history-retention")
	app.Settle()
	app.Press("role:menu >> text:90 days")
	app.Settle()
	if got := a.historyMaxAgeDays.GetUntracked(); got != 90 {
		t.Fatalf("history retention = %d, want 90", got)
	}
	if got := a.prefsStore.Get().HistoryMaxAgeDays; got != 90 {
		t.Fatalf("saved history retention = %d, want 90", got)
	}
	requireTexts(t, app, "90 days")

	app.Press("id:storage-history-chats-row")
	app.Settle()
	app.Find("id:storage-history-chats-page")
	requireTexts(t, app, "No cached messages from chats")
	app.Key("escape")
	app.Settle()

	a.openSettingsTab("storage")
	app.Settle()
	app.Press("id:storage-chats-row")
	app.Settle()
	app.Find("id:storage-chats-page")
	requireTexts(t, app, "No cached media from chats")
}

func TestStorageHistoryClearConfirmAndPerChat(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{Initialized: true, LoggedIn: true, Verified: true, UserID: "@me:example.org"}
		s.Rooms["!a:example.org"] = &state.Room{ID: "!a:example.org", Name: "Alpha"}
		s.Rooms["!b:example.org"] = &state.Room{ID: "!b:example.org", Name: "Beta"}
	})
	dataDir := t.TempDir()
	a := NewApp(config.Dirs{Data: dataDir}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	svc, err := matrix.NewService(config.Dirs{Data: dataDir}, zerolog.Nop(), st, nil, a.NotifyStateChanged)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Stop)
	a.matrix = svc

	db, err := sqlite.Open("file:"+filepath.Join(dataDir, "matrix.db"), database.SearchTextFunction())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for _, sqlStmt := range []string{
		"INSERT INTO room (room_id) VALUES ('!a:example.org'), ('!b:example.org')",
		`INSERT INTO event (room_id, event_id, sender, type, timestamp, content, unsigned) VALUES ('!a:example.org', '$a1', '@me:example.org', 'm.room.message', 1700000000000, '{"msgtype":"m.text","body":"hello alpha"}', '{}')`,
		`INSERT INTO event (room_id, event_id, sender, type, timestamp, content, unsigned) VALUES ('!b:example.org', '$b1', '@me:example.org', 'm.room.message', 1700000000000, '{"msgtype":"m.text","body":"hello beta much longer message body"}', '{}')`,
	} {
		if _, err := db.Exec(sqlStmt); err != nil {
			t.Fatalf("seed %q: %v", sqlStmt, err)
		}
	}

	a.SetInitialRoom("!a:example.org")
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 720), nsgotest.Environment(core.Environment{Locale: "en-US", OS: core.OSLinux, Idiom: core.IdiomDesktop}))
	app.Settle()

	a.openSettingsTab("storage")
	waitUntil(t, app, "the message history summary", func() bool {
		for _, txt := range app.Texts() {
			if strings.Contains(txt, "2 messages") {
				return true
			}
		}
		return false
	})

	// Single-chat clear executes directly without a confirmation modal.
	app.Press("id:storage-history-chats-row")
	app.Settle()
	app.Find("id:storage-history-chats-page")
	requireTexts(t, app, "Alpha", "Beta")
	app.Press("label:Clear Beta")
	waitUntil(t, app, "Beta removed from history chats", func() bool {
		return len(app.Query("id:storage-history-chats-page >> text:Beta")) == 0
	})

	// Return to Storage root and verify Clear All opens the confirmation dialog.
	app.Key("escape")
	app.Settle()
	a.openSettingsTab("storage")
	waitUntil(t, app, "1 message remaining", func() bool {
		for _, txt := range app.Texts() {
			if strings.Contains(txt, "1 message") && !strings.Contains(txt, "1 messages") {
				return true
			}
		}
		return false
	})
	app.Press("id:storage-history-clear-all")
	app.Settle()
	requireTexts(t, app, "Clear Message History")
	app.Press("id:storage-history-confirm-clear")
	waitUntil(t, app, "history cleared to zero", func() bool {
		return slices.Contains(app.Texts(), "No messages")
	})
}
