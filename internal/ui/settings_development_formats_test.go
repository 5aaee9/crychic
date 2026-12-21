// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/config/configtest"
)

func TestMediaFormatsPage(t *testing.T) {
	dir := t.TempDir()
	a := NewApp(config.Dirs{Config: dir}, configtest.PrefsStore(t, dir, developerPrefs()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 900), nsgotest.Environment(core.Environment{
		Locale: "en-US", OS: core.OSLinux, Idiom: core.IdiomDesktop,
	}))

	a.openSettingsTab("development")
	app.Settle()
	app.Press("id:settings-dev-media-formats")
	app.Settle()

	requireTexts(t, app, "Media Formats", "Images", "Video and Audio", "JPEG", "HEIC", "WebM · VP9", "Ogg · Opus")
	app.WaitForGone("text:Checking", 10*time.Second)
	// Go's decoders read PNG everywhere, after any the platform reports.
	if !slices.ContainsFunc(app.Texts(), func(s string) bool { return s == "go" || strings.HasSuffix(s, ", go") }) {
		t.Fatalf("no row names the decoders that read it in %v", app.Texts())
	}
	app.Find("id:settings-format-png")
	app.Find("id:settings-format-webm-vp9")
}
