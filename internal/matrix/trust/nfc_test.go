// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package trust

import (
	"context"
	"crypto/ed25519"
	"errors"
	"testing"

	"maunium.net/go/mautrix/id"
)

func TestNFCLocalIdentityAndVerifyUserByNFC(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	rs := newRoomServer(t)
	alice := rs.login(testAlice, "ALICE1", testBob)
	bob := rs.login(testBob, "BOB1", testAlice)

	// Attach Bob's self-signing key signature onto Bob's device keys in the mock
	// homeserver so Alice's FetchKeys observes a valid cross-signing chain.
	bobMach := bob.client().Crypto
	bobDev := rs.devices[testBob]["BOB1"]
	sskSig, err := bobMach.CrossSigningKeys.SelfSigningKey.SignJSON(bobDev)
	if err != nil {
		t.Fatalf("sign bob device with SSK: %v", err)
	}
	bobDev.Signatures[testBob][id.NewKeyID(id.KeyAlgorithmEd25519, bobMach.CrossSigningKeys.SelfSigningKey.PublicKey().String())] = sskSig

	bobCard, err := bob.NFCLocalIdentity(ctx)
	if err != nil {
		t.Fatalf("bob NFCLocalIdentity: %v", err)
	}
	if bobCard.UserID != testBob || bobCard.DeviceID != "BOB1" {
		t.Fatalf("bobCard identity = (%s, %s), want (%s, BOB1)", bobCard.UserID, bobCard.DeviceID, testBob)
	}
	// Verify that bobCard.Sign produces a valid raw 64-byte Ed25519 signature.
	msg := []byte("nfc-test-transcript")
	sig, err := bobCard.Sign(msg)
	if err != nil {
		t.Fatalf("bobCard.Sign: %v", err)
	}
	if len(sig) != ed25519.SignatureSize {
		t.Fatalf("sig len = %d, want %d", len(sig), ed25519.SignatureSize)
	}
	if !ed25519.Verify(ed25519.PublicKey(bobCard.DeviceKey[:]), msg, sig) {
		t.Fatal("bobCard.Sign produced invalid Ed25519 signature")
	}

	// Self-tap returns ErrNFCSelfTap.
	if err := alice.VerifyUserByNFC(ctx, testAlice, "ALICE1", bobCard.DeviceKey, bobCard.MasterKey); !errors.Is(err, ErrNFCSelfTap) {
		t.Fatalf("self-tap err = %v, want ErrNFCSelfTap", err)
	}

	// Tampered master key is rejected.
	badMaster := bobCard.MasterKey
	badMaster[0] ^= 0xFF
	if err := alice.VerifyUserByNFC(ctx, bobCard.UserID, bobCard.DeviceID, bobCard.DeviceKey, badMaster); !errors.Is(err, ErrNFCKeyMismatch) {
		t.Fatalf("tampered master err = %v, want ErrNFCKeyMismatch", err)
	}

	// Tampered device key is rejected.
	badDev := bobCard.DeviceKey
	badDev[0] ^= 0xFF
	if err := alice.VerifyUserByNFC(ctx, bobCard.UserID, bobCard.DeviceID, badDev, bobCard.MasterKey); !errors.Is(err, ErrNFCKeyMismatch) {
		t.Fatalf("tampered device err = %v, want ErrNFCKeyMismatch", err)
	}

	// Valid NFC keys sign Bob's master key and make Bob trusted.
	if err := alice.VerifyUserByNFC(ctx, bobCard.UserID, bobCard.DeviceID, bobCard.DeviceKey, bobCard.MasterKey); err != nil {
		t.Fatalf("VerifyUserByNFC: %v", err)
	}
	trusted, err := alice.client().Crypto.IsUserTrusted(ctx, testBob)
	if err != nil || !trusted {
		t.Fatalf("IsUserTrusted(bob) = %v, %v; want true", trusted, err)
	}
}

func TestVerifyUserByNFCRejectsUnverifiedPeerDevice(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	rs := newRoomServer(t)
	alice := rs.login(testAlice, "ALICE1", testBob)
	bob := rs.login(testBob, "BOB1", testAlice)
	// Note: Bob's DeviceKeys in roomServer are NOT signed by Bob's SSK.

	bobCard, err := bob.NFCLocalIdentity(ctx)
	if err != nil {
		t.Fatalf("bob NFCLocalIdentity: %v", err)
	}
	if err := alice.VerifyUserByNFC(ctx, bobCard.UserID, bobCard.DeviceID, bobCard.DeviceKey, bobCard.MasterKey); !errors.Is(err, ErrNFCPeerDeviceUnverified) {
		t.Fatalf("unverified peer device err = %v, want ErrNFCPeerDeviceUnverified", err)
	}
}
