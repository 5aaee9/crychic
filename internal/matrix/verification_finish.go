// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"crychic/internal/hicli/jsoncmd"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/crypto/backup"
	"maunium.net/go/mautrix/crypto/olm"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

const (
	secretRequestTimeout      = time.Minute
	secretRequestInitialDelay = 500 * time.Millisecond
	masterSecretGracePeriod   = 3 * time.Second
)

type secretRequestPolicy struct {
	initialDelay    time.Duration
	totalTimeout    time.Duration
	attemptTimeouts []time.Duration
}

func defaultSecretRequestPolicy() secretRequestPolicy {
	return secretRequestPolicy{
		initialDelay: secretRequestInitialDelay,
		totalTimeout: secretRequestTimeout,
		attemptTimeouts: []time.Duration{
			5 * time.Second,
			10 * time.Second,
			15 * time.Second,
			15 * time.Second,
			15 * time.Second,
		},
	}
}

func (s *Service) effectiveSecretRequestPolicy() secretRequestPolicy {
	if s.verifier != nil && s.verifier.secretPolicy.totalTimeout > 0 {
		return s.verifier.secretPolicy
	}
	return defaultSecretRequestPolicy()
}

// publicOnlySigningKey satisfies olm.PKSigning for the master cross-signing key
// when the verifying device (such as Element X) only shares self-signing,
// user-signing, and megolm backup secrets.
// compat(element-x)
type publicOnlySigningKey struct {
	pub id.Ed25519
}

func (k publicOnlySigningKey) Seed() []byte          { return nil }
func (k publicOnlySigningKey) PublicKey() id.Ed25519 { return k.pub }
func (k publicOnlySigningKey) Sign([]byte) ([]byte, error) {
	return nil, errors.New("master private key not available on this device")
}
func (k publicOnlySigningKey) SignJSON(any) (string, error) {
	return "", errors.New("master private key not available on this device")
}

// finishSelfVerificationInto runs finishSelfVerification and reports the
// result on the verification txnID.
func (s *Service) finishSelfVerificationInto(txnID id.VerificationTransactionID) {
	err := s.finishSelfVerification(s.log.WithContext(context.Background()))
	s.updateVerification(txnID, func(v *state.Verification) {
		if err != nil {
			s.log.Err(err).Msg("Failed to finish self-verification")
			v.Phase = state.VerificationCancelled
			v.CancelKind = state.VerifyCancelKeyTransfer
			return
		}
		*v = state.Verification{}
	})
}

// awaitingSecrets reports whether another device has verified this one but
// its keys never arrived. hicli cannot start in that state: it trusts the
// device and then fails to load the missing keys.
func (s *Service) awaitingSecrets(ctx context.Context) bool {
	mach := s.client.Crypto
	pubkeys, err := mach.GetOwnCrossSigningPublicKeys(ctx)
	if err != nil || pubkeys == nil {
		return false
	}
	signed, err := s.client.CryptoStore.IsKeySignedBy(ctx, s.client.Account.UserID, mach.OwnIdentity().SigningKey, s.client.Account.UserID, pubkeys.SelfSigningKey)
	if err != nil || !signed {
		return false
	}
	for _, name := range []id.Secret{id.SecretXSSelfSigning, id.SecretXSUserSigning, id.SecretMegolmBackupV1} {
		if secret, err := s.client.CryptoStore.GetSecret(ctx, name); err == nil && secret == "" {
			return true
		}
	}
	return false
}

// recoverMissingSecrets fetches the keys of a device that was verified before
// its keys arrived. The user's other devices already trust it, so no new
// verification is needed. On failure the login page offers to verify again.
func (s *Service) recoverMissingSecrets(ctx context.Context) {
	if s.currentVerification().Active() {
		return
	}
	defaultKeyID, _ := s.client.Crypto.SSSS.GetDefaultKeyID(ctx)
	s.client.VerificationState = jsoncmd.VerificationState{
		HasCrossSigning: true,
		HasSSSS:         defaultKeyID != "",
		StateChecked:    true,
	}
	s.storeLocalAccount(s.client.Account)
	chain := s.ownTrustChain(ctx, s.client, s.client.Account.UserID)
	s.store.WithLock(func(st *state.Store) {
		st.Account.Verified = false
		st.Account.TrustChain = chain
		st.Account.VerificationChecked = true
		st.Account.HasCrossSigning = true
		st.Account.HasSSSS = defaultKeyID != ""
	})
	s.setVerification(state.Verification{Phase: state.VerificationFinishing})
	// Other devices answer key requests over to-device messages.
	s.syncToDevicePollState()
	s.finishSelfVerificationInto("")
}

// finishSelfVerification fetches this device's keys from the user's other
// devices, then starts syncing.
func (s *Service) finishSelfVerification(ctx context.Context) error {
	mach := s.client.Crypto
	pubkeys, err := mach.GetOwnCrossSigningPublicKeys(ctx)
	if err != nil {
		return fmt.Errorf("get own cross-signing public keys: %w", err)
	} else if pubkeys == nil {
		return errors.New("account has no cross-signing keys")
	}

	seeds, backupKeyBytes, err := s.requestSecrets(ctx, pubkeys)
	if err != nil {
		return err
	}
	if err = s.importCrossSigningSecrets(pubkeys, seeds, backupKeyBytes); err != nil {
		return fmt.Errorf("import cross-signing keys: %w", err)
	}
	// Signing locally means hicli's verification check below does not depend
	// on when the other device's signature for us reaches this device.
	if err = mach.SignOwnDevice(ctx, mach.OwnIdentity()); err != nil {
		return fmt.Errorf("sign own device: %w", err)
	}
	s.refreshOwnTrustChain(ctx, s.client, mach.Client.UserID)
	return s.startVerifiedSession(ctx)
}

func (s *Service) importCrossSigningSecrets(pubkeys *crypto.CrossSigningPublicKeysCache, seeds crypto.CrossSigningSeeds, backupKeyBytes []byte) error {
	mach := s.client.Crypto
	if len(seeds.MasterKey) > 0 {
		if err := mach.ImportCrossSigningKeys(seeds); err != nil {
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
		mach.CrossSigningKeys = &crypto.CrossSigningKeysCache{
			MasterKey:      publicOnlySigningKey{pub: pubkeys.MasterKey},
			SelfSigningKey: ssk,
			UserSigningKey: usk,
		}
	}
	if len(backupKeyBytes) > 0 {
		key, err := backup.MegolmBackupKeyFromBytes(backupKeyBytes)
		if err != nil {
			return fmt.Errorf("parse megolm backup key: %w", err)
		}
		s.client.KeyBackupKey = key
	}
	return nil
}

// hasLocalVerificationSecrets reports whether the three essential secrets
// needed for a verified session are already present in the local crypto store.
func (s *Service) hasLocalVerificationSecrets(ctx context.Context) bool {
	if s.client == nil || s.client.CryptoStore == nil {
		return false
	}
	for _, name := range []id.Secret{id.SecretXSSelfSigning, id.SecretXSUserSigning, id.SecretMegolmBackupV1} {
		if secret, err := s.client.CryptoStore.GetSecret(ctx, name); err != nil || secret == "" {
			return false
		}
	}
	return true
}

// preloadStoredCrossSigningSecrets loads self-signing, user-signing, and megolm
// backup secrets into hicli when the device was verified by a client that does
// not share m.cross_signing.master (so hicli.Start does not fail looking for it).
func (s *Service) preloadStoredCrossSigningSecrets(ctx context.Context) {
	if s.client == nil || s.client.Account == nil || s.client.Crypto == nil {
		return
	}
	if s.client.Crypto.CrossSigningKeys != nil && s.client.KeyBackupKey != nil {
		return
	}
	if master, err := s.client.CryptoStore.GetSecret(ctx, id.SecretXSMaster); err == nil && master != "" {
		// All four secrets are present; let hicli load them normally.
		return
	}
	sskRaw, err := s.client.CryptoStore.GetSecret(ctx, id.SecretXSSelfSigning)
	if err != nil || sskRaw == "" {
		return
	}
	uskRaw, err := s.client.CryptoStore.GetSecret(ctx, id.SecretXSUserSigning)
	if err != nil || uskRaw == "" {
		return
	}
	backupRaw, err := s.client.CryptoStore.GetSecret(ctx, id.SecretMegolmBackupV1)
	if err != nil || backupRaw == "" {
		return
	}
	ssk, err := decodeSecret(sskRaw)
	if err != nil {
		return
	}
	usk, err := decodeSecret(uskRaw)
	if err != nil {
		return
	}
	backupBytes, err := decodeSecret(backupRaw)
	if err != nil {
		return
	}
	pubkeys, err := s.client.Crypto.GetOwnCrossSigningPublicKeys(ctx)
	if err != nil || pubkeys == nil {
		return
	}
	if err := s.importCrossSigningSecrets(pubkeys, crypto.CrossSigningSeeds{
		SelfSigningKey: ssk,
		UserSigningKey: usk,
	}, backupBytes); err != nil {
		s.log.Warn().Err(err).Msg("Failed to preload stored cross-signing secrets")
	}
}

// wantedSecret is one secret to fetch from the user's other devices.
type wantedSecret struct {
	name  id.Secret
	valid func(data []byte) bool
	value []byte
}

// requestSecrets fetches the secrets hicli needs and stores them in the
// crypto store. m.cross_signing.master is requested opportunistically with a
// short grace period after the essential secrets arrive, because many modern
// Matrix clients never share the master private key.
func (s *Service) requestSecrets(ctx context.Context, pubkeys *crypto.CrossSigningPublicKeysCache) (crypto.CrossSigningSeeds, []byte, error) {
	master := &wantedSecret{name: id.SecretXSMaster, valid: matchesSigningKey(pubkeys.MasterKey)}
	selfSigning := &wantedSecret{name: id.SecretXSSelfSigning, valid: matchesSigningKey(pubkeys.SelfSigningKey)}
	userSigning := &wantedSecret{name: id.SecretXSUserSigning, valid: matchesSigningKey(pubkeys.UserSigningKey)}
	megolmBackup := &wantedSecret{name: id.SecretMegolmBackupV1, valid: isMegolmBackupKey}
	required := []*wantedSecret{selfSigning, userSigning, megolmBackup}

	masterCtx, cancelMaster := context.WithCancel(ctx)
	defer cancelMaster()
	masterDone := make(chan struct{})
	go func() {
		defer close(masterDone)
		_ = s.requestSecret(masterCtx, master)
	}()

	var wg sync.WaitGroup
	errs := make([]error, len(required))
	for i, ws := range required {
		wg.Go(func() { errs[i] = s.requestSecret(ctx, ws) })
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		cancelMaster()
		<-masterDone
		return crypto.CrossSigningSeeds{}, nil, err
	}

	select {
	case <-masterDone:
	case <-time.After(masterSecretGracePeriod):
		cancelMaster()
		<-masterDone
	case <-ctx.Done():
		cancelMaster()
		<-masterDone
	}

	if len(master.value) == 0 {
		s.log.Info().Msg("Proceeding without m.cross_signing.master (not shared by verifying device)")
	}
	return crypto.CrossSigningSeeds{
		MasterKey:      master.value,
		SelfSigningKey: selfSigning.value,
		UserSigningKey: userSigning.value,
	}, megolmBackup.value, nil
}

func (s *Service) secretPushSignal(name id.Secret) <-chan struct{} {
	if s.verifier == nil {
		return nil
	}
	s.verifier.secretPushMu.Lock()
	defer s.verifier.secretPushMu.Unlock()
	if s.verifier.secretPushCh == nil {
		s.verifier.secretPushCh = make(map[id.Secret]chan struct{})
	}
	ch := s.verifier.secretPushCh[name]
	if ch == nil {
		ch = make(chan struct{})
		s.verifier.secretPushCh[name] = ch
	}
	return ch
}

func (s *Service) notifySecretPushed(name id.Secret) {
	if s.verifier == nil {
		return
	}
	s.verifier.secretPushMu.Lock()
	ch := s.verifier.secretPushCh[name]
	delete(s.verifier.secretPushCh, name)
	s.verifier.secretPushMu.Unlock()
	if ch != nil {
		close(ch)
	}
}

func (s *Service) handleSecretPush(ctx context.Context, _ *crypto.DecryptedOlmEvent, content *event.SecretPushEventContent) {
	if s.client == nil || s.client.Crypto == nil || content == nil {
		return
	}
	log := s.log.With().Stringer("secret", content.Name).Logger()
	valid, err := s.secretValidator(ctx, content.Name)
	if err != nil {
		log.Warn().Err(err).Msg("Failed to resolve validator for pushed secret")
		return
	}
	if valid == nil {
		log.Debug().Msg("Ignoring pushed secret with unrecognized name")
		return
	}
	data, err := decodeSecret(content.Secret)
	if err != nil || !valid(data) {
		log.Warn().Msg("Ignoring pushed secret that does not match the account's keys")
		return
	}
	if err = s.client.Crypto.CryptoStore.PutSecret(ctx, content.Name, base64.StdEncoding.EncodeToString(data)); err != nil {
		log.Warn().Err(err).Msg("Failed to store pushed secret")
		return
	}
	log.Info().Msg("Stored pushed secret")
	s.notifySecretPushed(content.Name)
}

func (s *Service) secretValidator(ctx context.Context, name id.Secret) (func([]byte) bool, error) {
	switch name {
	case id.SecretMegolmBackupV1:
		return isMegolmBackupKey, nil
	case id.SecretXSMaster, id.SecretXSSelfSigning, id.SecretXSUserSigning:
		pubkeys, err := s.client.Crypto.GetOwnCrossSigningPublicKeys(ctx)
		if err != nil || pubkeys == nil {
			return nil, err
		}
		switch name {
		case id.SecretXSMaster:
			return matchesSigningKey(pubkeys.MasterKey), nil
		case id.SecretXSSelfSigning:
			return matchesSigningKey(pubkeys.SelfSigningKey), nil
		case id.SecretXSUserSigning:
			return matchesSigningKey(pubkeys.UserSigningKey), nil
		}
	}
	return nil, nil
}

func (s *Service) loadStoredSecret(ctx context.Context, ws *wantedSecret) (bool, error) {
	secret, err := s.client.Crypto.CryptoStore.GetSecret(ctx, ws.name)
	if err != nil {
		return false, fmt.Errorf("read stored secret %s: %w", ws.name, err)
	}
	if secret == "" {
		return false, nil
	}
	data, err := decodeSecret(secret)
	if err != nil || !ws.valid(data) {
		return false, nil //nolint:nilerr // Ignore a malformed or stale stored secret so we request a fresh copy.
	}
	ws.value = data
	// Normalize padding in case the stored secret came from an unpadded sender.
	if padded := base64.StdEncoding.EncodeToString(data); secret != padded {
		if err = s.client.Crypto.CryptoStore.PutSecret(ctx, ws.name, padded); err != nil {
			return false, fmt.Errorf("store secret %s: %w", ws.name, err)
		}
	}
	return true, nil
}

func (s *Service) requestSecret(ctx context.Context, ws *wantedSecret) error {
	log := s.log.With().Stringer("secret", ws.name).Logger()
	policy := s.effectiveSecretRequestPolicy()
	totalCtx, cancelTotal := context.WithTimeout(ctx, policy.totalTimeout)
	defer cancelTotal()

	pushCh := s.secretPushSignal(ws.name)
	if ok, err := s.loadStoredSecret(totalCtx, ws); err != nil {
		return err
	} else if ok {
		log.Info().Msg("Loaded stored secret")
		return nil
	}

	// Give the verifying peer a moment after m.key.verification.done to publish
	// our cross-signing signature; peers drop m.secret.request arriving earlier.
	if policy.initialDelay > 0 {
		timer := time.NewTimer(policy.initialDelay)
		select {
		case <-timer.C:
		case <-pushCh:
			timer.Stop()
		case <-totalCtx.Done():
			timer.Stop()
			return fmt.Errorf("request secret %s: %w", ws.name, totalCtx.Err())
		}
	}

	for attempt := 0; ; attempt++ {
		pushCh = s.secretPushSignal(ws.name)
		if ok, err := s.loadStoredSecret(totalCtx, ws); err != nil {
			return err
		} else if ok {
			log.Info().Msg("Received secret")
			return nil
		}

		attemptTimeout := policy.attemptTimeout(attempt)
		if deadline, ok := totalCtx.Deadline(); ok {
			remaining := time.Until(deadline)
			if remaining <= 0 {
				return fmt.Errorf("request secret %s: %w", ws.name, context.DeadlineExceeded)
			}
			attemptTimeout = min(attemptTimeout, remaining)
		}

		attemptCtx, cancelAttempt := context.WithCancel(totalCtx)
		stopWatch := make(chan struct{})
		watchDone := make(chan struct{})
		go func() {
			defer close(watchDone)
			select {
			case <-pushCh:
				cancelAttempt()
			case <-stopWatch:
			}
		}()

		err := s.client.Crypto.GetOrRequestSecret(attemptCtx, ws.name, func(secret string) (bool, error) {
			data, err := decodeSecret(secret)
			if err != nil || !ws.valid(data) {
				log.Warn().Msg("Ignoring secret that does not match the account's keys")
				return false, nil //nolint:nilerr // Rejecting a bad secret keeps waiting for another device.
			}
			ws.value = data
			return true, nil
		}, attemptTimeout)
		close(stopWatch)
		<-watchDone
		cancelAttempt()

		if err == nil {
			// Other clients may send the secret unpadded; hicli reads it as padded base64.
			if err = s.client.Crypto.CryptoStore.PutSecret(totalCtx, ws.name, base64.StdEncoding.EncodeToString(ws.value)); err != nil {
				return fmt.Errorf("store secret %s: %w", ws.name, err)
			}
			log.Info().Int("attempt", attempt+1).Msg("Received secret")
			return nil
		}

		// A concurrent secret push cancels attemptCtx so we can pick up the stored secret immediately.
		if ok, loadErr := s.loadStoredSecret(totalCtx, ws); loadErr != nil {
			return loadErr
		} else if ok {
			log.Info().Msg("Received pushed secret")
			return nil
		}

		if totalCtx.Err() != nil {
			return fmt.Errorf("request secret %s: %w", ws.name, totalCtx.Err())
		}
		if errors.Is(err, context.DeadlineExceeded) {
			log.Debug().Int("attempt", attempt+1).Dur("attempt_timeout", attemptTimeout).Msg("Secret request timed out, retrying")
			continue
		}
		return fmt.Errorf("request secret %s: %w", ws.name, err)
	}
}

func (p secretRequestPolicy) attemptTimeout(attempt int) time.Duration {
	if len(p.attemptTimeouts) == 0 {
		return p.totalTimeout
	}
	if attempt >= len(p.attemptTimeouts) {
		return p.attemptTimeouts[len(p.attemptTimeouts)-1]
	}
	return p.attemptTimeouts[attempt]
}

// decodeSecret decodes base64 with or without padding.
func decodeSecret(secret string) ([]byte, error) {
	return base64.RawStdEncoding.DecodeString(strings.TrimRight(secret, "="))
}

func matchesSigningKey(want id.Ed25519) func(seed []byte) bool {
	return func(seed []byte) bool {
		key, err := olm.NewPKSigningFromSeed(seed)
		return err == nil && key.PublicKey() == want
	}
}

func isMegolmBackupKey(data []byte) bool {
	_, err := backup.MegolmBackupKeyFromBytes(data)
	return err == nil
}

// startVerifiedSession re-runs hicli's startup, which loads the keys and
// starts syncing.
func (s *Service) startVerifiedSession(ctx context.Context) error {
	s.stopToDevicePoll()
	if err := s.discardUnverifiedSyncToken(ctx); err != nil {
		s.syncToDevicePollState()
		return err
	}
	if err := s.client.Start(ctx); err != nil {
		s.syncToDevicePollState()
		return fmt.Errorf("restart session: %w", err)
	}
	if !s.client.VerificationState.IsVerified {
		s.syncToDevicePollState()
		return errors.New("device still unverified after loading secrets")
	}
	if s.onSessionReload != nil {
		go s.onSessionReload(context.Background())
	}
	return nil
}

// discardUnverifiedSyncToken forces the next sync to be a full one. A token
// saved while unverified comes from a sync without rooms.
func (s *Service) discardUnverifiedSyncToken(ctx context.Context) error {
	acc := s.client.Account
	if acc == nil || acc.NextBatch == "" || s.client.VerificationState.IsVerified || s.client.IsSyncing() {
		return nil
	}
	s.log.Info().Msg("Discarding sync token saved while unverified")
	if err := s.client.DB.Account.PutNextBatch(ctx, acc.UserID, ""); err != nil {
		return fmt.Errorf("clear sync token: %w", err)
	}
	acc.NextBatch = ""
	return nil
}
