// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/crypto/backup"
	"maunium.net/go/mautrix/crypto/olm"
	"maunium.net/go/mautrix/crypto/ssss"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/jsoncmd"
)

// toDevicePollFilter limits a /sync response to to-device events, device list
// changes and one-time key counts. Room IDs allow no wildcard, so an empty
// rooms list excludes all rooms; mautrix.RoomFilter would omit it.
const toDevicePollFilter = `{"presence":{"not_types":["*"]},"account_data":{"not_types":["*"]},"room":{"rooms":[]}}`

const (
	toDevicePollTimeout    = 30 * time.Second
	toDevicePollMaxBackoff = 30 * time.Second
)

// ToDevicePollHandlers receives events observed during unverified to-device polling.
type ToDevicePollHandlers struct {
	// OnDecrypted is called for decrypted Olm to-device events.
	OnDecrypted func(ctx context.Context, evt *crypto.DecryptedOlmEvent)
	// OnVerification is called for unencrypted m.key.verification.* to-device events.
	OnVerification func(ctx context.Context, evt *event.Event)
}

// publicOnlySigningKey satisfies olm.PKSigning for the master cross-signing key
// when the verifying device (such as Element X) only shares self-signing,
// user-signing, and megolm backup secrets.
// compat(element-x)
type publicOnlySigningKey struct {
	pub id.Ed25519
}

// PublicOnlySigningKey wraps an Ed25519 public key as a read-only PKSigning.
func PublicOnlySigningKey(pub id.Ed25519) olm.PKSigning {
	return publicOnlySigningKey{pub: pub}
}

func (k publicOnlySigningKey) Seed() []byte          { return nil }
func (k publicOnlySigningKey) PublicKey() id.Ed25519 { return k.pub }
func (k publicOnlySigningKey) Sign([]byte) ([]byte, error) {
	return nil, errors.New("master private key not available on this device")
}
func (k publicOnlySigningKey) SignJSON(any) (string, error) {
	return "", errors.New("master private key not available on this device")
}

// SetSendKeysTrust only affects outbound sessions. Requests for historical
// keys must retain mautrix's independent trust policy.
func (h *HiClient) SetSendKeysTrust(sendMin id.TrustState) {
	if h.Crypto == nil {
		return
	}
	h.Crypto.SendKeysMinTrust = sendMin
}

// SetSecretPushReceiver registers the callback invoked when another device
// pushes an encrypted secret (MSC4385).
func (h *HiClient) SetSecretPushReceiver(fn func(ctx context.Context, decrypted *crypto.DecryptedOlmEvent, content *event.SecretPushEventContent)) {
	if h.Crypto == nil {
		return
	}
	h.Crypto.SecretPushReceiver = fn
}

// PollToDeviceEvents long-polls /sync for to-device events only while the
// device is unverified. The since token stays strictly in memory so hicli's
// first real sync never skips rooms.
func (h *HiClient) PollToDeviceEvents(ctx context.Context, handlers ToDevicePollHandlers) {
	log := h.Log.With().Str("component", "to_device_poll").Logger()
	log.Info().Msg("Polling to-device events while unverified")
	defer log.Info().Msg("Stopped polling to-device events")
	since := ""
	backoff := time.Second
	for ctx.Err() == nil {
		resp, err := h.Client.FullSyncRequest(ctx, mautrix.ReqSync{
			Timeout:     int(toDevicePollTimeout.Milliseconds()),
			Since:       since,
			FilterID:    toDevicePollFilter,
			SetPresence: event.PresenceOffline,
		})
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if errors.Is(err, mautrix.MUnknownToken) {
				log.Err(err).Msg("Access token rejected, stopping to-device poll")
				return
			}
			log.Warn().Err(err).Dur("retry_in", backoff).Msg("To-device poll failed")
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			backoff = min(backoff*2, toDevicePollMaxBackoff)
			continue
		}
		backoff = time.Second
		since = resp.NextBatch
		h.processPolledToDeviceSync(ctx, resp, handlers)
	}
}

func (h *HiClient) processPolledToDeviceSync(ctx context.Context, resp *mautrix.RespSync, handlers ToDevicePollHandlers) {
	mach := h.Crypto
	if mach == nil || resp == nil {
		return
	}
	mach.HandleDeviceLists(ctx, &resp.DeviceLists, "")
	for _, evt := range resp.ToDevice.Events {
		evt.Type.Class = event.ToDeviceEventType
		if err := evt.Content.ParseRaw(evt.Type); err != nil && !errors.Is(err, event.ErrContentAlreadyParsed) {
			continue
		}
		switch {
		case evt.Type == event.ToDeviceEncrypted:
			if decrypted := mach.HandleEncryptedEvent(ctx, evt); decrypted != nil && handlers.OnDecrypted != nil {
				handlers.OnDecrypted(ctx, decrypted)
			}
		case strings.HasPrefix(evt.Type.Type, "m.key.verification."):
			if handlers.OnVerification != nil {
				handlers.OnVerification(ctx, evt)
			}
		default:
			mach.HandleToDeviceEvent(ctx, evt)
		}
	}
	mach.HandleOTKCountsAndFallbackKeys(ctx, &resp.DeviceOTKCount, resp.FallbackKeys)
	mach.MarkOlmHashSavePoint(ctx)
}

// HasLoadedPrivateKeys reports whether both cross-signing keys and the Megolm
// key backup key are currently loaded in memory.
func (h *HiClient) HasLoadedPrivateKeys() bool {
	return h.Crypto != nil && h.Crypto.GetCrossSigningKeys() != nil && h.KeyBackupKey != nil
}

// LocalRecoverySecrets returns the currently loaded cross-signing keys and
// Megolm backup key, if any.
func (h *HiClient) LocalRecoverySecrets() (*crypto.CrossSigningKeysCache, *backup.MegolmBackupKey) {
	if h.Crypto == nil {
		return nil, nil
	}
	return h.Crypto.GetCrossSigningKeys(), h.KeyBackupKey
}

// SSSSMachine returns hicli's SSSS machine, or nil when crypto is unavailable.
func (h *HiClient) SSSSMachine() *ssss.Machine {
	if h.Crypto == nil {
		return nil
	}
	return h.Crypto.SSSS
}

// MarkHasRecoveryKey records that the account now has an SSSS recovery key.
func (h *HiClient) MarkHasRecoveryKey() {
	h.VerificationState.HasSSSS = true
}

// MarkAwaitingSecrets checks whether SSSS has a default key and updates
// VerificationState to reflect a cross-signed device awaiting its secrets.
func (h *HiClient) MarkAwaitingSecrets(ctx context.Context) bool {
	var defaultKeyID string
	if h.Crypto != nil && h.Crypto.SSSS != nil {
		defaultKeyID, _ = h.Crypto.SSSS.GetDefaultKeyID(ctx)
	}
	hasSSSS := defaultKeyID != ""
	h.VerificationState = jsoncmd.VerificationState{
		HasCrossSigning: true,
		HasSSSS:         hasSSSS,
		StateChecked:    true,
	}
	return hasSSSS
}

// HasLocalVerificationSecrets reports whether the three essential secrets
// needed for a verified session are already present in the local crypto store.
func (h *HiClient) HasLocalVerificationSecrets(ctx context.Context) bool {
	if h.CryptoStore == nil {
		return false
	}
	for _, name := range []id.Secret{id.SecretXSSelfSigning, id.SecretXSUserSigning, id.SecretMegolmBackupV1} {
		if secret, err := h.CryptoStore.GetSecret(ctx, name); err != nil || secret == "" {
			return false
		}
	}
	return true
}

// IsAwaitingVerificationSecrets reports whether another device has verified
// this one but one or more essential secrets have not arrived yet.
func (h *HiClient) IsAwaitingVerificationSecrets(ctx context.Context) bool {
	if h.Account == nil || h.Crypto == nil || h.CryptoStore == nil {
		return false
	}
	pubkeys, err := h.Crypto.GetOwnCrossSigningPublicKeys(ctx)
	if err != nil || pubkeys == nil {
		return false
	}
	signed, err := h.CryptoStore.IsKeySignedBy(ctx, h.Account.UserID, h.Crypto.OwnIdentity().SigningKey, h.Account.UserID, pubkeys.SelfSigningKey)
	if err != nil || !signed {
		return false
	}
	for _, name := range []id.Secret{id.SecretXSSelfSigning, id.SecretXSUserSigning, id.SecretMegolmBackupV1} {
		if secret, err := h.CryptoStore.GetSecret(ctx, name); err == nil && secret == "" {
			return true
		}
	}
	return false
}

// OwnCrossSigningPublicKeys returns this account's cached or fetched
// cross-signing public keys.
func (h *HiClient) OwnCrossSigningPublicKeys(ctx context.Context) (*crypto.CrossSigningPublicKeysCache, error) {
	if h.Crypto == nil {
		return nil, ErrCryptoStoreUnavailable
	}
	return h.Crypto.GetOwnCrossSigningPublicKeys(ctx)
}

// ImportVerificationSecrets loads cross-signing seeds (with or without the
// master private key) and the Megolm backup key into hicli's crypto state.
func (h *HiClient) ImportVerificationSecrets(pubkeys *crypto.CrossSigningPublicKeysCache, seeds crypto.CrossSigningSeeds, backupKeyBytes []byte) error {
	if h.Crypto == nil {
		return ErrCryptoStoreUnavailable
	}
	if len(seeds.MasterKey) > 0 {
		if err := h.Crypto.ImportCrossSigningKeys(seeds); err != nil {
			return err
		}
	} else {
		ssk, err := olm.NewPKSigningFromSeed(seeds.SelfSigningKey)
		if err != nil {
			return fmt.Errorf("decode self-signing key: %w", err)
		}
		usk, err := olm.NewPKSigningFromSeed(seeds.UserSigningKey)
		if err != nil {
			return fmt.Errorf("decode user-signing key: %w", err)
		}
		h.Crypto.SetCrossSigningKeys(&crypto.CrossSigningKeysCache{
			MasterKey:      publicOnlySigningKey{pub: pubkeys.MasterKey},
			SelfSigningKey: ssk,
			UserSigningKey: usk,
		})
	}
	if len(backupKeyBytes) > 0 {
		key, err := backup.MegolmBackupKeyFromBytes(backupKeyBytes)
		if err != nil {
			return fmt.Errorf("parse megolm backup key: %w", err)
		}
		h.KeyBackupKey = key
	}
	return nil
}

// PreloadStoredCrossSigningSecrets loads self-signing, user-signing, and megolm
// backup secrets into hicli when the device was verified by a client that does
// not share m.cross_signing.master (so Start does not fail looking for it).
func (h *HiClient) PreloadStoredCrossSigningSecrets(ctx context.Context) {
	if h.Account == nil || h.Crypto == nil || h.CryptoStore == nil {
		return
	}
	if h.HasLoadedPrivateKeys() {
		return
	}
	if master, err := h.CryptoStore.GetSecret(ctx, id.SecretXSMaster); err == nil && master != "" {
		// All four secrets are present; let hicli load them normally.
		return
	}
	sskRaw, err := h.CryptoStore.GetSecret(ctx, id.SecretXSSelfSigning)
	if err != nil || sskRaw == "" {
		return
	}
	uskRaw, err := h.CryptoStore.GetSecret(ctx, id.SecretXSUserSigning)
	if err != nil || uskRaw == "" {
		return
	}
	backupRaw, err := h.CryptoStore.GetSecret(ctx, id.SecretMegolmBackupV1)
	if err != nil || backupRaw == "" {
		return
	}
	decode := func(raw string) ([]byte, error) {
		return base64.RawStdEncoding.DecodeString(strings.TrimRight(raw, "="))
	}
	ssk, err := decode(sskRaw)
	if err != nil {
		return
	}
	usk, err := decode(uskRaw)
	if err != nil {
		return
	}
	backupBytes, err := decode(backupRaw)
	if err != nil {
		return
	}
	pubkeys, err := h.Crypto.GetOwnCrossSigningPublicKeys(ctx)
	if err != nil || pubkeys == nil {
		return
	}
	if err := h.ImportVerificationSecrets(pubkeys, crypto.CrossSigningSeeds{
		SelfSigningKey: ssk,
		UserSigningKey: usk,
	}, backupBytes); err != nil {
		h.Log.Warn().Err(err).Msg("Failed to preload stored cross-signing secrets")
	}
}

// SignOwnDevice signs this device's identity with its loaded self-signing key.
func (h *HiClient) SignOwnDevice(ctx context.Context) error {
	if h.Crypto == nil {
		return ErrCryptoStoreUnavailable
	}
	return h.Crypto.SignOwnDevice(ctx, h.Crypto.OwnIdentity())
}

// AcceptUserIdentity stops reporting the identity of userID as changed.
func (h *HiClient) AcceptUserIdentity(ctx context.Context, userID id.UserID) error {
	if h.CryptoStore == nil {
		return ErrCryptoStoreUnavailable
	}
	keys, err := h.CryptoStore.GetCrossSigningKeys(ctx, userID)
	if err != nil {
		return err
	}
	master := keys[id.XSUsageMaster]
	if master.Key == master.First {
		return nil
	}
	return h.CryptoStore.ResetMasterKeyTOFU(ctx, userID, master.Key)
}

func (h *HiClient) cryptoStore() crypto.Store {
	if h.CryptoStore != nil {
		return h.CryptoStore
	}
	if h.Crypto != nil {
		return h.Crypto.CryptoStore
	}
	return nil
}

// GetStoredSecret reads a secret from hicli's crypto store.
func (h *HiClient) GetStoredSecret(ctx context.Context, name id.Secret) (string, error) {
	store := h.cryptoStore()
	if store == nil {
		return "", ErrCryptoStoreUnavailable
	}
	return store.GetSecret(ctx, name)
}

// PutStoredSecret stores a secret in hicli's crypto store.
func (h *HiClient) PutStoredSecret(ctx context.Context, name id.Secret, value string) error {
	store := h.cryptoStore()
	if store == nil {
		return ErrCryptoStoreUnavailable
	}
	return store.PutSecret(ctx, name, value)
}

// RequestSecret requests a secret from the user's other verified devices via
// m.secret.request, waiting up to timeout for a validated response.
func (h *HiClient) RequestSecret(ctx context.Context, name id.Secret, validate func(string) (bool, error), timeout time.Duration) error {
	if h.Crypto == nil {
		return ErrCryptoStoreUnavailable
	}
	return h.Crypto.GetOrRequestSecret(ctx, name, validate, timeout)
}
