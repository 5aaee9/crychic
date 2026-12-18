// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"testing"

	"maunium.net/go/mautrix/event"

	"crychic/internal/state"
)

func TestRoomBridge(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		in   event.BridgeInfoSection
		want state.RoomBridge
	}{
		{event.BridgeInfoSection{ID: "telegram", DisplayName: "Telegram", AvatarURL: "mxc://x/tg"}, state.RoomBridge{Network: "Telegram", AvatarMXC: "mxc://x/tg"}},
		{event.BridgeInfoSection{ID: "irc", DisplayName: " ", AvatarURL: "https://x/irc.png"}, state.RoomBridge{Network: "irc"}},
		{event.BridgeInfoSection{AvatarURL: "mxc://x/tg"}, state.RoomBridge{}},
	} {
		if got := roomBridge(tc.in); got != tc.want {
			t.Errorf("roomBridge(%+v) = %+v, want %+v", tc.in, got, tc.want)
		}
	}
}
