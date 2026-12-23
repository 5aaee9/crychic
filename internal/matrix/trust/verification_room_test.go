// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package trust

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli"
	"crychic/internal/hicli/database"
	"crychic/internal/state"
)

const (
	testAlice = id.UserID("@alice:example.org")
	testBob   = id.UserID("@bob:example.org")
	testDM    = id.RoomID("!dm:example.org")
	testGroup = id.RoomID("!group:example.org")
)

// roomServer is a homeserver for one room, reduced to key queries and sending.
type roomServer struct {
	t       *testing.T
	url     string
	mu      sync.Mutex
	devices map[id.UserID]map[id.DeviceID]*mautrix.DeviceKeys
	master  map[id.UserID]mautrix.CrossSigningKeys
	self    map[id.UserID]mautrix.CrossSigningKeys
	user    map[id.UserID]mautrix.CrossSigningKeys
	events  []*database.Event
	toDev   int
}

func newRoomServer(t *testing.T) *roomServer {
	t.Helper()
	rs := &roomServer{
		t:       t,
		devices: make(map[id.UserID]map[id.DeviceID]*mautrix.DeviceKeys),
		master:  make(map[id.UserID]mautrix.CrossSigningKeys),
		self:    make(map[id.UserID]mautrix.CrossSigningKeys),
		user:    make(map[id.UserID]mautrix.CrossSigningKeys),
	}
	srv := httptest.NewServer(rs)
	t.Cleanup(srv.Close)
	rs.url = srv.URL
	return rs
}

func (rs *roomServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	sender := id.UserID(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	w.Header().Set("Content-Type", "application/json")
	var resp any = struct{}{}
	switch path := r.URL.Path; {
	case strings.HasSuffix(path, "/keys/query"):
		resp = map[string]any{"device_keys": rs.devices, "master_keys": rs.master, "self_signing_keys": rs.self, "user_signing_keys": rs.user}
	case strings.HasSuffix(path, "/keys/device_signing/upload"):
		var req mautrix.UploadCrossSigningKeysReq[any]
		if err := json.Unmarshal(body, &req); err != nil {
			rs.t.Errorf("decode cross-signing keys: %v", err)
		}
		rs.master[sender], rs.self[sender], rs.user[sender] = req.Master, req.SelfSigning, req.UserSigning
	case strings.Contains(path, "/sendToDevice/"):
		rs.toDev++
	case strings.Contains(path, "/send/"):
		parts := strings.Split(path, "/")
		resp = map[string]any{"event_id": rs.addLocked(id.RoomID(parts[5]), sender, parts[7], body).ID}
	}
	_ = json.MarshalWrite(w, resp)
}

func (rs *roomServer) addLocked(roomID id.RoomID, sender id.UserID, evtType string, content []byte) *database.Event {
	evt := &database.Event{
		ID: id.EventID(fmt.Sprintf("$%d", len(rs.events)+1)), RoomID: roomID, Sender: sender,
		Type: evtType, Content: jsontext.Value(content), Timestamp: jsontime.UnixMilliNow(),
	}
	rs.events = append(rs.events, evt)
	return evt
}

func (rs *roomServer) add(roomID id.RoomID, sender id.UserID, evtType, content string) *database.Event {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	return rs.addLocked(roomID, sender, evtType, []byte(content))
}

func (rs *roomServer) sent(evtType string) (n int) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	for _, evt := range rs.events {
		if evt.Type == evtType {
			n++
		}
	}
	return n
}

func (rs *roomServer) login(userID id.UserID, deviceID id.DeviceID, peer id.UserID) *Trust {
	rs.t.Helper()
	ctx := context.Background()
	cli, err := mautrix.NewClient(rs.url, userID, string(userID))
	if err != nil {
		rs.t.Fatal(err)
	}
	cli.DeviceID = deviceID
	cli.Syncer = mautrix.NewDefaultSyncer()
	cli.Crypto = noopCryptoHelper{}
	stateStore := mautrix.NewMemoryStateStore()
	cli.StateStore = stateStore
	log := zerolog.Nop()
	mach := crypto.NewOlmMachine(cli, &log, crypto.NewMemoryStore(nil), stateStore.(crypto.StateStore))
	if err := mach.Load(ctx); err != nil {
		rs.t.Fatal(err)
	}
	own := mach.OwnIdentity()
	deviceKeys := &mautrix.DeviceKeys{
		UserID: userID, DeviceID: deviceID, Algorithms: []id.Algorithm{id.AlgorithmMegolmV1, id.AlgorithmOlmV1},
		Keys: mautrix.KeyMap{
			id.NewDeviceKeyID(id.KeyAlgorithmCurve25519, deviceID): own.IdentityKey.String(),
			id.NewDeviceKeyID(id.KeyAlgorithmEd25519, deviceID):    own.SigningKey.String(),
		},
	}
	signature, err := mach.GetAccount().SignJSON(deviceKeys)
	if err != nil {
		rs.t.Fatal(err)
	}
	deviceKeys.Signatures = map[id.UserID]map[id.KeyID]string{userID: {id.NewKeyID(id.KeyAlgorithmEd25519, deviceID.String()): signature}}
	rs.mu.Lock()
	rs.devices[userID] = map[id.DeviceID]*mautrix.DeviceKeys{deviceID: deviceKeys}
	rs.mu.Unlock()

	reset, err := NewEncryptionReset()
	if err != nil {
		rs.t.Fatal(err)
	}
	if err := publishIdentity(ctx, mach, reset.identity, nil); err != nil {
		rs.t.Fatal(err)
	}
	client := &hicli.HiClient{Client: cli, Crypto: mach}
	client.VerificationState.IsVerified = true
	s := newTestTrust(client)
	s.store.WithLock(func(st *state.Store) {
		st.Rooms[testDM] = &state.Room{ID: testDM, DMUserID: peer, MemberCount: 2}
		st.Rooms[testGroup] = &state.Room{ID: testGroup, MemberCount: 5}
	})
	if err := s.Init(ctx); err != nil {
		rs.t.Fatal(err)
	}
	rs.t.Cleanup(s.Stop)
	return s
}

// sync delivers every event to each user until nobody answers with more. It
// repeats old events, as sync does.
func (rs *roomServer) sync(users ...*Trust) {
	rs.t.Helper()
	for done := 0; ; {
		rs.mu.Lock()
		evts := append([]*database.Event(nil), rs.events...)
		rs.mu.Unlock()
		if len(evts) == done {
			return
		}
		done = len(evts)
		for _, s := range users {
			s.RouteRoomEvents(evts)
			waitRoomEvents(s)
		}
	}
}

func waitRoomEvents(s *Trust) { s.verifier.pushes.Wait() }

func requestContent(to id.UserID, fromDevice string) string {
	return fmt.Sprintf("{\"msgtype\":\"m.key.verification.request\",\"body\":\"x\",\"to\":%q,\"from_device\":%q,\"methods\":[\"m.sas.v1\"]}", to, fromDevice)
}

func relatedContent(txn id.EventID, extra string) string {
	return fmt.Sprintf("{\"m.relates_to\":{\"rel_type\":\"m.reference\",\"event_id\":%q},%s}", txn, extra)
}

func wantPhase(t *testing.T, s *Trust, want state.VerificationPhase) state.Verification {
	t.Helper()
	v := s.currentVerification()
	if v.Phase != want {
		t.Fatalf("phase = %v, want %v (%+v)", v.Phase, want, v)
	}
	return v
}

func TestVerifyOtherUserInDirectChat(t *testing.T) {
	t.Parallel()
	for _, aliceFirst := range []bool{true, false} {
		t.Run(fmt.Sprintf("aliceConfirmsFirst=%t", aliceFirst), func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			rs := newRoomServer(t)
			alice, bob := rs.login(testAlice, "ALICE", testBob), rs.login(testBob, "BOB", testAlice)

			if err := alice.StartUserVerification(ctx, testDM, testBob); err != nil {
				t.Fatal(err)
			}
			rs.sync(alice, bob)
			if v := wantPhase(t, bob, state.VerificationIncoming); v.UserID != testAlice || v.RoomID != testDM {
				t.Fatalf("incoming request = %+v, want alice in the direct chat", v)
			}
			if err := bob.AcceptVerification(ctx); err != nil {
				t.Fatal(err)
			}
			// Both sides start SAS on their own goroutines once ready.
			deadline := time.Now().Add(10 * time.Second)
			for alice.currentVerification().Phase != state.VerificationCompare || bob.currentVerification().Phase != state.VerificationCompare {
				if time.Now().After(deadline) {
					t.Fatalf("no emoji: alice %+v, bob %+v", alice.currentVerification(), bob.currentVerification())
				}
				rs.sync(alice, bob)
				time.Sleep(5 * time.Millisecond)
			}
			a, b := wantPhase(t, alice, state.VerificationCompare), wantPhase(t, bob, state.VerificationCompare)
			if len(a.Emojis) != 7 || fmt.Sprint(a.Emojis) != fmt.Sprint(b.Emojis) {
				t.Fatalf("emoji differ: %v and %v", a.Emojis, b.Emojis)
			}
			first, second := bob, alice
			if aliceFirst {
				first, second = alice, bob
			}
			if err := first.ConfirmVerification(ctx); err != nil {
				t.Fatal(err)
			}
			rs.sync(alice, bob)
			if err := second.ConfirmVerification(ctx); err != nil {
				t.Fatal(err)
			}
			rs.sync(alice, bob)
			for s, peer := range map[*Trust]id.UserID{alice: testBob, bob: testAlice} {
				if v := wantPhase(t, s, state.VerificationVerified); v.UserID != peer {
					t.Errorf("verified %s, want %s", v.UserID, peer)
				}
				if trusted, err := s.client().Crypto.IsUserTrusted(ctx, peer); err != nil || !trusted {
					t.Errorf("IsUserTrusted(%s) = %v, %v; want true", peer, trusted, err)
				}
			}
			if rs.toDev != 0 {
				t.Errorf("sent %d to-device messages; own secrets must stay with own devices", rs.toDev)
			}
		})
	}
}

func TestRoomRequestOutsideDirectChatWaitsForUser(t *testing.T) {
	t.Parallel()
	rs := newRoomServer(t)
	bob := rs.login(testBob, "BOB", testAlice)
	req := rs.add(testGroup, testAlice, "m.room.message", requestContent(testBob, "ALICE"))
	rs.sync(bob)
	wantPhase(t, bob, state.VerificationIdle)
	if !bob.CanAnswerRequest(req.ID) {
		t.Fatal("request from a group room cannot be answered")
	}
	if err := bob.OpenRequest(context.Background(), req.ID); err != nil {
		t.Fatal(err)
	}
	if v := wantPhase(t, bob, state.VerificationIncoming); v.RoomID != testGroup {
		t.Fatalf("room = %s, want the group", v.RoomID)
	}
}

func TestRoomRequestIgnored(t *testing.T) {
	t.Parallel()
	for name, prepare := range map[string]func(*Trust, *database.Event){
		"for another user": func(_ *Trust, e *database.Event) {
			e.Content = jsontext.Value(requestContent("@carol:example.org", "ALICE"))
		},
		"ignored sender": func(s *Trust, _ *database.Event) { s.host.(*testHost).ignored = testAlice },
		"expired":        func(_ *Trust, e *database.Event) { e.Timestamp = jsontime.UM(time.Now().Add(-11 * time.Minute)) },
		"far future":     func(_ *Trust, e *database.Event) { e.Timestamp = jsontime.UM(time.Now().Add(time.Hour)) },
		"redacted":       func(_ *Trust, e *database.Event) { e.RedactedBy = "$redaction" },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rs := newRoomServer(t)
			bob := rs.login(testBob, "BOB", testAlice)
			req := rs.add(testDM, testAlice, "m.room.message", requestContent(testBob, "ALICE"))
			prepare(bob, req)
			rs.sync(bob)
			wantPhase(t, bob, state.VerificationIdle)
			if bob.CanAnswerRequest(req.ID) {
				t.Fatal("request can be answered")
			}
		})
	}
}

func TestRoomRequestAnsweredOnOtherDevice(t *testing.T) {
	t.Parallel()
	for name, answer := range map[string][2]string{
		"accepted": {"m.key.verification.ready", "\"from_device\":\"BOBPHONE\",\"methods\":[\"m.sas.v1\"]"},
		"declined": {"m.key.verification.cancel", "\"code\":\"m.user\",\"reason\":\"no\""},
	} {
		for _, late := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s requestDecryptedLate=%t", name, late), func(t *testing.T) {
				t.Parallel()
				rs := newRoomServer(t)
				bob := rs.login(testBob, "BOB", testAlice)
				req := rs.add(testDM, testAlice, "m.room.message", requestContent(testBob, "ALICE"))
				reply := rs.add(testDM, testBob, answer[0], relatedContent(req.ID, answer[1]))
				if late {
					bob.RouteRoomEvents([]*database.Event{reply})
				} else {
					bob.RouteRoomEvents([]*database.Event{req})
					waitRoomEvents(bob)
					wantPhase(t, bob, state.VerificationIncoming)
				}
				waitRoomEvents(bob)
				rs.sync(bob)
				wantPhase(t, bob, state.VerificationIdle)
				if bob.CanAnswerRequest(req.ID) {
					t.Fatal("answered request can be answered again")
				}
				if n := rs.sent("m.key.verification.cancel"); name == "accepted" && n != 0 {
					t.Fatalf("sent %d cancellations into the other device's verification", n)
				}
			})
		}
	}
}

func TestUnansweredRoomRequestClosesSilently(t *testing.T) {
	t.Parallel()
	rs := newRoomServer(t)
	bob := rs.login(testBob, "BOB", testAlice)
	req := rs.add(testDM, testAlice, "m.room.message", requestContent(testBob, "ALICE"))
	rs.sync(bob)
	wantPhase(t, bob, state.VerificationIncoming)
	bob.verifier.closePrompt(context.Background(), id.VerificationTransactionID(req.ID))
	wantPhase(t, bob, state.VerificationIdle)
	if n := rs.sent("m.key.verification.cancel"); n != 0 {
		t.Fatalf("sent %d cancellations", n)
	}
	if err := bob.OpenRequest(context.Background(), req.ID); err != nil {
		t.Fatalf("reopen from the timeline: %v", err)
	}
	wantPhase(t, bob, state.VerificationIncoming)
}

func TestRoomRequestWithdrawnOnlyBySender(t *testing.T) {
	t.Parallel()
	rs := newRoomServer(t)
	bob := rs.login(testBob, "BOB", testAlice)
	req := rs.add(testGroup, testAlice, "m.room.message", requestContent(testBob, "ALICE"))
	cancel := relatedContent(req.ID, "\"code\":\"m.user\",\"reason\":\"no\"")
	rs.add(testGroup, "@carol:example.org", "m.key.verification.cancel", cancel)
	rs.sync(bob)
	if !bob.CanAnswerRequest(req.ID) {
		t.Fatal("another member withdrew alice's request")
	}
	rs.add(testGroup, testAlice, "m.key.verification.cancel", cancel)
	rs.sync(bob)
	if bob.CanAnswerRequest(req.ID) {
		t.Fatal("withdrawn request can still be answered")
	}
}

func TestStartUserVerificationPreconditions(t *testing.T) {
	t.Parallel()
	rs := newRoomServer(t)
	alice := rs.login(testAlice, "ALICE", testBob)
	if err := alice.StartUserVerification(context.Background(), testDM, testBob); !errors.Is(err, ErrVerifyNoIdentity) {
		t.Fatalf("user without cross-signing: err = %v, want ErrVerifyNoIdentity", err)
	}
	alice.client().VerificationState.IsVerified = false
	if err := alice.StartUserVerification(context.Background(), testDM, testBob); !errors.Is(err, ErrVerifyOwnDeviceFirst) {
		t.Fatalf("unverified device: err = %v, want ErrVerifyOwnDeviceFirst", err)
	}
	if n := rs.sent("m.room.message"); n != 0 {
		t.Fatalf("sent %d requests", n)
	}
}
