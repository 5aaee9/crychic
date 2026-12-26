// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/rs/zerolog"

	"crychic/internal/config"
	"crychic/internal/matrix"
)

// guestServer is a homeserver for one guest, who gets a message after the
// first sync. Once silent it answers no sync.
func guestServer(t *testing.T) (address string, silent *atomic.Bool) {
	t.Helper()
	silent = &atomic.Bool{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		q := r.URL.Query()
		switch {
		case strings.HasSuffix(r.URL.Path, "/versions"):
			fmt.Fprint(w, `{"versions":["v1.1","v1.11"]}`)
		case strings.HasSuffix(r.URL.Path, "/register"):
			fmt.Fprint(w, `{"user_id":"@alice:example.org","access_token":"token","device_id":"DEV"}`)
		case !strings.HasSuffix(r.URL.Path, "/sync"):
			fmt.Fprint(w, "{}")
		case silent.Load() || q.Get("since") != "" && q.Get("timeout") != "0" && q.Get("since") != "s1":
			<-r.Context().Done()
		case q.Get("since") == "":
			fmt.Fprint(w, `{"next_batch":"s1","account_data":{"events":[{"type":"m.push_rules","content":{"global":{"underride":[
				{"rule_id":".m.rule.message","default":true,"enabled":true,"actions":["notify"],"conditions":[{"kind":"event_match","key":"type","pattern":"m.room.message"}]}
			]}}}]},"rooms":{"join":{"!band:example.org":{"state":{"events":[
				{"type":"m.room.create","state_key":"","sender":"@bob:example.org","event_id":"$create","origin_server_ts":1,"content":{"room_version":"11"}},
				{"type":"m.room.name","state_key":"","sender":"@bob:example.org","event_id":"$name","origin_server_ts":1,"content":{"name":"Band"}},
				{"type":"m.room.member","state_key":"@bob:example.org","sender":"@bob:example.org","event_id":"$join","origin_server_ts":1,"content":{"membership":"join","displayname":"Bob"}}
			]}}}}}`)
		case q.Get("since") == "s1":
			fmt.Fprint(w, `{"next_batch":"s2","rooms":{"join":{"!band:example.org":{"timeline":{"events":[
				{"type":"m.room.message","sender":"@bob:example.org","event_id":"$missed","origin_server_ts":2,"content":{"msgtype":"m.text","body":"Rehearsal at six"}}
			]}}}}}`)
		default:
			fmt.Fprintf(w, `{"next_batch":%q}`, q.Get("since"))
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL, silent
}

func newBackgroundTest(t *testing.T) (*nsgotest.App, *background, core.Secrets, config.Dirs) {
	t.Helper()
	for _, name := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME"} {
		t.Setenv(name, t.TempDir())
	}
	var secrets core.Secrets
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		secrets = appSecrets(cx.Secrets())
		return core.View{}
	}, nsgotest.BackgroundRefresh())
	app.NotificationPermission = core.NotificationsGranted
	d := core.AppDirs(core.App().ID)
	dirs := config.Dirs{Config: d.Config, Data: d.Data, Cache: d.Cache, Logs: d.Logs}
	if err := config.EnsureDirs(dirs); err != nil {
		t.Fatal(err)
	}
	logs := &launchLog{}
	t.Cleanup(func() { _ = logs.Close() })
	bg := &background{log: zerolog.Nop(), logs: logs, open: func(dirs config.Dirs) (*device, error) { return openDevice(dirs, zerolog.Nop()) }}
	core.OnBackgroundRefresh(bg.refresh)
	t.Cleanup(func() { core.OnBackgroundRefresh(nil) })
	return app, bg, secrets, dirs
}

// openWindowAccounts opens the accounts as a window does.
func openWindowAccounts(t *testing.T, dirs config.Dirs, secrets core.Secrets) (accounts *matrix.AccountManager, closeAll func()) {
	t.Helper()
	dev, err := openDevice(dirs, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	accounts = matrix.NewAccountManager(dirs, dev.prefs, zerolog.Nop(), secrets)
	if err := accounts.LoadLocal(t.Context()); err != nil {
		t.Fatal(err)
	}
	return accounts, func() {
		accounts.FlushAndStop()
		if err := dev.close(); err != nil {
			t.Error(err)
		}
	}
}

func signInGuest(t *testing.T, dirs config.Dirs, secrets core.Secrets, server string) {
	t.Helper()
	accounts, closeAll := openWindowAccounts(t, dirs, secrets)
	defer closeAll()
	s, err := accounts.EnsureLoginSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	since := time.Now()
	if err := s.Service.RegisterGuest(t.Context(), server); err != nil {
		t.Fatal(err)
	}
	if _, err := accounts.CommitPendingAccount(); err != nil {
		t.Fatal(err)
	}
	if err := accounts.CatchUp(t.Context(), since); err != nil {
		t.Fatal(err)
	}
}

func TestBackgroundRunNotifiesWithoutAWindow(t *testing.T) {
	app, _, secrets, dirs := newBackgroundTest(t)
	// Without an account there is nothing to do, nor any settings to create.
	if err := app.RunBackgroundRefresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	server, silent := guestServer(t)
	silent.Store(false)
	signInGuest(t, dirs, secrets, server)

	if err := app.RunBackgroundRefresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(app.Notifications) != 1 || app.Notifications[0].Title != "Band" || !strings.Contains(app.Notifications[0].Body, "Rehearsal at six") {
		t.Fatalf("notifications = %+v, want the message that came without a window", app.Notifications)
	}
}

func TestWindowTakesAccountsOverFromBackgroundRun(t *testing.T) {
	app, bg, secrets, dirs := newBackgroundTest(t)
	server, silent := guestServer(t)
	signInGuest(t, dirs, secrets, server)

	silent.Store(true)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	ran := make(chan struct{})
	go func() {
		defer close(ran)
		_ = app.RunBackgroundRefresh(ctx)
	}()
	for {
		bg.mu.Lock()
		running := bg.cancel != nil
		bg.mu.Unlock()
		if running {
			break
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case <-bg.takeOver():
	case <-time.After(20 * time.Second):
		t.Fatal("the run kept the accounts from the window")
	}
	<-ran

	silent.Store(false)
	accounts, closeAll := openWindowAccounts(t, dirs, secrets)
	defer closeAll()
	accounts.Start(ctx)
	bg.share(accounts)
	if err := app.RunBackgroundRefresh(ctx); err != nil || ctx.Err() != nil {
		t.Fatalf("run with the window's accounts: %v, %v", err, ctx.Err())
	}
	if s := accounts.ActiveSession(); s == nil || !s.Service.Conn().Active() {
		t.Fatal("the run closed the window's accounts")
	}
}
