// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/crypto/backup"
	"maunium.net/go/mautrix/crypto/verificationhelper"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func newVerificationPushTest(t *testing.T) (*Service, *crypto.OlmAccount, <-chan event.EncryptedEventContent) {
	t.Helper()
	ctx := t.Context()
	reset, err := NewEncryptionReset()
	if err != nil {
		t.Fatal(err)
	}
	sent := make(chan event.EncryptedEventContent, 4)
	svc, store := newVerificationTestService(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/keys/device_signing/upload"):
		case strings.HasSuffix(r.URL.Path, "/room_keys/version"):
			_ = json.NewEncoder(w).Encode(mautrix.RespRoomKeysVersion[backup.MegolmAuthData]{
				Algorithm: id.KeyBackupAlgorithmMegolmBackupV1,
				Version:   "1",
				AuthData:  backup.MegolmAuthData{PublicKey: id.Ed25519(base64.RawStdEncoding.EncodeToString(reset.backupKey.PublicKey().Bytes()))},
			})
			return
		case strings.Contains(r.URL.Path, "/sendToDevice/m.room.encrypted/"):
			var req struct {
				Messages map[id.UserID]map[id.DeviceID]event.EncryptedEventContent
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
				return
			}
			devices := req.Messages["@me:example.org"]
			msg, ok := devices["PEER"]
			if len(req.Messages) != 1 || len(devices) != 1 || !ok || msg.Algorithm != id.AlgorithmOlmV1 {
				t.Error("expected a single Olm message to PEER")
				return
			}
			select {
			case sent <- msg:
			default:
				t.Error("unexpected extra secret push")
			}
		default:
			t.Errorf("unexpected request: %s", r.URL.Path)
		}
		_, _ = w.Write([]byte("{}"))
	})
	mach := svc.client.Crypto
	if err := publishIdentity(ctx, mach, reset.identity, nil); err != nil {
		t.Fatal(err)
	}
	if err := storeLocalSecrets(ctx, store, reset.secrets()); err != nil {
		t.Fatal(err)
	}
	peer := setupTrustedPeerAccount(t, store)
	user := mach.Client.UserID
	if err := store.PutSignature(ctx, user, peer.SigningKey(), user, reset.identity.SelfSigningKey.PublicKey(), "verified"); err != nil {
		t.Fatal(err)
	}
	session := newTestOutboundSession(t, mach.GetAccount(), peer)
	if err := store.AddSession(ctx, peer.IdentityKey(), &crypto.OlmSession{Internal: session}); err != nil {
		t.Fatal(err)
	}
	svc.client.VerificationState.IsVerified = true
	return svc, peer, sent
}

func TestPushVerificationSecrets(t *testing.T) {
	svc, peer, sent := newVerificationPushTest(t)
	mach := svc.client.Crypto
	ctx := t.Context()
	if err := pushVerificationSecrets(ctx, mach, "PEER"); err != nil {
		t.Fatal(err)
	}
	checkSecretPushes(t, mach, peer, sent, id.SecretXSSelfSigning, id.SecretXSUserSigning, id.SecretMegolmBackupV1)
}

func checkSecretPushes(t *testing.T, mach *crypto.OlmMachine, peer *crypto.OlmAccount, sent <-chan event.EncryptedEventContent, names ...id.Secret) {
	t.Helper()
	want := make(map[id.Secret]bool)
	for _, name := range names {
		want[name] = true
	}
	var session *crypto.OlmSession
	for len(sent) > 0 {
		msg := <-sent
		ciphertext := msg.OlmCiphertext[peer.IdentityKey()]
		if session == nil {
			var err error
			session, err = peer.NewInboundSessionFrom(msg.SenderKey, ciphertext.Body)
			if err != nil {
				t.Fatal(err)
			}
		}
		data, err := session.Decrypt(ciphertext.Body, ciphertext.Type)
		if err != nil {
			t.Fatal(err)
		}
		var push struct {
			Type    string
			Content event.SecretPushEventContent
		}
		if err := json.Unmarshal(data, &push); err != nil {
			t.Fatal(err)
		}
		name := push.Content.Name
		if push.Type != event.ToDeviceSecretPush.Type || !want[name] {
			t.Fatalf("unexpected event %s for %s", push.Type, name)
		}
		if secret, err := mach.CryptoStore.GetSecret(t.Context(), name); err != nil || secret == "" || secret != push.Content.Secret {
			t.Fatalf("incorrect secret for %s: %v", name, err)
		}
		delete(want, name)
	}
	if len(want) != 0 {
		t.Fatalf("missing pushes: %v", want)
	}
}

func TestPushVerificationSecretsRejectsInvalidPeer(t *testing.T) {
	for _, tc := range []string{"self", "wildcard", "other user", "deleted", "blocked", "local trust only", "unsigned self-signing key"} {
		t.Run(tc, func(t *testing.T) {
			svc, _, sent := newVerificationPushTest(t)
			mach := svc.client.Crypto
			ctx := t.Context()
			user := mach.Client.UserID
			peer, err := mach.CryptoStore.GetDevice(ctx, user, "PEER")
			if err != nil || peer == nil {
				t.Fatalf("get peer: %v", err)
			}
			switch tc {
			case "self":
				mach.Client.DeviceID = peer.DeviceID
			case "wildcard":
				peer.DeviceID = "*"
				if err := mach.CryptoStore.PutDevice(ctx, user, peer); err != nil {
					t.Fatal(err)
				}
			case "other user":
				peer.UserID = "@other:example.org"
			case "deleted":
				peer.Deleted = true
			case "blocked":
				peer.Trust = id.TrustStateBlacklisted
			case "local trust only", "unsigned self-signing key":
				signer := mach.CrossSigningKeys.SelfSigningKey
				if tc == "unsigned self-signing key" {
					signer = mach.CrossSigningKeys.MasterKey
				}
				if _, err := mach.CryptoStore.DropSignaturesByKey(ctx, user, signer.PublicKey()); err != nil {
					t.Fatal(err)
				}
			}
			if err := pushVerificationSecrets(ctx, mach, peer.DeviceID); err == nil || len(sent) != 0 {
				t.Fatalf("sent %d pushes to invalid peer, err = %v", len(sent), err)
			}
		})
	}
}

func TestPushVerificationSecretsSkipsStaleKeys(t *testing.T) {
	svc, peer, sent := newVerificationPushTest(t)
	mach := svc.client.Crypto
	ctx := t.Context()
	stale, err := NewEncryptionReset()
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[id.Secret][]byte{
		id.SecretXSSelfSigning:  stale.identity.SelfSigningKey.Seed(),
		id.SecretMegolmBackupV1: stale.backupKey.Bytes(),
	} {
		if err := mach.CryptoStore.PutSecret(ctx, name, base64.StdEncoding.EncodeToString(data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := pushVerificationSecrets(ctx, mach, "PEER"); err == nil {
		t.Fatal("expected stale keys to be reported")
	}
	checkSecretPushes(t, mach, peer, sent, id.SecretXSUserSigning)
}

func TestVerificationDonePushesOnce(t *testing.T) {
	for _, tc := range []struct {
		method event.VerificationMethod
		phase  verificationhelper.VerificationState
	}{
		{event.VerificationMethodSAS, verificationhelper.VerificationStateSASMACExchanged},
		{event.VerificationMethodReciprocate, verificationhelper.VerificationStateOurQRScanned},
	} {
		t.Run(string(tc.method), func(t *testing.T) {
			svc, peer, sent := newVerificationPushTest(t)
			ctx := t.Context()
			txn := verificationhelper.VerificationTransaction{
				TransactionID: "txn", TheirUserID: svc.client.Client.UserID, TheirDeviceID: "PEER",
				VerificationState: tc.phase, SentOurDone: true,
				StartEventContent: &event.VerificationStartEventContent{Method: tc.method},
			}
			if err := svc.verifier.store.SaveVerificationTransaction(ctx, txn); err != nil {
				t.Fatal(err)
			}
			if tc.method == event.VerificationMethodSAS {
				// Ready arrived before StartSelfVerification recorded the transaction.
				svc.setVerification(state.Verification{TxnID: txn.TransactionID, Phase: state.VerificationWaiting})
				svc.verifier.ShowSAS(ctx, txn.TransactionID, nil, nil, nil)
			} else {
				svc.setVerification(state.Verification{TxnID: txn.TransactionID, DeviceID: txn.TheirDeviceID, Phase: state.VerificationConfirmed})
			}
			svc.routeToDevice(ctx, txn.TheirUserID, event.ToDeviceVerificationDone, json.RawMessage(`{"transaction_id":"txn"}`))
			if v := svc.currentVerification(); v.Phase != state.VerificationIdle {
				t.Fatalf("verification still active after done: %v", v.Phase)
			}
			svc.verifier.VerificationDone(ctx, txn.TransactionID, tc.method)
			svc.verifier.pushes.Wait()
			checkSecretPushes(t, svc.client.Crypto, peer, sent, id.SecretXSSelfSigning, id.SecretXSUserSigning, id.SecretMegolmBackupV1)
		})
	}
}

func TestVerificationDoneIgnoresUnrelatedAndCancelled(t *testing.T) {
	svc, _, sent := newVerificationPushTest(t)
	ctx := t.Context()
	svc.setVerification(state.Verification{TxnID: "shown", DeviceID: "PEER", Phase: state.VerificationConfirmed})
	svc.verifier.VerificationDone(ctx, "other", event.VerificationMethodSAS)
	if v := svc.currentVerification(); v.TxnID != "shown" {
		t.Fatal("unrelated completion cleared the active verification")
	}
	svc.verifier.VerificationCancelled(ctx, "shown", event.VerificationCancelCodeTimeout, "")
	svc.verifier.VerificationDone(ctx, "shown", event.VerificationMethodSAS)
	svc.verifier.pushes.Wait()
	if v := svc.currentVerification(); v.Phase != state.VerificationCancelled || len(sent) != 0 {
		t.Fatalf("phase = %v, sent %d pushes", v.Phase, len(sent))
	}
}

func TestVerificationDoneOnUnverifiedDeviceFetchesKeys(t *testing.T) {
	svc, _ := newVerificationTestService(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/keys/query") {
			t.Errorf("unexpected request from unverified device: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}"))
	})
	svc.setVerification(state.Verification{TxnID: "txn", DeviceID: "PEER", Phase: state.VerificationConfirmed})
	changes := make(chan state.Verification, 2)
	svc.onChange = func() { changes <- svc.currentVerification() }
	svc.verifier.VerificationDone(t.Context(), "txn", event.VerificationMethodSAS)
	for _, want := range []state.VerificationPhase{state.VerificationFinishing, state.VerificationCancelled} {
		select {
		case got := <-changes:
			if got.Phase != want || (want == state.VerificationCancelled && got.CancelKind != state.VerifyCancelKeyTransfer) {
				t.Fatalf("phase = %v, cancel kind = %v; expected key fetch followed by missing keys", got.Phase, got.CancelKind)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("did not reach phase %v", want)
		}
	}
}

type blockedSecretPush chan context.Context

func (started blockedSecretPush) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx := req.Context()
	select {
	case started <- ctx:
	case <-ctx.Done():
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestVerificationPushStopsWithSession(t *testing.T) {
	svc, _, _ := newVerificationPushTest(t)
	started := make(blockedSecretPush, 1)
	svc.client.Client.Client = &http.Client{Transport: started}
	verification := state.Verification{TxnID: "shown", DeviceID: "PEER", Phase: state.VerificationConfirmed}
	svc.setVerification(verification)
	batch, cancel := context.WithCancel(t.Context())
	old := svc.verifier
	old.VerificationDone(batch, "shown", event.VerificationMethodSAS)
	cancel()
	select {
	case ctx := <-started:
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > secretPushTimeout || ctx.Err() != nil {
			t.Fatalf("push should have a session deadline independent of the sync batch: %v", ctx.Err())
		}
		svc.stopVerification()
		if ctx.Err() == nil || svc.currentVerification().Phase != state.VerificationIdle {
			t.Fatal("session stop must cancel the push without reverting verification")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("push did not start")
	}
	svc.setVerification(verification)
	old.VerificationDone(t.Context(), "shown", event.VerificationMethodSAS)
	if !svc.currentVerification().Active() {
		t.Fatal("late completion from a stopped verifier cleared the new transaction")
	}
}
