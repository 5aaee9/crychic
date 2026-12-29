// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/mobile"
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
		case silent.Load() || q.Get("since") != "" && q.Get("timeout") != "0":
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
	}, nsgotest.BackgroundRefresh(), nsgotest.Push())
	app.NotificationPermission = core.NotificationsGranted
	d := core.AppDirs(core.App().ID)
	dirs := config.Dirs{Config: d.Config, Data: d.Data, Cache: d.Cache, Logs: d.Logs}
	if err := config.EnsureDirs(dirs); err != nil {
		t.Fatal(err)
	}
	logs := &launchLog{}
	t.Cleanup(func() { _ = logs.Close() })
	bg := &background{log: zerolog.New(zerolog.NewTestWriter(t)).Level(zerolog.DebugLevel), logs: logs, open: func(dirs config.Dirs) (*device, error) { return openDevice(dirs, zerolog.Nop()) }}
	bg.handle()
	t.Cleanup(func() {
		core.OnBackgroundRefresh(nil)
		mobile.OnPush(nil)
	})
	return app, bg, secrets, dirs
}

// openWindowAccounts opens the accounts as a window does.
func openWindowAccounts(t *testing.T, dirs config.Dirs, secrets core.Secrets) (accounts *matrix.AccountManager, closeAll func()) {
	t.Helper()
	dev, err := openDevice(dirs, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	accounts = matrix.NewAccountManager(dirs, dev.prefs, zerolog.New(zerolog.NewTestWriter(t)).With().Str("who", "window").Logger(), secrets)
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

func signInGuest(t *testing.T, dirs config.Dirs, secrets core.Secrets, server string) (accountID string) {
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
	return accounts.ActiveAccountID()
}

// recordPushers stands before the homeserver at server and records the
// endpoints it is told to send push messages to, with a minus those it is told
// to drop.
func recordPushers(t *testing.T, server string) (address string, told func() []string) {
	t.Helper()
	to, err := url.Parse(server)
	if err != nil {
		t.Fatal(err)
	}
	endpoints := make(chan string, 16)
	proxy := httputil.NewSingleHostReverseProxy(to)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/pushers/set") {
			proxy.ServeHTTP(w, r)
			return
		}
		var pusher struct {
			Kind    *string `json:"kind"`
			PushKey string  `json:"pushkey"`
		}
		if err := json.UnmarshalRead(r.Body, &pusher); err != nil {
			t.Error(err)
		}
		if pusher.Kind == nil {
			pusher.PushKey = "-" + pusher.PushKey
		}
		endpoints <- pusher.PushKey
		fmt.Fprint(w, "{}")
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func() (out []string) {
		for len(endpoints) > 0 {
			out = append(out, <-endpoints)
		}
		return out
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

// pushMessage is a push message for account about the message guestServer
// sends after the first sync.
func pushMessage(account string) mobile.PushEvent {
	return mobile.PushEvent{Kind: mobile.PushMessage, Instance: account,
		Message: []byte(`{"notification":{"room_id":"!band:example.org","event_id":"$missed","counts":{"unread":1}}}`)}
}

func TestPushMessageNotifiesWithoutAWindow(t *testing.T) {
	app, _, secrets, dirs := newBackgroundTest(t)
	server, _ := guestServer(t)
	account := signInGuest(t, dirs, secrets, server)

	// A message for an account that signed out opens no other.
	if err := app.DeliverPush(t.Context(), pushMessage("removed")); err != nil || len(app.Notifications) != 0 {
		t.Fatalf("message for no account: %v, notifications %+v", err, app.Notifications)
	}
	if err := app.DeliverPush(t.Context(), pushMessage(account)); err != nil {
		t.Fatal(err)
	}
	if len(app.Notifications) != 1 || app.Notifications[0].Title != "Band" || !strings.Contains(app.Notifications[0].Body, "Rehearsal at six") {
		t.Fatalf("notifications = %+v, want the message the push told of", app.Notifications)
	}
}

func TestPushFastLaneNotifiesWithoutSync(t *testing.T) {
	app, _, secrets, dirs := newBackgroundTest(t)
	var (
		seeded       atomic.Bool
		syncAfter    atomic.Int32
		eventFetches atomic.Int32
		eventStatus  atomic.Int32
		eventBody    atomic.Value
	)
	eventStatus.Store(http.StatusOK)
	eventBody.Store(`{"type":"m.room.message","room_id":"!band:example.org","sender":"@bob:example.org","event_id":"$fast","origin_server_ts":10,"content":{"msgtype":"m.text","body":"Fast lane hello"}}`)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		q := r.URL.Query()
		switch {
		case strings.HasSuffix(r.URL.Path, "/versions"):
			fmt.Fprint(w, `{"versions":["v1.1","v1.11"]}`)
		case strings.HasSuffix(r.URL.Path, "/register"):
			fmt.Fprint(w, `{"user_id":"@alice:example.org","access_token":"token","device_id":"DEV"}`)
		case strings.Contains(r.URL.Path, "/rooms/") && strings.Contains(r.URL.Path, "/event/"):
			eventFetches.Add(1)
			w.WriteHeader(int(eventStatus.Load()))
			fmt.Fprint(w, eventBody.Load().(string))
		case strings.HasSuffix(r.URL.Path, "/sync"):
			if seeded.Load() {
				syncAfter.Add(1)
			}
			switch {
			case q.Get("since") == "":
				fmt.Fprint(w, `{"next_batch":"s1","account_data":{"events":[{"type":"m.push_rules","content":{"global":{"underride":[
					{"rule_id":".m.rule.message","default":true,"enabled":true,"actions":["notify"],"conditions":[{"kind":"event_match","key":"type","pattern":"m.room.message"}]}
				]}}}]},"rooms":{"join":{"!band:example.org":{"state":{"events":[
					{"type":"m.room.create","state_key":"","sender":"@bob:example.org","event_id":"$create","origin_server_ts":1,"content":{"room_version":"11"}},
					{"type":"m.room.name","state_key":"","sender":"@bob:example.org","event_id":"$name","origin_server_ts":1,"content":{"name":"Band"}},
					{"type":"m.room.member","state_key":"@bob:example.org","sender":"@bob:example.org","event_id":"$join","origin_server_ts":1,"content":{"membership":"join","displayname":"Bob"}}
				]}}}}}`)
			case q.Get("since") == "s1" && seeded.Load():
				fmt.Fprint(w, `{"next_batch":"s2","rooms":{"join":{"!band:example.org":{"timeline":{"events":[
					{"type":"m.room.message","sender":"@bob:example.org","event_id":"$fallback","origin_server_ts":20,"content":{"msgtype":"m.text","body":"Fallback sync works"}}
				]}}}}}`)
			default:
				<-r.Context().Done()
			}
		default:
			fmt.Fprint(w, "{}")
		}
	}))
	t.Cleanup(srv.Close)

	account := signInGuest(t, dirs, secrets, srv.URL)
	seeded.Store(true)

	// 1. Plaintext event in known room: delivered with 1 GET /event and 0 /sync calls.
	fast := mobile.PushEvent{
		Kind:     mobile.PushMessage,
		Instance: account,
		Message:  []byte(`{"notification":{"room_id":"!band:example.org","event_id":"$fast"}}`),
	}
	if err := app.DeliverPush(t.Context(), fast); err != nil {
		t.Fatal(err)
	}
	if eventFetches.Load() != 1 || syncAfter.Load() != 0 {
		t.Fatalf("fetches=%d syncAfter=%d, want 1 and 0", eventFetches.Load(), syncAfter.Load())
	}
	if len(app.Notifications) != 1 || app.Notifications[0].Title != "Band" || !strings.Contains(app.Notifications[0].Body, "Fast lane hello") {
		t.Fatalf("notifications = %+v, want fast-lane Band notification", app.Notifications)
	}

	// 2. Non-notifying event type suppressed by push rules with 0 /sync calls.
	app.Notifications = nil
	eventBody.Store(`{"type":"m.reaction","room_id":"!band:example.org","sender":"@bob:example.org","event_id":"$react","origin_server_ts":11,"content":{}}`)
	react := mobile.PushEvent{
		Kind:     mobile.PushMessage,
		Instance: account,
		Message:  []byte(`{"notification":{"room_id":"!band:example.org","event_id":"$react"}}`),
	}
	if err := app.DeliverPush(t.Context(), react); err != nil {
		t.Fatal(err)
	}
	if syncAfter.Load() != 0 || len(app.Notifications) != 0 {
		t.Fatalf("suppressed event caused sync=%d notifications=%+v", syncAfter.Load(), app.Notifications)
	}

	// 3. When GET /event fails (e.g. 403), fast lane falls back to targeted sync and notifies.
	eventStatus.Store(http.StatusForbidden)
	eventBody.Store(`{"errcode":"M_FORBIDDEN","error":"no"}`)
	fallback := mobile.PushEvent{
		Kind:     mobile.PushMessage,
		Instance: account,
		Message:  []byte(`{"notification":{"room_id":"!band:example.org","event_id":"$fallback"}}`),
	}
	if err := app.DeliverPush(t.Context(), fallback); err != nil {
		t.Fatal(err)
	}
	if syncAfter.Load() == 0 {
		t.Fatal("expected fallback to /sync when GET /event returns 403")
	}
	if len(app.Notifications) != 1 || !strings.Contains(app.Notifications[0].Body, "Fallback sync works") {
		t.Fatalf("fallback notifications = %+v", app.Notifications)
	}
}

func TestPushMessageOfTheKnownEndsAtOnce(t *testing.T) {
	app, bg, secrets, dirs := newBackgroundTest(t)
	guests, _ := guestServer(t)
	server, told := recordPushers(t, guests)
	account := signInGuest(t, dirs, secrets, server)
	const endpoint = "https://push.crychic.moe/webpush/dev1ce%3AAPA91b-x_y"
	if err := app.DeliverPush(t.Context(), mobile.PushEvent{Kind: mobile.PushRegistered, Instance: account, Endpoint: endpoint}); err != nil {
		t.Fatal(err)
	}
	<-bg.takeOver()
	accounts, closeAll := openWindowAccounts(t, dirs, secrets)
	defer closeAll()
	since := time.Now()
	accounts.Start(t.Context())
	bg.share(accounts, nil, nil)
	if err := accounts.CatchUp(t.Context(), since); err != nil {
		t.Fatal(err)
	}

	// The server answers no sync from here on, so waiting for one would fail.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	unread := mobile.PushEvent{Kind: mobile.PushMessage, Instance: account, Message: []byte(`{"notification":{"counts":{"unread":0}}}`)}
	junk := mobile.PushEvent{Kind: mobile.PushMessage, Instance: account, Message: []byte("hello")}
	withReceipt := pushMessage(account)
	withReceipt.Message = []byte(`{"notification":{"room_id":"!band:example.org","event_id":"$missed"},"moe.crychic.push_receipt":"v1.12K1JctgefosNbdHWRbBGKSC1CIKnE2Pj8_5fL65BQE.aIpXvk7OjvY1sN6ehHxUT7WTv8LTe-_6uSrllS9yeWo"}`)
	for _, e := range []mobile.PushEvent{pushMessage(account), unread, junk, withReceipt, withReceipt} {
		if err := app.DeliverPush(ctx, e); err != nil {
			t.Errorf("push message %s: %v", e.Message, err)
		}
	}
	if got := told(); !slices.Equal(got, []string{endpoint, endpoint}) {
		t.Fatalf("homeserver was told %v, want registration and one update", got)
	}
}

func TestPushRegistrationReachesTheHomeserver(t *testing.T) {
	app, bg, secrets, dirs := newBackgroundTest(t)
	guests, _ := guestServer(t)
	server, told := recordPushers(t, guests)
	account := signInGuest(t, dirs, secrets, server)
	pushServer := httptest.NewServer(http.NotFoundHandler())
	defer pushServer.Close()
	endpoint := pushServer.URL + "/up1"
	registered := mobile.PushEvent{Kind: mobile.PushRegistered, Instance: account, Endpoint: endpoint}

	if err := app.DeliverPush(t.Context(), registered); err != nil {
		t.Fatal(err)
	}
	if got := told(); !slices.Equal(got, []string{endpoint}) {
		t.Fatalf("homeserver was told %v, want the endpoint", got)
	}
	// The run that hears of its end is another, which finds it on record.
	if err := app.DeliverPush(t.Context(), mobile.PushEvent{Kind: mobile.PushUnregistered, Instance: account}); err != nil {
		t.Fatal(err)
	}
	if got := told(); !slices.Equal(got, []string{"-" + endpoint}) {
		t.Fatalf("homeserver was told %v, want the endpoint dropped", got)
	}

	// The system gives an event again that comes while a window starts.
	<-bg.takeOver()
	if err := app.DeliverPush(t.Context(), registered); !errors.Is(err, errWindowOpening) {
		t.Fatalf("event for a window that starts: %v", err)
	}
	accounts, closeAll := openWindowAccounts(t, dirs, secrets)
	defer closeAll()
	var refused []mobile.PushFailure
	bg.share(accounts, func(f mobile.PushFailure) { refused = append(refused, f) }, nil)
	if err := app.DeliverPush(t.Context(), registered, mobile.PushEvent{Kind: mobile.PushFailed, Instance: account, Failure: mobile.PushFailureAction}); err != nil {
		t.Fatal(err)
	}
	if got := told(); !slices.Equal(got, []string{endpoint, "-" + endpoint}) {
		t.Fatalf("homeserver was told %v by the window's account, want the endpoint until the refusal", got)
	}
	if !slices.Equal(refused, []mobile.PushFailure{mobile.PushFailureAction}) {
		t.Fatalf("window heard of %v", refused)
	}
}

func TestBackgroundRunsTakeTurns(t *testing.T) {
	app, bg, secrets, dirs := newBackgroundTest(t)
	server, silent := guestServer(t)
	account := signInGuest(t, dirs, secrets, server)
	var opened atomic.Int32
	open := bg.open
	bg.open = func(dirs config.Dirs) (*device, error) {
		opened.Add(1)
		return open(dirs)
	}

	silent.Store(true)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	refreshed := make(chan struct{})
	go func() {
		defer close(refreshed)
		_ = app.RunBackgroundRefresh(ctx)
	}()
	for opened.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	pushed := make(chan error, 1)
	go func() {
		pushed <- app.DeliverPush(t.Context(), pushMessage(account))
	}()
	time.Sleep(100 * time.Millisecond)
	if n := opened.Load(); n != 1 {
		t.Fatalf("%d runs had the accounts open at once", n)
	}
	stop()
	<-refreshed
	silent.Store(false)
	if err := <-pushed; err != nil {
		t.Fatal(err)
	}
	if n := opened.Load(); n != 2 || len(app.Notifications) != 1 {
		t.Fatalf("after its turn: opened %d times, notifications %+v", n, app.Notifications)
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
	bg.share(accounts, nil, nil)
	if err := app.RunBackgroundRefresh(ctx); err != nil || ctx.Err() != nil {
		t.Fatalf("run with the window's accounts: %v, %v", err, ctx.Err())
	}
	if s := accounts.ActiveSession(); s == nil || !s.Service.Conn().Active() {
		t.Fatal("the run closed the window's accounts")
	}
}
