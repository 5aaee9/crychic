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
	for _, r := range []struct {
		Type  msc.Name
		Class event.TypeClass
	}{
		{Type: msc.RTCMember, Class: event.MessageEventType},
		{Type: msc.RTCInvite, Class: event.MessageEventType},
		{Type: msc.RTCDecline, Class: event.MessageEventType},
		{Type: msc.RTCSlot, Class: event.StateEventType},
		{Type: msc.RTCEncryptionKey, Class: event.ToDeviceEventType},
	} {
		for _, form := range r.Type.Reads() {
			event.TypeMap[event.Type{Type: form, Class: r.Class}] = raw
		}
	}
}
