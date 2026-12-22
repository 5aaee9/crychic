// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/config/configtest"
)

func startFeedbackApp(t *testing.T) (*App, *nsgotest.App) {
	t.Helper()
	dir := t.TempDir()
	a := NewApp(config.Dirs{Config: dir}, configtest.PrefsStore(t, dir, config.DefaultPreferences()), loggedInStoreForI18nTest())
	return a, nsgotest.Start(t, a.Root, nsgotest.Size(1000, 700))
}

func TestToastTimerRestartsWithEachToast(t *testing.T) {
	a, app := startFeedbackApp(t)
	a.showToast("first")
	app.Advance(2 * time.Second)
	a.showToast("first")
	app.Advance(2 * time.Second)
	if got := a.toastText.GetUntracked(); got != "first" {
		t.Fatalf("toast = %q, want it to stay for its own time", got)
	}
	app.Advance(time.Second)
	if got := a.toastText.GetUntracked(); got != "" {
		t.Fatalf("toast = %q after its time, want none", got)
	}
}

func TestHighlightTimerRestartsWithEachMessage(t *testing.T) {
	a, app := startFeedbackApp(t)
	app.Post(func() { a.highlightMessage("$one") })
	app.Advance(time.Second)
	app.Post(func() { a.highlightMessage("$two") })
	app.Advance(time.Second)
	if got := a.highlightedEvent.GetUntracked(); got != id.EventID("$two") {
		t.Fatalf("highlighted = %q, want $two", got)
	}
	app.Advance(time.Second)
	if got := a.highlightedEvent.GetUntracked(); got != "" {
		t.Fatalf("highlighted = %q after its time, want none", got)
	}
}
