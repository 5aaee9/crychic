// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
