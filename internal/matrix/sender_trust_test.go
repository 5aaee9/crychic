// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"testing"

	"crychic/internal/hicli/database"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestKeyShareThresholdsFollowPreference(t *testing.T) {
	t.Parallel()
	if got := sendKeysMinTrustFor(false); got != id.TrustStateUnset {
		t.Errorf("off send = %v, want unset", got)
	}
	if got := sendKeysMinTrustFor(true); got != id.TrustStateCrossSignedUntrusted {
		t.Errorf("on send = %v, want cross-signed-untrusted", got)
	}
	if got := shareKeysMinTrustFor(false); got != id.TrustStateUnset {
		t.Errorf("off share = %v, want unset", got)
	}
	if got := shareKeysMinTrustFor(true); got != id.TrustStateCrossSignedTOFU {
		t.Errorf("on share = %v, want cross-signed-tofu", got)
	}
	if id.TrustStateUnset < shareKeysMinTrustFor(false) {
		t.Error("off share threshold would still exclude unverified own devices")
	}
}

func TestSendKeysMinTrustExcludesNonCrossSignedDevices(t *testing.T) {
	t.Parallel()
	cases := []struct {
		state id.TrustState
		send  bool
	}{
		{id.TrustStateBlacklisted, false},
		{id.TrustStateDeviceKeyMismatch, false},
		{id.TrustStateUnset, false},
		{id.TrustStateUnknownDevice, false},
		{id.TrustStateCrossSignedUntrusted, true},
		{id.TrustStateCrossSignedTOFU, true},
		{id.TrustStateCrossSignedVerified, true},
		{id.TrustStateVerified, true},
	}
	for _, tc := range cases {
		if got := tc.state >= sendKeysMinTrust; got != tc.send {
			t.Errorf("%s: send=%v, want %v", tc.state, got, tc.send)
		}
	}
}

func TestInsecureSenderTrust(t *testing.T) {
	t.Parallel()
	cases := []struct {
		state    id.TrustState
		insecure bool
	}{
		{id.TrustStateBlacklisted, true},
		{id.TrustStateDeviceKeyMismatch, true},
		{id.TrustStateUnset, true},
		{id.TrustStateBackup, false},
		{id.TrustStateCrossSignedUntrusted, false},
		{id.TrustStateCrossSignedTOFU, false},
		{id.TrustStateVerified, false},
	}
	for _, tc := range cases {
		if got := insecureSenderTrust(tc.state); got != tc.insecure {
			t.Errorf("%s: insecure=%v, want %v", tc.state, got, tc.insecure)
		}
	}
}

func TestSenderTrustCacheInvalidatesOnlyChangedUsers(t *testing.T) {
	t.Parallel()
	c := make(senderTrustCache)
	c.put("@alice:example.org", roomSession{session: "s1"}, sessionTrust{insecure: true})
	c.put("@alice:example.org", roomSession{session: "s2"}, sessionTrust{insecure: false})
	c.put("@bob:example.org", roomSession{session: "s3"}, sessionTrust{insecure: true})

	c.invalidate([]id.UserID{"@alice:example.org"})

	for _, sid := range []id.SessionID{"s1", "s2"} {
		if _, ok := c.get("@alice:example.org", roomSession{session: sid}); ok {
			t.Errorf("alice %s still cached", sid)
		}
	}
	if v, ok := c.get("@bob:example.org", roomSession{session: "s3"}); !ok || !v.insecure {
		t.Errorf("bob s3 = (%v, %v), want (true, true)", v, ok)
	}
}

func TestApplySessionTrustUpdatesOnlyChangedRows(t *testing.T) {
	t.Parallel()
	msgs := []*state.Message{
		{RowID: 1, SenderDeviceInsecure: true},
		{RowID: 2, SenderDeviceInsecure: true},
		{RowID: 3},
	}
	next := map[database.EventRowID]sessionTrust{1: {sharedBy: "@bob:example.org"}, 2: {insecure: true}}
	if !applySessionTrust(msgs, next) {
		t.Fatal("expected a change")
	}
	if msgs[0].KeySharedBy != "@bob:example.org" || msgs[0].SenderDeviceInsecure || !msgs[1].SenderDeviceInsecure || msgs[2].SenderDeviceInsecure {
		t.Errorf("unexpected flags: %v %v %v", msgs[0].SenderDeviceInsecure, msgs[1].SenderDeviceInsecure, msgs[2].SenderDeviceInsecure)
	}
	if applySessionTrust(msgs, next) {
		t.Error("second apply reported a change")
	}
}

func TestSessionOriginKey(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		chain     []string
		want      id.SenderKey
		forwarded bool
	}{
		{"direct", nil, "origin", false},
		{"self chain", []string{"origin"}, "origin", false},
		{"forwarded", []string{"a", "b"}, "b", true},
	}
	for _, tc := range cases {
		sess := &crypto.InboundGroupSession{SenderKey: "origin", ForwardingChains: tc.chain}
		got, forwarded := sessionOriginKey(sess)
		if got != tc.want || forwarded != tc.forwarded {
			t.Errorf("%s: got (%s, %v), want (%s, %v)", tc.name, got, forwarded, tc.want, tc.forwarded)
		}
	}
}

func TestBundleSender(t *testing.T) {
	t.Parallel()
	sess := &crypto.InboundGroupSession{SourceUser: "@alice:example.org", SharedHistory: new(true)}
	for _, source := range []id.KeySource{id.KeySourceBundle, id.KeySourceForward, id.KeySourceBackup, id.KeySourceDirect, id.KeySourceImport} {
		sess.KeySource = source
		var want id.UserID
		if source == id.KeySourceBundle {
			want = sess.SourceUser
		}
		if got := bundleSender(sess); got != want {
			t.Errorf("%s: got %q, want %q", source, got, want)
		}
	}
}
