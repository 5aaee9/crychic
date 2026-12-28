// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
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

func TestToastClearsSafeAreaAndKeyboard(t *testing.T) {
	a, app := startFeedbackApp(t)
	a.showToast("Copied")
	bottom := func(env core.Environment) core.Points {
		env.OS, env.Locale = core.OSAndroid, "en-US"
		app.SetEnvironment(env)
		app.Advance(0)
		f := app.Find("text:Copied").WindowFrame()
		return f.Origin.Y + f.Size.Height
	}
	plain := bottom(core.Environment{})
	safe := core.Edges{Top: 47, Bottom: 34}
	if got, want := bottom(core.Environment{SafeArea: safe}), plain-34; got != want {
		t.Errorf("toast bottom = %v, want %v above the safe area", got, want)
	}
	// The keyboard covers the bottom safe area too.
	if got, want := bottom(core.Environment{SafeArea: safe, KeyboardHeight: 336}), plain-336; got != want {
		t.Errorf("toast bottom = %v, want %v above the keyboard", got, want)
	}
}

func TestToastFitsPhoneWidth(t *testing.T) {
	a, app := exitReportApp(t)
	app.Resize(390, 844)
	app.Settle()
	inside := func(sel string) {
		t.Helper()
		f := app.Find(sel).WindowFrame()
		if left, right := f.Origin.X, f.Origin.X+f.Size.Width; left < 0 || right > 390 {
			t.Errorf("%s spans %v to %v, want it inside the 390 wide window", sel, left, right)
		}
	}
	inside(lastExitText)
	inside("label:Close")

	long := "Could not send: example.org limits how many messages you can send right now, try again in a few minutes"
	a.showToast(long)
	app.Advance(0)
	inside("text:" + long)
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

func TestToastExitAnimationAndReduceMotion(t *testing.T) {
	a, app := startFeedbackApp(t)
	a.showToast("Saved")
	app.Advance(motionNormal)
	app.Find("text:Saved")

	// Dismissing keeps the toast text latched during the exit transition,
	// then unmounts once motionQuick finishes.
	app.Post(func() { a.toastText.Set("") })
	app.Advance(0)
	app.Find("text:Saved")
	app.Advance(motionQuick + 20*time.Millisecond)
	if app.Exists("text:Saved") {
		t.Fatal("toast still mounted after exit motion finished")
	}

	// Under reduced motion, dismissal unmounts immediately.
	app.SetEnvironment(core.Environment{OS: core.OSLinux, Locale: "en-US", ReduceMotion: true})
	a.showToast("Instant")
	app.Advance(0)
	app.Find("text:Instant")
	app.Post(func() { a.toastText.Set("") })
	app.Advance(0)
	if app.Exists("text:Instant") {
		t.Fatal("toast should unmount immediately under reduced motion")
	}
}
