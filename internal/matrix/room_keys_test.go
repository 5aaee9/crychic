// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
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

func exportTestKeys(t *testing.T, passphrase string) ([]byte, id.SessionID) {
	t.Helper()
	src := newTestKeyMachine()
	sid := storeTestSession(t, src)
	data, err := exportRoomKeys(context.Background(), src.CryptoStore, passphrase)
	if err != nil {
		t.Fatal(err)
	}
	return data, sid
}

func TestRoomKeysRoundTrip(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	data, sid := exportTestKeys(t, "correct horse")
	// Hand-copied files often use CRLF and lose the final newline.
	data = bytes.TrimSuffix(bytes.ReplaceAll(data, []byte("\n"), []byte("\r\n")), []byte("\r\n"))

	dst := newTestKeyMachine()
	imported, total, err := importRoomKeys(ctx, dst, "correct horse", data)
	if err != nil || imported != 1 || total != 1 {
		t.Fatalf("import = (%d, %d, %v), want (1, 1, nil)", imported, total, err)
	}
	if igs, err := dst.CryptoStore.GetGroupSession(ctx, testKeyRoom, sid); err != nil || igs == nil {
		t.Fatalf("imported session missing: %v", err)
	}
}

func TestExportRoomKeysEmpty(t *testing.T) {
	t.Parallel()
	_, err := exportRoomKeys(context.Background(), crypto.NewMemoryStore(nil), "pass")
	if !errors.Is(err, ErrNoRoomKeys) {
		t.Fatalf("err = %v, want ErrNoRoomKeys", err)
	}
}

func TestImportRoomKeysWrongPassphrase(t *testing.T) {
	t.Parallel()
	data, _ := exportTestKeys(t, "right")
	_, _, err := importRoomKeys(context.Background(), newTestKeyMachine(), "wrong", data)
	if !errors.Is(err, ErrKeyFilePassphrase) {
		t.Fatalf("err = %v, want ErrKeyFilePassphrase", err)
	}
}

func armorKeyFile(raw []byte) []byte {
	return []byte(keyFilePrefix + base64.StdEncoding.EncodeToString(raw) + "\n" + keyFileSuffix)
}

func TestImportRoomKeysRejectsMalformedFiles(t *testing.T) {
	t.Parallel()
	data, _ := exportTestKeys(t, "pass")
	raw, err := base64.StdEncoding.DecodeString(string(bytes.TrimSuffix(bytes.TrimPrefix(data, []byte(keyFilePrefix)), []byte(keyFileSuffix))))
	if err != nil {
		t.Fatal(err)
	}
	costly := bytes.Clone(raw)
	binary.BigEndian.PutUint32(costly[keyFileRoundsAt:], maxKeyFileRounds+1)
	badVersion := bytes.Clone(raw)
	badVersion[0] = 0x02

	cases := map[string][]byte{
		"not a key file":  []byte("hello"),
		"empty body":      []byte(keyFilePrefix + keyFileSuffix),
		"truncated":       armorKeyFile(raw[:keyFileMinDataLen-1]),
		"bad base64":      []byte(keyFilePrefix + "!!!!\n" + keyFileSuffix),
		"bad version":     armorKeyFile(badVersion),
		"too many rounds": armorKeyFile(costly),
	}
	for name, file := range cases {
		_, _, err := importRoomKeys(context.Background(), newTestKeyMachine(), "pass", file)
		if !errors.Is(err, ErrKeyFileInvalid) {
			t.Errorf("%s: err = %v, want ErrKeyFileInvalid", name, err)
		}
	}
}
