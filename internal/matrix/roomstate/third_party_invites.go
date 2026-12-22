// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package roomstate

import (
	"crychic/internal/hicli/database"
	"strings"
	"time"

	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/id"
)

// ThirdPartyInvite is an active m.room.third_party_invite waiting to be claimed.
type ThirdPartyInvite struct {
	Token       string
	DisplayName string
	Sender      id.UserID
	SenderName  string
	Timestamp   time.Time
}

func ThirdPartyInviteContent(raw []byte) (displayName string, active bool) {
	displayName = strings.TrimSpace(gjson.GetBytes(raw, "display_name").Str)
	publicKey := strings.TrimSpace(gjson.GetBytes(raw, "public_key").Str)
	publicKeys := gjson.GetBytes(raw, "public_keys")
	return displayName, displayName != "" || publicKey != "" || (publicKeys.IsArray() && len(publicKeys.Array()) > 0)
}

func isActiveThirdPartyInvite(ev *database.Event) (displayName string, active bool) {
	if ev == nil || ev.StateKey == nil || *ev.StateKey == "" || ev.RedactedBy != "" {
		return "", false
	}
	return ThirdPartyInviteContent(ev.Content)
}

func exchangedThirdPartyToken(ev *database.Event) string {
	return gjson.GetBytes(ev.Content, "third_party_invite.signed.token").Str
}

func pendingThirdPartyInvite(ev *database.Event, name string) ThirdPartyInvite {
	return ThirdPartyInvite{Token: *ev.StateKey, DisplayName: name, Sender: ev.Sender, Timestamp: ev.Timestamp.Time}
}
