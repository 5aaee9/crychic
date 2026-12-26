// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestBackgroundLifecycleFlushesPendingPrefs(t *testing.T) {
	dir := t.TempDir()
	db, err := config.OpenSettingsDB(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	prefsStore, err := config.OpenPrefsStore(t.Context(), db, dir, nil)
	if err != nil {
		t.Fatal(err)
	}

	a := NewApp(config.Dirs{Config: dir}, prefsStore, state.NewStore())
	env := core.Environment{OS: core.OSLinux, Idiom: core.IdiomDesktop, Lifecycle: core.LifecycleActive}
	app := nsgotest.StartApp(t, func(cx *core.Scope) {
		nsgo.SetMainView(cx, a.Root)
	}, nsgotest.Size(800, 600), nsgotest.Environment(env))

	prefsStore.Update(func(p *config.Preferences) {
		p.WindowWidth = 1444
	})

	env.Lifecycle = core.LifecycleBackground
	app.SetEnvironment(env)
	app.Settle()

	deadline := time.Now().Add(5 * time.Second)
	for {
		reloaded, err := config.OpenPrefsStore(t.Context(), db, dir, nil)
		if err != nil {
			t.Fatal(err)
		}
		if reloaded.Get().WindowWidth == 1444 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("persisted WindowWidth = %d, want 1444 after background flush", reloaded.Get().WindowWidth)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
