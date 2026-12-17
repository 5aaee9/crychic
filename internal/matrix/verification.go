// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto/verificationhelper"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// toDevicePollFilter limits a /sync response to to-device events, device list
// changes and one-time key counts. Room IDs allow no wildcard, so an empty
// rooms list excludes all rooms; mautrix.RoomFilter would omit it.
const toDevicePollFilter = `{"presence":{"not_types":["*"]},"account_data":{"not_types":["*"]},"room":{"rooms":[]}}`

const (
	toDevicePollTimeout    = 30 * time.Second
	toDevicePollMaxBackoff = 30 * time.Second
)

// lockedVerificationStore serializes access to the in-memory transaction store
// so StartEmojiVerification and event dispatch can inspect transaction state
// alongside VerificationHelper.
type lockedVerificationStore struct {
	mu    sync.Mutex
	inner verificationhelper.VerificationStore
}

func newLockedVerificationStore() *lockedVerificationStore {
	return &lockedVerificationStore{inner: verificationhelper.NewInMemoryVerificationStore()}
}

func (s *lockedVerificationStore) DeleteVerification(ctx context.Context, txnID id.VerificationTransactionID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inner.DeleteVerification(ctx, txnID)
}

func (s *lockedVerificationStore) GetVerificationTransaction(ctx context.Context, txnID id.VerificationTransactionID) (verificationhelper.VerificationTransaction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inner.GetVerificationTransaction(ctx, txnID)
}

func (s *lockedVerificationStore) SaveVerificationTransaction(ctx context.Context, txn verificationhelper.VerificationTransaction) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inner.SaveVerificationTransaction(ctx, txn)
}

func (s *lockedVerificationStore) FindVerificationTransactionForUserDevice(ctx context.Context, userID id.UserID, deviceID id.DeviceID) (verificationhelper.VerificationTransaction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inner.FindVerificationTransactionForUserDevice(ctx, userID, deviceID)
}

func (s *lockedVerificationStore) GetAllVerificationTransactions(ctx context.Context) ([]verificationhelper.VerificationTransaction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inner.GetAllVerificationTransactions(ctx)
}

// verifier owns one client's verification helper, to-device poll and secret pushes.
// The helper can hold its transaction lock during callbacks, so callbacks must
// never call back into the helper synchronously.
type verifier struct {
	service *Service
	helper  *verificationhelper.VerificationHelper
	store   *lockedVerificationStore
	router  mautrix.DispatchableSyncer

	secretPolicy secretRequestPolicy
	secretPushMu sync.Mutex
	secretPushCh map[id.Secret]chan struct{}
	pushCtx      context.Context
	cancelPushes context.CancelFunc
	pushes       sync.WaitGroup

	pollMu     sync.Mutex
	pollCancel context.CancelFunc
	pollDone   chan struct{}
}

func (s *Service) initVerification(ctx context.Context) error {
	router, ok := s.client.Client.Syncer.(mautrix.DispatchableSyncer)
	if !ok {
		return fmt.Errorf("init verification helper: syncer %T is not dispatchable", s.client.Client.Syncer)
	}
	store := newLockedVerificationStore()
	v := &verifier{
		service:      s,
		router:       router,
		store:        store,
		secretPushCh: make(map[id.Secret]chan struct{}),
	}
	v.helper = verificationhelper.NewVerificationHelper(s.client.Client, s.client.Crypto, store, v, true, false, true)

	if err := v.helper.Init(ctx); err != nil {
		return fmt.Errorf("init verification helper: %w", err)
	}

	// Make hicli include unhandled to-device events in SyncComplete.
	s.client.ToDeviceInSync.Store(true)
	v.pushCtx, v.cancelPushes = context.WithCancel(s.log.WithContext(context.Background()))
	s.verifier = v
	s.client.Crypto.SecretPushReceiver = s.handleSecretPush
	return nil
}

func isVerificationEventType(t event.Type) bool {
	return strings.HasPrefix(t.Type, "m.key.verification.")
}

func isSASInProgress(st verificationhelper.VerificationState) bool {
	switch st {
	case verificationhelper.VerificationStateSASStarted,
		verificationhelper.VerificationStateSASAccepted,
		verificationhelper.VerificationStateSASKeysExchanged,
		verificationhelper.VerificationStateSASMACExchanged:
		return true
	default:
		return false
	}
}

func (s *Service) hasSASStarted(ctx context.Context, txnID id.VerificationTransactionID) bool {
	if s.verifier == nil || s.verifier.store == nil {
		return false
	}
	txn, err := s.verifier.store.GetVerificationTransaction(ctx, txnID)
	return err == nil && isSASInProgress(txn.VerificationState)
}

func (s *Service) dispatchVerificationEvent(ctx context.Context, evt *event.Event) {
	s.verifier.router.Dispatch(ctx, evt)
	if evt.Type != event.ToDeviceVerificationStart {
		return
	}
	start := evt.Content.AsVerificationStart()
	if start == nil || start.Method != event.VerificationMethodSAS || start.TransactionID == "" {
		return
	}
	if !s.hasSASStarted(ctx, start.TransactionID) {
		return
	}
	// VerificationHelper accepts incoming SAS starts without a UI callback;
	// leave the QR screen once the peer has switched the transaction to SAS.
	s.updateVerification(start.TransactionID, func(v *state.Verification) {
		if v.Phase == state.VerificationShowQR {
			v.Phase = state.VerificationWaiting
		}
	})
}

// routeToDevice passes one to-device verification event to the helper.
func (s *Service) routeToDevice(ctx context.Context, sender id.UserID, evtType event.Type, raw jsontext.Value) {
	if !isVerificationEventType(evtType) {
		return
	}
	evt, err := parseToDeviceEvent(sender, evtType, raw)
	if err != nil {
		s.log.Warn().Err(err).Str("event_type", evtType.Type).Msg("Dropping unparseable verification event")
		return
	}
	s.dispatchVerificationEvent(ctx, evt)
}

func parseToDeviceEvent(sender id.UserID, evtType event.Type, raw jsontext.Value) (*event.Event, error) {
	evtType.Class = event.ToDeviceEventType
	evt := &event.Event{
		Sender:  sender,
		Type:    evtType,
		Content: event.Content{VeryRaw: raw},
	}
	if err := evt.Content.ParseRaw(evtType); err != nil && !errors.Is(err, event.ErrContentAlreadyParsed) {
		return nil, err
	}
	return evt, nil
}

// syncToDevicePollState starts the to-device poll while this device is logged
// in but unverified, and stops it otherwise. hicli does not sync before the
// device is verified, so without the poll no verification event would arrive.
func (s *Service) syncToDevicePollState() {
	vs := s.client.VerificationState
	if s.client.IsLoggedIn() && vs.StateChecked && !vs.IsVerified && !s.client.IsSyncing() {
		s.startToDevicePoll()
	} else {
		s.stopToDevicePoll()
	}
}

func (s *Service) startToDevicePoll() {
	v := s.verifier
	v.pollMu.Lock()
	defer v.pollMu.Unlock()
	for v.pollDone != nil && v.pollCancel == nil {
		done := v.pollDone
		v.pollMu.Unlock()
		<-done
		v.pollMu.Lock()
	}
	if v.pollCancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(s.log.WithContext(context.Background()))
	done := make(chan struct{})
	v.pollCancel, v.pollDone = cancel, done
	go func() {
		s.runToDevicePoll(ctx)
		v.pollMu.Lock()
		v.pollCancel, v.pollDone = nil, nil
		close(done)
		v.pollMu.Unlock()
	}()
}

// Stop polling and pushing before hicli closes the crypto store.
func (s *Service) stopVerification() {
	v := s.verifier
	v.secretPushMu.Lock()
	v.cancelPushes()
	v.secretPushMu.Unlock()
	s.stopToDevicePoll()
	v.pushes.Wait()
}

// stopToDevicePoll stops the poll and waits for it to exit, so the caller can
// start hicli's sync without two consumers of the to-device stream.
func (s *Service) stopToDevicePoll() {
	v := s.verifier
	v.pollMu.Lock()
	cancel, done := v.pollCancel, v.pollDone
	v.pollCancel = nil
	v.pollMu.Unlock()
	if done == nil {
		return
	}
	if cancel != nil {
		cancel()
	}
	warn := time.AfterFunc(5*time.Second, func() { s.log.Warn().Msg("Still waiting for to-device polling to stop") })
	defer warn.Stop()
	<-done
}

// runToDevicePoll long-polls /sync for to-device events only. The since token
// stays in memory: persisting it would make hicli's first real sync skip rooms.
func (s *Service) runToDevicePoll(ctx context.Context) {
	log := s.log.With().Str("component", "to_device_poll").Logger()
	log.Info().Msg("Polling to-device events while unverified")
	defer log.Info().Msg("Stopped polling to-device events")
	since := ""
	backoff := time.Second
	for ctx.Err() == nil {
		resp, err := s.client.Client.FullSyncRequest(ctx, mautrix.ReqSync{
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
		s.processPolledSync(ctx, resp)
	}
}

func (s *Service) processPolledSync(ctx context.Context, resp *mautrix.RespSync) {
	mach := s.client.Crypto
	mach.HandleDeviceLists(ctx, &resp.DeviceLists, "")
	for _, evt := range resp.ToDevice.Events {
		evt.Type.Class = event.ToDeviceEventType
		if err := evt.Content.ParseRaw(evt.Type); err != nil && !errors.Is(err, event.ErrContentAlreadyParsed) {
			continue
		}
		switch {
		case evt.Type == event.ToDeviceEncrypted:
			if decrypted := mach.HandleEncryptedEvent(ctx, evt); decrypted != nil {
				s.routeToDevice(ctx, decrypted.Sender, decrypted.Type, decrypted.Content.VeryRaw)
			}
		case isVerificationEventType(evt.Type):
			s.dispatchVerificationEvent(ctx, evt)
		default:
			mach.HandleToDeviceEvent(ctx, evt)
		}
	}
	mach.HandleOTKCountsAndFallbackKeys(ctx, &resp.DeviceOTKCount, resp.FallbackKeys)
	mach.MarkOlmHashSavePoint(ctx)
}

// StartSelfVerification asks the user's other devices to verify this device.
func (s *Service) StartSelfVerification(ctx context.Context) error {
	if s.client.Account == nil {
		return ErrNotLoggedIn
	}
	if s.currentVerification().Active() {
		return ErrVerifyInProgress
	}
	txnID, err := s.verifier.helper.StartVerification(ctx, s.client.Account.UserID)
	if err != nil {
		return err
	}
	s.setVerification(state.Verification{TxnID: txnID, Phase: state.VerificationWaiting})
	return nil
}

// AcceptVerification accepts the incoming verification request.
func (s *Service) AcceptVerification(ctx context.Context) error {
	v := s.currentVerification()
	if v.Phase != state.VerificationIncoming {
		return ErrVerifyNoRequest
	}
	s.updateVerification(v.TxnID, func(v *state.Verification) { v.Phase = state.VerificationWaiting })
	if err := s.verifier.helper.AcceptVerification(ctx, v.TxnID); err != nil {
		s.updateVerification(v.TxnID, func(v *state.Verification) { v.Phase = state.VerificationIncoming })
		return err
	}
	return nil
}

// ConfirmVerification tells the other device that the emoji match.
func (s *Service) ConfirmVerification(ctx context.Context) error {
	v := s.currentVerification()
	if v.Phase != state.VerificationCompare {
		return ErrVerifyNothingConfirm
	}
	if err := s.verifier.helper.ConfirmSAS(ctx, v.TxnID); err != nil {
		return err
	}
	// ConfirmSAS reports completion synchronously when the other device confirmed first.
	s.updateVerification(v.TxnID, func(v *state.Verification) {
		if v.Phase == state.VerificationCompare {
			v.Phase = state.VerificationConfirmed
		}
	})
	return nil
}

// StartEmojiVerification switches from the QR code to comparing emoji.
func (s *Service) StartEmojiVerification(ctx context.Context) error {
	v := s.currentVerification()
	if v.Phase != state.VerificationShowQR || !v.EmojiAvailable {
		return ErrVerifyEmojiUnavailable
	}
	if err := s.verifier.helper.StartSAS(ctx, v.TxnID); err != nil && !s.hasSASStarted(ctx, v.TxnID) {
		return err
	}
	s.updateVerification(v.TxnID, func(v *state.Verification) {
		if v.Phase == state.VerificationShowQR {
			v.Phase = state.VerificationWaiting
		}
	})
	return nil
}

// ConfirmQRScan tells the other device that it reported a successful scan.
func (s *Service) ConfirmQRScan(ctx context.Context) error {
	v := s.currentVerification()
	if v.Phase != state.VerificationConfirmScan {
		return ErrVerifyNothingConfirm
	}
	if err := s.verifier.helper.ConfirmQRCodeScanned(ctx, v.TxnID); err != nil {
		return err
	}
	s.updateVerification(v.TxnID, func(v *state.Verification) {
		if v.Phase == state.VerificationConfirmScan {
			v.Phase = state.VerificationConfirmed
		}
	})
	return nil
}

// CancelVerification cancels the current verification. mismatch tells the
// other device that the emoji or the scan did not match.
func (s *Service) CancelVerification(ctx context.Context, mismatch bool) error {
	v := s.currentVerification()
	if !v.Active() {
		return nil
	}
	code, reason := event.VerificationCancelCodeUser, "The user cancelled the verification."
	switch {
	case mismatch && v.Phase == state.VerificationConfirmScan:
		code, reason = event.VerificationCancelCodeKeyMismatch, "The other device did not confirm the scan."
	case mismatch:
		code, reason = event.VerificationCancelCodeSASMismatch, "The emoji did not match."
	}
	s.setVerification(state.Verification{})
	err := s.verifier.helper.CancelVerification(ctx, v.TxnID, code, reason)
	if errors.Is(err, verificationhelper.ErrUnknownVerificationTransaction) {
		return nil
	}
	return err
}

// DismissVerification hides a cancelled verification.
func (s *Service) DismissVerification() {
	if s.currentVerification().Active() {
		return
	}
	s.setVerification(state.Verification{})
}

func (s *Service) currentVerification() state.Verification {
	var v state.Verification
	s.store.WithRLock(func(st *state.Store) { v = st.Verification })
	return v
}

func (s *Service) setVerification(v state.Verification) {
	s.store.WithLock(func(st *state.Store) { st.Verification = v })
	s.notify()
}

// updateVerification applies fn only if txnID is still the shown verification.
func (s *Service) updateVerification(txnID id.VerificationTransactionID, fn func(v *state.Verification)) {
	matched := false
	s.store.WithLock(func(st *state.Store) {
		if st.Verification.TxnID == txnID {
			fn(&st.Verification)
			matched = true
		}
	})
	if matched {
		s.notify()
	}
}

func (c *verifier) VerificationRequested(ctx context.Context, txnID id.VerificationTransactionID, from id.UserID, fromDevice id.DeviceID) {
	s := c.service
	if from != s.client.Account.UserID || s.currentVerification().Active() {
		// Only self-verification is supported, and only one at a time.
		go func() { _ = c.helper.DismissVerification(context.WithoutCancel(ctx), txnID) }()
		return
	}
	s.setVerification(state.Verification{
		TxnID:    txnID,
		Phase:    state.VerificationIncoming,
		Incoming: true,
		DeviceID: fromDevice,
	})
	go s.resolveVerificationDeviceName(context.WithoutCancel(ctx), txnID, from, fromDevice)
}

func (c *verifier) VerificationReady(ctx context.Context, txnID id.VerificationTransactionID, otherDeviceID id.DeviceID, supportsSAS, _ bool, qrCode *verificationhelper.QRCode) {
	s := c.service
	go s.resolveVerificationDeviceName(context.WithoutCancel(ctx), txnID, s.client.Account.UserID, otherDeviceID)
	if qrCode != nil {
		// Let the user scan, or switch to emoji with StartEmojiVerification.
		s.updateVerification(txnID, func(v *state.Verification) {
			v.Phase = state.VerificationShowQR
			v.DeviceID = otherDeviceID
			v.QRCode = qrCode.Bytes()
			v.EmojiAvailable = supportsSAS
		})
		return
	}
	// The ready event can arrive before StartSelfVerification has recorded the
	// transaction, so the SAS start below must not depend on this update.
	s.updateVerification(txnID, func(v *state.Verification) {
		v.Phase = state.VerificationWaiting
		v.DeviceID = otherDeviceID
	})
	if !supportsSAS {
		go func() {
			_ = c.helper.CancelVerification(context.WithoutCancel(ctx), txnID, event.VerificationCancelCodeUnknownMethod, "No common verification method.")
			s.updateVerification(txnID, func(v *state.Verification) {
				v.Phase = state.VerificationCancelled
				v.CancelKind = state.VerifyCancelUnsupported
			})
		}()
		return
	}
	// Both sides may start SAS at once; the helper resolves that per spec.
	// StartSAS fails harmlessly when the other device started first.
	go func() {
		if err := c.helper.StartSAS(context.WithoutCancel(ctx), txnID); err != nil {
			s.log.Debug().Err(err).Msg("Not starting SAS")
		}
	}()
}

func (c *verifier) QRCodeScanned(_ context.Context, txnID id.VerificationTransactionID) {
	c.service.updateVerification(txnID, func(v *state.Verification) { v.Phase = state.VerificationConfirmScan })
}

func (c *verifier) ShowSAS(ctx context.Context, txnID id.VerificationTransactionID, emojis []rune, emojiDescriptions []string, decimals []int) {
	sas := make([]state.SASEmoji, len(emojis))
	for i, r := range emojis {
		sas[i] = state.SASEmoji{Emoji: string(r)}
		if i < len(emojiDescriptions) {
			sas[i].Description = emojiDescriptions[i]
		}
	}
	c.service.updateVerification(txnID, func(v *state.Verification) {
		// An early ready event can miss the UI state. Recover the peer before
		// the helper deletes the transaction at completion.
		if v.DeviceID == "" {
			txn, err := c.store.GetVerificationTransaction(ctx, txnID)
			if err == nil && txn.TheirUserID == c.service.client.Client.UserID {
				v.DeviceID = txn.TheirDeviceID
			}
		}
		v.Phase = state.VerificationCompare
		v.Emojis = sas
		v.Decimals = decimals
	})
}

func (c *verifier) VerificationCancelled(_ context.Context, txnID id.VerificationTransactionID, code event.VerificationCancelCode, _ string) {
	s := c.service
	if code == event.VerificationCancelCodeAccepted {
		// Another of the user's devices took over this request.
		s.updateVerification(txnID, func(v *state.Verification) { *v = state.Verification{} })
		return
	}
	s.updateVerification(txnID, func(v *state.Verification) {
		v.Phase = state.VerificationCancelled
		v.CancelKind = cancelKindForCode(code)
	})
}

func (c *verifier) VerificationDone(_ context.Context, txnID id.VerificationTransactionID, _ event.VerificationMethod) {
	if txnID == "" {
		return
	}
	s := c.service
	var finishLocal bool
	s.updateVerification(txnID, func(v *state.Verification) {
		if !v.Active() || v.Phase == state.VerificationFinishing {
			return
		}
		// Serialize admission with shutdown, including late callbacks from a
		// helper whose client has already been replaced after logout.
		c.secretPushMu.Lock()
		defer c.secretPushMu.Unlock()
		if c.pushCtx.Err() != nil {
			return
		}
		if !s.client.VerificationState.IsVerified {
			v.Phase = state.VerificationFinishing
			finishLocal = true
			return
		}
		peer := v.DeviceID
		*v = state.Verification{}
		if peer != "" {
			c.startSecretPush(s.client.Crypto, peer)
		}
	})
	if finishLocal {
		go s.finishSelfVerificationInto(txnID)
	}
}

func (s *Service) resolveVerificationDeviceName(ctx context.Context, txnID id.VerificationTransactionID, userID id.UserID, deviceID id.DeviceID) {
	if deviceID == "" {
		return
	}
	device, err := s.client.Crypto.GetOrFetchDevice(ctx, userID, deviceID)
	if err != nil || device == nil || device.Name == "" {
		return
	}
	s.updateVerification(txnID, func(v *state.Verification) {
		if v.DeviceID == deviceID {
			v.DeviceName = device.Name
		}
	})
}

func cancelKindForCode(code event.VerificationCancelCode) state.VerificationCancelKind {
	switch code {
	case event.VerificationCancelCodeTimeout:
		return state.VerifyCancelTimeout
	case event.VerificationCancelCodeSASMismatch, event.VerificationCancelCodeKeyMismatch, event.VerificationCancelCodeCommitmentMismatch:
		return state.VerifyCancelMismatch
	case event.VerificationCancelCodeUser:
		return state.VerifyCancelUser
	default:
		return state.VerifyCancelOther
	}
}
