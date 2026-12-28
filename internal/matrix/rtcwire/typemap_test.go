// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtcwire

import (
	"encoding/json/jsontext"
	"reflect"
	"testing"

	"maunium.net/go/mautrix/event"
)

// mautrix has its own types for the stable forms; decryption must still
// hand over content its types reject.
func TestTypeMapKeepsRawContent(t *testing.T) {
	raw := reflect.TypeFor[jsontext.Value]()
	for _, typ := range []event.Type{
		{Type: "m.rtc.member", Class: event.MessageEventType},
		{Type: "org.matrix.msc4143.rtc.member", Class: event.MessageEventType},
		{Type: "org.matrix.msc4075.rtc.notification", Class: event.MessageEventType},
		{Type: "org.matrix.msc4310.rtc.decline", Class: event.MessageEventType},
		{Type: "m.rtc.slot", Class: event.StateEventType},
		{Type: "org.matrix.msc4143.rtc.slot", Class: event.StateEventType},
		{Type: "m.rtc.encryption_key", Class: event.ToDeviceEventType},
		{Type: "io.element.call.encryption_keys", Class: event.ToDeviceEventType},
	} {
		if got := event.TypeMap[typ]; got != raw {
			t.Errorf("TypeMap[%s] = %v, want raw JSON", typ.Type, got)
		}
	}
	content := event.Content{VeryRaw: []byte(`{"room_id":"!r:x","media_key":{"index":"0","key":"k"}}`)}
	if err := content.ParseRaw(event.Type{Type: "m.rtc.encryption_key", Class: event.ToDeviceEventType}); err != nil {
		t.Fatalf("ParseRaw of a key mautrix's type rejects: %v", err)
	}
}
