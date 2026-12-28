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
	"go.mau.fi/util/ptr"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/crypto/olm"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/matrix/calls"
	"crychic/internal/matrix/rtcwire"
	"crychic/internal/matrix/sticky"
	"crychic/internal/msc"
	"crychic/internal/state"
)

func callMemberEvent(evtID id.EventID, sender id.UserID, memberID string, membership event.RTCMembership, sent time.Time, encrypted bool) sticky.Event {
	c := rtcwire.Membership{SlotID: rtcwire.ElementSlot, Member: rtcwire.IdentityClaim{ID: memberID, Membership: membership}, StickyKey: memberID}
	if membership == event.RTCMembershipJoin {
		c.Application = &event.RTCApplication{Type: event.RTCApplicationCall}
	}
	raw, _ := json.Marshal(c)
	return sticky.Event{
		EventID: evtID, Sender: sender, Type: rtcwire.Stable.Member, Encrypted: encrypted,
		StickyKey: memberID, Content: raw, Timestamp: sent, Duration: time.Hour, ExpiresAt: sent.Add(time.Hour),
	}
}

// syncTrace records what the user and the calls hear about a sync, in order.
type syncTrace []string

// openCallSlot opens the m.call slot the members of callMemberEvent join.
func openCallSlot(t *testing.T, db *database.Database, room id.RoomID, encrypted bool) {
	t.Helper()
	content := `{"status":"open","application":{"type":"m.call"}}`
	if encrypted {
		content = `{"status":"open","application":{"type":"m.call"},"encryption":{"type":"m.per_member"}}`
	}
	key := rtcwire.ElementSlot
	typ := event.Type{Type: rtcwire.Stable.Slot, Class: event.StateEventType}
	row, err := db.Event.Upsert(t.Context(), &database.Event{
		RoomID: room, ID: "$slot", Sender: "@a:x", Type: typ.Type, StateKey: &key,
		Timestamp: jsontime.UnixMilliNow(), Content: []byte(content), Unsigned: []byte("{}"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.CurrentState.Set(t.Context(), room, typ, key, row, ""); err != nil {
		t.Fatal(err)
	}
}

func (r *syncTrace) add(step string)                           { *r = append(*r, step) }
func (r *syncTrace) OnNotification(n Notification)             { r.add("notify " + n.RoomName) }
func (r *syncTrace) OnNotificationsDismissed(roomID id.RoomID) { r.add("dismiss") }

// A sync applies its sticky events, its rooms, then the calls, then shows the
// change, then notifies and takes over the device's settings, and routes its
// to-device messages last. So a call key is usable at once when it comes in
// the same sync as its sender's membership.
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
	openCallSlot(t, db, room, true)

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

	join := callMemberEvent("$call", alice, "a1", event.RTCMembershipJoin, now, true)
	keyContent, err := json.Marshal(rtcwire.NewEncryptionKey(room, "a1", rtcwire.MediaKey{Key: base64.RawStdEncoding.EncodeToString(make([]byte, calls.CallKeyLength))}))
	if err != nil {
		t.Fatal(err)
	}
	s.client.Account.DeviceID = "DEV1"
	s.prefs = config.NewAccountPrefsStore(nil, "", config.DefaultAccountPreferences())
	var trace syncTrace
	s.prefs.Subscribe(func(config.AccountPreferences) { trace.add("settings") })
	s.SetNotificationHandler(&trace)
	s.onChange = func() { trace.add("show") }
	type heard struct{ members, keys int }
	var changes []heard
	s.calls.SetCallObserver(func(id.RoomID) {
		h := heard{len(s.calls.CallMembers(room)), len(s.calls.CallKeys(ctx, room))}
		changes = append(changes, h)
		if h.keys == 0 {
			var name string
			s.store.WithRLock(func(st *state.Store) { name = st.Rooms[room].Name })
			trace.add("call in " + name)
		} else {
			trace.add("key")
		}
	})
	s.handleEvent(&jsoncmd.SyncComplete{
		AccountData: map[event.Type]*database.AccountData{
			{Type: msc.LocalNotificationSettings.Stable + "DEV1", Class: event.AccountDataEventType}: {Content: []byte(`{"is_silenced":true}`)},
		},
		Rooms: map[id.RoomID]*jsoncmd.SyncRoom{room: {
			Meta: &database.Room{ID: room, Name: ptr.Ptr("Team"), EncryptionEvent: &event.EncryptionEventContent{Algorithm: id.AlgorithmMegolmV1}},
			Notifications: []*database.SyncNotification{{RowID: 8, Highlight: true, Event: &database.Event{
				RowID: 8, RoomID: room, ID: "$hi", Sender: alice, Type: event.EventMessage.Type,
				Timestamp: jsontime.UM(now), Content: []byte(`{"msgtype":"m.text","body":"hi"}`), Unsigned: []byte("{}"),
			}}},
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
	if got, want := slices.Compact(trace), []string{"call in Team", "show", "notify Team", "settings", "key"}; !slices.Equal(got, want) {
		t.Fatalf("sync order = %q, want %q", got, want)
	}
}

func TestLoadRestoresStickyCall(t *testing.T) {
	t.Parallel()
	s := newHicliTestService(t, http.NotFoundHandler())
	ctx, db, room := t.Context(), s.client.DB, id.RoomID("!stored:x")
	now := time.Now()
	if err := db.Room.Exec(ctx, "INSERT INTO room (room_id, room_type, sorting_timestamp) VALUES ($1, '', $2)", room, now.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	key := "@a:x"
	row, err := db.Event.Upsert(ctx, &database.Event{RoomID: room, ID: "$m", Sender: "@a:x", Type: event.StateMember.Type, StateKey: &key, Timestamp: jsontime.UM(now), Content: []byte(`{"membership":"join"}`), Unsigned: []byte("{}")})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.CurrentState.Set(ctx, room, event.StateMember, key, row, "join"); err != nil {
		t.Fatal(err)
	}
	openCallSlot(t, db, room, false)
	join := callMemberEvent("$call", "@a:x", "a1", event.RTCMembershipJoin, now.Add(-time.Minute), false)
	if _, err = db.Event.Upsert(ctx, &database.Event{
		RoomID: room, ID: join.EventID, Sender: join.Sender, Type: join.Type, Timestamp: jsontime.UM(join.Timestamp),
		Content: join.Content, Unsigned: []byte(`{"msc4354_sticky_duration_ttl_ms":3540000}`), StickyDuration: jsontime.MS(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	s.loadInitialFromDB(ctx)
	var call state.RoomCall
	s.store.WithRLock(func(st *state.Store) { call = st.Calls[room] })
	if len(call.Participants) != 1 || call.Participants[0].UserID != "@a:x" {
		t.Fatalf("stored call not restored: %+v", call)
	}
}

func TestMemberJoinAdmitsEarlierStickyCall(t *testing.T) {
	t.Parallel()
	s := newHicliTestService(t, http.NotFoundHandler())
	ctx, db, room := t.Context(), s.client.DB, id.RoomID("!late:x")
	now := time.Now()
	if err := db.Room.Exec(ctx, "INSERT INTO room (room_id, room_type, sorting_timestamp) VALUES ($1, '', $2)", room, now.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	openCallSlot(t, db, room, false)
	join := callMemberEvent("$call", "@a:x", "a1", event.RTCMembershipJoin, now.Add(-time.Minute), false)
	if _, err := db.Event.Upsert(ctx, &database.Event{
		RoomID: room, ID: join.EventID, Sender: join.Sender, Type: join.Type, Timestamp: jsontime.UM(join.Timestamp),
		Content: join.Content, Unsigned: []byte(`{"msc4354_sticky_duration_ttl_ms":3540000}`), StickyDuration: jsontime.MS(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	participants := func() int {
		var n int
		s.store.WithRLock(func(st *state.Store) { n = len(st.Calls[room].Participants) })
		return n
	}
	s.loadInitialFromDB(ctx)
	if participants() != 0 {
		t.Fatal("admitted a sender whose membership is unknown")
	}

	key := "@a:x"
	member := &database.Event{RoomID: room, ID: "$m", Sender: "@a:x", Type: event.StateMember.Type, StateKey: &key, Timestamp: jsontime.UM(now), Content: []byte(`{"membership":"join"}`), Unsigned: []byte("{}")}
	row, err := db.Event.Upsert(ctx, member)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.CurrentState.Set(ctx, room, event.StateMember, key, row, "join"); err != nil {
		t.Fatal(err)
	}
	member.RowID = row
	s.calls.AfterSync(ctx, &jsoncmd.SyncComplete{Rooms: map[id.RoomID]*jsoncmd.SyncRoom{room: {
		Events: []*database.Event{member},
		State:  map[event.Type]map[string]database.EventRowID{event.StateMember: {key: row}},
	}}})
	if participants() != 1 {
		t.Fatal("membership change did not admit the sticky call member")
	}
}

func TestIncomingCallNotifies(t *testing.T) {
	t.Parallel()
	rec := newRecordedNotifications()
	s := &Service{notifications: newNotificationQueue()}
	s.SetNotificationHandler(rec)
	h := callHost{s}
	h.IncomingCall(state.IncomingCall{RoomID: "!dm:x", RoomName: "Bob", Name: "Bob", IsDM: true, Ring: true})
	if n := rec.next(t); !n.IsCall || !n.Sound || !n.IsDM || n.RoomID != "!dm:x" || n.RoomName != "Bob" || n.Sender != "Bob" {
		t.Fatalf("notification %+v", n)
	}
	h.IncomingCallEnded("!dm:x")
	if got := <-rec.dismissed; got != "!dm:x" {
		t.Fatalf("dismissed %s", got)
	}
}
