// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func settleMobileFullScreenDialog(t *testing.T, app *nsgotest.App) {
	t.Helper()
	app.Advance(300 * time.Millisecond)
	app.Settle()
}

func newMobileFullScreenTestApp(t *testing.T, env core.Environment, width, height core.Points, seed func(*state.Store)) (*App, *nsgotest.App) {
	t.Helper()
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		if seed != nil {
			seed(s)
		}
		s.RebuildSpacesLocked()
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(width, height), nsgotest.Environment(env))
	app.Settle()
	return a, app
}

func TestMobileFullScreenDialogLayout(t *testing.T) {
	cases := []struct {
		name     string
		env      core.Environment
		width    core.Points
		height   core.Points
		wantFull bool
		wantW    core.Points
		wantX    core.Points
	}{
		{
			name:     "ios phone width (mobile)",
			env:      core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, Locale: "en-US"},
			width:    390,
			height:   844,
			wantFull: true,
		},
		{
			name:     "android phone width (mobile)",
			env:      core.Environment{OS: core.OSAndroid, Idiom: core.IdiomPhone, Locale: "en-US"},
			width:    390,
			height:   844,
			wantFull: true,
		},
		{
			name:     "desktop mobile width",
			env:      core.Environment{OS: core.OSLinux, Idiom: core.IdiomDesktop, Locale: "en-US"},
			width:    390,
			height:   844,
			wantFull: true,
		},
		{
			name:     "desktop tiny width",
			env:      core.Environment{OS: core.OSLinux, Idiom: core.IdiomDesktop, Locale: "en-US"},
			width:    200,
			height:   300,
			wantFull: true,
		},
		{
			name:     "default test environment mobile width",
			env:      core.Environment{Locale: "en-US"},
			width:    390,
			height:   844,
			wantFull: true,
		},
		{
			name:     "simulated android mobile width",
			env:      core.Environment{OS: core.OSAndroid, Idiom: core.IdiomPhone, Simulated: true, Locale: "en-US"},
			width:    390,
			height:   844,
			wantFull: true,
		},
		{
			name:   "narrow desktop stays centered",
			env:    core.Environment{OS: core.OSLinux, Idiom: core.IdiomDesktop, Locale: "en-US"},
			width:  500,
			height: 844,
			wantW:  420,
			wantX:  40,
		},
		{
			name:   "narrow android phone stays centered",
			env:    core.Environment{OS: core.OSAndroid, Idiom: core.IdiomPhone, Locale: "en-US"},
			width:  500,
			height: 844,
			wantW:  420,
			wantX:  40,
		},
		{
			name:   "half tablet stays centered",
			env:    core.Environment{OS: core.OSIOS, Idiom: core.IdiomTablet, Locale: "en-US"},
			width:  1024,
			height: 768,
			wantW:  420,
			wantX:  302,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, app := newMobileFullScreenTestApp(t, tc.env, tc.width, tc.height, nil)
			a.openCreateRoom(createRoomTarget{})
			settleMobileFullScreenDialog(t, app)
			frame := app.Find("role:dialog >> role:dialog").WindowFrame()
			if tc.wantFull {
				if frame.Origin.X != 0 || frame.Origin.Y != 0 || frame.Size.Width != tc.width || frame.Size.Height != tc.height {
					t.Fatalf("dialog frame = %+v, want full window %vx%v", frame, tc.width, tc.height)
				}
				return
			}
			if frame.Size.Width != tc.wantW || frame.Origin.X != tc.wantX {
				t.Fatalf("dialog frame = %+v, want centered card width %v at x %v", frame, tc.wantW, tc.wantX)
			}
		})
	}
}

func TestMobileFullScreenDialogRespectsSafeAreaKeyboardAndRotation(t *testing.T) {
	for _, os := range []core.OS{core.OSIOS, core.OSAndroid} {
		t.Run(string(os), func(t *testing.T) {
			env := core.Environment{
				OS:       os,
				Idiom:    core.IdiomPhone,
				Locale:   "en-US",
				SafeArea: core.Edges{Top: 47, Bottom: 34},
			}
			a, app := newMobileFullScreenTestApp(t, env, 390, 844, nil)
			a.openCreateRoom(createRoomTarget{})
			settleMobileFullScreenDialog(t, app)

			title := app.Find(`role:dialog >> text:"New Room"`)
			if title.WindowFrame().Origin.Y < 47 {
				t.Fatalf("title top = %v, want below the 47pt safe area", title.WindowFrame().Origin.Y)
			}
			submit := app.Find("id:create-room-submit")
			if bottom := submit.WindowFrame().Origin.Y + submit.WindowFrame().Size.Height; bottom > 844-34 {
				t.Fatalf("footer bottom = %v, want above the 34pt bottom safe area", bottom)
			}

			const nameInput = "role:dialog >> role:textbox >> nth=0"
			app.Type(nameInput, "Draft")
			app.Settle()
			if !app.Find(nameInput).Focused || app.Find(nameInput).Text != "Draft" {
				t.Fatalf("input before keyboard: focused=%v text=%q", app.Find(nameInput).Focused, app.Find(nameInput).Text)
			}

			env.KeyboardHeight = 300
			app.SetEnvironment(env)
			app.Settle()
			submit = app.Find("id:create-room-submit")
			if bottom := submit.WindowFrame().Origin.Y + submit.WindowFrame().Size.Height; bottom > 844-300 {
				t.Fatalf("footer bottom = %v with keyboard, want above %v", bottom, 844-300)
			}
			if !app.Find(nameInput).Focused || app.Find(nameInput).Text != "Draft" {
				t.Fatalf("input after keyboard: focused=%v text=%q", app.Find(nameInput).Focused, app.Find(nameInput).Text)
			}

			app.Resize(844, 390)
			frame := app.Find("role:dialog >> role:dialog").WindowFrame()
			if frame.Size.Width != 420 || frame.Origin.X != 212 {
				t.Fatalf("rotated half-mode dialog frame = %+v, want centered card width 420 at x 212", frame)
			}
			if !app.Find(nameInput).Focused || app.Find(nameInput).Text != "Draft" {
				t.Fatalf("input after rotation: focused=%v text=%q", app.Find(nameInput).Focused, app.Find(nameInput).Text)
			}

			app.Resize(390, 844)
			frame = app.Find("role:dialog >> role:dialog").WindowFrame()
			if frame.Origin.X != 0 || frame.Origin.Y != 0 || frame.Size.Width != 390 || frame.Size.Height != 844 {
				t.Fatalf("portrait dialog frame = %+v, want full window 390x844", frame)
			}
		})
	}
}

func TestMobileFullScreenFirstBatchDialogs(t *testing.T) {
	const rid = id.RoomID("!lobby:example.org")
	cases := []struct {
		name string
		open func(a *App, msg *state.Message)
		find string
	}{
		{
			name: "settings",
			open: func(a *App, _ *state.Message) { a.openSettingsTab("general") },
			find: `role:dialog >> text:"General"`,
		},
		{
			name: "details",
			open: func(a *App, _ *state.Message) {
				a.openDetailsPage(a.rootCx, rid, detailsPageMain)
				a.detailsData.Set(&matrix.RoomDetails{ID: rid, Name: "Lobby", JoinedMembers: 2})
			},
			find: `role:dialog >> text:"Lobby" >> nth=0`,
		},
		{
			name: "global search",
			open: func(a *App, _ *state.Message) { a.openGlobalSearch() },
			find: "id:global-search-input",
		},
		{
			name: "room search",
			open: func(a *App, _ *state.Message) { a.openRoomMessageSearch(rid) },
			find: "id:global-search-block-room:!lobby:example.org",
		},
		{
			name: "forward",
			open: func(a *App, msg *state.Message) { a.openForward(msg) },
			find: "id:forward-search",
		},
		{
			name: "create room",
			open: func(a *App, _ *state.Message) { a.openCreateRoom(createRoomTarget{}) },
			find: "id:create-room-submit",
		},
		{
			name: "create poll",
			open: func(a *App, _ *state.Message) { a.createPollTarget.Set(&createPollRequest{cs: a.composer, room: rid}) },
			find: "id:create-poll-confirm",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, Locale: "en-US"}
			var msg *state.Message
			a, app := newMobileFullScreenTestApp(t, env, 390, 844, func(s *state.Store) {
				s.Rooms[rid] = &state.Room{ID: rid, Name: "Lobby"}
				msg = &state.Message{
					EventID: "$lobby", RoomID: rid, Sender: "@bob:example.org",
					SenderName: "Bob", Body: "Hello",
				}
				s.UpsertMessageLocked(rid, msg)
			})
			tc.open(a, msg)
			app.Settle()
			settleMobileFullScreenDialog(t, app)

			frame := app.Find("role:dialog >> role:dialog").WindowFrame()
			if frame.Origin.X != 0 || frame.Origin.Y != 0 || frame.Size.Width != 390 || frame.Size.Height != 844 {
				t.Fatalf("dialog frame = %+v, want full phone window", frame)
			}
			app.Find(tc.find)
			if !app.Exists(`role:dialog >> label:"Close"`) {
				t.Fatal("dialog has no close entry")
			}
		})
	}
}

func TestMobileFullScreenBackDismissesKeyboardThenSubpageThenCloses(t *testing.T) {
	const rid = id.RoomID("!lobby:example.org")
	env := core.Environment{OS: core.OSAndroid, Idiom: core.IdiomPhone, Locale: "en-US"}
	a, app := newMobileFullScreenTestApp(t, env, 390, 844, func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Lobby"}
	})
	app.Post(func() {
		a.openDetailsPage(a.rootCx, rid, detailsPageAdvanced)
	})
	settleMobileFullScreenDialog(t, app)
	if frame := app.Find("role:dialog >> role:dialog").WindowFrame(); frame.Size.Width != 390 || frame.Size.Height != 844 {
		t.Fatalf("details dialog frame = %+v, want full phone window", frame)
	}

	env.KeyboardHeight = 300
	app.SetEnvironment(env)
	app.Settle()
	before := app.BackUnhandled
	app.Back()
	app.Settle()
	if a.detailsPage.Get() != detailsPageAdvanced || a.detailsRoom.Get() != rid {
		t.Fatalf("first back with keyboard: page=%v room=%q, want advanced page kept", a.detailsPage.Get(), a.detailsRoom.Get())
	}
	if app.BackUnhandled != before {
		t.Fatal("back dismissing the keyboard was unhandled")
	}

	env.KeyboardHeight = 0
	app.SetEnvironment(env)
	app.Settle()
	app.Back()
	app.Settle()
	if a.detailsPage.Get() != detailsPageMain || a.detailsRoom.Get() != rid {
		t.Fatalf("second back: page=%v room=%q, want main page kept", a.detailsPage.Get(), a.detailsRoom.Get())
	}

	app.Back()
	app.Settle()
	if a.detailsRoom.Get() != "" {
		t.Fatalf("third back left details open on %q", a.detailsRoom.Get())
	}
}

func TestMobileFullScreenIsOptInPerDialog(t *testing.T) {
	env := core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, Locale: "en-US"}
	a, app := newMobileFullScreenTestApp(t, env, 390, 844, nil)
	a.logoutOpen.Set(true)
	settleMobileFullScreenDialog(t, app)
	frame := app.Find("role:dialog >> role:dialog").WindowFrame()
	if frame.Size.Width > 390-48 || frame.Origin.X < 24 || frame.Origin.Y < 24 {
		t.Fatalf("logout dialog frame = %+v, want centered card on phone when not opted in", frame)
	}
}
