// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"time"

	"crychic/internal/hicli"
	"crychic/internal/hicli/database"
	"crychic/internal/matrix/mxerr"
	"github.com/rs/zerolog"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/msc"
)

// MSC3890 lets other clients, such as Element's session manager, see and
// switch whether a device shows notifications, through global account data
// named after the device.
// compat(element)

type localNotificationSettings struct {
	IsSilenced bool `json:"is_silenced"`
}

// localNotificationSettingsTypes names deviceID's account data in each of
// forms, which are forms of msc.LocalNotificationSettings.
func localNotificationSettingsTypes(forms []string, deviceID id.DeviceID) []event.Type {
	types := make([]event.Type, len(forms))
	for i, prefix := range forms {
		types[i] = event.Type{Type: prefix + string(deviceID), Class: event.AccountDataEventType}
	}
	return types
}

func (s *Service) ownDevice() (id.UserID, id.DeviceID) {
	if s.client == nil || s.client.Account == nil {
		return "", ""
	}
	return s.client.Account.UserID, s.client.Account.DeviceID
}

// DeviceNotificationsSilenced reports whether the account data silences this
// device's notifications; known is false while the account has none for it.
func (s *Service) DeviceNotificationsSilenced(ctx context.Context) (silenced, known bool) {
	userID, deviceID := s.ownDevice()
	if deviceID == "" {
		return false, false
	}
	types := localNotificationSettingsTypes(msc.LocalNotificationSettings.Reads(), deviceID)
	return s.deviceNotificationSetting(ctx, userID, types, nil)
}

func (s *Service) deviceNotificationSetting(ctx context.Context, userID id.UserID, types []event.Type, delta map[event.Type]*database.AccountData) (bool, bool) {
	for _, typ := range types {
		ad, ok := delta[typ]
		if !ok {
			var err error
			ad, err = s.client.DB.AccountData.GetGlobal(ctx, userID, typ)
			if err != nil {
				s.log.Debug().Err(err).Msg("Failed to read device notification settings")
				return false, false
			}
		}
		if ad != nil {
			if silenced, ok := parseLocalNotificationSettings(ad); ok {
				return silenced, true
			}
		}
	}
	return false, false
}

// SetDeviceNotificationsSilenced writes whether this device's notifications
// are silenced to the account data other clients read. Failures are logged
// as well as returned.
func (s *Service) SetDeviceNotificationsSilenced(ctx context.Context, silenced bool) error {
	_, deviceID := s.ownDevice()
	if deviceID == "" || s.client.Client == nil {
		return mxerr.ErrClientUnavailable
	}
	content := localNotificationSettings{IsSilenced: silenced}
	for _, evtType := range localNotificationSettingsTypes(msc.LocalNotificationSettings.Writes(), deviceID) {
		if err := s.client.Client.SetAccountData(ctx, evtType.Type, content); err != nil {
			s.log.Warn().Err(err).Str("type", evtType.Type).Msg("Failed to write device notification settings")
			return err
		}
	}
	return nil
}

// dispatchDeviceNotificationSettings applies a change of this device's
// silencing in a sync's account data directly to the shared preferences store.
func (s *Service) dispatchDeviceNotificationSettings(accountData map[event.Type]*database.AccountData) {
	userID, deviceID := s.ownDevice()
	if s.prefs == nil || deviceID == "" || len(accountData) == 0 {
		return
	}
	types := localNotificationSettingsTypes(msc.LocalNotificationSettings.Reads(), deviceID)
	for _, typ := range types {
		if _, ok := accountData[typ]; !ok {
			continue
		}
		// A delta may contain only the fallback even when a stable setting exists.
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if silenced, known := s.deviceNotificationSetting(ctx, userID, types, accountData); known {
			s.prefs.SetNotificationsEnabled(!silenced)
		}
		return
	}
}

func parseLocalNotificationSettings(ad *database.AccountData) (silenced, ok bool) {
	var content localNotificationSettings
	if len(ad.Content) == 0 || json.Unmarshal(ad.Content, &content) != nil {
		return false, false
	}
	return content.IsSilenced, true
}

// deleteDeviceNotificationSettings removes this device's entries on logout,
// where the server supports MSC3391. Servers that delete them with the
// device make this a no-op, and a failure only leaves a stale entry.
func deleteDeviceNotificationSettings(ctx context.Context, cli *hicli.HiClient, log zerolog.Logger) {
	if cli.Account == nil || cli.Account.DeviceID == "" || cli.Client == nil ||
		cli.Client.HomeserverURL == nil || cli.Client.AccessToken == "" {
		return
	}
	userID, deviceID := cli.Account.UserID, cli.Account.DeviceID
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	for _, evtType := range localNotificationSettingsTypes(msc.LocalNotificationSettings.Reads(), deviceID) {
		u := cli.Client.BuildClientURL("unstable", msc.AccountDataDeletion.Unstable, "user", userID, "account_data", evtType.Type)
		if _, err := cli.Client.MakeRequest(ctx, http.MethodDelete, u, nil, nil); err != nil {
			log.Debug().Err(err).Str("type", evtType.Type).Msg("Could not delete device notification settings")
		}
	}
}
