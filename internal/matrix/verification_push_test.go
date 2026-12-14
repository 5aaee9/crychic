// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/crypto/backup"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func newVerificationPushTest(t *testing.T) (*crypto.OlmMachine, *crypto.OlmAccount, <-chan event.EncryptedEventContent) {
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
	return mach, peer, sent
}

func TestPushVerificationSecrets(t *testing.T) {
	mach, peer, sent := newVerificationPushTest(t)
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
			mach, _, sent := newVerificationPushTest(t)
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
	mach, peer, sent := newVerificationPushTest(t)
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
