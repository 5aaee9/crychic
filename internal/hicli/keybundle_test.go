// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"crychic/internal/hicli/jsoncmd"

	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/crypto/attachment"
	"maunium.net/go/mautrix/crypto/olm"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func TestInviteHistory(t *testing.T) {
	for _, vis := range []string{"shared", "world_readable", "invited", "joined", "unencrypted", "no_devices"} {
		t.Run(vis, func(t *testing.T) {
			h, ctx, _ := leftClient(t)
			noDevices := vis == "no_devices"
			if noDevices {
				vis = "shared"
			}
			var joined mautrix.SyncJoinedRoom
			if err := json.Unmarshal([]byte(`{"state":{"events":[{"event_id":"$vis","type":"m.room.history_visibility","state_key":"","sender":"@test:example.org","content":{"history_visibility":"`+vis+`"}}]}}`), &joined); err != nil {
				t.Fatal(err)
			}
			if err := h.processSyncJoinedRoom(ctx, sendTestRoom, &joined, nil); err != nil {
				t.Fatal(err)
			}
			if vis != "unencrypted" {
				if _, err := h.DB.Exec(ctx, `UPDATE room SET encryption_event='{"algorithm":"m.megolm.v1.aes-sha2"}'`); err != nil {
					t.Fatal(err)
				}
			}
			var uploads, invites atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/invite") {
					invites.Add(1)
					_, _ = w.Write([]byte("{}"))
					return
				}
				if strings.HasSuffix(r.URL.Path, "/upload") && invites.Load() == 0 {
					uploads.Add(1)
					if noDevices {
						_, _ = w.Write([]byte(`{"content_uri":"mxc://example.org/bundle"}`))
						return
					}
				} else if noDevices && strings.HasSuffix(r.URL.Path, "/keys/query") {
					_, _ = w.Write([]byte(`{"device_keys":{"@bob:example.org":{}}}`))
					return
				} else {
					t.Errorf("unexpected request %s", r.URL.Path)
				}
				w.WriteHeader(403)
				_, _ = w.Write([]byte(`{"errcode":"M_FORBIDDEN"}`))
			}))
			defer srv.Close()
			client, err := mautrix.NewClient(srv.URL, h.Account.UserID, "token")
			if err != nil {
				t.Fatal(err)
			}
			h.Client = client
			h.Crypto.Client = client
			notice, err := h.inviteUser(ctx, sendTestRoom, &mautrix.ReqInviteUser{UserID: "@bob:example.org"})
			if err != nil {
				t.Fatal(err)
			}
			var want jsoncmd.InviteHistoryNotice
			if noDevices {
				want = jsoncmd.HistoryNoEligibleDevices
			} else if vis == "shared" || vis == "world_readable" {
				want = jsoncmd.HistoryShareFailed
			}
			if notice != want {
				t.Fatalf("notice %q want %q", notice, want)
			}
			if invites.Load() != 1 || (uploads.Load() == 1) != (vis == "shared" || vis == "world_readable") {
				t.Fatalf("uploads %d invites %d", uploads.Load(), invites.Load())
			}
		})
	}
}

func TestRoomKeyBundle(t *testing.T) {
	h, ctx, _ := leftClient(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const room id.RoomID = "!new:example.org"
	const alice id.UserID = "@alice:example.org"
	store := h.Crypto.CryptoStore
	check(store.PutCrossSigningKey(ctx, alice, id.XSUsageMaster, "master"))
	check(store.PutCrossSigningKey(ctx, alice, id.XSUsageSelfSigning, "self"))
	e := &crypto.DecryptedOlmEvent{Sender: alice, SenderKey: "curve", SenderDeviceKeys: &mautrix.DeviceKeys{UserID: alice, DeviceID: "A"}, SenderDevice: &id.Device{UserID: alice, DeviceID: "A", IdentityKey: "curve", SigningKey: "ed", Trust: id.TrustStateVerified}}
	file := attachment.NewEncryptedFile()
	out, err := olm.NewOutboundGroupSession()
	check(err)
	in, err := olm.NewInboundGroupSession([]byte(out.Key()))
	check(err)
	export, err := in.Export(0)
	check(err)
	raw, err := json.Marshal(crypto.RoomKeyBundle{RoomKeys: []*crypto.ExportedSession{{
		Algorithm: id.AlgorithmMegolmV1, RoomID: room, SessionID: in.ID(), SessionKey: string(export), SenderKey: "original", SenderClaimedKeys: crypto.SenderClaimedKeys{Ed25519: "signing"},
	}}})
	check(err)
	data := file.Encrypt(raw)
	c := &event.RoomKeyBundleEventContent{RoomID: room, File: event.EncryptedFileInfo{URL: "mxc://example.org/file", EncryptedFile: *file}}
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			_, _ = w.Write([]byte("{}"))
			return
		}
		if requests.Add(1) == 1 {
			_, _ = w.Write(data)
		} else {
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	client, err := mautrix.NewClient(srv.URL, h.Account.UserID, "token")
	check(err)
	h.Crypto.Client = client
	pending := func(want int) {
		t.Helper()
		var got int
		check(h.DB.QueryRow(ctx, "SELECT count(*) FROM pending_room_key_bundle").Scan(&got))
		if got != want {
			t.Fatalf("pending %d, want %d", got, want)
		}
	}
	receive := func() { h.Crypto.OnRoomKeyBundle(ctx, e, c) }
	receive()
	pending(0)
	check(store.PutSignature(ctx, alice, "ed", alice, "self", "sig"))
	receive()
	pending(0)
	check(store.PutSignature(ctx, alice, "self", alice, "master", "sig"))
	receive()
	receive()
	pending(1)
	check(h.processRoomKeyBundles(ctx))
	if requests.Load() != 0 {
		t.Fatal("downloaded before join")
	}
	var invite mautrix.SyncInvitedRoom
	check(json.Unmarshal([]byte(`{"invite_state":{"events":[{"type":"m.room.member","state_key":"@test:example.org","sender":"@alice:example.org","content":{"membership":"invite"}}]}}`), &invite))
	check(h.processSyncInvitedRoom(ctx, room, &invite))
	old := time.Now().Add(-25 * time.Hour).UnixMilli()
	_, err = h.DB.Exec(ctx, "UPDATE pending_room_key_bundle SET received_at=$1", old)
	check(err)
	check(h.processRoomKeyBundles(ctx))
	pending(1)
	check(h.processSyncJoinedRoom(ctx, room, &mautrix.SyncJoinedRoom{}, nil))
	check(h.processRoomKeyBundles(ctx))
	pending(0)
	imported, err := store.GetGroupSession(ctx, room, in.ID())
	check(err)
	if imported == nil || imported.SourceUser != alice || imported.KeySource != id.KeySourceBundle {
		t.Fatal("missing session or incorrect provenance")
	}
	receive()
	check(h.processRoomKeyBundles(ctx))
	pending(0)
	if requests.Load() != 2 {
		t.Fatalf("downloads: %d", requests.Load())
	}
	receive()
	_, err = h.DB.Exec(ctx, "UPDATE accepted_room_invite SET sender='@other:example.org'")
	check(err)
	check(h.processRoomKeyBundles(ctx))
	pending(1)
	_, err = h.DB.Exec(ctx, "UPDATE accepted_room_invite SET sender=$1, joined_at=$2", alice, old)
	check(err)
	check(h.processRoomKeyBundles(ctx))
	pending(0)
	if requests.Load() != 2 {
		t.Fatal("downloaded without recent matching invite")
	}
	receive()
	pending(1)
	check(h.processSyncLeftRoom(ctx, room, &mautrix.SyncLeftRoom{}, nil))
	pending(0)
}
