// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package trust

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"

	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli"
	"crychic/internal/matrix/mxerr"
)

var (
	// ErrNFCSelfTap reports that the tapped phone is signed in to the same Matrix account.
	ErrNFCSelfTap = errors.New("nfc: tapped device belongs to the same account")
	// ErrNFCKeyMismatch reports that the keys proven over NFC do not match the homeserver's keys.
	ErrNFCKeyMismatch = errors.New("nfc: peer keys do not match homeserver")
	// ErrNFCPeerDeviceUnverified reports that the tapped peer device is not cross-signed by its master key.
	ErrNFCPeerDeviceUnverified = errors.New("nfc: peer device is not cross-signed")
)

// NFCLocalCard holds the local Matrix identity and Ed25519 signing callback for
// an offline ISO-DEP NFC exchange.
type NFCLocalCard struct {
	UserID    id.UserID
	DeviceID  id.DeviceID
	MasterKey [ed25519.PublicKeySize]byte
	DeviceKey [ed25519.PublicKeySize]byte
	Sign      func(msg []byte) ([]byte, error)
}

func nfcSelfUserID(cli *hicli.HiClient) id.UserID {
	if cli == nil {
		return ""
	}
	if cli.Account != nil && cli.Account.UserID != "" {
		return cli.Account.UserID
	}
	if cli.Client != nil {
		return cli.Client.UserID
	}
	return ""
}

// NFCLocalIdentity builds the local identity card for NFC sharing and verification.
// If cross-signing is not yet set up on this account, MasterKey is left zeroed so
// the tap can still share the user's identity and start a direct chat.
func (s *Trust) NFCLocalIdentity(ctx context.Context) (NFCLocalCard, error) {
	cli := s.client()
	selfID := nfcSelfUserID(cli)
	if cli == nil || selfID == "" || cli.Crypto == nil {
		return NFCLocalCard{}, mxerr.ErrNotLoggedIn
	}
	mach := cli.Crypto
	own := mach.OwnIdentity()
	if own == nil || own.SigningKey == "" {
		return NFCLocalCard{}, mxerr.ErrNotLoggedIn
	}
	devKeyBytes, err := base64.RawStdEncoding.DecodeString(string(own.SigningKey))
	if err != nil || len(devKeyBytes) != ed25519.PublicKeySize {
		return NFCLocalCard{}, fmt.Errorf("nfc: decode own device signing key: %w", err)
	}
	var card NFCLocalCard
	card.UserID = selfID
	card.DeviceID = own.DeviceID
	copy(card.DeviceKey[:], devKeyBytes)

	if pubkeys, err := cli.OwnCrossSigningPublicKeys(ctx); err == nil && pubkeys != nil && pubkeys.MasterKey != "" {
		if raw, err := base64.RawStdEncoding.DecodeString(string(pubkeys.MasterKey)); err == nil && len(raw) == ed25519.PublicKeySize {
			copy(card.MasterKey[:], raw)
		}
	}

	acct := mach.GetAccount()
	if acct == nil || acct.Internal == nil {
		return NFCLocalCard{}, mxerr.ErrNotLoggedIn
	}
	card.Sign = func(msg []byte) ([]byte, error) {
		sigB64, err := acct.Internal.Sign(msg)
		if err != nil {
			return nil, err
		}
		sig, err := base64.RawStdEncoding.DecodeString(string(sigB64))
		if err != nil {
			return nil, fmt.Errorf("nfc: decode device signature: %w", err)
		}
		return sig, nil
	}
	return card, nil
}

// VerifyUserByNFC checks that the keys proven over NFC match the peer's
// homeserver keys and cross-signing chain, then signs the peer's master key
// with this account's user-signing key.
func (s *Trust) VerifyUserByNFC(ctx context.Context, peerUserID id.UserID, peerDeviceID id.DeviceID, peerDeviceKey, peerMasterKey [ed25519.PublicKeySize]byte) error {
	cli := s.client()
	selfID := nfcSelfUserID(cli)
	if cli == nil || selfID == "" || cli.Crypto == nil || cli.Crypto.CryptoStore == nil {
		return mxerr.ErrNotLoggedIn
	}
	if peerUserID == "" || peerUserID == selfID {
		return ErrNFCSelfTap
	}
	mach := cli.Crypto
	csKeys := mach.GetCrossSigningKeys()
	if !cli.VerificationState.IsVerified || csKeys == nil || csKeys.UserSigningKey == nil {
		return ErrVerifyOwnDeviceFirst
	}
	var zeroKey [ed25519.PublicKeySize]byte
	if peerMasterKey == zeroKey {
		return ErrVerifyNoIdentity
	}

	expectedDeviceKey := id.Ed25519(base64.RawStdEncoding.EncodeToString(peerDeviceKey[:]))
	expectedMasterKey := id.Ed25519(base64.RawStdEncoding.EncodeToString(peerMasterKey[:]))

	if _, err := mach.FetchKeys(ctx, []id.UserID{peerUserID}, true); err != nil {
		return err
	}

	dev, err := mach.CryptoStore.GetDevice(ctx, peerUserID, peerDeviceID)
	if err != nil {
		return err
	}
	if dev == nil || dev.SigningKey != expectedDeviceKey {
		return ErrNFCKeyMismatch
	}

	keys, err := mach.CryptoStore.GetCrossSigningKeys(ctx, peerUserID)
	if err != nil {
		return err
	}
	master := keys[id.XSUsageMaster].Key
	if master == "" {
		return ErrVerifyNoIdentity
	}
	if master != expectedMasterKey {
		return ErrNFCKeyMismatch
	}
	ssk := keys[id.XSUsageSelfSigning].Key
	if ssk == "" {
		return ErrNFCPeerDeviceUnverified
	}
	sskOK, err := mach.CryptoStore.IsKeySignedBy(ctx, peerUserID, ssk, peerUserID, master)
	if err != nil {
		return err
	}
	devOK, err := mach.CryptoStore.IsKeySignedBy(ctx, peerUserID, dev.SigningKey, peerUserID, ssk)
	if err != nil {
		return err
	}
	if !sskOK || !devOK {
		return ErrNFCPeerDeviceUnverified
	}

	if err := mach.SignUser(ctx, peerUserID, master); err != nil {
		return err
	}
	if err := cli.AcceptUserIdentity(ctx, peerUserID); err != nil {
		s.log.Warn().Err(err).Stringer("user_id", peerUserID).Msg("Failed to reset TOFU after NFC verification")
	}
	return nil
}
