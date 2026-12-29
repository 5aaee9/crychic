// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func TestComposerCommandWarningKeepsDraft(t *testing.T) {
	a, app, rec, _ := newGalleryComposer(t)
	a.matrix = matrix.NewLocalService(a.store)
	// The local service has no read-position debouncer to flush on teardown.
	t.Cleanup(func() { a.matrix = nil })
	warning := func() bool { return len(app.QueryMounted("id:composer-command-warning")) != 0 }

	a.composer.text.Set("/foobar baz")
	app.Settle()
	app.Press("label:Send message")
	app.Settle()
	if a.composer.text.Get() != "/foobar baz" || !warning() || len(rec.calls) != 0 {
		t.Fatal("unknown command cleared the draft or sent it")
	}
	app.Press("label:Send message")
	if call := rec.next(t); call.text != "/foobar baz" {
		t.Fatalf("second send: %+v", call)
	}
	app.Settle()
	if a.composer.text.Get() != "" || warning() {
		t.Fatal("sent draft not cleared")
	}

	a.composer.text.Set("/ban")
	app.Settle()
	app.Press("label:Send message")
	app.Press("label:Send message")
	app.Settle()
	if a.composer.text.Get() != "/ban" || !warning() || len(rec.calls) != 0 {
		t.Fatal("usage error sent on second press")
	}
	a.composer.text.Set("/ban @x:example.org")
	app.Settle()
	if warning() {
		t.Fatal("warning outlived the edit")
	}

	a.composer.text.Set("/upgraderoom extra")
	app.Settle()
	app.Press("label:Send message")
	app.Settle()
	if a.composer.text.Get() != "/upgraderoom extra" || !warning() || len(rec.calls) != 0 {
		t.Fatal("upgraderoom usage error cleared draft or sent message")
	}

	a.composer.text.Set("/myroomavatar https://example.org/not-mxc.png")
	app.Settle()
	app.Press("label:Send message")
	app.Settle()
	if a.composer.text.Get() != "/myroomavatar https://example.org/not-mxc.png" || !warning() || len(rec.calls) != 0 {
		t.Fatal("myroomavatar usage error cleared draft or sent message")
	}
}

func TestCommandResultToastAndUpgradeRoom(t *testing.T) {
	rid := id.RoomID("!upgrade:example.org")
	st := loggedInStoreForI18nTest()
	st.WithLock(func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "UpgradeRoom"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)

	var rootCx *core.Scope
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		rootCx = cx
		return a.Root(cx)
	}, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	app.Advance(0)

	// LocalNotice shows a toast and does not insert a message into the timeline.
	var beforeCount int
	a.store.WithRLock(func(st *state.Store) { beforeCount = len(st.Timelines[rid]) })
	a.applyCommandResult(rootCx, rid, matrix.CommandResult{Handled: true, LocalNotice: "Marked room as a DM"})
	app.Advance(0)
	if got := a.toastText.Get(); got != "Marked room as a DM" {
		t.Fatalf("local notice toast = %q, want %q", got, "Marked room as a DM")
	}
	var afterCount int
	a.store.WithRLock(func(st *state.Store) { afterCount = len(st.Timelines[rid]) })
	if afterCount != beforeCount {
		t.Fatalf("timeline len changed from %d to %d for local notice", beforeCount, afterCount)
	}

	// OpenUpgradeRoom opens room details on the main page where Room Version lives.
	a.applyCommandResult(rootCx, rid, matrix.CommandResult{Handled: true, OpenUpgradeRoom: true})
	app.Advance(0)
	if got := a.detailsRoom.Get(); got != rid {
		t.Fatalf("detailsRoom = %q, want %q", got, rid)
	}
	if got := a.currentDetailsPage(); got != detailsPageMain {
		t.Fatalf("detailsPage = %v, want detailsPageMain", got)
	}

	// PickRoomAvatar opens the file picker and uploads the chosen room avatar.
	var uploadedPath string
	a.roomProfileHooks = &roomProfileTestHooks{
		pickFile: func(cb func([]core.File, error)) {
			cb([]core.File{{Path: "/tmp/room-avatar.png", Name: "room-avatar.png", MIME: "image/png"}}, nil)
		},
		setAvatar: func(_ context.Context, _ id.RoomID, filePath, _, _ string) (id.ContentURIString, error) {
			uploadedPath = filePath
			return "mxc://example.org/picked", nil
		},
	}
	a.applyCommandResult(rootCx, rid, matrix.CommandResult{Handled: true, PickRoomAvatar: true})
	waitUntil(t, app, "myroomavatar picker uploaded", func() bool {
		return a.toastText.Get() == "Your avatar in this room updated" && uploadedPath == "/tmp/room-avatar.png"
	})
}
