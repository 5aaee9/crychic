// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func policyServerTestApp(t *testing.T, details *matrix.RoomDetails, hooks *roomSettingsTestHooks) *nsgotest.App {
	t.Helper()
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@alice:example.org"
		s.Account.SyncStatus = "ok"
		s.Rooms[details.ID] = &state.Room{ID: details.ID, Name: details.Name}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.roomSettingsHooks = hooks
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 700))
	app.Advance(0)
	a.postToRoot(func(*core.Scope) {
		a.detailsData.Set(details)
		a.detailsRoom.Set(details.ID)
	})
	app.Settle()
	app.Press("role:dialog Details >> text:Access & Privacy")
	app.Settle()
	return app
}

func TestPolicyServerRowSetsAndTurnsOff(t *testing.T) {
	const room = id.RoomID("!room:example.org")
	var mu sync.Mutex
	var set []string
	unset := 0
	hooks := &roomSettingsTestHooks{
		caps: func(id.RoomID) matrix.RoomSettingsCaps {
			return matrix.RoomSettingsCaps{CanSetPolicyServer: true}
		},
		setPolicyServer: func(_ context.Context, rid id.RoomID, server string) (matrix.RoomPolicyServer, error) {
			mu.Lock()
			defer mu.Unlock()
			if rid != room {
				t.Errorf("set on %s", rid)
			}
			set = append(set, server)
			return matrix.RoomPolicyServer{Server: "policy.example.org", Key: "key"}, nil
		},
		unsetPolicyServer: func(context.Context, id.RoomID) error {
			mu.Lock()
			defer mu.Unlock()
			unset++
			return nil
		},
	}
	app := policyServerTestApp(t, &matrix.RoomDetails{ID: room, Name: "Room", JoinRule: "invite"}, hooks)

	app.Find("role:dialog Details >> text:Policy Server")
	if app.Exists("id:policy-server-save") || app.Exists("id:policy-server-remove") {
		t.Fatal("save or remove shown before any server")
	}
	app.Type("role:dialog Details >> role:textbox", " https://Policy.example.org/ ")
	app.Settle()
	app.Press("id:policy-server-save")
	waitUntil(t, app, "policy server set", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(set) == 1 && app.Exists("id:policy-server-remove")
	})
	if set[0] != "https://Policy.example.org/" {
		t.Fatalf("set %q", set[0])
	}
	if box := app.Find("role:dialog Details >> role:textbox"); box.Text != "policy.example.org" {
		t.Fatalf("field = %q after save", box.Text)
	}

	app.Press("id:policy-server-remove")
	waitUntil(t, app, "policy server turned off", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return unset == 1 && !app.Exists("id:policy-server-remove")
	})
	if box := app.Find("role:dialog Details >> role:textbox"); box.Text != "" {
		t.Fatalf("field = %q after turning off", box.Text)
	}
}

func TestPolicyServerRowReadOnly(t *testing.T) {
	const room = id.RoomID("!room:example.org")
	hooks := &roomSettingsTestHooks{
		caps: func(id.RoomID) matrix.RoomSettingsCaps {
			return matrix.RoomSettingsCaps{CanEditName: true}
		},
	}
	app := policyServerTestApp(t, &matrix.RoomDetails{ID: room, Name: "Room", JoinRule: "invite", PolicyServer: "policy.example.org"}, hooks)
	app.Find("role:dialog Details >> text:Policy Server")
	app.Find("role:dialog Details >> text:policy.example.org")
	if app.Exists("role:dialog Details >> role:textbox") {
		t.Fatal("field shown without permission")
	}
}

func TestPolicyServerRowHiddenWithoutServer(t *testing.T) {
	const room = id.RoomID("!room:example.org")
	hooks := &roomSettingsTestHooks{
		caps: func(id.RoomID) matrix.RoomSettingsCaps {
			return matrix.RoomSettingsCaps{CanEditName: true}
		},
	}
	app := policyServerTestApp(t, &matrix.RoomDetails{ID: room, Name: "Room", JoinRule: "invite"}, hooks)
	if app.Exists("role:dialog Details >> text:Policy Server") {
		t.Fatal("policy server row shown for a room without one")
	}
}

func TestFormatPolicyServerError(t *testing.T) {
	en := locales.In("en")
	if got := formatPolicyServerError(en, "x", matrix.ErrPolicyServerName); got != "Enter a server name, such as example.org" {
		t.Errorf("bad name = %q", got)
	}
	if got := formatPolicyServerError(en, "chat.example.org", fmt.Errorf("lookup: %w", matrix.ErrPolicyServerNoKey)); got != "chat.example.org is not a policy server" {
		t.Errorf("no key = %q", got)
	}
}
