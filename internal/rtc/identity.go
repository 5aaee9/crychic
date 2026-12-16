// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package rtc runs the media side of MatrixRTC voice calls: the LiveKit
// connections, call audio and its encryption.
package rtc

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/v2"

	"maunium.net/go/mautrix/crypto/canonicaljson"
	"maunium.net/go/mautrix/id"
)

// participantIdentity is the LiveKit identity MSC4195 derives for a member.
func participantIdentity(sender id.UserID, memberID string) string {
	raw, _ := json.Marshal([]string{string(sender), memberID})
	sum := sha256.Sum256(canonicaljson.CanonicalJSONAssumeValid(raw))
	return base64.RawStdEncoding.EncodeToString(sum[:])
}
