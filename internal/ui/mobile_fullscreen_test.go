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
			wantW:  448,
			wantX:  26,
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
			wantW := uiPt(420)
			wantX := (844 - wantW) / 2
			if !near(frame.Size.Width, wantW) || !near(frame.Origin.X, wantX) {
				t.Fatalf("rotated half-mode dialog frame = %+v, want centered card width %v at x %v", frame, wantW, wantX)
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
			find: "id:settings-scroll-general",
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
			open: func(a *App, _ *state.Message) { a.openCreatePollDialog(&createPollRequest{cs: a.composer, room: rid}) },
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
			backBtn := app.Find(`role:dialog >> label:"Back"`)
			if backBtn.WindowFrame().Origin.X > 24 {
				t.Fatalf("mobile back button x = %v, want on the left", backBtn.WindowFrame().Origin.X)
			}
			for _, closeBtn := range app.Query(`role:dialog >> label:"Close"`) {
				if closeBtn.WindowFrame().Origin.Y < 100 {
					t.Fatalf("mobile full-screen dialog should not show a Close button in the top bar: %+v", closeBtn.WindowFrame())
				}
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
	if page := a.currentDetailsPage(); page != detailsPageAdvanced || a.detailsRoom.Get() != rid {
		t.Fatalf("first back with keyboard: page=%v room=%q, want advanced page kept", page, a.detailsRoom.Get())
	}
	if app.BackUnhandled != before {
		t.Fatal("back dismissing the keyboard was unhandled")
	}

	env.KeyboardHeight = 0
	app.SetEnvironment(env)
	app.Settle()
	app.Back()
	app.Settle()
	if page := a.currentDetailsPage(); page != detailsPageMain || a.detailsRoom.Get() != rid {
		t.Fatalf("second back: page=%v room=%q, want main page kept", page, a.detailsRoom.Get())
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
	a.openLogoutDialog()
	settleMobileFullScreenDialog(t, app)
	frame := app.Find("role:dialog >> role:dialog").WindowFrame()
	if frame.Size.Width > 390-48 || frame.Origin.X < 24 || frame.Origin.Y < 24 {
		t.Fatalf("logout dialog frame = %+v, want centered card on phone when not opted in", frame)
	}
}

func TestMobileSearchHasBackOnLeftAndSearchOnRight(t *testing.T) {
	const rid = id.RoomID("!lobby:example.org")
	env := core.Environment{OS: core.OSLinux, Idiom: core.IdiomDesktop, Locale: "en-US"}
	a, app := newMobileFullScreenTestApp(t, env, 390, 844, func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Lobby"}
	})
	a.openGlobalSearch()
	settleMobileFullScreenDialog(t, app)

	backBtn := app.Find(`role:dialog >> label:"Back"`)
	searchBtn := app.Find("id:global-search-submit")
	if backBtn.WindowFrame().Origin.X > 24 {
		t.Fatalf("search back button x = %v, want on the left", backBtn.WindowFrame().Origin.X)
	}
	if searchBtn.WindowFrame().Origin.X < 390-56 {
		t.Fatalf("search action button x = %v, want on the right", searchBtn.WindowFrame().Origin.X)
	}
	if app.Exists(`role:dialog >> label:"Close"`) {
		t.Fatal("mobile search should not show a Close button")
	}

	app.Type("id:global-search-input", "Lobby")
	app.Settle()
	if app.Exists("id:global-search-hint-tab") {
		t.Fatal("mobile search should not show Tab/Right-Arrow filter hint")
	}
	app.Press("id:global-search-submit")
	settleMobileFullScreenDialog(t, app)
	if a.selectedRoom.Get() != rid {
		t.Fatalf("selectedRoom = %q after pressing Search button, want %q", a.selectedRoom.Get(), rid)
	}

	a.openGlobalSearch()
	settleMobileFullScreenDialog(t, app)
	app.Press(`role:dialog >> label:"Back"`)
	settleMobileFullScreenDialog(t, app)
	if app.Exists("id:global-search-input") {
		t.Fatal("pressing Back button did not close mobile search")
	}
}

func TestMobileDialogCloseAnimationSlidesRight(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.RebuildSpacesLocked()
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	env := core.Environment{OS: core.OSLinux, Idiom: core.IdiomDesktop, Locale: "en-US"}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(390, 844), nsgotest.Environment(env), nsgotest.ManualFrames())
	app.Advance(time.Second)

	a.openCreateRoom(createRoomTarget{})
	app.Advance(time.Second)

	app.Press(`role:dialog >> label:"Back"`)
	app.Advance(80 * time.Millisecond)
	mid := app.Find("role:dialog >> role:dialog").WindowFrame()
	if mid.Origin.X <= 0 {
		t.Fatalf("closing mobile dialog WindowFrame = %+v, want right-edge slide (Origin.X > 0)", mid)
	}
	app.Advance(time.Second)
	if app.Exists("id:create-room-submit") {
		t.Fatal("dialog stayed mounted after close animation")
	}
}

func TestBackButtonPositionsAlignedAcrossViews(t *testing.T) {
	const (
		rid   = id.RoomID("!lobby:example.org")
		invID = id.RoomID("!invite:example.org")
	)
	env := core.Environment{OS: core.OSLinux, Idiom: core.IdiomDesktop, Locale: "en-US"}
	a, app := newMobileFullScreenTestApp(t, env, 390, 844, func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Lobby"}
		s.Invites[invID] = state.Invite{RoomID: invID, Name: "Club", Abbr: "C"}
	})

	checkPos := func(name string, b core.Bounds) {
		t.Helper()
		if b.Origin.X != headerBackInset || b.Origin.Y != headerBackInset {
			t.Errorf("%s back button origin = (%v, %v), want (%v, %v)", name, b.Origin.X, b.Origin.Y, headerBackInset, headerBackInset)
		}
	}

	// Room header back button.
	a.selectRoom(rid)
	settleMobileFullScreenDialog(t, app)
	checkPos("room header", app.Find(`label:"Back to rooms"`).WindowFrame())

	// Invite header back button.
	a.selectInvite(invID)
	settleMobileFullScreenDialog(t, app)
	checkPos("invite header", app.Find(`label:"Back to rooms"`).WindowFrame())

	// Popup dialog back button.
	a.openCreateRoom(createRoomTarget{})
	settleMobileFullScreenDialog(t, app)
	checkPos("popup dialog", app.Find(`role:dialog >> label:"Back"`).WindowFrame())
	a.dismissModal("create-room")
	settleMobileFullScreenDialog(t, app)

	// Settings root and secondary page back buttons.
	a.openSettings()
	settleMobileFullScreenDialog(t, app)
	checkPos("settings root", app.Find(`role:dialog >> label:"Back"`).WindowFrame())
	if rowH := app.Find(`role:dialog >> text:"General"`).Parent.Frame.Size.Height; rowH < 48 {
		t.Fatalf("mobile settings overview row height = %v, want >= 48", rowH)
	}
	app.Press(`role:dialog >> text:"General"`)
	settleMobileFullScreenDialog(t, app)
	checkPos("settings page", app.Find(`role:dialog >> label:"Back"`).WindowFrame())
	a.settingsOpen.Set(false)
	settleMobileFullScreenDialog(t, app)

	// Deep-linking directly to a secondary settings subpage opens it immediately.
	a.openSettingsTab("translation-service")
	settleMobileFullScreenDialog(t, app)
	checkPos("settings subpage", app.Find(`role:dialog >> label:"Back"`).WindowFrame())
	app.Back()
	settleMobileFullScreenDialog(t, app)
	app.Back()
	settleMobileFullScreenDialog(t, app)
	app.Back()
	settleMobileFullScreenDialog(t, app)
	if !a.settingsOpen.Get() {
		t.Fatal("back from settings section closed settings instead of returning to overview")
	}
	a.settingsOpen.Set(false)
	settleMobileFullScreenDialog(t, app)

	// Add-account overlay back button.
	a.addingAccount.Set(true)
	settleMobileFullScreenDialog(t, app)
	checkPos("add account", app.Find("id:login-back-button").WindowFrame())
}

func TestSecondarySettingsAndAddAccountAnimate(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.RebuildSpacesLocked()
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	env := core.Environment{OS: core.OSLinux, Idiom: core.IdiomDesktop, Locale: "en-US"}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(390, 844), nsgotest.Environment(env), nsgotest.ManualFrames())
	app.Advance(time.Second)

	// Secondary settings slide-in and slide-out.
	a.openSettings()
	app.Advance(time.Second)
	app.Press(`role:dialog >> text:"General"`)
	if got := app.Find("id:settings-language-select").WindowFrame(); got.Origin.X <= 200 {
		t.Fatalf("entering secondary settings initial frame = %+v, want starting off right edge", got)
	}
	app.Advance(time.Second)
	if got := app.Find("id:settings-language-select").WindowFrame(); got.Origin.X >= 100 {
		t.Fatalf("settled secondary settings frame = %+v, want on-screen", got)
	}
	app.Press(`role:dialog >> label:"Back"`)
	app.Advance(80 * time.Millisecond)
	if got := app.Find("id:settings-language-select").WindowFrame(); got.Origin.X <= 200 {
		t.Fatalf("exiting secondary settings frame = %+v, want sliding right", got)
	}
	app.Advance(time.Second)
	if app.Exists("id:settings-language-select") {
		t.Fatal("secondary settings stayed mounted after exit animation")
	}
	a.settingsOpen.Set(false)
	app.Advance(time.Second)

	// Add-account slide-in and slide-out.
	a.addingAccount.Set(true)
	app.Advance(0)
	if got := app.Find("id:login-body").WindowFrame(); got.Origin.X <= 200 {
		t.Fatalf("entering add-account initial body frame = %+v, want starting off right edge", got)
	}
	app.Advance(time.Second)
	if got := app.Find("id:login-back-button").WindowFrame(); got.Origin.X != headerBackInset || got.Origin.Y != headerBackInset {
		t.Fatalf("settled add-account back button = %+v, want (%v, %v)", got, headerBackInset, headerBackInset)
	}
	a.addingAccount.Set(false)
	app.Advance(80 * time.Millisecond)
	if got := app.Find("id:login-body").WindowFrame(); got.Origin.X <= 200 {
		t.Fatalf("exiting add-account body frame = %+v, want sliding right", got)
	}
	if got := app.Find("id:login-back-button").WindowFrame(); got.Origin.X <= 200 {
		t.Fatalf("exiting add-account back button frame = %+v, want sliding right", got)
	}
	app.Advance(time.Second)
	if app.Exists("id:login-body") {
		t.Fatal("add-account view stayed mounted after exit animation")
	}
}

// The scrim fades out with the page so the room list never sits dimmed after the page has gone.
func TestMobileFullScreenScrimFadesWithThePage(t *testing.T) {
	a, app := newMobileFullScreenTestApp(t, mobileTestEnv(), 390, 844, nil)
	a.openSettings()
	settleMobileFullScreenDialog(t, app)
	scrim := app.Find("id:popup-scrim")
	if scrim.Style.Opacity != 1 {
		t.Fatalf("open scrim opacity = %v, want 1", scrim.Style.Opacity)
	}
	gesture := app.StartBack(core.BackEdgeLeft, 0.2)
	if got := app.BackPreview().Scrim; got != scrim.ID {
		t.Fatalf("predictive back scrim = %v, want the popup scrim %v", got, scrim.ID)
	}
	gesture.Cancel()
	app.Settle()

	a.settingsOpen.Set(false)
	app.Advance(navSlideDuration / 2)
	if !app.Exists("id:popup-scrim") {
		t.Fatal("scrim left before the page finished sliding out")
	}
	if got := app.Find("id:popup-scrim").Style.Opacity; got != 0 {
		t.Fatalf("closing scrim opacity = %v, want 0", got)
	}
}
