// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"crychic/internal/matrix/rtcwire"
	"encoding/json/jsontext"
	"encoding/json/v2"

	"testing"
	"time"

	"crychic/internal/hicli/database"
	"crychic/internal/state"

	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/event"
)

func TestSlotOpenFor(t *testing.T) {
	t.Parallel()
	open := rtcwire.Slot{Status: rtcwire.SlotOpen, Application: &rtcwire.Application{Type: rtcwire.ApplicationCall}}
	enc := open
	enc.Encryption = &rtcwire.SlotEncryption{Type: "org.matrix.msc4143.per_member"}
	if !open.OpenFor(rtcwire.ApplicationCall, false) || open.OpenFor(rtcwire.ApplicationCall, true) {
		t.Error("unencrypted slot")
	}
	if !enc.OpenFor(rtcwire.ApplicationCall, true) || enc.OpenFor(rtcwire.ApplicationCall, false) {
		t.Error("encrypted slot")
	}
	if (rtcwire.Slot{Status: rtcwire.SlotClosed, Application: open.Application}).OpenFor(rtcwire.ApplicationCall, false) {
		t.Error("closed slot")
	}
}

func TestRTCEventsHiddenFromTimeline(t *testing.T) {
	t.Parallel()
	for _, typ := range []string{rtcwire.Stable.Member, rtcwire.Unstable.Member, rtcwire.DeclineType, rtcwire.InviteType} {
		if !isHiddenTimelineEvent(&database.Event{}, typ, []byte(`{}`)) {
			t.Errorf("%s shown", typ)
		}
	}
	sticky := &database.Event{StickyDuration: jsontime.MS(time.Hour)}
	if !isHiddenTimelineEvent(sticky, "m.room.encrypted", []byte(`{}`)) {
		t.Error("undecryptable sticky event shown")
	}
	if isHiddenTimelineEvent(&database.Event{}, "m.room.encrypted", []byte(`{}`)) {
		t.Error("undecryptable message hidden")
	}
}

func TestSlotStatusEvents(t *testing.T) {
	t.Parallel()
	s := &Service{roomState: testRoomState(nil)}
	key := rtcwire.ElementSlot
	for raw, want := range map[string]state.StatusKind{
		`{"status":"open","application":{"type":"m.call"}}`:   state.StatusCallsEnabled,
		`{"status":"closed","application":{"type":"m.call"}}`: state.StatusCallsDisabled,
	} {
		m := s.convertStateEvent(&database.Event{Type: rtcwire.Stable.Slot, StateKey: &key, Content: jsontext.Value(raw), Sender: "@a:x"})
		if m == nil || m.StatusKind != want {
			t.Errorf("%s: %+v", raw, m)
		}
	}
	other := "m.call#line1"
	if s.convertStateEvent(&database.Event{Type: rtcwire.Stable.Slot, StateKey: &other, Content: jsontext.Value(`{"status":"open"}`)}) != nil {
		t.Error("other slot shown")
	}
}

func TestCallInviteStatusLine(t *testing.T) {
	t.Parallel()
	s := &Service{roomState: testRoomState(nil), store: state.NewStore()}
	raw, _ := json.Marshal(rtcwire.Invite{SlotID: rtcwire.ElementSlot, SenderTS: 1, Lifetime: 90_000, Mentions: &event.Mentions{Room: true}, StickyKey: rtcwire.ElementSlot})
	m := s.convertEvent(&database.Event{ID: "$i", Type: rtcwire.InviteType, Content: raw, Sender: "@a:x"})
	if m == nil || !m.IsStatus || m.StatusKind != state.StatusCallStarted {
		t.Fatalf("invite: %+v", m)
	}
	if s.convertEvent(&database.Event{ID: "$w", Type: rtcwire.InviteType, Content: jsontext.Value(`{"sticky_key":"m.call#room"}`), Sender: "@a:x"}) != nil {
		t.Fatal("withdrawal shown")
	}
}
