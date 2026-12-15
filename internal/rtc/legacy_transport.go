// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"crypto/sha256"
	"encoding/base64"

	"maunium.net/go/mautrix/id"
)

// legacyParticipantIdentity is the literal /sfu/get subject, not a member hash.
func legacyParticipantIdentity(user id.UserID, device id.DeviceID) string {
	return string(user) + ":" + string(device)
}

// legacyHashParticipantIdentity is the standalone lk-jwt-service /get_token
// subject: unpadded standard base64 of SHA-256("user|device|member").
func legacyHashParticipantIdentity(user id.UserID, device id.DeviceID, member string) string {
	sum := sha256.Sum256([]byte(string(user) + "|" + string(device) + "|" + member))
	return base64.RawStdEncoding.EncodeToString(sum[:])
}

func (k *call) memberIdentities(user id.UserID, device id.DeviceID, member string) []string {
	if !k.session.UsesRoomState() {
		return []string{participantIdentity(user, member)}
	}
	// Room-state participants may authenticate via /sfu/get (literal user:device),
	// MSC4195 CS API get_token (SHA256([user, member])), or standalone /get_token
	// (SHA256("user|device|member")).
	ids := []string{
		legacyParticipantIdentity(user, device),
		participantIdentity(user, member),
	}
	if device != "" {
		ids = append(ids, legacyHashParticipantIdentity(user, device, member))
	}
	return ids
}
