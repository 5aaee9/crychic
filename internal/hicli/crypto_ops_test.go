// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto/backup"
	"maunium.net/go/mautrix/crypto/olm"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func TestSendKeysTrustPreservesKeyRequestPolicy(t *testing.T) {
	h, ctx, _ := leftClient(t)
	h.Crypto.Client = h.Client
	peer := &id.Device{UserID: h.Client.UserID, DeviceID: "OTHER"}
	for _, send := range []id.TrustState{id.TrustStateUnset, id.TrustStateCrossSignedUntrusted, id.TrustStateUnset} {
		h.SetSendKeysTrust(send)
		if h.Crypto.SendKeysMinTrust != send {
			t.Fatalf("send threshold = %v, want %v", h.Crypto.SendKeysMinTrust, send)
		}
		rejection := h.Crypto.AllowKeyShare(ctx, peer, event.RequestedKeyInfo{})
		if rejection == nil || rejection.Code != event.RoomKeyWithheldUnverified {
			t.Fatalf("send=%v: expected unverified device rejection, got %v", send, rejection)
		}
	}
}

func TestVerificationSecretsAndPreload(t *testing.T) {
	h, ctx, _ := leftClient(t)
	h.Crypto.Client = h.Client
	if err := h.Crypto.Load(ctx); err != nil {
		t.Fatal(err)
	}

	if h.HasLocalVerificationSecrets(ctx) || h.HasLoadedPrivateKeys() {
		t.Fatal("fresh client unexpectedly has verification secrets")
	}

	master, err := olm.NewPKSigning()
	if err != nil {
		t.Fatal(err)
	}
	ssk, err := olm.NewPKSigning()
	if err != nil {
		t.Fatal(err)
	}
	usk, err := olm.NewPKSigning()
	if err != nil {
		t.Fatal(err)
	}
	backupKey, err := backup.NewMegolmBackupKey()
	if err != nil {
		t.Fatal(err)
	}

	if err := h.CryptoStore.PutCrossSigningKey(ctx, h.Account.UserID, id.XSUsageMaster, master.PublicKey()); err != nil {
		t.Fatal(err)
	}
	if err := h.CryptoStore.PutCrossSigningKey(ctx, h.Account.UserID, id.XSUsageSelfSigning, ssk.PublicKey()); err != nil {
		t.Fatal(err)
	}
	if err := h.CryptoStore.PutCrossSigningKey(ctx, h.Account.UserID, id.XSUsageUserSigning, usk.PublicKey()); err != nil {
		t.Fatal(err)
	}

	// Store the 3 non-master secrets (Element X style) and verify preload populates keys.
	for name, raw := range map[id.Secret][]byte{
		id.SecretXSSelfSigning:  ssk.Seed(),
		id.SecretXSUserSigning:  usk.Seed(),
		id.SecretMegolmBackupV1: backupKey.Bytes(),
	} {
		if err := h.PutStoredSecret(ctx, name, base64.StdEncoding.EncodeToString(raw)); err != nil {
			t.Fatalf("PutStoredSecret(%s): %v", name, err)
		}
	}
	if !h.HasLocalVerificationSecrets(ctx) {
		t.Fatal("HasLocalVerificationSecrets = false, want true")
	}

	h.PreloadStoredCrossSigningSecrets(ctx)
	if !h.HasLoadedPrivateKeys() {
		t.Fatal("HasLoadedPrivateKeys = false after PreloadStoredCrossSigningSecrets")
	}
	keys, gotBackup := h.LocalRecoverySecrets()
	if keys == nil || gotBackup == nil || keys.MasterKey.PublicKey() != master.PublicKey() || len(keys.MasterKey.Seed()) != 0 {
		t.Fatalf("unexpected preloaded recovery secrets: keys=%+v backup=%v", keys, gotBackup != nil)
	}

	h.MarkHasRecoveryKey()
	if !h.VerificationState.HasSSSS {
		t.Fatal("MarkHasRecoveryKey did not set HasSSSS")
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

func TestPollToDeviceEventsDispatchesWithoutPersistingNextBatch(t *testing.T) {
	h, ctx, _ := leftClient(t)
	if err := h.Crypto.Load(ctx); err != nil {
		t.Fatal(err)
	}
	h.Account.NextBatch = ""
	if err := h.DB.Account.Put(ctx, h.Account); err != nil {
		t.Fatal(err)
	}

	pollCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var syncCalls atomic.Int32
	var gotVerif atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/sync") {
			n := syncCalls.Add(1)
			if n == 1 {
				resp := map[string]any{
					"next_batch": "ephemeral-batch-1",
					"to_device": map[string]any{
						"events": []map[string]any{{
							"type":   "m.key.verification.request",
							"sender": "@other:example.org",
							"content": map[string]any{
								"from_device":    "PEER",
								"transaction_id": "tx1",
							},
						}},
					},
				}
				_ = json.MarshalWrite(w, resp)
				return
			}
			cancel()
			<-r.Context().Done()
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	cli, err := mautrix.NewClient(srv.URL, h.Account.UserID, "token")
	if err != nil {
		t.Fatal(err)
	}
	h.Client = cli
	h.Crypto.Client = cli

	h.PollToDeviceEvents(pollCtx, ToDevicePollHandlers{
		OnVerification: func(_ context.Context, evt *event.Event) {
			if evt.Type.Type == "m.key.verification.request" {
				gotVerif.Add(1)
			}
		},
	})

	if gotVerif.Load() != 1 {
		t.Fatalf("verification events dispatched = %d, want 1", gotVerif.Load())
	}
	// Invariant: polling must never persist its ephemeral since token into account.next_batch.
	acc, err := h.DB.Account.Get(ctx, h.Account.UserID)
	if err != nil {
		t.Fatal(err)
	}
	if acc.NextBatch != "" || h.Account.NextBatch != "" {
		t.Fatalf("next_batch polluted by to-device poll: db=%q mem=%q", acc.NextBatch, h.Account.NextBatch)
	}
}
