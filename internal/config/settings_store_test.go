// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/liustack/sqlite"
	"go.mau.fi/util/dbutil"

	"crychic/internal/dbguard"
)

func openTestDB(t *testing.T, dir string) *SettingsDB {
	t.Helper()
	db, err := OpenSettingsDB(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// reopenPrefs reads the device settings db holds, as at the next launch.
func reopenPrefs(t *testing.T, db *SettingsDB) Preferences {
	t.Helper()
	s, err := OpenPrefsStore(context.Background(), db, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return s.Get()
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestOpenPrefsStoreMovesPreferencesJSONOnce(t *testing.T) {
	ctx := context.Background()
	configDir, dataDir := t.TempDir(), t.TempDir()
	legacy := DefaultPreferences()
	legacy.Language = "de"
	legacy.ChatTextScale = 120
	legacy.Accent = "#1E66F5"
	legacy.MediaCacheMB = 100 // out of range: the legacy reader brings it back to the default
	legacy.PresenceMode = PresenceAway
	if err := writeLegacyPrefs(configDir, legacy); err != nil {
		t.Fatal(err)
	}
	db := openTestDB(t, dataDir)
	var warnings []error
	s, err := OpenPrefsStore(ctx, db, configDir, func(err error) { warnings = append(warnings, err) })
	if err != nil {
		t.Fatal(err)
	}
	got := s.Get()
	if got.Language != "de" || got.ChatTextScale != 120 || got.Accent != "#1e66f5" || got.MediaCacheMB != 1024 {
		t.Fatalf("moved preferences = %+v", got)
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings: %v", warnings)
	}
	rows, _ := db.Rows(ctx, GlobalScope)
	if len(rows) != 3 {
		t.Fatalf("rows = %v, want language, text scale and accent", rows)
	}
	legacy.Language = "fr"
	if err := writeLegacyPrefs(configDir, legacy); err != nil {
		t.Fatal(err)
	}
	s, err = OpenPrefsStore(ctx, db, configDir, nil)
	if err != nil || s.Get().Language != "de" {
		t.Fatalf("preferences.json is read only the first time: %q, %v", s.Get().Language, err)
	}
}

func TestOpenPrefsStoreSkipsRowsThatNoLongerFit(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t, t.TempDir())
	if err := db.Import(ctx, GlobalScope, map[string]jsontext.Value{
		"chat.text_scale":     jsontext.Value(`101`),
		"appearance.language": jsontext.Value(`"ja"`),
		"some.future.setting": jsontext.Value(`true`),
	}, nil); err != nil {
		t.Fatal(err)
	}
	var warnings []error
	s, err := OpenPrefsStore(ctx, db, t.TempDir(), func(err error) { warnings = append(warnings, err) })
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Get(); got.ChatTextScale != DefaultChatTextScale || got.Language != "ja" {
		t.Fatalf("got %+v", got)
	}
	var se *SettingError
	if len(warnings) != 1 || !errors.As(warnings[0], &se) || se.Key != "chat.text_scale" {
		t.Fatalf("warnings = %v", warnings)
	}
	s.Save(func(p *Preferences) { p.Language = "ko" })
	s.Flush()
	rows, _ := db.Rows(ctx, GlobalScope)
	if string(rows["some.future.setting"]) != `true` {
		t.Fatal("a setting this version does not know is kept for the version that wrote it")
	}
}

func TestPrefsStoreValues(t *testing.T) {
	db := openTestDB(t, t.TempDir())
	s := NewPrefsStore(db, DefaultPreferences())
	if src := s.Source("chat.send_key"); src != SourceDefault {
		t.Fatalf("source = %v", src)
	}
	s.Update(func(p *Preferences) { p.SendKey = SendKeyShiftEnter })
	if s.Get().SendKey != SendKeyShiftEnter || s.Source("chat.send_key") != SourceStored {
		t.Fatalf("send key = %q, source %v", s.Get().SendKey, s.Source("chat.send_key"))
	}
	if v, ok := s.Value("chat.send_key"); !ok || string(v) != `"shift_enter"` {
		t.Fatalf("value = %s", v)
	}
	s.Update(func(p *Preferences) { p.SendKey = SendKeyEnter })
	if s.Source("chat.send_key") != SourceDefault {
		t.Fatal("default still stored")
	}
}

func TestPrefsStoreOverrides(t *testing.T) {
	db := openTestDB(t, t.TempDir())
	s := NewPrefsStore(db, DefaultPreferences())
	s.Save(func(p *Preferences) { p.Accent = AccentRed; p.Language = "ja" })
	var seen []AccentChoice
	s.Subscribe(func(p Preferences) { seen = append(seen, p.Accent) })

	if !s.SetOverrides(map[string]jsontext.Value{
		"appearance.accent":  jsontext.Value(`"mauve"`),
		"chat.text_scale":    jsontext.Value(`999`),            // does not fit: ignored
		"state.window.width": jsontext.Value(`2000`),           // state: not overridable
		"network.proxy":      jsontext.Value(`{"mode":"off"}`), // fixed: not overridable
	}) {
		t.Fatal("override did not change the preferences")
	}
	got := s.Get()
	if got.Accent != AccentMauve || got.ChatTextScale != DefaultChatTextScale || got.WindowWidth != DefaultPreferences().WindowWidth || got.Proxy.Mode != ProxyModeSystem {
		t.Fatalf("got %+v", got)
	}
	if s.Source("appearance.accent") != SourceOverride || s.Source("chat.text_scale") != SourceDefault {
		t.Fatal("wrong sources")
	}
	s.Save(func(p *Preferences) { p.Accent = AccentGreen; p.Language = "ko" })
	s.Flush()
	if got := s.Get(); got.Accent != AccentMauve || got.Language != "ko" {
		t.Fatalf("an override must win over a change: %+v", got)
	}
	rows, _ := db.Rows(context.Background(), GlobalScope)
	if string(rows["appearance.accent"]) != `"red"` {
		t.Fatalf("the saved value under an override must stay: %s", rows["appearance.accent"])
	}
	if s.SetOverrides(map[string]jsontext.Value{"appearance.accent": jsontext.Value(`"mauve"`)}) {
		t.Fatal("the same overrides report a change")
	}
	if !s.SetOverrides(nil) || s.Get().Accent != AccentRed || s.Source("appearance.accent") != SourceStored {
		t.Fatalf("without the override the saved value returns: %q", s.Get().Accent)
	}
	if len(seen) == 0 || seen[len(seen)-1] != AccentRed {
		t.Fatalf("subscribers saw %v", seen)
	}
}

func mustReadLegacy(t *testing.T, dir string) Preferences {
	t.Helper()
	p, err := readLegacyPreferences(dir)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
func mustReadLegacyAccount(t *testing.T, dir string) AccountPreferences {
	t.Helper()
	p, err := LegacyAccountSource(dir, "", false)()
	if err != nil {
		t.Fatal(err)
	}
	return p
}
func TestLegacyImportRetriesAfterRepair(t *testing.T) {
	db := openTestDB(t, t.TempDir())
	dir := t.TempDir()
	ctx := t.Context()
	write := func(raw string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, prefsFile), []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("{")
	legacy := LegacyAccountSource(dir, "", false)
	if _, err := OpenPrefsStore(ctx, db, dir, nil); err == nil {
		t.Fatal("accepted malformed device preferences")
	}
	if _, err := OpenAccountPrefsStore(ctx, db, "acc", legacy, nil); err == nil {
		t.Fatal("accepted malformed account preferences")
	}
	write(`{"language":"de","presence_mode":"away"}`)
	d, err := OpenPrefsStore(ctx, db, dir, nil)
	if err != nil || d.Get().Language != "de" {
		t.Fatalf("device import failed: %v", err)
	}
	a, err := OpenAccountPrefsStore(ctx, db, "acc", legacy, nil)
	if err != nil || a.Get().PresenceMode != PresenceAway {
		t.Fatalf("account import failed: %v", err)
	}
}
func TestUpdateRejectsInvalidField(t *testing.T) {
	s := NewPrefsStore(nil, DefaultPreferences())
	var reported error
	var seenLang string
	s.SetErrorHandler(func(err error) {
		reported = err
		seenLang = s.Get().Language
	})
	s.Update(func(p *Preferences) { p.ChatTextScale = -1; p.Language = "de" })
	got := s.Get()
	if got.ChatTextScale != DefaultChatTextScale || got.Language != "de" {
		t.Fatalf("scale=%d language=%s", got.ChatTextScale, got.Language)
	}
	var se *SettingError
	if !errors.As(reported, &se) || se.Key != "chat.text_scale" || seenLang != "de" {
		t.Fatalf("reported=%v seenLang=%q", reported, seenLang)
	}
}

func TestFlushAfterConcurrentSettingsChanges(t *testing.T) {
	db := openTestDB(t, t.TempDir())
	s := NewPrefsStore(db, DefaultPreferences())
	var writers sync.WaitGroup
	for i := range 16 {
		writers.Go(func() { s.Save(func(p *Preferences) { p.WindowWidth = 1000 + i }) })
	}
	writers.Wait()
	s.Update(func(p *Preferences) { p.Language = "de" })
	s.Flush()
	got := reopenPrefs(t, db)
	if got.WindowWidth != s.Get().WindowWidth || got.Language != "de" {
		t.Fatalf("reloaded width %d language %q", got.WindowWidth, got.Language)
	}
}

func TestSettingsDBUpgradeV1ToV2(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dsn := "file:" + filepath.Join(dir, settingsDBFile) + "?_pragma=journal_mode(WAL)"
	raw, err := sqlite.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	v1, err := dbutil.NewWithDB(raw, "sqlite3")
	if err != nil {
		_ = raw.Close()
		t.Fatal(err)
	}
	v1.UpgradeTable = dbutil.BuildUpgradeTable().With(settingsUpgradeV1).Finish()
	if err := v1.Upgrade(ctx); err != nil {
		_ = v1.Close()
		t.Fatal(err)
	}
	for _, r := range []struct{ scope, key, val string }{
		{GlobalScope, "appearance.language", `"de"`},
		{GlobalScope, "state.call_peers", `{"@alice:example.org":{"volume":0.5,"muted":true}}`},
		{"acc1", "notifications.rooms", `{"!r1:example.org":"off","!r2:example.org":"mentions"}`},
		{"acc1", "translation.rooms", `{"!r1:example.org":{"auto_translate":true}}`},
		{"acc1", "state.sidebar.sections", `{"!s1:example.org":{"rooms_collapsed":true}}`},
		{"acc2", "notifications.rooms", `not-json`},
	} {
		if _, err := v1.Exec(ctx, `INSERT INTO setting (scope, key, value) VALUES ($1, $2, $3)`, r.scope, r.key, r.val); err != nil {
			_ = v1.Close()
			t.Fatal(err)
		}
	}
	if err := v1.Close(); err != nil {
		t.Fatal(err)
	}

	db := openTestDB(t, dir)
	globalRows, err := db.Rows(ctx, GlobalScope)
	if err != nil || string(globalRows["appearance.language"]) != `"de"` || globalRows["state.call_peers"] != nil {
		t.Fatalf("globalRows = %v, err = %v", globalRows, err)
	}
	globalEntries, err := db.Entries(ctx, GlobalScope)
	if err != nil || string(globalEntries["state.call_peers"]["@alice:example.org"]) != `{"volume":0.5,"muted":true}` {
		t.Fatalf("globalEntries = %v, err = %v", globalEntries, err)
	}
	accRows, err := db.Rows(ctx, "acc1")
	if err != nil || len(accRows) != 0 {
		t.Fatalf("acc1 rows should be moved: %v, %v", accRows, err)
	}
	accEntries, err := db.Entries(ctx, "acc1")
	if err != nil ||
		string(accEntries["notifications.rooms"]["!r1:example.org"]) != `"off"` ||
		string(accEntries["notifications.rooms"]["!r2:example.org"]) != `"mentions"` ||
		string(accEntries["translation.rooms"]["!r1:example.org"]) != `{"auto_translate":true}` ||
		string(accEntries["state.sidebar.sections"]["!s1:example.org"]) != `{"rooms_collapsed":true}` {
		t.Fatalf("acc1 entries = %v, err = %v", accEntries, err)
	}
	badRows, err := db.Rows(ctx, "acc2")
	if err != nil || string(badRows["notifications.rooms"]) != "not-json" {
		t.Fatalf("invalid row should be left untouched: %v, %v", badRows, err)
	}
	if err := db.DeleteOtherAccounts(ctx, []string{"acc2"}); err != nil {
		t.Fatal(err)
	}
	if left, _ := db.Entries(ctx, "acc1"); len(left) != 0 {
		t.Fatalf("DeleteOtherAccounts left setting_entry rows: %v", left)
	}
}

func TestEntrySettingsPersistenceAndSubscriptions(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t, t.TempDir())
	ps := NewPrefsStore(db, DefaultPreferences())
	var seenKeys []string
	stop := ps.SubscribeEntry(func(key string) { seenKeys = append(seenKeys, key) })
	if !ps.SetCallPeer("@bob:example.org", PeerAudio{Volume: 0.5, Muted: true}) {
		t.Fatal("expected change")
	}
	if ps.SetCallPeer("@bob:example.org", PeerAudio{Volume: 0.5, Muted: true}) {
		t.Fatal("unchanged value reported change")
	}
	stop()
	ps.Flush()
	if len(seenKeys) != 1 || seenKeys[0] != SettingCallPeers {
		t.Fatalf("seenKeys = %v", seenKeys)
	}
	reloaded, err := OpenPrefsStore(ctx, db, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.CallPeer("@bob:example.org"); got != (PeerAudio{Volume: 0.5, Muted: true}) {
		t.Fatalf("reloaded CallPeer = %+v", got)
	}
	if !reloaded.SetCallPeer("@bob:example.org", DefaultPeerAudio) {
		t.Fatal("expected delete")
	}
	reloaded.Flush()
	if entries, _ := db.Entries(ctx, GlobalScope); len(entries[SettingCallPeers]) != 0 {
		t.Fatalf("default peer stayed stored: %v", entries)
	}
}

func TestVideoPreferences(t *testing.T) {
	db := openTestDB(t, t.TempDir())
	store, err := OpenPrefsStore(t.Context(), db, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := CallPrefs{CameraDevice: "usb", CameraHeight: 360, CameraFPS: 30, ScreenHeight: 0, ScreenFPS: 60, ScreenAudio: true}
	store.Save(func(p *Preferences) { p.Calls = want })
	store.Flush()
	if got := reopenPrefs(t, db).Calls; got != want {
		t.Fatalf("reloaded: %+v", got)
	}
	store.Save(func(p *Preferences) { p.Calls.CameraFPS = 0; p.Calls.ScreenHeight = 600 })
	if got := store.Get().Calls; got != want {
		t.Fatalf("invalid settings replaced valid values: %+v", got)
	}
}

func TestSettingsUpgradesStrictCompat(t *testing.T) {
	dbguard.AssertStrictCompat(t, settingsUpgrades)
}

func TestOpenSettingsDBRejectsNewerVersion(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, settingsDBFile)
	raw, err := sqlite.Open("file:" + filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.ExecContext(t.Context(), "CREATE TABLE version (version INTEGER, compat INTEGER); INSERT INTO version VALUES (99, 1);"); err != nil {
		_ = raw.Close()
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenSettingsDB(dir); !errors.Is(err, dbguard.ErrDatabaseDowngrade) {
		t.Fatalf("OpenSettingsDB future = %v, want ErrDatabaseDowngrade", err)
	}
}

func TestDeviceDatabaseEncryption(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	db := openTestDB(t, dir)
	if enabled, err := db.DatabaseEncryptionEnabled(ctx); err != nil || enabled {
		t.Fatal(enabled, err)
	}
	for _, mode := range []string{"enable", "disable", "encrypted"} {
		if err := db.SetDatabaseMode(ctx, "removed", mode); err != nil {
			t.Fatal(err)
		}
		want := mode
		if mode == "encrypted" {
			want = ""
		}
		if got, err := db.PendingDatabaseMigration(ctx); err != nil || got != want {
			t.Fatal(got, err)
		}
	}
	for _, enabled := range []bool{true, false} {
		if err := db.SetDatabaseEncryptionEnabled(ctx, enabled); err != nil {
			t.Fatal(err)
		}
		if err := db.DeleteOtherAccounts(ctx, nil); err != nil {
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		db = openTestDB(t, dir)
		if got, err := db.DatabaseEncryptionEnabled(ctx); err != nil || got != enabled {
			t.Fatal(got, err)
		}
		if mode, err := db.DatabaseMode(ctx, "removed"); err != nil || mode != "plain" {
			t.Fatal(mode, err)
		}
	}
}
