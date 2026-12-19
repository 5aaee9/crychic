// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseOverrides(t *testing.T) {
	o, skipped, err := ParseOverrides([]byte(`{
		"$schema": "ignored",
		"appearance": {"style": "dark", "accent": "mauve"},
		"chat.text_scale": 110,
		"privacy": {"private_read_receipts": true},
		"accounts": {
            "background_unread_badge": false,
			"@me:example.org": {"privacy.private_read_receipts": false, "presence": {"mode": "away"}},
			"@you:example.org": {"chat": {"text_scale": 120}},
			"me": {}
		},
		"state": {"window": {"width": 900}},
		"network": {"proxy": {"mode": "off"}},
		"chat": {"text_scale_typo": 1, "image_scale": 101},
		"nope": true
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if string(o.Device["appearance.style"]) != `"dark"` || string(o.Device["appearance.accent"]) != `"mauve"` || string(o.Device["chat.text_scale"]) != `110` || string(o.Device["accounts.background_unread_badge"]) != "false" || len(o.Device) != 4 {
		t.Fatalf("device = %v", o.Device)
	}
	if string(o.AllAccounts["privacy.private_read_receipts"]) != `true` || len(o.AllAccounts) != 1 {
		t.Fatalf("all accounts = %v", o.AllAccounts)
	}
	me := o.Account("@me:example.org")
	if string(me["privacy.private_read_receipts"]) != `false` || string(me["presence.mode"]) != `"away"` {
		t.Fatalf("@me = %v", me)
	}
	if other := o.Account("@other:example.org"); string(other["privacy.private_read_receipts"]) != `true` || len(other) != 1 {
		t.Fatalf("@other = %v", other)
	}
	if _, ok := o.Accounts["@you:example.org"]; ok {
		t.Fatal("a device setting under an account applied")
	}
	var text []string
	for _, err := range skipped {
		text = append(text, err.Error())
	}
	joined := strings.Join(text, "\n")
	for _, want := range []string{"state.window.width", "network.proxy", "chat.text_scale_typo", "chat.image_scale", "nope", `"me"`, "device setting"} {
		if !strings.Contains(joined, want) {
			t.Errorf("skipped does not mention %s:\n%s", want, joined)
		}
	}
	if len(skipped) != 7 {
		t.Errorf("skipped %d entries, want 7:\n%s", len(skipped), joined)
	}
	if _, _, err := ParseOverrides([]byte(`{"chat": `)); err == nil {
		t.Fatal("broken JSON parsed")
	}
}

func TestDuplicateOverridePaths(t *testing.T) {
	for _, raw := range []string{
		`{"chat.text_scale":110,"chat":{"text_scale":120}}`,
		`{"accounts":{"@me:example.org":{"presence.mode":"away","presence":{"mode":"online"}}}}`,
	} {
		if _, _, err := ParseOverrides([]byte(raw)); err == nil || !strings.Contains(err.Error(), "duplicate setting") {
			t.Fatalf("%s: %v", raw, err)
		}
	}
}

func TestOverridesReadFailure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, OverridesFile)
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	w := NewOverridesWatcher(dir)
	if w.Status().Err == nil || w.Current().Len() != 0 {
		t.Fatalf("empty file at startup: %+v", w.Status())
	}
	if err := os.WriteFile(path, []byte(`{"privacy.private_read_receipts":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	w.Reload()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if !w.Reload() || w.Status().Err == nil || w.Current().Len() != 1 {
		t.Fatalf("read error: %+v", w.Status())
	}
	if w.Reload() {
		t.Fatal("unchanged error reported twice")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if !w.Reload() || w.Status().Err != nil || w.Current().Len() != 0 {
		t.Fatalf("removal after read error: %+v", w.Status())
	}
}

func TestOverridesWatcher(t *testing.T) {
	dir := t.TempDir()
	w := NewOverridesWatcher(dir)
	if st := w.Status(); st.Found || st.Err != nil || st.Applied != 0 || st.Path != filepath.Join(dir, OverridesFile) {
		t.Fatalf("status without a file = %+v", st)
	}
	var seen []int
	w.Subscribe(func(o Overrides) { seen = append(seen, o.Len()) })
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, OverridesFile), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"chat": {"text_scale": 110}, "fonts.chat": "Inter"}`)
	if !w.Reload() || w.Status().Applied != 2 || !w.Status().Found {
		t.Fatalf("status = %+v", w.Status())
	}
	if w.Reload() {
		t.Fatal("reading the same content again reported a change")
	}
	write(`{"chat": {"text_scale": 110}`)
	if !w.Reload() || w.Status().Err == nil || w.Status().Applied != 2 || string(w.Current().Device["chat.text_scale"]) != "110" {
		t.Fatalf("broken file replaced valid settings: %+v", w.Status())
	}
	if err := os.Remove(filepath.Join(dir, OverridesFile)); err != nil {
		t.Fatal(err)
	}
	if !w.Reload() || w.Status().Found {
		t.Fatal("a removed file")
	}
	if len(seen) != 4 || seen[0] != 0 || seen[1] != 2 || seen[2] != 2 || seen[3] != 0 {
		t.Fatalf("subscriber saw %v", seen)
	}
}

func TestOverridesApplyToStores(t *testing.T) {
	db := openTestDB(t, t.TempDir())
	device := NewPrefsStore(db, DefaultPreferences())
	account := NewAccountPrefsStore(db, "acc", DefaultAccountPreferences())
	o, _, err := ParseOverrides([]byte(`{"appearance.style": "light", "presence.mode": "offline"}`))
	if err != nil {
		t.Fatal(err)
	}
	device.SetOverrides(o.Device)
	account.SetOverrides(o.Account("@me:example.org"))
	if device.Get().Appearance != AppearanceLight || account.Get().PresenceMode != PresenceOffline {
		t.Fatalf("device %q, account %q", device.Get().Appearance, account.Get().PresenceMode)
	}
	account.Update(func(p *AccountPreferences) { p.PresenceMode = PresenceOnline })
	if account.Get().PresenceMode != PresenceOffline {
		t.Fatal("changed overridden presence")
	}
}
