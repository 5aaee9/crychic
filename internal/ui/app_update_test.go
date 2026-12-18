// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/updater"

	"crychic/internal/config"
)

func offerUpdate(a *App) {
	a.update.offer.Set(&updater.Update{Release: updater.Release{Version: "canary-20270101.000000-aaaaaaa"}, Size: 23 << 20})
}

// A found update marks the downloads button without stretching its icon and heads the downloads list.
func TestFoundUpdateIsListedWithDownloads(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 900), nsgotest.Idiom(core.IdiomDesktop))
	app.Settle()
	if app.Exists("id:sidebar-update-badge") {
		t.Fatal("badge without an update")
	}
	dlBtn := app.Find("id:sidebar-downloads")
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
