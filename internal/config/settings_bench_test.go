// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"fmt"
	"testing"
)

func BenchmarkSettingsUpdate(b *testing.B) {
	b.Run("device", func(b *testing.B) {
		s := NewPrefsStore(nil, DefaultPreferences())
		for b.Loop() {
			s.Update(func(p *Preferences) { p.DeveloperMode = !p.DeveloperMode })
		}
	})
	for _, rooms := range []int{0, 1000} {
		b.Run(fmt.Sprintf("account/%d-rooms", rooms), func(b *testing.B) {
			p := DefaultAccountPreferences()
			p.Notifications.Rooms = make(map[string]RoomNotifyOverride, rooms)
			for i := range rooms {
				p.Notifications.Rooms[fmt.Sprintf("!%d:example.org", i)] = RoomNotifyOff
			}
			s := NewAccountPrefsStore(nil, "a", p)
			for b.Loop() {
				s.Update(func(p *AccountPreferences) { p.PrivateReadReceipts = !p.PrivateReadReceipts })
			}
		})
	}
}
