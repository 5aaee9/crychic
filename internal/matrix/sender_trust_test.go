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

func TestSendKeysMinTrustFollowsPreference(t *testing.T) {
	t.Parallel()
	if got := sendKeysMinTrustFor(false); got != id.TrustStateUnset {
		t.Errorf("off send = %v, want unset", got)
	}
	if got := sendKeysMinTrustFor(true); got != id.TrustStateCrossSignedUntrusted {
		t.Errorf("on send = %v, want cross-signed-untrusted", got)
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

func TestSenderTrustWarning(t *testing.T) {
	t.Parallel()
	for _, source := range []id.KeySource{id.KeySourceBackup, id.KeySourceImport} {
		trust, ok := resolveSessionTrust(t.Context(), nil, &crypto.InboundGroupSession{KeySource: source}, "@alice:example.org")
		if !ok || senderTrustWarning(trust) != state.UnconfirmedAuthenticity {
			t.Errorf("source %v: expected unconfirmed authenticity", source)
		}
	}
	for _, tc := range []struct {
		trust id.TrustState
		want  state.TrustWarning
	}{
		{id.TrustStateBlacklisted, state.UnverifiedSenderDevice},
		{id.TrustStateDeviceKeyMismatch, state.UnverifiedSenderDevice},
		{id.TrustStateUnset, state.UnverifiedSenderDevice},
		{id.TrustStateCrossSignedUntrusted, state.NoTrustWarning},
		{id.TrustStateCrossSignedTOFU, state.NoTrustWarning},
		{id.TrustStateVerified, state.NoTrustWarning},
	} {
		if got := senderTrustWarning(tc.trust); got != tc.want {
			t.Errorf("%s: warning=%v, want %v", tc.trust, got, tc.want)
		}
	}
}

func TestSenderTrustCacheInvalidatesOnlyChangedUsers(t *testing.T) {
	t.Parallel()
	c := make(senderTrustCache)
	c.put("@alice:example.org", roomSession{session: "s1"}, SessionTrust{Warning: state.UnconfirmedAuthenticity})
	c.put("@alice:example.org", roomSession{session: "s2"}, SessionTrust{})
	c.put("@bob:example.org", roomSession{session: "s3"}, SessionTrust{Warning: state.UnconfirmedAuthenticity})

	c.invalidate([]id.UserID{"@alice:example.org"})

	for _, sid := range []id.SessionID{"s1", "s2"} {
		if _, ok := c.get("@alice:example.org", roomSession{session: sid}); ok {
			t.Errorf("alice %s still cached", sid)
		}
	}
	if v, ok := c.get("@bob:example.org", roomSession{session: "s3"}); !ok || v.Warning != state.UnconfirmedAuthenticity {
		t.Errorf("bob s3 = (%v, %v), want cached authenticity warning", v, ok)
	}
}

func TestApplySessionTrustUpdatesOnlyChangedRows(t *testing.T) {
	t.Parallel()
	msgs := []*state.Message{
		{RowID: 1, SenderTrustWarning: state.UnverifiedSenderDevice},
		{RowID: 2, SenderTrustWarning: state.UnverifiedSenderDevice},
		{RowID: 3},
	}
	next := map[database.EventRowID]SessionTrust{1: {SharedBy: "@bob:example.org"}, 2: {Warning: state.UnconfirmedAuthenticity}}
	if !applySessionTrust(msgs, next) {
		t.Fatal("expected a change")
	}
	if msgs[0].KeySharedBy != "@bob:example.org" || msgs[0].SenderTrustWarning != state.NoTrustWarning || msgs[1].SenderTrustWarning != state.UnconfirmedAuthenticity || msgs[2].SenderTrustWarning != state.NoTrustWarning {
		t.Errorf("unexpected flags: %v %v %v", msgs[0].SenderTrustWarning, msgs[1].SenderTrustWarning, msgs[2].SenderTrustWarning)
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
