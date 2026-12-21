// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state

import "testing"

func TestDisplayAccountMeta(t *testing.T) {
	msg := &Message{EventID: "$m", Sender: "@alice:example.org", SenderName: "Alice", SenderAbbr: "A", SenderAvatarMXC: "mxc://example.org/alice"}
	msg.PerMessageProfile = &PerMessageProfile{
		ID: "persona", DisplayName: "Persona", AvatarSet: true, AvatarMXC: "mxc://example.org/persona",
	}

	accountMeta := DisplayAccountMeta(msg)
	if accountMeta.UserID() != "@alice:example.org" || accountMeta.DisplayName() != "Alice" || accountMeta.Avatar() != "mxc://example.org/alice" {
		t.Fatalf("account meta = %q %q %q", accountMeta.UserID(), accountMeta.DisplayName(), accountMeta.Avatar())
	}
	if accountMeta.Abbr() != "A" {
		t.Fatalf("account abbr = %q, want A", accountMeta.Abbr())
	}

	timeline := msg.DisplayAccount()
	if timeline.DisplayName() != "Persona" || timeline.Avatar() != "mxc://example.org/persona" || timeline.Abbr() != "P" {
		t.Fatalf("timeline meta = %q %q %q", timeline.DisplayName(), timeline.Avatar(), timeline.Abbr())
	}

	if msg.DisplayName() != "Alice" || msg.Avatar() != "mxc://example.org/alice" {
		t.Fatalf("account profile = %q %q", msg.DisplayName(), msg.Avatar())
	}

	msg.SenderName = "Alice Renamed"
	msg.SenderAvatarMXC = "mxc://example.org/alice2"
	if timeline := msg.DisplayAccount(); timeline.DisplayName() != "Persona" || timeline.Avatar() != "mxc://example.org/persona" || msg.DisplayName() != "Alice Renamed" {
		t.Fatalf("after account rename: timeline = %q %q, account = %q", timeline.DisplayName(), timeline.Avatar(), msg.DisplayName())
	}

	member := Member{UserID: "@bob:example.org", DisplayName: "Bob", Abbr: "B", AvatarMXC: "mxc://example.org/bob", ColorIndex: 3}.DisplayAccount()
	if member.DisplayName() != "Bob" || member.Abbr() != "B" || member.ColorIndex() != 3 {
		t.Fatalf("member profile = %+v", member)
	}

	acc := AccountState{UserID: "@me:example.org", DisplayName: "Me", AvatarMXC: "mxc://example.org/me"}.DisplayAccount()
	if acc.DisplayName() != "Me" || acc.Avatar() != "mxc://example.org/me" {
		t.Fatalf("account state profile = %+v", acc)
	}
	if acc.UserID() != "@me:example.org" {
		t.Fatal("account state user ID mismatch")
	}
}
