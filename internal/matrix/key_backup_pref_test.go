// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"crychic/internal/hicli"
	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"

	"crychic/internal/state"
)

var (
	accountDataKeyBackup         = event.Type{Type: "m.key_backup", Class: event.AccountDataEventType}
	accountDataKeyBackupDisabled = event.Type{Type: "m.org.matrix.custom.backup_disabled", Class: event.AccountDataEventType}
)

func TestSetKeyBackupPrefWritesBothEvents(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	stored := map[string]string{
		accountDataKeyBackupDisabled.Type: `{"disabled":true,"extra":"kept"}`,
	}
	failPut := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		prefix := "/_matrix/client/v3/user/" + string(inviteSelf) + "/account_data/"
		typ, ok := strings.CutPrefix(r.URL.Path, prefix)
		if !ok {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodGet:
			body, ok := stored[typ]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				_, _ = io.WriteString(w, `{"errcode":"M_NOT_FOUND"}`)
				return
			}
			_, _ = io.WriteString(w, body)
		case http.MethodPut:
			if typ == failPut {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = io.WriteString(w, `{"errcode":"M_UNKNOWN"}`)
				return
			}
			body, _ := io.ReadAll(r.Body)
			stored[typ] = string(body)
			_, _ = io.WriteString(w, "{}")
		}
	}))
	t.Cleanup(srv.Close)
	cli, err := mautrix.NewClient(srv.URL, inviteSelf, "token")
	if err != nil {
		t.Fatal(err)
	}
	notified := 0
	svc := &Service{
		store:    state.NewStore(),
		client:   &hicli.HiClient{Client: cli},
		onChange: func() { notified++ },
	}
	svc.initFeatures()
	ctx := context.Background()
	pref := func() (p state.KeyBackupPreference) {
		svc.store.WithRLock(func(st *state.Store) { p = st.Account.KeyBackup })
		return
	}

	if err := svc.trust.SetKeyBackupPref(ctx, true); err != nil {
		t.Fatalf("enable: %v", err)
	}
	if stored[accountDataKeyBackup.Type] != `{"enabled":true}` {
		t.Fatalf("stable = %s", stored[accountDataKeyBackup.Type])
	}
	assertLegacyChoice := func(disabled bool) {
		t.Helper()
		mu.Lock()
		raw := stored[accountDataKeyBackupDisabled.Type]
		mu.Unlock()
		var content struct {
			Disabled *bool  `json:"disabled"`
			Extra    string `json:"extra"`
		}
		if err := json.Unmarshal([]byte(raw), &content); err != nil || content.Disabled == nil || *content.Disabled != disabled || content.Extra != "kept" {
			t.Fatalf("unstable = %s, want disabled=%v with extra preserved", raw, disabled)
		}
	}
	assertLegacyChoice(false)
	if pref() != state.KeyBackupOn || notified != 1 {
		t.Fatalf("pref = %v notified = %d", pref(), notified)
	}

	if err := svc.trust.SetKeyBackupPref(ctx, false); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if stored[accountDataKeyBackup.Type] != `{"enabled":false}` {
		t.Fatalf("stable after disable = %s", stored[accountDataKeyBackup.Type])
	}
	assertLegacyChoice(true)
	if pref() != state.KeyBackupOff {
		t.Fatalf("pref = %v", pref())
	}

	// A failed stable write is reported and leaves the recorded choice alone.
	mu.Lock()
	failPut = accountDataKeyBackup.Type
	mu.Unlock()
	if err := svc.trust.SetKeyBackupPref(ctx, true); err == nil {
		t.Fatal("expected error when the stable write fails")
	}
	if pref() != state.KeyBackupOff {
		t.Fatalf("pref after failed stable write = %v, want off", pref())
	}
}

func TestKeyBackupPrefSyncAndLocalDBLoad(t *testing.T) {
	t.Parallel()
	svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "{}")
	}))
	ctx := context.Background()
	pref := func() (p state.KeyBackupPreference) {
		svc.store.WithRLock(func(st *state.Store) { p = st.Account.KeyBackup })
		return
	}
	syncAD := func(typ event.Type, raw string) {
		svc.applySyncComplete(&jsoncmd.SyncComplete{
			AccountData: map[event.Type]*database.AccountData{typ: {Content: jsontext.Value(raw)}},
		})
	}

	if _, err := svc.client.DB.AccountData.Put(ctx, inviteSelf, accountDataKeyBackupDisabled, jsontext.Value(`{"disabled":true}`)); err != nil {
		t.Fatal(err)
	}
	svc.trust.LoadKeyBackup(ctx)
	if pref() != state.KeyBackupOff {
		t.Fatalf("unstable only from DB = %v, want off", pref())
	}

	// The stable event wins once it records a choice.
	syncAD(accountDataKeyBackup, `{"enabled":true}`)
	if pref() != state.KeyBackupOn {
		t.Fatalf("stable on over unstable off = %v", pref())
	}
	// A batch with only the unstable event keeps the stable choice.
	syncAD(accountDataKeyBackupDisabled, `{"disabled":false}`)
	if pref() != state.KeyBackupOn {
		t.Fatalf("after unstable-only batch = %v", pref())
	}
	// An invalid stable value falls back to the unstable one.
	syncAD(accountDataKeyBackup, `{"enabled":"yes"}`)
	if pref() != state.KeyBackupOn {
		t.Fatalf("invalid stable over unstable on = %v", pref())
	}
	syncAD(accountDataKeyBackupDisabled, `{}`)
	if pref() != state.KeyBackupUnset {
		t.Fatalf("both unset = %v", pref())
	}

	syncAD(accountDataKeyBackup, `{"enabled":false}`)
	svc.applySyncComplete(&jsoncmd.SyncComplete{ClearState: true})
	if pref() != state.KeyBackupUnset {
		t.Fatalf("after clear state = %v", pref())
	}
}
