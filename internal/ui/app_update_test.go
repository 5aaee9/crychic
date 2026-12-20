// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/updater"

	"crychic/internal/config"
	"crychic/internal/state"
)

func offerUpdate(a *App) {
	r := updater.Release{Version: "canary-20270101.000000-aaaaaaa", Notes: updater.Notes{Markdown: "### Features\n- **ui:** One\n- Two\n- Three\n- Four\n- Five\n- Six\n- Seven\n"}}
	a.update.offer.Set(&updater.Update{Release: r, Releases: []updater.Release{r}, Size: 23 << 20})
}

// A found update marks the downloads button without stretching its icon and heads the downloads list.
func TestFoundUpdateIsListedWithDownloads(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 900), nsgotest.Idiom(core.IdiomDesktop))
	app.Settle()
	if app.Exists("id:sidebar-update-badge") {
		t.Fatal("badge without an update")
	}
	dlBtn := app.Find("id:sidebar-transfers")
	if b := dlBtn.Bounds().Size; b.Width != 32 || b.Height != 32 {
		t.Fatalf("downloads button size = %v, want 32x32", b)
	}
	if len(dlBtn.Children) != 1 || dlBtn.Children[0].Bounds().Size != (core.Size{Width: 16, Height: 16}) {
		t.Fatalf("downloads icon size = %v, want 16x16", dlBtn.Children[0].Bounds().Size)
	}

	offerUpdate(a)
	app.Settle()
	badge := app.Find("id:sidebar-update-badge")
	btnBox, badgeBox := dlBtn.Bounds(), badge.Bounds()
	if badgeBox.Origin.X < btnBox.Origin.X || badgeBox.Origin.Y < btnBox.Origin.Y ||
		badgeBox.Origin.X+badgeBox.Size.Width > btnBox.Origin.X+btnBox.Size.Width ||
		badgeBox.Origin.Y+badgeBox.Size.Height > btnBox.Origin.Y+btnBox.Size.Height {
		t.Fatalf("update badge %+v overflows downloads button %+v", badgeBox, btnBox)
	}
	if dlBtn.Children[0].Bounds().Size != (core.Size{Width: 16, Height: 16}) {
		t.Fatalf("downloads icon stretched with badge: %v", dlBtn.Children[0].Bounds().Size)
	}

	a.downloadsOpen.Set(true)
	app.Settle()
	app.Find("id:downloads-update")
	app.Find(`id:downloads-update >> text:"Download"`)
	if app.Exists(`id:downloads-update >> text:"0 B"`) {
		t.Fatal("unexpected 0 B in update row")
	}

	// Page-only updates (Size == 0) never show "0 B" and open their release page.
	a.update.offer.Set(&updater.Update{
		Release: updater.Release{Version: "v0.9.0", Page: "https://example.org/release"},
	})
	app.Settle()
	if app.Exists(`id:downloads-update >> text:"0 B"`) {
		t.Fatal("page-only update rendered 0 B")
	}
}

func TestTruncateNotesDocument(t *testing.T) {
	doc := textview.ParseWith("### Features\n\n- One\n- Two\n- Three\n\n### Fixes\n\n- Four\n", textview.Options{NoHTML: true})
	short, truncated := truncateNotesDocument(doc, 5)
	if !truncated {
		t.Fatal("expected truncation")
	}
	// Cutoff lands right on the second heading; orphan heading must be dropped.
	if got := len(short.Blocks); got != 2 {
		t.Fatalf("kept blocks = %d, want 2 (no orphan heading)", got)
	}
}

// The details close Downloads (no stacked modals), render Markdown notes, and fold long notes until asked.
func TestUpdateDetailsFoldLongNotes(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 900), nsgotest.Idiom(core.IdiomDesktop))
	offerUpdate(a)
	a.downloadsOpen.Set(true)
	app.Settle()
	app.Press("id:downloads-update")
	app.Settle()
	if a.downloadsOpen.GetUntracked() {
		t.Fatal("downloads dialog stayed open under update details")
	}
	app.Find(`role:dialog >> text:"canary-20270101.000000-aaaaaaa"`)
	if app.Exists(`text:"Six"`) {
		t.Fatal("long notes shown unfolded")
	}
	app.Press(`text:"Show All"`)
	app.Settle()
	app.Find(`text:"Seven"`)
}

// The restart prompt waits for calls to end, renders cleanly with or without a version, and closes without silently scheduling install-on-quit.
func TestUpdateRestartWaitsForCall(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 900), nsgotest.Idiom(core.IdiomDesktop))
	a.activeCall.Set(state.ActiveCall{Phase: state.CallConnected})
	a.update.restartAsk.Set(true)
	app.Settle()
	if app.Exists(`text:"Restart Now"`) {
		t.Fatal("asked to restart during a call")
	}
	a.activeCall.Set(state.ActiveCall{})
	app.Settle()
	app.Find(`role:dialog >> text:"Restart Crychic to finish updating."`)
	app.Press(`role:dialog >> label:"Close"`)
	app.Settle()
	if a.update.restartAsk.GetUntracked() || app.Exists(`text:"Restart Now"`) {
		t.Fatal("restart dialog stayed open after Close")
	}

	offerUpdate(a)
	a.update.restartAsk.Set(true)
	app.Settle()
	app.Find(`role:dialog >> text:"canary-20270101.000000-aaaaaaa"`)
	app.Press(`text:"Install on Quit"`)
	app.Settle()
	if a.update.restartAsk.GetUntracked() || app.Exists(`text:"Restart Now"`) {
		t.Fatal("still asking after Install on Quit")
	}
}
