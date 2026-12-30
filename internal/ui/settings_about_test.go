// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic"
	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/state"
)

func TestParseAboutEntity(t *testing.T) {
	tests := []struct {
		url         string
		roundedRect bool
		wantLabel   string
		wantAvatar  string
		wantRounded bool
	}{
		{
			url:         "https://github.com/Moraxyc",
			roundedRect: false,
			wantLabel:   "Moraxyc",
			wantAvatar:  "https://github.com/Moraxyc.png?size=96",
			wantRounded: false,
		},
		{
			url:         "https://github.com/nsgo-dev/",
			roundedRect: true,
			wantLabel:   "nsgo-dev",
			wantAvatar:  "https://github.com/nsgo-dev.png?size=96",
			wantRounded: true,
		},
		{
			url:         "https://github.com/TelegramMessenger/",
			roundedRect: true,
			wantLabel:   "TelegramMessenger",
			wantAvatar:  "https://github.com/TelegramMessenger.png?size=96",
			wantRounded: true,
		},
		{
			url:         "https://matrix.org/ecosystem/clients/sable/",
			roundedRect: true,
			wantLabel:   "Sable",
			wantAvatar:  "https://matrix.org/ecosystem/clients/sable.svg",
			wantRounded: true,
		},
		{
			url:         "https://matrix.org/ecosystem/clients/fractal/",
			roundedRect: true,
			wantLabel:   "Fractal",
			wantAvatar:  "https://matrix.org/ecosystem/clients/fractal.svg",
			wantRounded: true,
		},
		{
			url:         "https://matrix.org/ecosystem/clients/element/",
			roundedRect: true,
			wantLabel:   "Element",
			wantAvatar:  "https://matrix.org/ecosystem/clients/element.svg",
			wantRounded: true,
		},
	}

	for _, tc := range tests {
		got := parseAboutEntity(tc.url, tc.roundedRect)
		if got.label != tc.wantLabel {
			t.Errorf("parseAboutEntity(%q).label = %q, want %q", tc.url, got.label, tc.wantLabel)
		}
		if got.avatarURL != tc.wantAvatar {
			t.Errorf("parseAboutEntity(%q).avatarURL = %q, want %q", tc.url, got.avatarURL, tc.wantAvatar)
		}
		if got.targetURL != tc.url {
			t.Errorf("parseAboutEntity(%q).targetURL = %q, want %q", tc.url, got.targetURL, tc.url)
		}
		if got.roundedRect != tc.wantRounded {
			t.Errorf("parseAboutEntity(%q).roundedRect = %v, want %v", tc.url, got.roundedRect, tc.wantRounded)
		}
	}
}

func TestParseThirdPartyNotices(t *testing.T) {
	sample := strings.Join([]string{
		"Third-party license notices",
		"",
		"Go runtime and standard library (go1.27.4)",
		"------------------------------------------",
		"",
		"src/vendor/golang.org/x/crypto/LICENSE",
		"",
		"Copyright 2009 The Go Authors.",
		"",
		"crychic",
		"-------",
		"",
		"LICENSE",
		"",
		"GNU AFFERO GENERAL PUBLIC LICENSE",
		"",
		"crychic/internal/hicli, copied from go.mau.fi/gomuks v0.0.0-abc",
		"---------------------------------------------------------------",
		"",
		"LICENSE",
		"",
		"Mozilla Public License Version 2.0",
		"",
		"1. Definitions",
		"--------------",
		"",
		"1.1. \"Contributor\"",
		"    means each individual.",
		"",
		"2. License Grants and Conditions",
		"--------------------------------",
		"",
		"2.1. Grants",
		"",
		"Each Contributor hereby grants You a license.",
		"",
		"10. Versions of the License",
		"---------------------------",
		"",
		"10.1. New Versions",
		"",
		"Mozilla Foundation is the license steward.",
		"",
		"github.com/nsgo-dev/nsgo v0.6.0 => github.com/crychic-dev/nsgo v0.0.0-123",
		"-------------------------------------------------------------------------",
		"",
		"LICENSE",
		"",
		"Apache License Version 2.0",
		"",
		"Noto Sans",
		"---------",
		"",
		"License: OFL-1.1",
		"",
		"SIL Open Font License",
		"",
	}, "\n")

	entries := parseThirdPartyNotices(sample)
	if len(entries) != 4 {
		t.Fatalf("got %d entries, want 4", len(entries))
	}

	want := []struct {
		title    string
		subtitle string
		contains string
	}{
		{"Go runtime and standard library", "go1.27.4", "The Go Authors"},
		{"crychic/internal/hicli", "copied from go.mau.fi/gomuks v0.0.0-abc", "10.1. New Versions"},
		{"github.com/nsgo-dev/nsgo", "v0.6.0 => github.com/crychic-dev/nsgo v0.0.0-123", "Apache License Version 2.0"},
		{"Noto Sans", "OFL-1.1", "SIL Open Font License"},
	}
	for i, w := range want {
		got := entries[i]
		if got.title != w.title || got.subtitle != w.subtitle {
			t.Errorf("entry[%d] = (%q, %q), want (%q, %q)", i, got.title, got.subtitle, w.title, w.subtitle)
		}
		if !strings.Contains(got.text, w.contains) {
			t.Errorf("entry[%d] text missing %q", i, w.contains)
		}
		if len(got.blocks) == 0 {
			t.Errorf("entry[%d] produced no blocks", i)
		}
	}

	fallback := parseThirdPartyNotices("Custom plain notice text without underlined headers")
	if len(fallback) != 1 || fallback[0].title != "" || !strings.Contains(fallback[0].text, "Custom plain notice") {
		t.Fatalf("unexpected fallback parse result: %+v", fallback)
	}
}

func TestSplitLicenseBlocksBounds(t *testing.T) {
	blocks := splitLicenseBlocks(crychic.License)
	if len(blocks) < 20 {
		t.Fatalf("AGPL split into only %d blocks, want many small blocks", len(blocks))
	}
	for i, b := range blocks {
		if len(b.text) > licenseBlockMaxBytes {
			t.Errorf("block[%d] len=%d exceeds %d", i, len(b.text), licenseBlockMaxBytes)
		}
		if n := strings.Count(b.text, "\n") + 1; n > licenseBlockMaxLines {
			t.Errorf("block[%d] lines=%d exceeds %d", i, n, licenseBlockMaxLines)
		}
	}
	if blocks[len(blocks)-1].gapAfter {
		t.Error("last block should not have trailing paragraph gap")
	}

	longPara := strings.Repeat("word ", 600) + "\n\nNext paragraph"
	longBlocks := splitLicenseBlocks(longPara)
	if len(longBlocks) < 3 {
		t.Fatalf("expected long paragraph to split into multiple chunks, got %d", len(longBlocks))
	}
	if longBlocks[0].gapAfter {
		t.Error("mid-paragraph continuation block should not set gapAfter")
	}
	if !longBlocks[len(longBlocks)-2].gapAfter {
		t.Error("final block of first paragraph should set gapAfter")
	}
}

func TestAboutPageRendersLogoVersionAndAcknowledgmentPills(t *testing.T) {
	prevNotices := core.ThirdPartyNotices()
	t.Cleanup(func() { core.SetBundledThirdPartyNotices(prevNotices) })
	core.SetBundledThirdPartyNotices(strings.Join([]string{
		"Third-party license notices",
		"",
		"crychic",
		"-------",
		"",
		"LICENSE",
		"",
		"GNU AFFERO GENERAL PUBLIC LICENSE",
		"",
		"github.com/example/dep v1.2.3",
		"-----------------------------",
		"",
		"LICENSE",
		"",
		"MIT License",
		"",
		"Copyright (c) Example Contributors",
		"",
	}, "\n"))

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 900))

	a.openSettingsTab("about")
	app.Settle()

	app.Find("id:about-app-logo")
	app.Find("id:about-app-name")
	app.Find(`role:dialog >> text:"Version"`)
	app.Find(`role:dialog >> text:"License"`)
	app.Find(`role:dialog >> text:"AGPL-3.0-or-later"`)
	app.Find("id:about-acknowledgments")
	app.Find("id:about-ack-user")
	if app.Exists(`role:dialog >> text:"Third-Party Licenses"`) {
		t.Fatal("About page should consolidate third-party licenses under License subpage")
	}

	wantPills := []string{
		"about-pill-moraxyc",
		"about-pill-aleksanaa",
		"about-pill-nsgo-dev",
		"about-pill-oneo-me",
		"about-pill-houko",
		"about-pill-gomuks",
		"about-pill-mautrix",
		"about-pill-telegrammessenger",
		"about-pill-sable",
		"about-pill-fractal",
		"about-pill-element",
	}
	for _, id := range wantPills {
		pillBounds := app.Find("id:" + id).Bounds()
		if pillBounds.Size.Height > 20 {
			t.Fatalf("pill %s height = %v, want <= 20 (default pill height)", id, pillBounds.Size.Height)
		}
	}

	// Opening License pushes the consolidated Licenses subpage inside Settings.
	app.Press(`role:dialog >> text:"License"`)
	app.Settle()
	app.Find("id:about-licenses-page")
	app.Find(`role:dialog >> text:"Third-Party Licenses"`)
	app.Find(`role:dialog >> text:"github.com/example/dep"`)
	app.Find(`role:dialog >> text:"v1.2.3"`)

	// Opening Crychic shows the virtualized AGPL text.
	app.Press(`id:about-licenses-page >> text:"Crychic"`)
	app.Settle()
	app.Find("id:about-license-detail")
	app.Find("id:about-license-list")
	if got := strings.Join(app.Texts(), "\n"); !strings.Contains(got, "GNU AFFERO GENERAL PUBLIC LICENSE") {
		t.Fatalf("license list text = %q, want AGPL header", got)
	}

	// Copying puts the full license text on the clipboard.
	app.Press(`role:dialog >> label:"Copy License"`)
	app.Settle()
	if got := app.Clipboard; !strings.Contains(got, "GNU AFFERO GENERAL PUBLIC LICENSE") {
		t.Fatalf("clipboard after Copy License = %q, want AGPL text", got)
	}

	// Back returns to the Licenses list, then open a third-party entry.
	app.Press(`role:dialog >> label:"Back"`)
	app.Settle()
	app.Find("id:about-licenses-page")

	app.Press(`id:about-licenses-page >> text:"github.com/example/dep"`)
	app.Settle()
	app.Find("id:about-license-detail")
	if got := strings.Join(app.Texts(), "\n"); !strings.Contains(got, "MIT License") {
		t.Fatalf("third-party license list text = %q, want MIT License", got)
	}

	// Back twice returns to the About page.
	app.Press(`role:dialog >> label:"Back"`)
	app.Settle()
	app.Find("id:about-licenses-page")
	app.Press(`role:dialog >> label:"Back"`)
	app.Settle()
	app.Find("id:about-page")

	// Scroll to bottom and verify the last line is visible inside the scroll viewport.
	app.Scroll("id:about-acknowledgments", 2000)
	app.Settle()
	thanksBounds := app.Find("id:about-ack-thanks").Bounds()
	if thanksBounds.Origin.Y+thanksBounds.Size.Height > 900 {
		t.Fatalf("after scrolling to bottom, thanks text (%+v) extends past window", thanksBounds)
	}
}

func containsAllParts(haystack string, parts []string) bool {
	for _, p := range parts {
		if p != "" && !strings.Contains(haystack, p) {
			return false
		}
	}
	return true
}

func TestAboutPageThanksInternalTestersInGroup(t *testing.T) {
	zh := locales.In("zh-Hans")
	const tok = "\x00"
	userParts := strings.Split(zh.SettingsAboutAckUser(tok), tok)
	testerParts := strings.Split(zh.SettingsAboutAckInternalTester(tok), tok)

	for _, alias := range aboutInternalTestersAliases {
		t.Run(alias, func(t *testing.T) {
			st := loggedInStoreForI18nTest()
			a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
			app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 900), nsgotest.Environment(core.Environment{Locale: "zh-Hans"}))

			a.openSettingsTab("about")
			app.Settle()
			app.Find("id:about-ack-user")
			if got := strings.Join(app.Texts(), "\n"); !containsAllParts(got, userParts) || containsAllParts(got, testerParts) {
				t.Fatalf("About texts before joining = %q, want generic user thanks", got)
			}

			st.WithLock(func(s *state.Store) {
				s.Rooms["!testers:qaq.li"] = &state.Room{
					ID:             "!testers:qaq.li",
					CanonicalAlias: id.RoomAlias(alias),
					Name:           "Crychic Matrix Test",
				}
			})
			a.openSettingsTab("general")
			app.Settle()
			a.openSettingsTab("about")
			app.Settle()

			app.Find("id:about-ack-user")
			pill := app.Find("id:about-ack-user-pill")
			if pill.Bounds().Size.Height > 20 {
				t.Fatalf("internal tester pill height = %v, want <= 20", pill.Bounds().Size.Height)
			}
			app.Find("id:about-ack-user-pill >> text:Alice")
			if got := strings.Join(app.Texts(), "\n"); !containsAllParts(got, testerParts) {
				t.Fatalf("About texts = %q, want internal tester thanks", got)
			}

			testerBounds := app.Find("id:about-ack-user").Bounds()
			thanksBounds := app.Find("id:about-ack-thanks").Bounds()
			if testerBounds.Origin.Y >= thanksBounds.Origin.Y {
				t.Fatalf("internal tester thanks should appear before the final thanks line: %+v vs %+v", testerBounds, thanksBounds)
			}
		})
	}
}

// Settings covers the whole window on a phone, so opening the community space
// must close it or the switch happens out of sight.
func TestAboutDiscussionsClosesSettings(t *testing.T) {
	const space = id.RoomID("!band:example.org")
	a, _, app := newMobileBackTestApp(t, mobileTestEnv(), func(s *state.Store) {
		s.Rooms[space] = &state.Room{ID: space, Name: "The Band", IsSpace: true, CanonicalAlias: aboutDiscussionsAlias}
	})
	a.openSettingsTab("about")
	settleMobileFullScreenDialog(t, app)
	app.Press("id:about-discussions-pill")
	settleMobileFullScreenDialog(t, app)
	if a.settingsOpen.Get() || a.selectedSpace.Get() != space {
		t.Fatalf("settings open = %v, space = %q, want closed on %q", a.settingsOpen.Get(), a.selectedSpace.Get(), space)
	}
}

// Every copy says how it updates: a development build never does, and an official one the test host updates offers its channel.
func TestAboutPageSaysHowThisCopyUpdates(t *testing.T) {
	for channel, want := range map[string]string{"": "settings-update-development", "canary": "settings-update-check"} {
		t.Run(want, func(t *testing.T) {
			prev := crychic.Channel
			crychic.Channel = channel
			t.Cleanup(func() { crychic.Channel = prev })
			a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
			app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 900))
			a.openSettingsTab("about")
			app.Settle()
			app.Find("id:" + want)
		})
	}
}

func TestAboutPageHidesUpdatesOnMobile(t *testing.T) {
	prev := crychic.Channel
	crychic.Channel = "canary"
	t.Cleanup(func() { crychic.Channel = prev })
	for _, os := range []core.OS{core.OSAndroid, core.OSIOS} {
		a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
		app := nsgotest.Start(t, a.Root, nsgotest.Size(480, 900), nsgotest.Environment(core.Environment{OS: os, Idiom: core.IdiomPhone, Locale: "en-US"}))
		a.openSettingsTab("about")
		app.Settle()
		if app.Exists(`text:"Updates"`) {
			t.Errorf("updates shown on %s", os)
		}
	}
}

// About's update row matches its action when an update is offered and clears stale offers on channel switches.
func TestAboutUpdateRowMatchesOfferAndChannelSwitch(t *testing.T) {
	prev := crychic.Channel
	crychic.Channel = "canary"
	t.Cleanup(func() { crychic.Channel = prev })
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 900))
	a.openSettingsTab("about")
	offerUpdate(a)
	app.Settle()

	app.Find(`id:settings-update-check >> text:"Update Available"`)
	app.Find(`id:settings-update-check >> text:"canary-20270101.000000-aaaaaaa · 23.0 MB"`)

	app.Press("id:settings-update-channel")
	app.Settle()
	app.Press(`role:menuitemradio >> text:"Beta"`)
	app.Settle()
	if a.update.offer.GetUntracked() != nil {
		t.Fatal("stale offer survived channel switch")
	}
	app.Find(`id:settings-update-check >> text:"Check for Updates"`)
}
