// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtcwire

import (
	"encoding/json/jsontext"
	"reflect"

	"maunium.net/go/mautrix/event"

	"crychic/internal/msc"
)

// Olm and Megolm decryption parse content through event.TypeMap: they warn
// on an unknown type, and Olm drops an event whose content does not fit the
// registered type. This package parses these events from raw content, with
// the matrix-js-sdk forms mautrix's types do not read, so every form
// registers as raw JSON, over mautrix's own types too.
func init() {
	raw := reflect.TypeFor[jsontext.Value]()
	for class, names := range map[event.TypeClass][]msc.Name{
		event.MessageEventType:  {msc.RTCMember, msc.RTCInvite, msc.RTCDecline},
		event.StateEventType:    {msc.RTCSlot},
		event.ToDeviceEventType: {msc.RTCEncryptionKey},
	} {
		for _, name := range names {
			for _, form := range name.Reads() {
				event.TypeMap[event.Type{Type: form, Class: class}] = raw
			}
		}
	}
}
