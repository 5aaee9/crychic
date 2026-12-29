// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package trust

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/crypto/verificationhelper"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/state"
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

// verifier owns one client's verification helper, to-device poll, secret pushes
// and in-room events. Pushes and in-room events run in pushes until pushCtx ends.
// The helper can hold its transaction lock during callbacks, so callbacks must
// never call back into the helper synchronously.
type verifier struct {
	trust  *Trust
	helper *verificationhelper.VerificationHelper
	store  *lockedVerificationStore
	router mautrix.DispatchableSyncer

	secretPolicy secretRequestPolicy
	secretPushMu sync.Mutex
	secretPushCh map[id.Secret]chan struct{}
	pushCtx      context.Context
	cancelPushes context.CancelFunc
	pushes       sync.WaitGroup

	rooms roomVerifications

	pollMu     sync.Mutex
	pollCancel context.CancelFunc
	pollDone   chan struct{}
}

// Init prepares verification for the current client.
func (s *Trust) Init(ctx context.Context) error {
	router, ok := s.client().Client.Syncer.(mautrix.DispatchableSyncer)
	if !ok {
		return fmt.Errorf("init verification helper: syncer %T is not dispatchable", s.client().Client.Syncer)
	}
	store := newLockedVerificationStore()
	v := &verifier{
		trust:        s,
		router:       router,
		store:        store,
		secretPushCh: make(map[id.Secret]chan struct{}),
		rooms:        newRoomVerifications(),
	}
	v.helper = verificationhelper.NewVerificationHelper(s.client().Client, s.client().Crypto, store, v, true, s.host.ScansQRCodes(), true)

	if err := v.helper.Init(ctx); err != nil {
		return fmt.Errorf("init verification helper: %w", err)
	}

	// Make hicli include unhandled to-device events in SyncComplete.
	s.client().ToDeviceInSync.Store(true)
	v.pushCtx, v.cancelPushes = context.WithCancel(s.log.WithContext(context.Background()))
	s.verifier = v
	s.client().SetSecretPushReceiver(s.handleSecretPush)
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

func (s *Trust) hasSASStarted(ctx context.Context, txnID id.VerificationTransactionID) bool {
	if s.verifier == nil || s.verifier.store == nil {
		return false
	}
	txn, err := s.verifier.store.GetVerificationTransaction(ctx, txnID)
	return err == nil && isSASInProgress(txn.VerificationState)
}

func (s *Trust) dispatchVerificationEvent(ctx context.Context, evt *event.Event) {
	s.verifier.router.Dispatch(ctx, evt)
	if evt.Type.Type != event.ToDeviceVerificationStart.Type {
		return
	}
	start, txnID := evt.Content.AsVerificationStart(), verificationTxnID(evt)
	if start == nil || start.Method != event.VerificationMethodSAS || txnID == "" {
		return
	}
	if !s.hasSASStarted(ctx, txnID) {
		return
	}
	// VerificationHelper accepts incoming SAS starts without a UI callback;
	// leave the QR screen once the peer has switched the transaction to SAS.
	s.updateVerification(txnID, func(v *state.Verification) {
		if v.Phase.OffersQRCode() {
			v.Phase = state.VerificationWaiting
		}
	})
}

// RouteToDevice passes one to-device verification event to the helper.
func (s *Trust) RouteToDevice(ctx context.Context, sender id.UserID, evtType event.Type, raw jsontext.Value) {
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

// SyncPollState starts the to-device poll while this device is logged
// in but unverified, and stops it otherwise. hicli does not sync before the
// device is verified, so without the poll no verification event would arrive.
func (s *Trust) SyncPollState() {
	vs := s.client().VerificationState
	if s.client().IsLoggedIn() && vs.StateChecked && !vs.IsVerified && !s.client().IsSyncing() {
		s.startToDevicePoll()
	} else {
		s.StopPoll()
	}
}

func (s *Trust) startToDevicePoll() {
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

// Stop ends polling and pushing. Call it before hicli closes the crypto store.
func (s *Trust) Stop() {
	v := s.verifier
	v.secretPushMu.Lock()
	v.cancelPushes()
	v.secretPushMu.Unlock()
	s.StopPoll()
	v.pushes.Wait()
}

// StopPoll stops the poll and waits for it to exit, so the caller can
// start hicli's sync without two consumers of the to-device stream.
func (s *Trust) StopPoll() {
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

// runToDevicePoll long-polls /sync for to-device events only via hicli.
func (s *Trust) runToDevicePoll(ctx context.Context) {
	s.client().PollToDeviceEvents(ctx, hicli.ToDevicePollHandlers{
		OnDecrypted: func(ctx context.Context, decrypted *crypto.DecryptedOlmEvent) {
			s.RouteToDevice(ctx, decrypted.Sender, decrypted.Type, decrypted.Content.VeryRaw)
		},
		OnVerification: s.dispatchVerificationEvent,
	})
}

// StartSelfVerification asks the user's other devices to verify this device.
func (s *Trust) StartSelfVerification(ctx context.Context) error {
	if s.client().Account == nil {
		return mxerr.ErrNotLoggedIn
	}
	if s.currentVerification().Active() {
		return ErrVerifyInProgress
	}
	txnID, err := s.verifier.helper.StartVerification(ctx, s.client().Account.UserID)
	if err != nil {
		return err
	}
	s.setVerification(state.Verification{TxnID: txnID, Phase: state.VerificationWaiting})
	return nil
}

// AcceptVerification accepts the incoming verification request.
func (s *Trust) AcceptVerification(ctx context.Context) error {
	v := s.currentVerification()
	if v.Phase != state.VerificationIncoming {
		return ErrVerifyNoRequest
	}
	s.updateVerification(v.TxnID, func(v *state.Verification) { v.Phase = state.VerificationWaiting })
	if err := s.acceptVerification(ctx, v); err != nil {
		s.updateVerification(v.TxnID, func(v *state.Verification) { v.Phase = state.VerificationIncoming })
		return err
	}
	return nil
}

func (s *Trust) acceptVerification(ctx context.Context, v state.Verification) error {
	if v.UserID != "" {
		if err := s.fetchIdentity(ctx, v.UserID); err != nil {
			return err
		}
	}
	if err := s.verifier.helper.AcceptVerification(ctx, v.TxnID); err != nil {
		return err
	}
	if v.RoomID != "" {
		s.verifier.rooms.closeRequest(id.EventID(v.TxnID))
	}
	return nil
}

// ConfirmVerification tells the other device that the emoji match.
func (s *Trust) ConfirmVerification(ctx context.Context) error {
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

// StartEmojiVerification switches from the QR codes to comparing emoji.
func (s *Trust) StartEmojiVerification(ctx context.Context) error {
	v := s.currentVerification()
	if !v.Phase.OffersQRCode() || !v.EmojiAvailable {
		return ErrVerifyEmojiUnavailable
	}
	if err := s.verifier.helper.StartSAS(ctx, v.TxnID); err != nil && !s.hasSASStarted(ctx, v.TxnID) {
		return err
	}
	s.updateVerification(v.TxnID, func(v *state.Verification) {
		if v.Phase.OffersQRCode() {
			v.Phase = state.VerificationWaiting
		}
	})
	return nil
}

// ScanQRCode verifies the other device by data, the QR code it shows.
func (s *Trust) ScanQRCode(ctx context.Context, data []byte) error {
	v := s.currentVerification()
	if !v.Phase.OffersQRCode() || !v.ScanAvailable {
		return ErrVerifyWrongCode
	}
	if code, err := verificationhelper.NewQRCodeFromBytes(data); err != nil || code.TransactionID != v.TxnID {
		return ErrVerifyWrongCode
	}
	if err := s.verifier.helper.HandleScannedQRData(ctx, data); err != nil {
		// A code with other keys cancels the verification, whose screen says why.
		if !s.currentVerification().Active() {
			return nil
		}
		return err
	}
	// The helper reports completion synchronously when the other device confirmed first.
	s.updateVerification(v.TxnID, func(v *state.Verification) {
		if v.Phase.OffersQRCode() {
			v.Phase = state.VerificationScanned
		}
	})
	return nil
}

// ConfirmQRScan tells the other device that it reported a successful scan.
func (s *Trust) ConfirmQRScan(ctx context.Context) error {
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
func (s *Trust) CancelVerification(ctx context.Context, mismatch bool) error {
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
	if v.RoomID != "" {
		s.verifier.rooms.closeRequest(id.EventID(v.TxnID))
	}
	s.setVerification(state.Verification{})
	err := s.verifier.helper.CancelVerification(ctx, v.TxnID, code, reason)
	if errors.Is(err, verificationhelper.ErrUnknownVerificationTransaction) {
		return nil
	}
	return err
}

// DismissVerification hides a cancelled verification.
func (s *Trust) DismissVerification() {
	if s.currentVerification().Active() {
		return
	}
	s.setVerification(state.Verification{})
}

func (s *Trust) currentVerification() state.Verification {
	var v state.Verification
	s.store.WithRLock(func(st *state.Store) { v = st.Verification })
	return v
}

func (s *Trust) setVerification(v state.Verification) {
	s.store.WithDomainLock(state.DomainAccount, func(st *state.Store) { st.Verification = v })
	s.host.Notify()
}

// updateVerification applies fn only if txnID is still the shown verification.
func (s *Trust) updateVerification(txnID id.VerificationTransactionID, fn func(v *state.Verification)) {
	matched := false
	s.store.WithTrackedLock(func(st *state.Store) {
		if st.Verification.TxnID == txnID {
			fn(&st.Verification)
			st.MarkDirtyLocked(state.DomainAccount)
			matched = true
		}
	})
	if matched {
		s.host.Notify()
	}
}

func (c *verifier) VerificationRequested(ctx context.Context, txnID id.VerificationTransactionID, from id.UserID, fromDevice id.DeviceID) {
	s := c.trust
	dismiss := func() {
		go func() { _ = c.helper.DismissVerification(context.WithoutCancel(ctx), txnID) }()
	}
	if s.currentVerification().Active() {
		dismiss()
		return
	}
	v := state.Verification{
		TxnID:    txnID,
		Phase:    state.VerificationIncoming,
		Incoming: true,
		DeviceID: fromDevice,
	}
	if from != s.client().Client.UserID {
		request := c.rooms.request(id.EventID(txnID))
		if request == nil {
			// Other users must ask in a room.
			dismiss()
			return
		}
		v.UserID, v.RoomID = from, request.RoomID
		s.setVerification(v)
		return
	}
	s.setVerification(v)
	go s.resolveVerificationDeviceName(context.WithoutCancel(ctx), txnID, from, fromDevice)
}

func (c *verifier) VerificationReady(ctx context.Context, txnID id.VerificationTransactionID, otherDeviceID id.DeviceID, supportsSAS, supportsScanQRCode bool, qrCode *verificationhelper.QRCode) {
	s := c.trust
	if s.currentVerification().UserID == "" {
		go s.resolveVerificationDeviceName(context.WithoutCancel(ctx), txnID, s.client().Client.UserID, otherDeviceID)
	}
	if qrCode != nil || supportsScanQRCode {
		// Let the users scan a code, or switch to emoji with StartEmojiVerification.
		s.updateVerification(txnID, func(v *state.Verification) {
			v.Phase = state.VerificationScanQR
			if qrCode != nil {
				v.Phase = state.VerificationShowQR
				v.QRCode = qrCode.Bytes()
			}
			v.DeviceID = otherDeviceID
			v.ScanAvailable = supportsScanQRCode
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
	c.trust.updateVerification(txnID, func(v *state.Verification) { v.Phase = state.VerificationConfirmScan })
}

func (c *verifier) ShowSAS(ctx context.Context, txnID id.VerificationTransactionID, emojis []rune, emojiDescriptions []string, decimals []int) {
	sas := make([]state.SASEmoji, len(emojis))
	for i, r := range emojis {
		sas[i] = state.SASEmoji{Emoji: string(r)}
		if i < len(emojiDescriptions) {
			sas[i].Description = emojiDescriptions[i]
		}
	}
	c.trust.updateVerification(txnID, func(v *state.Verification) {
		// An early ready event can miss the UI state. Recover the peer before
		// the helper deletes the transaction at completion.
		if v.DeviceID == "" {
			txn, err := c.store.GetVerificationTransaction(ctx, txnID)
			if err == nil && txn.TheirUserID == c.trust.client().Client.UserID {
				v.DeviceID = txn.TheirDeviceID
			}
		}
		v.Phase = state.VerificationCompare
		v.Emojis = sas
		v.Decimals = decimals
	})
}

func (c *verifier) VerificationCancelled(_ context.Context, txnID id.VerificationTransactionID, code event.VerificationCancelCode, _ string) {
	s := c.trust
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

func (c *verifier) VerificationDone(ctx context.Context, txnID id.VerificationTransactionID, _ event.VerificationMethod) {
	if txnID == "" {
		return
	}
	s := c.trust
	if v := s.currentVerification(); v.TxnID == txnID && v.UserID != "" {
		s.finishUserVerification(ctx, v)
		return
	}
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
		if !s.client().VerificationState.IsVerified {
			v.Phase = state.VerificationFinishing
			finishLocal = true
			return
		}
		peer := v.DeviceID
		*v = state.Verification{}
		if peer != "" {
			c.startSecretPush(s.client().Crypto, peer)
		}
	})
	if finishLocal {
		go s.finishSelfVerificationInto(txnID)
	}
}

func (s *Trust) resolveVerificationDeviceName(ctx context.Context, txnID id.VerificationTransactionID, userID id.UserID, deviceID id.DeviceID) {
	if deviceID == "" {
		return
	}
	device, err := s.client().Crypto.GetOrFetchDevice(ctx, userID, deviceID)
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
