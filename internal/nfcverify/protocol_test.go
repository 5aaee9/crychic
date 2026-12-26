// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package nfcverify

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"testing"

	"github.com/nsgo-dev/nsgo/nfc"
)

func newTestIdentity(t *testing.T, userID, deviceID string) LocalIdentity {
	t.Helper()
	masterPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	devPub, devPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var masterArr, devArr [ed25519.PublicKeySize]byte
	copy(masterArr[:], masterPub)
	copy(devArr[:], devPub)
	return LocalIdentity{
		UserID:    userID,
		DeviceID:  deviceID,
		MasterKey: masterArr,
		DeviceKey: devArr,
		Sign: func(msg []byte) ([]byte, error) {
			return ed25519.Sign(devPriv, msg), nil
		},
	}
}

func TestMutualNFCExchange(t *testing.T) {
	t.Parallel()
	alice := newTestIdentity(t, "@alice:example.org", "ALICEDEV1")
	bob := newTestIdentity(t, "@bob:example.org", "BOBDEV2")

	var (
		selectedCalled bool
		hceRes         *ExchangeResult
		hceErr         error
	)
	hce := NewHCEExchangeState(bob, func() { selectedCalled = true }, func(err error) { hceErr = err })
	tag := nfc.NewTestTag(261, func(_ context.Context, apdu []byte) ([]byte, error) {
		resp, completed := hce.HandleAPDU(apdu)
		if completed != nil {
			hceRes = completed
		}
		return resp, nil
	})

	readerRes, err := RunReaderExchange(context.Background(), tag, alice)
	if err != nil {
		t.Fatalf("RunReaderExchange: %v", err)
	}
	if !selectedCalled {
		t.Fatal("HCE onSelected was not called")
	}
	if hceErr != nil {
		t.Fatalf("unexpected HCE error: %v", hceErr)
	}
	if hceRes == nil {
		t.Fatal("HCE did not report completion")
	}
	if readerRes.Role != RoleReader || hceRes.Role != RoleHCE {
		t.Fatalf("roles = (%v, %v), want (reader, hce)", readerRes.Role, hceRes.Role)
	}
	if readerRes.Peer.UserID != bob.UserID || readerRes.Peer.DeviceID != bob.DeviceID || readerRes.Peer.MasterKey != bob.MasterKey || readerRes.Peer.DeviceKey != bob.DeviceKey {
		t.Fatalf("reader peer mismatch: %+v", readerRes.Peer)
	}
	if hceRes.Peer.UserID != alice.UserID || hceRes.Peer.DeviceID != alice.DeviceID || hceRes.Peer.MasterKey != alice.MasterKey || hceRes.Peer.DeviceKey != alice.DeviceKey {
		t.Fatalf("HCE peer mismatch: %+v", hceRes.Peer)
	}
}

func TestMutualNFCExchangeRejectsBadPeerSignature(t *testing.T) {
	t.Parallel()
	alice := newTestIdentity(t, "@alice:example.org", "ALICEDEV1")
	bob := newTestIdentity(t, "@bob:example.org", "BOBDEV2")
	// Tamper Bob's signing callback so his signature does not match DeviceKey.
	_, wrongPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	bob.Sign = func(msg []byte) ([]byte, error) {
		return ed25519.Sign(wrongPriv, msg), nil
	}

	hce := NewHCEExchangeState(bob, nil, nil)
	tag := nfc.NewTestTag(261, func(_ context.Context, apdu []byte) ([]byte, error) {
		resp, _ := hce.HandleAPDU(apdu)
		return resp, nil
	})

	if _, err := RunReaderExchange(context.Background(), tag, alice); err == nil {
		t.Fatal("expected reader to reject invalid peer Ed25519 signature")
	}
}

func TestMutualNFCExchangeRejectsBadReaderSignature(t *testing.T) {
	t.Parallel()
	alice := newTestIdentity(t, "@alice:example.org", "ALICEDEV1")
	bob := newTestIdentity(t, "@bob:example.org", "BOBDEV2")
	_, wrongPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	alice.Sign = func(msg []byte) ([]byte, error) {
		return ed25519.Sign(wrongPriv, msg), nil
	}

	var hceCompleted bool
	var hceErr error
	hce := NewHCEExchangeState(bob, nil, func(err error) { hceErr = err })
	tag := nfc.NewTestTag(261, func(_ context.Context, apdu []byte) ([]byte, error) {
		resp, completed := hce.HandleAPDU(apdu)
		if completed != nil {
			hceCompleted = true
		}
		return resp, nil
	})

	if _, err := RunReaderExchange(context.Background(), tag, alice); err == nil {
		t.Fatal("expected exchange to fail when reader signature is invalid")
	}
	if hceCompleted {
		t.Fatal("HCE should not complete on invalid reader signature")
	}
	if hceErr == nil {
		t.Fatal("HCE should report invalid reader signature error")
	}
}
