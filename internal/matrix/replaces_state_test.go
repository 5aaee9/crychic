// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"slices"
	"testing"

	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
	"go.mau.fi/util/ptr"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func replacesStateService(old ...*database.Event) *Service {
	s := &Service{roomState: testRoomState(nil), eventCache: newEventLRU(16)}
	for i, ev := range old {
		s.eventCache.Put(database.EventRowID(i+1), ev)
	}
	return s
}

func replacingEvent(evID id.EventID, typ, stateKey, sender, content, unsigned string) *database.Event {
	return &database.Event{
		ID: evID, RoomID: "!r:example.org", Sender: id.UserID(sender),
		Type: typ, StateKey: ptr.Ptr(stateKey),
		Content: []byte(content), Unsigned: []byte(unsigned),
	}
}

func TestMemberDiffFromReplacesState(t *testing.T) {
	t.Parallel()
	const alice = "@alice:example.org"
	s := replacesStateService(
		replacingEvent("$join", event.StateMember.Type, alice, alice, `{"membership":"join","displayname":"Alice"}`, `{}`),
		replacingEvent("$inv", event.StateMember.Type, "@bob:example.org", alice, `{"membership":"invite"}`, `{}`),
	)

	rename := s.convertEvent(replacingEvent("$ren", event.StateMember.Type, alice, alice,
		`{"membership":"join","displayname":"Alicia"}`, `{"replaces_state":"$join"}`))
	if rename == nil || rename.StatusKind != state.StatusDisplayNameChanged || rename.StatusPrevValue != "Alice" || rename.StatusValue != "Alicia" {
		t.Fatalf("rename = %+v", rename)
	}

	avatarOnly := s.convertEvent(replacingEvent("$av", event.StateMember.Type, alice, alice,
		`{"membership":"join","displayname":"Alice","avatar_url":"mxc://example.org/a"}`, `{"replaces_state":"$join"}`))
	if avatarOnly != nil {
		t.Fatalf("avatar-only update shown: %+v", avatarOnly)
	}

	rejected := s.convertEvent(replacingEvent("$rej", event.StateMember.Type, "@bob:example.org", "@bob:example.org",
		`{"membership":"leave"}`, `{"replaces_state":"$inv"}`))
	if rejected == nil || rejected.StatusKind != state.StatusMemberInviteRejected {
		t.Fatalf("rejected = %+v", rejected)
	}
}

func TestPrevContentWinsOverReplacesState(t *testing.T) {
	t.Parallel()
	const alice = "@alice:example.org"
	s := replacesStateService(
		replacingEvent("$join", event.StateMember.Type, alice, alice, `{"membership":"join","displayname":"Stale"}`, `{}`),
	)
	m := s.convertEvent(replacingEvent("$ren", event.StateMember.Type, alice, alice,
		`{"membership":"join","displayname":"Alicia"}`,
		`{"prev_content":{"membership":"join","displayname":"Alice"},"replaces_state":"$join"}`))
	if m == nil || m.StatusPrevValue != "Alice" {
		t.Fatalf("rename = %+v", m)
	}
}

func TestReplacesStateMustMatchSlot(t *testing.T) {
	t.Parallel()
	const alice = "@alice:example.org"
	s := replacesStateService(
		replacingEvent("$other", event.StateMember.Type, "@bob:example.org", alice, `{"membership":"join","displayname":"Bob"}`, `{}`),
		replacingEvent("$name", event.StateRoomName.Type, alice, alice, `{"membership":"join","displayname":"Bob"}`, `{}`),
	)
	for _, replaced := range []string{"$other", "$name", "$missing"} {
		m := s.convertEvent(replacingEvent("$ren", event.StateMember.Type, alice, alice,
			`{"membership":"join","displayname":"Alicia"}`, `{"replaces_state":"`+replaced+`"}`))
		if m == nil || m.StatusKind != state.StatusMemberJoined {
			t.Fatalf("replaces_state %s: got %+v, want a plain join", replaced, m)
		}
	}
}

func TestOtherStateDiffsFromReplacesState(t *testing.T) {
	t.Parallel()
	const alice = "@alice:example.org"
	s := replacesStateService(
		replacingEvent("$3pid", event.StateThirdPartyInvite.Type, "tok", alice, `{"display_name":"Bob"}`, `{}`),
		replacingEvent("$pack", stateImagePack.Type, "packkey", alice, `{"images":{"a":{"url":"mxc://x/a"}},"pack":{"display_name":"Cats"}}`, `{}`),
		replacingEvent("$acl", event.StateServerACL.Type, "", alice, `{"allow":["*"],"deny":["old.org"]}`, `{}`),
	)

	revoked := s.convertEvent(replacingEvent("$3pid2", event.StateThirdPartyInvite.Type, "tok", alice, `{}`, `{"replaces_state":"$3pid"}`))
	if revoked == nil || revoked.StatusKind != state.StatusThirdPartyInviteRevoked || revoked.StatusValue != "Bob" {
		t.Fatalf("revoked = %+v", revoked)
	}

	packGone := s.convertEvent(replacingEvent("$pack2", stateImagePack.Type, "packkey", alice, `{}`, `{"replaces_state":"$pack"}`))
	if packGone == nil || packGone.StatusKind != state.StatusImagePackRemoved || packGone.StatusValue != "Cats" {
		t.Fatalf("pack removed = %+v", packGone)
	}

	acl := s.convertEvent(replacingEvent("$acl2", event.StateServerACL.Type, "", alice, `{"allow":["*"],"deny":["new.org"]}`, `{"replaces_state":"$acl"}`))
	if c := acl.ServerACLChange; c == nil || !c.HasPrev || !slices.Equal(c.DenyAdded, []string{"new.org"}) || !slices.Equal(c.DenyRemoved, []string{"old.org"}) {
		t.Fatalf("acl change = %+v", c)
	}
}

func TestSyncDecoderSnapshotsReplacedState(t *testing.T) {
	t.Parallel()
	const alice = "@alice:example.org"
	cached := replacingEvent("$join", event.StateMember.Type, alice, alice, `{"membership":"join","displayname":"Alice"}`, `{}`)
	cached.RowID = 1
	s := replacesStateService(cached)

	ren := replacingEvent("$ren", event.StateMember.Type, alice, alice, `{"membership":"join","displayname":"Alicia"}`, `{"replaces_state":"$join"}`)
	ren.RowID = 2
	inBatchOld := replacingEvent("$topic1", event.StateTopic.Type, "", alice, `{"topic":"a"}`, `{}`)
	inBatchOld.RowID = 3
	gone := replacingEvent("$ren2", event.StateMember.Type, "@bob:example.org", "@bob:example.org", `{"membership":"join","displayname":"B"}`, `{"replaces_state":"$evicted"}`)
	gone.RowID = 4

	d := s.syncDecoder(&jsoncmd.SyncRoom{Events: []*database.Event{ren, inBatchOld, gone}})
	if d.byID["$join"] != cached {
		t.Fatalf("cached replaced event not in snapshot")
	}
	if ev, ok := d.byID["$evicted"]; !ok || ev != nil {
		t.Fatalf("missing replaced event should be recorded as absent, got %v %v", ev, ok)
	}
	m := d.convertEvent(ren)
	if m == nil || m.StatusKind != state.StatusDisplayNameChanged || m.StatusPrevValue != "Alice" {
		t.Fatalf("rename = %+v", m)
	}
	if m := d.convertEvent(gone); m == nil || m.StatusKind != state.StatusMemberJoined {
		t.Fatalf("missing replaced event: got %+v, want a plain join", m)
	}
}
