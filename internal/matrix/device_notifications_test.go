// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json/jsontext"
	"slices"
	"testing"

	"crychic/internal/hicli"
	"crychic/internal/hicli/database"
	"maunium.net/go/mautrix/event"

	"crychic/internal/config"
	"crychic/internal/msc"
)

func TestParseLocalNotificationSettings(t *testing.T) {
	tests := []struct {
		content      string
		silenced, ok bool
	}{
		{`{"is_silenced":true}`, true, true},
		{`{"is_silenced":false}`, false, true},
		{`{}`, false, true},
		{``, false, false},
		{`not json`, false, false},
	}
	for _, tt := range tests {
		silenced, ok := parseLocalNotificationSettings(&database.AccountData{Content: jsontext.Value(tt.content)})
		if silenced != tt.silenced || ok != tt.ok {
			t.Errorf("parse(%q) = %v, %v; want %v, %v", tt.content, silenced, ok, tt.silenced, tt.ok)
		}
	}
}

func TestLocalNotificationSettingsTypes(t *testing.T) {
	want := []string{"m.local_notification_settings.ABCDEF", "org.matrix.msc3890.local_notification_settings.ABCDEF"}
	for _, forms := range [][]string{msc.LocalNotificationSettings.Reads(), msc.LocalNotificationSettings.Writes()} {
		types := localNotificationSettingsTypes(forms, "ABCDEF")
		got := make([]string, len(types))
		for i, typ := range types {
			got[i] = typ.Type
		}
		if !slices.Equal(got, want) {
			t.Errorf("types = %q, want %q", got, want)
		}
	}
}

func TestDispatchDeviceNotificationSettingsUpdatesPrefsStore(t *testing.T) {
	ps := config.NewAccountPrefsStore("", config.DefaultAccountPreferences())
	svc := &Service{
		prefs: ps,
		client: &hicli.HiClient{
			Account: &database.Account{UserID: "@alice:example.org", DeviceID: "DEV1"},
		},
	}
	evtType := event.Type{Type: msc.LocalNotificationSettings.Stable + "DEV1", Class: event.AccountDataEventType}
	svc.dispatchDeviceNotificationSettings(map[event.Type]*database.AccountData{
		evtType: {Content: jsontext.Value(`{"is_silenced":true}`)},
	})
	if ps.Get().Notifications.Enabled {
		t.Fatal("expected Notifications.Enabled = false after silenced account data")
	}
	svc.dispatchDeviceNotificationSettings(map[event.Type]*database.AccountData{
		evtType: {Content: jsontext.Value(`{"is_silenced":false}`)},
	})
	if !ps.Get().Notifications.Enabled {
		t.Fatal("expected Notifications.Enabled = true after unsilenced account data")
	}
}
