// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"encoding/json/jsontext"
	"testing"

	"maunium.net/go/mautrix/event"

	"crychic/internal/hicli/database"
)

func TestPollStartPreviewAndUnread(t *testing.T) {
	for _, ev := range []*database.Event{
		{Type: "m.poll.start", Content: jsontext.Value(`{"m.poll":{"question":{"m.text":[{"body":"Lunch?"}]}}}`)},
		{Type: "m.room.encrypted", DecryptedType: "org.matrix.msc3381.poll.start", Decrypted: jsontext.Value(`{"org.matrix.msc3381.poll.start":{"question":{"org.matrix.msc1767.text":"Lunch?"}}}`)},
	} {
		t.Run(ev.GetType().Type, func(t *testing.T) {
			if !ev.CanUseForPreview() || ev.GetNonPushUnreadType() != database.UnreadTypeNormal {
				t.Error("poll missing from previews or unread counts")
			}
			local, _ := (&HiClient{}).calculateLocalContent(t.Context(), ev, ev.AsRawMautrix())
			if local == nil || local.PreviewText != "Poll: Lunch?" {
				t.Errorf("unexpected poll preview: %+v", local)
			}
			ev.RelationType = event.RelReplace
			if ev.CanUseForPreview() || ev.GetNonPushUnreadType() != database.UnreadTypeNone {
				t.Error("poll edit counted as a new poll")
			}
		})
	}
}
