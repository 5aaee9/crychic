// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json/jsontext"
	"net/http"
	"testing"

	"crychic/internal/hicli"
	"crychic/internal/hicli/database"
	"maunium.net/go/mautrix/event"

	"crychic/internal/config"
	"crychic/internal/msc"
)

func TestParseLocalNotificationSettings(t *testing.T) {
	t.Parallel()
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

func TestDeviceNotificationDeltaRespectsStoredStableSetting(t *testing.T) {
	t.Parallel()
	s := newHicliTestService(t, http.NotFoundHandler())
	s.client.Account.DeviceID = "DEV1"
	ps := config.NewAccountPrefsStore(nil, "", config.DefaultAccountPreferences())
	s.prefs = ps
	stable := event.Type{Type: "m.local_notification_settings.DEV1", Class: event.AccountDataEventType}
	legacy := event.Type{Type: "org.matrix.msc3890.local_notification_settings.DEV1", Class: event.AccountDataEventType}
	delta := map[event.Type]*database.AccountData{legacy: {Content: jsontext.Value(`{"is_silenced":true}`)}}
	s.dispatchDeviceNotificationSettings(delta)
	if ps.Get().Notifications.Enabled {
		t.Fatal("ignored legacy setting without a stable preference")
	}
	if _, err := s.client.DB.AccountData.Put(t.Context(), inviteSelf, stable, jsontext.Value(`{"is_silenced":false}`)); err != nil {
		t.Fatal(err)
	}
	s.dispatchDeviceNotificationSettings(delta)
	if !ps.Get().Notifications.Enabled {
		t.Fatal("legacy delta overrode explicit stable false")
	}
}

func TestDispatchDeviceNotificationSettingsUpdatesPrefsStore(t *testing.T) {
	t.Parallel()
	ps := config.NewAccountPrefsStore(nil, "", config.DefaultAccountPreferences())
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
