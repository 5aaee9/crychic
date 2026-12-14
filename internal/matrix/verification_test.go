// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/crypto/olm"
	"maunium.net/go/mautrix/crypto/verificationhelper"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli"
	"crychic/internal/state"
)

func TestParseToDeviceVerificationRequest(t *testing.T) {
	raw := []byte(`{"transaction_id":"txn1","from_device":"PHONE","methods":["m.sas.v1"],"timestamp":1}`)
	evt, err := parseToDeviceEvent("@me:example.org", event.Type{Type: "m.key.verification.request"}, raw)
	if err != nil {
		t.Fatal(err)
	}
	if evt.Type != event.ToDeviceVerificationRequest {
		t.Fatalf("type = %v, want to-device verification request", evt.Type)
	}
	req := evt.Content.AsVerificationRequest()
	if req.TransactionID != "txn1" || req.FromDevice != "PHONE" {
		t.Fatalf("parsed request = %+v", req)
	}
}

func TestVerificationCallbacksOnlyTouchShownTransaction(t *testing.T) {
	s := &Service{store: state.NewStore()}
	cb := (*verificationCallbacks)(s)
	ctx := context.Background()
	const shown, other = id.VerificationTransactionID("shown"), id.VerificationTransactionID("other")
	s.setVerification(state.Verification{TxnID: shown, Phase: state.VerificationWaiting})

	cb.ShowSAS(ctx, other, []rune{'🐶'}, []string{"Dog"}, nil)
	if v := s.currentVerification(); v.Phase != state.VerificationWaiting || len(v.Emojis) != 0 {
		t.Fatalf("unrelated transaction changed state: %+v", v)
	}

	cb.ShowSAS(ctx, shown, []rune{'🐶', '🔑'}, []string{"Dog", "Key"}, []int{1, 2, 3})
	v := s.currentVerification()
	if v.Phase != state.VerificationCompare || len(v.Emojis) != 2 || v.Emojis[1] != (state.SASEmoji{Emoji: "🔑", Description: "Key"}) {
		t.Fatalf("after ShowSAS: %+v", v)
	}

	cb.VerificationCancelled(ctx, shown, event.VerificationCancelCodeTimeout, "")
	if v := s.currentVerification(); v.Phase != state.VerificationCancelled || v.CancelKind != state.VerifyCancelTimeout {
		t.Fatalf("after timeout: %+v", v)
	}
}

func TestVerificationAcceptedElsewhereClearsState(t *testing.T) {
	s := &Service{store: state.NewStore()}
	s.setVerification(state.Verification{TxnID: "t", Phase: state.VerificationIncoming, Incoming: true})
	(*verificationCallbacks)(s).VerificationCancelled(context.Background(), "t", event.VerificationCancelCodeAccepted, "")
	if v := s.currentVerification(); v.Phase != state.VerificationIdle {
		t.Fatalf("request accepted on another device should disappear, got %+v", v)
	}
}

func TestToDevicePollFilterExcludesAllRooms(t *testing.T) {
	var f mautrix.Filter
	if err := json.Unmarshal([]byte(toDevicePollFilter), &f); err != nil {
		t.Fatal(err)
	}
	if f.Room == nil || f.Room.Rooms == nil || len(f.Room.Rooms) != 0 {
		t.Fatalf("room filter must list no rooms: %+v", f.Room)
	}
	// Servers validate room IDs in the room filter and reject wildcards.
	if len(f.Room.NotRooms) != 0 {
		t.Fatalf("room filter must not use not_rooms: %v", f.Room.NotRooms)
	}
}

func TestCrossSigningSecretAcceptsUnpaddedBase64(t *testing.T) {
	key, err := olm.NewPKSigning()
	if err != nil {
		t.Fatal(err)
	}
	other, err := olm.NewPKSigning()
	if err != nil {
		t.Fatal(err)
	}
	matches := matchesSigningKey(key.PublicKey())
	for name, secret := range map[string]string{
		"padded":   base64.StdEncoding.EncodeToString(key.Seed()),
		"unpadded": base64.RawStdEncoding.EncodeToString(key.Seed()),
	} {
		seed, err := decodeSecret(secret)
		if err != nil || !matches(seed) {
			t.Fatalf("%s seed for the published key was rejected: %v", name, err)
		}
	}
	if matchesSigningKey(other.PublicKey())(key.Seed()) {
		t.Fatal("seed for a different key was accepted")
	}
	if _, err := decodeSecret("not base64!"); err == nil {
		t.Fatal("malformed secret was accepted")
	}
}

func TestQRCodeScannedAsksForConfirmation(t *testing.T) {
	s := &Service{store: state.NewStore()}
	s.setVerification(state.Verification{TxnID: "t", Phase: state.VerificationShowQR, QRCode: []byte("MATRIX")})
	(*verificationCallbacks)(s).QRCodeScanned(context.Background(), "t")
	if v := s.currentVerification(); v.Phase != state.VerificationConfirmScan {
		t.Fatalf("after scan: %+v", v)
	}
}

type noopCryptoHelper struct{}

func (noopCryptoHelper) Init(context.Context) error { return nil }
func (noopCryptoHelper) Encrypt(context.Context, id.RoomID, event.Type, any) (*event.EncryptedEventContent, error) {
	return nil, nil
}
func (noopCryptoHelper) Decrypt(context.Context, *event.Event) (*event.Event, error) {
	return nil, nil
}
func (noopCryptoHelper) WaitForSession(context.Context, id.RoomID, id.SenderKey, id.SessionID, time.Duration) bool {
	return false
}
func (noopCryptoHelper) RequestSession(context.Context, id.RoomID, id.SenderKey, id.SessionID, id.UserID, id.DeviceID) {
}

func newVerificationTestService(t *testing.T, handler http.HandlerFunc) (*Service, *crypto.MemoryStore) {
	t.Helper()
	if handler == nil {
		handler = func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("{}"))
		}
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	cli, err := mautrix.NewClient(srv.URL, "@me:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}
	cli.DeviceID = "CRYCHIC"
	cli.Syncer = mautrix.NewDefaultSyncer()
	cli.Crypto = noopCryptoHelper{}

	cstore := crypto.NewMemoryStore(nil)
	if err := cstore.PutDevice(context.Background(), "@me:example.org", &id.Device{
		UserID:      "@me:example.org",
		DeviceID:    "PEER",
		IdentityKey: "peer-curve",
		SigningKey:  "peer-ed",
	}); err != nil {
		t.Fatal(err)
	}
	log := zerolog.Nop()
	mach := crypto.NewOlmMachine(cli, &log, cstore, nil)
	if err := mach.Load(context.Background()); err != nil {
		t.Fatal(err)
	}

	s := &Service{
		store: state.NewStore(),
		log:   log,
		client: &hicli.HiClient{
			Client: cli,
			Crypto: mach,
		},
	}
	if err := s.initVerification(context.Background()); err != nil {
		t.Fatal(err)
	}
	return s, cstore
}

func seedReadyQRTransaction(t *testing.T, s *Service, txnID id.VerificationTransactionID, stateVal verificationhelper.VerificationState) {
	t.Helper()
	err := s.verifier.store.SaveVerificationTransaction(context.Background(), verificationhelper.VerificationTransaction{
		ExpirationTime:    jsontime.UnixMilli{Time: time.Now().Add(10 * time.Minute)},
		VerificationState: stateVal,
		TransactionID:     txnID,
		TheirUserID:       "@me:example.org",
		TheirDeviceID:     "PEER",
		TheirSupportedMethods: []event.VerificationMethod{
			event.VerificationMethodSAS,
			event.VerificationMethodQRCodeScan,
			event.VerificationMethodReciprocate,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	s.setVerification(state.Verification{
		TxnID:          txnID,
		Phase:          state.VerificationShowQR,
		DeviceID:       "PEER",
		QRCode:         []byte("MATRIX"),
		EmojiAvailable: true,
	})
}

func TestPeerSASStartLeavesQRCodeScreen(t *testing.T) {
	s, _ := newVerificationTestService(t, nil)
	const txnID = id.VerificationTransactionID("txn-peer-sas")
	seedReadyQRTransaction(t, s, txnID, verificationhelper.VerificationStateReady)

	raw := []byte(`{"transaction_id":"txn-peer-sas","from_device":"PEER","method":"m.sas.v1","key_agreement_protocols":["curve25519-hkdf-sha256"],"hashes":["sha256"],"message_authentication_codes":["hkdf-hmac-sha256.v2"],"short_authentication_string":["emoji","decimal"]}`)
	s.routeToDevice(context.Background(), "@me:example.org", event.ToDeviceVerificationStart, raw)

	txn, err := s.verifier.store.GetVerificationTransaction(context.Background(), txnID)
	if err != nil {
		t.Fatalf("get txn: %v", err)
	}
	if txn.VerificationState != verificationhelper.VerificationStateSASAccepted {
		t.Fatalf("txn state = %v, want sas_accepted", txn.VerificationState)
	}
	if v := s.currentVerification(); v.Phase != state.VerificationWaiting {
		t.Fatalf("phase = %v, want VerificationWaiting", v.Phase)
	}
}

func TestStartEmojiVerificationToleratesPeerAlreadyStartedSAS(t *testing.T) {
	s, _ := newVerificationTestService(t, nil)
	const txnID = id.VerificationTransactionID("txn-race")
	seedReadyQRTransaction(t, s, txnID, verificationhelper.VerificationStateSASAccepted)

	if err := s.StartEmojiVerification(context.Background()); err != nil {
		t.Fatalf("StartEmojiVerification returned error after peer already started SAS: %v", err)
	}
	if v := s.currentVerification(); v.Phase != state.VerificationWaiting {
		t.Fatalf("phase = %v, want VerificationWaiting", v.Phase)
	}
}

func TestInvalidPeerSASStartDoesNotOverrideCancelled(t *testing.T) {
	s, _ := newVerificationTestService(t, nil)
	const txnID = id.VerificationTransactionID("txn-bad-device")
	seedReadyQRTransaction(t, s, txnID, verificationhelper.VerificationStateReady)

	raw := []byte(`{"transaction_id":"txn-bad-device","from_device":"OTHER_DEVICE","method":"m.sas.v1","key_agreement_protocols":["curve25519-hkdf-sha256"],"hashes":["sha256"],"message_authentication_codes":["hkdf-hmac-sha256.v2"],"short_authentication_string":["emoji"]}`)
	s.routeToDevice(context.Background(), "@me:example.org", event.ToDeviceVerificationStart, raw)

	if v := s.currentVerification(); v.Phase != state.VerificationCancelled {
		t.Fatalf("phase = %v, want VerificationCancelled", v.Phase)
	}
}

func newTestOutboundSession(t *testing.T, sender, recipient *crypto.OlmAccount) olm.Session {
	t.Helper()
	recipient.Internal.GenOneTimeKeys(1)
	otks, err := recipient.Internal.OneTimeKeys()
	if err != nil {
		t.Fatal(err)
	}
	var otk id.Curve25519
	for _, k := range otks {
		otk = k
		break
	}
	if otk == "" {
		t.Fatal("no one-time key generated")
	}
	sess, err := sender.Internal.NewOutboundSession(recipient.IdentityKey(), otk)
	if err != nil {
		t.Fatal(err)
	}
	return sess
}

func encryptOlmToDeviceForTest(t *testing.T, target *Service, peerAcc *crypto.OlmAccount, evtType event.Type, content any) *event.Event {
	t.Helper()
	mach := target.client.Crypto
	sess := newTestOutboundSession(t, peerAcc, mach.GetAccount())
	payload, err := json.Marshal(map[string]any{
		"type":           evtType.Type,
		"content":        content,
		"sender":         "@me:example.org",
		"sender_device":  "PEER",
		"recipient":      "@me:example.org",
		"recipient_keys": map[string]any{"ed25519": mach.OwnIdentity().SigningKey},
		"keys":           map[string]any{"ed25519": peerAcc.SigningKey()},
	})
	if err != nil {
		t.Fatal(err)
	}
	msgType, body, err := sess.Encrypt(payload)
	if err != nil {
		t.Fatal(err)
	}
	enc := &event.EncryptedEventContent{
		Algorithm: id.AlgorithmOlmV1,
		SenderKey: peerAcc.IdentityKey(),
		OlmCiphertext: event.OlmCiphertexts{
			mach.OwnIdentity().IdentityKey: {Type: msgType, Body: string(body)},
		},
	}
	return &event.Event{
		Sender:  "@me:example.org",
		Type:    event.ToDeviceEncrypted,
		Content: event.Content{Parsed: enc},
	}
}

func setupTrustedPeerAccount(t *testing.T, cstore *crypto.MemoryStore) *crypto.OlmAccount {
	t.Helper()
	peerAcc := crypto.NewOlmAccount()
	if err := cstore.PutDevice(context.Background(), "@me:example.org", &id.Device{
		UserID:      "@me:example.org",
		DeviceID:    "PEER",
		IdentityKey: peerAcc.IdentityKey(),
		SigningKey:  peerAcc.SigningKey(),
		Trust:       id.TrustStateVerified,
	}); err != nil {
		t.Fatal(err)
	}
	return peerAcc
}

func parseSecretRequestBody(t *testing.T, r *http.Request) *event.SecretRequestEventContent {
	t.Helper()
	var body struct {
		Messages map[id.UserID]map[id.DeviceID]event.SecretRequestEventContent `json:"messages"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		t.Fatalf("decode sendToDevice: %v", err)
	}
	for _, devs := range body.Messages {
		for _, c := range devs {
			return &c
		}
	}
	return nil
}

func TestRequestSecretRetriesAfterTimeout(t *testing.T) {
	ssk, err := olm.NewPKSigning()
	if err != nil {
		t.Fatal(err)
	}
	var attempts atomic.Int32
	var svc *Service
	var peerAcc *crypto.OlmAccount
	svc, cstore := newVerificationTestService(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/sendToDevice/m.secret.request/") {
			if req := parseSecretRequestBody(t, r); req != nil && req.Action == event.SecretRequestRequest {
				if attempts.Add(1) == 2 {
					reqID := req.RequestID
					go func() {
						evt := encryptOlmToDeviceForTest(t, svc, peerAcc, event.ToDeviceSecretSend, event.SecretSendEventContent{
							RequestID: reqID,
							Secret:    base64.RawStdEncoding.EncodeToString(ssk.Seed()),
						})
						svc.client.Crypto.HandleEncryptedEvent(context.Background(), evt)
					}()
				}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}"))
	})
	peerAcc = setupTrustedPeerAccount(t, cstore)
	svc.verifier.secretPolicy = secretRequestPolicy{
		initialDelay:    5 * time.Millisecond,
		totalTimeout:    time.Second,
		attemptTimeouts: []time.Duration{30 * time.Millisecond, 200 * time.Millisecond},
	}

	ws := &wantedSecret{name: id.SecretXSSelfSigning, valid: matchesSigningKey(ssk.PublicKey())}
	if err := svc.requestSecret(context.Background(), ws); err != nil {
		t.Fatalf("requestSecret failed after retry: %v", err)
	}
	if got := attempts.Load(); got != 2 {
		t.Fatalf("attempts = %d, want 2", got)
	}
	if stored, err := cstore.GetSecret(context.Background(), id.SecretXSSelfSigning); err != nil || stored != base64.StdEncoding.EncodeToString(ssk.Seed()) {
		t.Fatalf("stored secret = %q, err = %v", stored, err)
	}
}

func TestRequestSecretTimesOutAfterTotalBudget(t *testing.T) {
	ssk, err := olm.NewPKSigning()
	if err != nil {
		t.Fatal(err)
	}
	var attempts atomic.Int32
	svc, _ := newVerificationTestService(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/sendToDevice/m.secret.request/") {
			if req := parseSecretRequestBody(t, r); req != nil && req.Action == event.SecretRequestRequest {
				attempts.Add(1)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}"))
	})
	svc.verifier.secretPolicy = secretRequestPolicy{
		initialDelay:    5 * time.Millisecond,
		totalTimeout:    90 * time.Millisecond,
		attemptTimeouts: []time.Duration{25 * time.Millisecond, 25 * time.Millisecond},
	}

	ws := &wantedSecret{name: id.SecretXSSelfSigning, valid: matchesSigningKey(ssk.PublicKey())}
	err = svc.requestSecret(context.Background(), ws)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want DeadlineExceeded", err)
	}
	if got := attempts.Load(); got < 2 {
		t.Fatalf("attempts = %d, want >= 2", got)
	}
}

func TestRequestSecretAcceptsPushedSecretImmediately(t *testing.T) {
	ssk, err := olm.NewPKSigning()
	if err != nil {
		t.Fatal(err)
	}
	requested := make(chan struct{}, 1)
	svc, cstore := newVerificationTestService(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/sendToDevice/m.secret.request/") {
			if req := parseSecretRequestBody(t, r); req != nil && req.Action == event.SecretRequestRequest {
				select {
				case requested <- struct{}{}:
				default:
				}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}"))
	})
	peerAcc := setupTrustedPeerAccount(t, cstore)
	if err := cstore.PutCrossSigningKey(context.Background(), "@me:example.org", id.XSUsageMaster, ssk.PublicKey()); err != nil {
		t.Fatal(err)
	}
	if err := cstore.PutCrossSigningKey(context.Background(), "@me:example.org", id.XSUsageSelfSigning, ssk.PublicKey()); err != nil {
		t.Fatal(err)
	}
	svc.verifier.secretPolicy = secretRequestPolicy{
		initialDelay:    5 * time.Millisecond,
		totalTimeout:    2 * time.Second,
		attemptTimeouts: []time.Duration{time.Second},
	}

	go func() {
		<-requested
		evt := encryptOlmToDeviceForTest(t, svc, peerAcc, event.ToDeviceSecretPush, event.SecretPushEventContent{
			Name:   id.SecretXSSelfSigning,
			Secret: base64.RawStdEncoding.EncodeToString(ssk.Seed()),
		})
		svc.client.Crypto.HandleEncryptedEvent(context.Background(), evt)
	}()

	start := time.Now()
	ws := &wantedSecret{name: id.SecretXSSelfSigning, valid: matchesSigningKey(ssk.PublicKey())}
	if err := svc.requestSecret(context.Background(), ws); err != nil {
		t.Fatalf("requestSecret with push failed: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("requestSecret took %v, expected immediate wakeup on secret push", elapsed)
	}
	if stored, err := cstore.GetSecret(context.Background(), id.SecretXSSelfSigning); err != nil || stored != base64.StdEncoding.EncodeToString(ssk.Seed()) {
		t.Fatalf("stored secret = %q, err = %v", stored, err)
	}
}

func TestHandleSecretPushRejectsMismatchedKey(t *testing.T) {
	wantKey, err := olm.NewPKSigning()
	if err != nil {
		t.Fatal(err)
	}
	wrongKey, err := olm.NewPKSigning()
	if err != nil {
		t.Fatal(err)
	}
	svc, cstore := newVerificationTestService(t, nil)
	peerAcc := setupTrustedPeerAccount(t, cstore)
	if err := cstore.PutCrossSigningKey(context.Background(), "@me:example.org", id.XSUsageMaster, wantKey.PublicKey()); err != nil {
		t.Fatal(err)
	}
	if err := cstore.PutCrossSigningKey(context.Background(), "@me:example.org", id.XSUsageSelfSigning, wantKey.PublicKey()); err != nil {
		t.Fatal(err)
	}

	evt := encryptOlmToDeviceForTest(t, svc, peerAcc, event.ToDeviceSecretPush, event.SecretPushEventContent{
		Name:   id.SecretXSSelfSigning,
		Secret: base64.StdEncoding.EncodeToString(wrongKey.Seed()),
	})
	svc.client.Crypto.HandleEncryptedEvent(context.Background(), evt)

	if stored, err := cstore.GetSecret(context.Background(), id.SecretXSSelfSigning); err != nil || stored != "" {
		t.Fatalf("mismatched pushed secret was stored: %q (err=%v)", stored, err)
	}
}
