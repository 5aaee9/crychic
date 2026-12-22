// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"net/http"
	"testing"
	"time"

	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"

	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/crypto/olm"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

const testKeyRoom id.RoomID = "!room:example.org"

func TestRerequestSession(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	svc := newHicliTestService(t, http.NotFoundHandler())
	if err := svc.client.DB.Room.CreateRow(ctx, testKeyRoom); err != nil {
		t.Fatal(err)
	}
	sessionID := storeTestSession(t, newTestKeyMachine())
	const sender id.UserID = "@bob:example.org"
	for _, tc := range []struct {
		room    id.RoomID
		session id.SessionID
		sender  id.UserID
	}{
		{"", sessionID, sender},
		{testKeyRoom, "", sender},
		{testKeyRoom, "invalid", sender},
		{testKeyRoom, sessionID, ""},
	} {
		if err := svc.trust.RerequestSession(ctx, tc.room, tc.session, tc.sender); err == nil {
			t.Fatalf("accepted incomplete session request: %+v", tc)
		}
	}

	failed := database.MautrixToEvent(&event.Event{
		RoomID: testKeyRoom, ID: "$encrypted", Sender: sender, Type: event.EventEncrypted,
		Content: event.Content{VeryRaw: []byte(`{"session_id":"` + string(sessionID) + `"}`)},
	})
	failed.DecryptionError = "missing key"
	svc.ingestSingleEvent(testKeyRoom, failed)
	var msg *state.Message
	svc.store.WithRLock(func(st *state.Store) {
		msg = st.Timelines[testKeyRoom][0]
	})
	if msg.MegolmSessionID != sessionID || msg.DecryptionError == "" {
		t.Fatalf("undecryptable event lost session metadata: %+v", msg)
	}
	queue := svc.client.DB.SessionRequest
	if err := svc.trust.RerequestSession(ctx, msg.RoomID, msg.MegolmSessionID, msg.Sender); err != nil {
		t.Fatal(err)
	}
	pending, err := queue.Next(ctx, 2, time.Now())
	if err != nil || len(pending) != 1 || pending[0].RoomID != testKeyRoom || pending[0].Sender != sender || pending[0].SessionID != sessionID {
		t.Fatalf("initial request: %+v, %v", pending, err)
	}
	if err := queue.Put(ctx, &database.SessionRequest{
		RoomID: testKeyRoom, SessionID: sessionID, Sender: sender,
		MinIndex: 23, BackupChecked: true, RequestSent: true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.trust.RerequestSession(ctx, msg.RoomID, msg.MegolmSessionID, msg.Sender); err != nil {
		t.Fatal(err)
	}
	pending, err = queue.Next(ctx, 2, time.Now())
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending requests: %+v, %v", pending, err)
	}
	if req := pending[0]; req.SessionID != sessionID || req.BackupChecked || req.RequestSent || req.MinIndex != 23 {
		t.Fatalf("session not requeued: %+v", req)
	}

	recovered := *failed
	recovered.DecryptionError = ""
	recovered.DecryptedType = event.EventMessage.Type
	recovered.Decrypted = []byte(`{"msgtype":"m.text","body":"recovered"}`)
	svc.handleEvent(&jsoncmd.EventsDecrypted{RoomID: testKeyRoom, Events: []*database.Event{&recovered}})
	svc.store.WithRLock(func(st *state.Store) {
		messages := st.Timelines[testKeyRoom]
		if len(messages) != 1 || messages[0].DecryptionError != "" || messages[0].Body != "recovered" {
			t.Fatalf("placeholder not replaced: %+v", messages)
		}
	})
}

func newTestKeyMachine() *crypto.OlmMachine {
	return crypto.NewOlmMachine(nil, nil, crypto.NewMemoryStore(nil), nil)
}

func storeTestSession(t *testing.T, mach *crypto.OlmMachine) id.SessionID {
	t.Helper()
	ogs, err := olm.NewOutboundGroupSession()
	if err != nil {
		t.Fatal(err)
	}
	acc := crypto.NewOlmAccount()
	igs, err := crypto.NewInboundGroupSession(acc.IdentityKey(), acc.SigningKey(), testKeyRoom, ogs.Key(), time.Hour, 100, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := mach.StoreGroupSession(context.Background(), igs); err != nil {
		t.Fatal(err)
	}
	return igs.ID()
}
