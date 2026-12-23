// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package trust

import (
	"context"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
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
	"crychic/internal/hicli/database"
	"crychic/internal/state"
)

func TestParseToDeviceVerificationRequest(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	s, _ := newVerificationTest(t, nil)
	cb := s.verifier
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
	t.Parallel()
	s := newTestTrust(nil)
	s.setVerification(state.Verification{TxnID: "t", Phase: state.VerificationIncoming, Incoming: true})
	(&verifier{trust: s}).VerificationCancelled(context.Background(), "t", event.VerificationCancelCodeAccepted, "")
	if v := s.currentVerification(); v.Phase != state.VerificationIdle {
		t.Fatalf("request accepted on another device should disappear, got %+v", v)
	}
}

func TestCrossSigningSecretAcceptsUnpaddedBase64(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	s := newTestTrust(nil)
	s.setVerification(state.Verification{TxnID: "t", Phase: state.VerificationShowQR, QRCode: []byte("MATRIX")})
	(&verifier{trust: s}).QRCodeScanned(context.Background(), "t")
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

type testHost struct {
	notify  func()
	ignored id.UserID
	scansQR bool
}

func (h *testHost) Notify() {
	if h.notify != nil {
		h.notify()
	}
}
func (*testHost) StoreLocalAccount(*database.Account) {}
func (*testHost) LoggingOut() bool                    { return false }
func (h *testHost) ScansQRCodes() bool                { return h.scansQR }
func (*testHost) Reload(context.Context)              {}
func (h *testHost) IsIgnored(userID id.UserID) bool   { return userID == h.ignored }
func (*testHost) UpdateAccountData(context.Context, string, func(jsontext.Value) (any, bool, error)) error {
	return nil
}

func newTestTrust(client *hicli.HiClient) *Trust {
	return New(&testHost{}, func() *hicli.HiClient { return client }, state.NewStore(), zerolog.Nop())
}

func newVerificationTest(t *testing.T, handler http.HandlerFunc) (*Trust, *crypto.MemoryStore) {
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

	s := newTestTrust(&hicli.HiClient{Client: cli, Crypto: mach})
	if err := s.Init(context.Background()); err != nil {
		t.Fatal(err)
	}
	return s, cstore
}

func seedReadyQRTransaction(t *testing.T, s *Trust, txnID id.VerificationTransactionID, stateVal verificationhelper.VerificationState) {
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
	t.Parallel()
	s, _ := newVerificationTest(t, nil)
	const txnID = id.VerificationTransactionID("txn-peer-sas")
	seedReadyQRTransaction(t, s, txnID, verificationhelper.VerificationStateReady)

	raw := []byte(`{"transaction_id":"txn-peer-sas","from_device":"PEER","method":"m.sas.v1","key_agreement_protocols":["curve25519-hkdf-sha256"],"hashes":["sha256"],"message_authentication_codes":["hkdf-hmac-sha256.v2"],"short_authentication_string":["emoji","decimal"]}`)
	s.RouteToDevice(context.Background(), "@me:example.org", event.ToDeviceVerificationStart, raw)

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
	t.Parallel()
	s, _ := newVerificationTest(t, nil)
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
	t.Parallel()
	s, _ := newVerificationTest(t, nil)
	const txnID = id.VerificationTransactionID("txn-bad-device")
	seedReadyQRTransaction(t, s, txnID, verificationhelper.VerificationStateReady)

	raw := []byte(`{"transaction_id":"txn-bad-device","from_device":"OTHER_DEVICE","method":"m.sas.v1","key_agreement_protocols":["curve25519-hkdf-sha256"],"hashes":["sha256"],"message_authentication_codes":["hkdf-hmac-sha256.v2"],"short_authentication_string":["emoji"]}`)
	s.RouteToDevice(context.Background(), "@me:example.org", event.ToDeviceVerificationStart, raw)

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

func encryptOlmToDeviceForTest(t *testing.T, target *Trust, peerAcc *crypto.OlmAccount, evtType event.Type, content any) *event.Event {
	t.Helper()
	mach := target.client().Crypto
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
	if err := json.UnmarshalRead(r.Body, &body); err != nil {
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
	t.Parallel()
	ssk, err := olm.NewPKSigning()
	if err != nil {
		t.Fatal(err)
	}
	var attempts atomic.Int32
	var svc *Trust
	var peerAcc *crypto.OlmAccount
	svc, cstore := newVerificationTest(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/sendToDevice/m.secret.request/") {
			if req := parseSecretRequestBody(t, r); req != nil && req.Action == event.SecretRequestRequest {
				// The first attempt's timeout covers sending it, so on a busy
				// machine its request may arrive after the second one.
				if attempts.Add(1) >= 2 {
					reqID := req.RequestID
					go func() {
						evt := encryptOlmToDeviceForTest(t, svc, peerAcc, event.ToDeviceSecretSend, event.SecretSendEventContent{
							RequestID: reqID,
							Secret:    base64.RawStdEncoding.EncodeToString(ssk.Seed()),
						})
						svc.client().Crypto.HandleEncryptedEvent(context.Background(), evt)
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
		totalTimeout:    20 * time.Second,
		attemptTimeouts: []time.Duration{30 * time.Millisecond, 2 * time.Second},
	}

	ws := &wantedSecret{name: id.SecretXSSelfSigning, valid: matchesSigningKey(ssk.PublicKey())}
	if err := svc.requestSecret(context.Background(), ws); err != nil {
		t.Fatalf("requestSecret failed after retry: %v", err)
	}
	if got := attempts.Load(); got < 2 {
		t.Fatalf("attempts = %d, want a retry", got)
	}
	if stored, err := cstore.GetSecret(context.Background(), id.SecretXSSelfSigning); err != nil || stored != base64.StdEncoding.EncodeToString(ssk.Seed()) {
		t.Fatalf("stored secret = %q, err = %v", stored, err)
	}
}

func TestRequestSecretTimesOutAfterTotalBudget(t *testing.T) {
	t.Parallel()
	ssk, err := olm.NewPKSigning()
	if err != nil {
		t.Fatal(err)
	}
	var attempts atomic.Int32
	svc, _ := newVerificationTest(t, func(w http.ResponseWriter, r *http.Request) {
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
		totalTimeout:    time.Second,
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
	t.Parallel()
	ssk, err := olm.NewPKSigning()
	if err != nil {
		t.Fatal(err)
	}
	requested := make(chan struct{}, 1)
	svc, cstore := newVerificationTest(t, func(w http.ResponseWriter, r *http.Request) {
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
		totalTimeout:    time.Minute,
		attemptTimeouts: []time.Duration{30 * time.Second},
	}

	go func() {
		<-requested
		evt := encryptOlmToDeviceForTest(t, svc, peerAcc, event.ToDeviceSecretPush, event.SecretPushEventContent{
			Name:   id.SecretXSSelfSigning,
			Secret: base64.RawStdEncoding.EncodeToString(ssk.Seed()),
		})
		svc.client().Crypto.HandleEncryptedEvent(context.Background(), evt)
	}()

	start := time.Now()
	ws := &wantedSecret{name: id.SecretXSSelfSigning, valid: matchesSigningKey(ssk.PublicKey())}
	if err := svc.requestSecret(context.Background(), ws); err != nil {
		t.Fatalf("requestSecret with push failed: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 15*time.Second {
		t.Fatalf("requestSecret took %v, expected immediate wakeup on secret push", elapsed)
	}
	if stored, err := cstore.GetSecret(context.Background(), id.SecretXSSelfSigning); err != nil || stored != base64.StdEncoding.EncodeToString(ssk.Seed()) {
		t.Fatalf("stored secret = %q, err = %v", stored, err)
	}
}

func TestHandleSecretPushRejectsMismatchedKey(t *testing.T) {
	t.Parallel()
	wantKey, err := olm.NewPKSigning()
	if err != nil {
		t.Fatal(err)
	}
	wrongKey, err := olm.NewPKSigning()
	if err != nil {
		t.Fatal(err)
	}
	svc, cstore := newVerificationTest(t, nil)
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
	svc.client().Crypto.HandleEncryptedEvent(context.Background(), evt)

	if stored, err := cstore.GetSecret(context.Background(), id.SecretXSSelfSigning); err != nil || stored != "" {
		t.Fatalf("mismatched pushed secret was stored: %q (err=%v)", stored, err)
	}
}

func TestVerificationReadyOffersScanningTheirCode(t *testing.T) {
	t.Parallel()
	s, _ := newVerificationTest(t, nil)
	cb := s.verifier
	ctx := context.Background()

	s.setVerification(state.Verification{TxnID: "scan", Phase: state.VerificationWaiting})
	cb.VerificationReady(ctx, "scan", "PEER", true, true, nil)
	if v := s.currentVerification(); v.Phase != state.VerificationScanQR || !v.ScanAvailable || !v.EmojiAvailable || v.QRCode != nil {
		t.Fatalf("a peer that only shows a code: %+v", v)
	}

	qr := verificationhelper.NewQRCode(verificationhelper.QRCodeModeCrossSigning, "both", [32]byte{1}, [32]byte{2})
	s.setVerification(state.Verification{TxnID: "both", Phase: state.VerificationWaiting})
	cb.VerificationReady(ctx, "both", "PEER", false, true, qr)
	if v := s.currentVerification(); v.Phase != state.VerificationShowQR || !v.ScanAvailable || v.EmojiAvailable || len(v.QRCode) == 0 {
		t.Fatalf("a peer that shows and scans codes: %+v", v)
	}
}

func TestScanQRCodeRefusesOtherCodes(t *testing.T) {
	t.Parallel()
	s, _ := newVerificationTest(t, nil)
	ctx := context.Background()
	const txnID = id.VerificationTransactionID("txn-scan")
	seedReadyQRTransaction(t, s, txnID, verificationhelper.VerificationStateReady)

	other := verificationhelper.NewQRCode(verificationhelper.QRCodeModeSelfVerifyingMasterKeyTrusted, "txn-other", [32]byte{1}, [32]byte{2})
	if err := s.ScanQRCode(ctx, other.Bytes()); !errors.Is(err, ErrVerifyWrongCode) {
		t.Fatalf("scanning without a code to scan: %v, want ErrVerifyWrongCode", err)
	}
	s.updateVerification(txnID, func(v *state.Verification) { v.ScanAvailable = true })
	for name, data := range map[string][]byte{
		"text":                 []byte("https://matrix.to/#/@bob:example.org"),
		"no bytes":             nil,
		"another verification": other.Bytes(),
	} {
		if err := s.ScanQRCode(ctx, data); !errors.Is(err, ErrVerifyWrongCode) {
			t.Errorf("%s: ScanQRCode = %v, want ErrVerifyWrongCode", name, err)
		}
	}
	if v := s.currentVerification(); v.Phase != state.VerificationShowQR {
		t.Fatalf("a wrong code changed the verification: %+v", v)
	}
}

func TestScanQRCodeVerifiesTheOtherDevice(t *testing.T) {
	t.Parallel()
	s, _ := newVerificationTest(t, nil)
	ctx := context.Background()
	mach := s.client().Crypto
	keys, err := mach.GenerateCrossSigningKeys()
	if err != nil {
		t.Fatal(err)
	}
	mach.CrossSigningKeys = keys
	const txnID = id.VerificationTransactionID("txn-scan-ok")
	seedReadyQRTransaction(t, s, txnID, verificationhelper.VerificationStateReady)
	s.updateVerification(txnID, func(v *state.Verification) { v.ScanAvailable = true })

	// The other device trusts the master key and names this device's key.
	var master, device [32]byte
	copy(master[:], keys.PublicKeys().MasterKey.Bytes())
	copy(device[:], mach.OwnIdentity().SigningKey.Bytes())
	code := verificationhelper.NewQRCode(verificationhelper.QRCodeModeSelfVerifyingMasterKeyTrusted, txnID, master, device)
	if err := s.ScanQRCode(ctx, code.Bytes()); err != nil {
		t.Fatalf("ScanQRCode: %v", err)
	}
	if v := s.currentVerification(); v.Phase != state.VerificationScanned {
		t.Fatalf("phase = %v, want VerificationScanned", v.Phase)
	}
	txn, err := s.verifier.store.GetVerificationTransaction(ctx, txnID)
	if err != nil || txn.VerificationState != verificationhelper.VerificationStateTheirQRScanned || !txn.SentOurDone {
		t.Fatalf("txn = %+v, %v; want their code scanned and our done sent", txn, err)
	}
}
