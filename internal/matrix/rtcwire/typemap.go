// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtcwire

import (
	"encoding/json/jsontext"
	"reflect"

	"maunium.net/go/mautrix/event"

	"crychic/internal/msc"
)

// Megolm decryption parses content through event.TypeMap and warns on every
// unknown type. These events are parsed from raw content by this package, so
// they register as raw JSON.
func init() {
	raw := reflect.TypeFor[jsontext.Value]()
	for _, name := range []msc.Name{msc.RTCMember, msc.RTCInvite, msc.RTCDecline} {
		for _, form := range name.Reads() {
			event.TypeMap[event.Type{Type: form, Class: event.MessageEventType}] = raw
		}
	}
}
