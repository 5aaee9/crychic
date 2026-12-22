// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
)

func TestPostToRootBeforeStartDoesNothing(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	a.postToRoot(func(*core.Scope) { t.Error("ran without a root scope") })
}

func TestPostToRootRunsQueuedOutsideScopeLock(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(800, 600))
	ran := false
	app.Post(func() {
		a.postToRoot(func(cx *core.Scope) {
			ran = true
			if cx != a.chatRootScope() {
				t.Error("ran with another scope than the root")
			}
			if a.scopeMu.TryLock() {
				a.scopeMu.Unlock()
			} else {
				t.Error("ran under the scope lock")
			}
		})
		if ran {
			t.Error("ran before the caller returned")
		}
	})
	app.Settle()
	if !ran {
		t.Fatal("did not run")
	}
}
