// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/base64"
	"encoding/json/v2"
	"net/http"
	"slices"
	"testing"
	"time"

	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/crypto/olm"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/matrix/rtcwire"
	"crychic/internal/state"
)

// A sync applies its sticky events, then the calls, then its to-device
// messages, so a call key is usable at once when it comes in the same sync as
// its sender's membership.
func TestSyncAcceptsCallKeyWithItsMembership(t *testing.T) {
	t.Parallel()
	s := newHicliTestService(t, http.NotFoundHandler())
	ctx, db, room := t.Context(), s.client.DB, id.RoomID("!call:x")
	const alice = id.UserID("@alice:x")
	now := time.Now()
	if err := db.Room.CreateRow(ctx, room); err != nil {
		t.Fatal(err)
	}
	key := string(alice)
	row, err := db.Event.Upsert(ctx, &database.Event{
		RoomID: room, ID: "$m", Sender: alice, Type: event.StateMember.Type, StateKey: &key,
		Timestamp: jsontime.UM(now), Content: []byte(`{"membership":"join"}`), Unsigned: []byte("{}"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.CurrentState.Set(ctx, room, event.StateMember, key, row, "join"); err != nil {
		t.Fatal(err)
	}
	s.store.WithLock(func(st *state.Store) { st.Rooms[room] = &state.Room{ID: room, IsEncrypted: true} })

	account := crypto.NewOlmAccount()
	device := &id.Device{UserID: alice, DeviceID: "ALICE", IdentityKey: account.IdentityKey(), SigningKey: account.SigningKey(), Trust: id.TrustStateVerified}
	if err := s.client.CryptoStore.PutDevices(ctx, alice, map[id.DeviceID]*id.Device{device.DeviceID: device}); err != nil {
		t.Fatal(err)
	}
	outbound, err := olm.NewOutboundGroupSession()
	if err != nil {
		t.Fatal(err)
	}
	session, err := crypto.NewInboundGroupSession(device.IdentityKey, device.SigningKey, room, outbound.Key(), 0, 0, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.client.CryptoStore.PutGroupSession(ctx, session); err != nil {
		t.Fatal(err)
	}

	join := callMemberEvent("$call", alice, "a1", rtcwire.Joined, now, true)
	keyContent, err := json.Marshal(rtcwire.NewEncryptionKey(room, "a1", rtcwire.MediaKey{Key: base64.RawStdEncoding.EncodeToString(make([]byte, CallKeyLength))}))
	if err != nil {
		t.Fatal(err)
	}
	type heard struct{ members, keys int }
	var changes []heard
	s.calls.SetCallObserver(func(id.RoomID) {
		changes = append(changes, heard{len(s.calls.CallMembers(room)), len(s.calls.CallKeys(ctx, room))})
	})
	s.handleEvent(&jsoncmd.SyncComplete{
		Rooms: map[id.RoomID]*jsoncmd.SyncRoom{room: {
			Events: []*database.Event{{
				RowID: 7, RoomID: room, ID: join.EventID, Sender: alice, Type: event.EventEncrypted.Type,
				DecryptedType: join.Type, Decrypted: join.Content, MegolmSessionID: session.ID(),
				Timestamp: jsontime.UM(now), Content: []byte("{}"), Unsigned: []byte(`{"msc4354_sticky_duration_ttl_ms":3540000}`), StickyDuration: jsontime.MS(time.Hour),
			}},
			Sticky: []database.EventRowID{7},
		}},
		ToDevice: []*jsoncmd.SyncToDevice{{
			Sender: alice, SenderKey: device.IdentityKey, Encrypted: true, Content: keyContent,
			Type: event.Type{Type: rtcwire.Stable.EncryptionKey, Class: event.ToDeviceEventType},
		}},
	})
	if want := []heard{{members: 1}, {members: 1, keys: 1}}; !slices.Equal(changes, want) {
		t.Fatalf("call changes = %+v, want the member, then its key: %+v", changes, want)
	}
}
