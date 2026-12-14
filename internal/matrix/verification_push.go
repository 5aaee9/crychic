// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/crypto/backup"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

const secretPushTimeout = 30 * time.Second

// The callback's context may end with the sync batch or confirmation request.
// Keep the push tied to this client instead, until shutdown or the deadline.
func (v *verifier) startSecretPush(mach *crypto.OlmMachine, peer id.DeviceID) {
	v.pushes.Go(func() {
		ctx, cancel := context.WithTimeout(v.pushCtx, secretPushTimeout)
		defer cancel()
		if err := pushVerificationSecrets(ctx, mach, peer); err != nil && v.pushCtx.Err() == nil {
			v.service.log.Warn().Err(err).Stringer("device_id", peer).Msg("Failed to push verification secrets")
		}
	})
}

// pushVerificationSecrets targets only the verified peer. OlmMachine.PushSecret
// would send each secret to every trusted device on the account.
func pushVerificationSecrets(ctx context.Context, mach *crypto.OlmMachine, deviceID id.DeviceID) error {
	if deviceID == "" || deviceID == "*" || deviceID == mach.Client.DeviceID {
		return errors.New("invalid verification peer")
	}
	device, err := mach.CryptoStore.GetDevice(ctx, mach.Client.UserID, deviceID)
	if err != nil {
		return fmt.Errorf("get verification peer: %w", err)
	}
	if device == nil || device.Deleted || device.UserID != mach.Client.UserID || device.DeviceID != deviceID {
		return errors.New("verification peer not found on this account")
	}

	// SAS marks the device locally verified. ResolveTrustContext would then
	// skip checking the master -> self-signing -> device signature chain.
	peer := *device
	if peer.Trust == id.TrustStateVerified {
		peer.Trust = id.TrustStateUnset
	}
	trust, err := mach.ResolveTrustContext(ctx, &peer)
	if err != nil {
		return fmt.Errorf("check verification peer trust: %w", err)
	}
	if trust != id.TrustStateCrossSignedVerified {
		return errors.New("verification peer is not cross-signed by this account")
	}
	if mach.CrossSigningKeys == nil {
		return errors.New("no local cross-signing identity")
	}
	keys := mach.CrossSigningKeys.PublicKeys()
	var failures []error
	for _, name := range []id.Secret{id.SecretXSSelfSigning, id.SecretXSUserSigning, id.SecretMegolmBackupV1} {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := pushVerificationSecret(ctx, mach, &peer, keys, name); err != nil {
			failures = append(failures, fmt.Errorf("push %s: %w", name, err))
		}
	}
	return errors.Join(failures...)
}

func pushVerificationSecret(ctx context.Context, mach *crypto.OlmMachine, peer *id.Device, keys *crypto.CrossSigningPublicKeysCache, name id.Secret) error {
	secret, err := mach.CryptoStore.GetSecret(ctx, name)
	if err != nil {
		return err
	}
	if secret == "" {
		return errors.New("missing local secret")
	}
	data, err := decodeSecret(secret)
	if err != nil {
		return err
	}
	switch name {
	case id.SecretXSSelfSigning:
		if !matchesSigningKey(keys.SelfSigningKey)(data) {
			return errors.New("self-signing key mismatch")
		}
	case id.SecretXSUserSigning:
		if !matchesSigningKey(keys.UserSigningKey)(data) {
			return errors.New("user-signing key mismatch")
		}
	case id.SecretMegolmBackupV1:
		key, err := backup.MegolmBackupKeyFromBytes(data)
		if err != nil {
			return err
		}
		latest, err := mach.Client.GetKeyBackupLatestVersion(ctx)
		if err != nil {
			return fmt.Errorf("get current backup: %w", err)
		}
		publicKey := id.Ed25519(base64.RawStdEncoding.EncodeToString(key.PublicKey().Bytes()))
		if latest == nil || latest.Algorithm != id.KeyBackupAlgorithmMegolmBackupV1 || latest.AuthData.PublicKey != publicKey {
			return errors.New("key does not match current backup")
		}
	default:
		return errors.New("unexpected verification secret")
	}
	return mach.SendEncryptedToDevice(ctx, peer, event.ToDeviceSecretPush, event.Content{
		Parsed: event.SecretPushEventContent{Name: name, Secret: secret},
	})
}
