// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"testing"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/matrix/roomstate"
	"crychic/internal/state"
)

func TestVerificationRequestIsStatus(t *testing.T) {
	t.Parallel()
	s := &Service{roomState: testRoomState(map[id.RoomID]map[id.UserID]roomstate.Member{
		paginateRoom: {
			"@alice:example.org": {DisplayName: "Alice", Membership: "join"},
			"@bob:example.org":   {DisplayName: "Bob", Membership: "join"},
		},
	})}
	msg := s.convertEvent(&database.Event{
		ID: "$request", RoomID: paginateRoom, Sender: "@alice:example.org", Type: event.EventMessage.Type,
		Content: []byte(`{"msgtype":"m.key.verification.request","body":"Your client does not support verification","to":"@bob:example.org","from_device":"ALICE","methods":["m.sas.v1"]}`),
	})
	if msg == nil || !msg.IsStatus || msg.StatusKind != state.StatusVerificationRequest || msg.StatusTarget != "@bob:example.org" || msg.StatusTargetName != "Bob" {
		t.Fatalf("converted request = %+v", msg)
	}
	if msg.Body != "" {
		t.Fatalf("body = %q, want the fallback for other clients hidden", msg.Body)
	}
	if p := BuildMessagePreview(msg, "@bob:example.org", true); p.Kind != state.PreviewStatus || !p.HasContent() {
		t.Fatalf("preview = %+v, want the status", p)
	}
}
