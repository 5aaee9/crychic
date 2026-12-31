// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func newDetailsNavTestApp(t *testing.T, rooms ...*state.Room) (*App, *nsgotest.App) {
	t.Helper()
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		for _, r := range rooms {
			s.Rooms[r.ID] = r
		}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 700))
	app.Advance(0)
	return a, app
}

func TestDetailsNavHeaderSelection(t *testing.T) {
	for _, tc := range []struct {
		name  string
		env   core.Environment
		width core.Points
		want  bool
	}{
		{"iPhone", core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone}, 390, true},
		{"card", core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone}, 844, false},
		{"iPad", core.Environment{OS: core.OSIOS, Idiom: core.IdiomTablet}, 390, false},
		{"vertical bar", duoEnv(core.VerticalBarLeading), duoFolded.Width, false},
		{"simulated", core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, Simulated: true}, 390, false},
		{"Android", core.Environment{OS: core.OSAndroid, Idiom: core.IdiomPhone}, 390, false},
		{"desktop", core.Environment{OS: core.OSLinux, Idiom: core.IdiomDesktop}, 390, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := newMobileFullScreenTestApp(t, tc.env, tc.width, 844, nil)
			if got := a.nativeDetailsHeaders(a.rootCx); got != tc.want {
				t.Fatalf("native headers = %t, want %t", got, tc.want)
			}
		})
	}
	for page, want := range map[detailsPage]bool{
		detailsPageMain: false, detailsPageEdit: false, detailsPageProfile: false, detailsPagePermissions: false,
		detailsPageAccess: true, detailsPageStickers: true, detailsPageAdvanced: true,
	} {
		if page.supportsNativeHeader() != want {
			t.Errorf("page %q: want native header support %t", page, want)
		}
	}
}

func TestDetailsNavNativeHeader(t *testing.T) {
	const room = id.RoomID("!lobby:example.org")
	env := core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, Locale: "en-US", HeaderHeight: 44, SafeArea: core.Edges{Top: 47, Bottom: 34}}
	a, app := newMobileFullScreenTestApp(t, env, 390, 844, func(s *state.Store) {
		s.Rooms[room] = &state.Room{ID: room, Name: "Lobby"}
	})
	a.showRoomDetails(a.rootCx, room, detailsPageAccess, &matrix.RoomDetails{ID: room, Name: "Lobby", JoinRule: event.JoinRulePublic})
	settleMobileFullScreenDialog(t, app)
	page := app.Find("id:details-page-access")
	if h := page.Screen; h.HeaderHidden || h.Title != "Access & Privacy" || !h.CanGoBack || h.BackHidden || h.NoPopOnSwipe {
		t.Fatalf("access header = %+v", h)
	}
	if page.WindowFrame().Origin.Y != env.SafeArea.Top || page.Screen.HeaderHeight != env.HeaderHeight {
		t.Fatalf("access frame = %+v, header height = %v", page.WindowFrame(), page.Screen.HeaderHeight)
	}
	if app.Exists("role:dialog >> label:Back") || app.Exists("id:details-page-access >> text:Access & Privacy") {
		t.Fatal("custom back or title still shown with native header")
	}
	app.StartBack(core.BackEdgeLeft, 0.4).Cancel()
	app.Settle()
	if app.Find("id:details-page-access").ID != page.ID || a.detailsRoom.Get() != room {
		t.Fatal("cancelled swipe replaced the access page or closed the room")
	}
	app.Back()
	app.Settle()
	if !app.Find("id:details-page-main").Screen.HeaderHidden || len(app.Query("role:dialog >> label:Back")) != 1 {
		t.Fatal("returning to the room should restore only its floating back button")
	}
	app.Press("role:dialog >> text:Access & Privacy")
	app.Settle()
	app.Resize(844, 390)
	app.Settle()
	header := app.Find("id:details-page-access").Screen
	closeButton := fmt.Sprintf("view:%d >> label:Close", header.Right)
	if header.HeaderHidden || len(app.Query(closeButton)) != 1 || app.Exists("role:dialog >> label:Close") {
		t.Fatal("rotated card should have one close button in the header and no floating close")
	}
	app.Press(closeButton)
	app.Settle()
	if a.detailsRoom.Get() != "" {
		t.Fatal("explicit close popped the page instead of closing the dialog")
	}
}

func TestDetailsNavPushAndBackPopToMain(t *testing.T) {
	const room = id.RoomID("!nav-push:example.org")
	a, app := newDetailsNavTestApp(t, &state.Room{ID: room, Name: "Lobby", Abbr: "L"})

	longTopic := strings.Repeat("Details scroll line for route reset.\n", 25)
	details := &matrix.RoomDetails{
		ID:                room,
		Name:              "Lobby",
		Abbr:              "L",
		Topic:             longTopic,
		JoinRule:          event.JoinRulePublic,
		HistoryVisibility: event.HistoryVisibilityShared,
		RoomVersion:       "11",
	}
	a.postToRoot(func(cx *core.Scope) {
		a.openDetailsPage(cx, room, detailsPageMain)
		a.detailsData.Set(details)
	})
	app.Settle()
	app.Advance(250 * time.Millisecond)

	if got := a.detailsNav.Routes(); !slices.Equal(got, []detailsPage{detailsPageMain}) {
		t.Fatalf("initial routes = %v, want [main]", got)
	}
	if page := a.currentDetailsPage(); page != detailsPageMain {
		t.Fatalf("initial detailsPage = %q, want main", page)
	}
	app.Find("id:details-page-main")

	app.Scroll("id:room-details-scroll", 160)
	app.Advance(0)
	scrolledY := app.Find("id:room-details-scroll").Offset.Y
	if scrolledY <= 0 {
		t.Fatalf("expected room-details-scroll offset > 0 before push, got %v", scrolledY)
	}

	app.Press("role:dialog >> text:Access & Privacy")
	app.Settle()
	if got := a.detailsNav.Routes(); !slices.Equal(got, []detailsPage{detailsPageMain, detailsPageAccess}) {
		t.Fatalf("routes after push = %v, want [main access]", got)
	}
	if page := a.currentDetailsPage(); page != detailsPageAccess {
		t.Fatalf("detailsPage after push = %q, want access", page)
	}
	app.Find("id:details-page-access")
	app.Find("role:dialog >> text:History Visibility")

	app.Press("role:dialog >> label:Back")
	app.Settle()
	if got := a.detailsNav.Routes(); !slices.Equal(got, []detailsPage{detailsPageMain}) {
		t.Fatalf("routes after header Back = %v, want [main]", got)
	}
	if page := a.currentDetailsPage(); page != detailsPageMain || a.detailsRoom.Get() != room {
		t.Fatalf("after header Back: page=%q room=%q, want main on %q", page, a.detailsRoom.Get(), room)
	}
	app.Find("role:dialog >> text:Room Version")
	if y := app.Find("id:room-details-scroll").Offset.Y; y != scrolledY {
		t.Fatalf("room-details-scroll Offset.Y after header Back = %v, want %v", y, scrolledY)
	}

	app.Press("role:dialog >> text:Access & Privacy")
	app.Settle()
	app.Back()
	app.Settle()
	if got := a.detailsNav.Routes(); !slices.Equal(got, []detailsPage{detailsPageMain}) {
		t.Fatalf("routes after Back() = %v, want [main]", got)
	}
	if a.detailsRoom.Get() != room {
		t.Fatalf("first Back() closed details dialog: room=%q", a.detailsRoom.Get())
	}
	if y := app.Find("id:room-details-scroll").Offset.Y; y != scrolledY {
		t.Fatalf("room-details-scroll Offset.Y after Back() = %v, want %v", y, scrolledY)
	}

	app.Back()
	app.Settle()
	if a.detailsRoom.Get() != "" {
		t.Fatalf("second Back() left details open on %q", a.detailsRoom.Get())
	}
}

func TestDetailsNavRoomSwitchResetsToMain(t *testing.T) {
	const roomA = id.RoomID("!nav-room-a:example.org")
	const roomB = id.RoomID("!nav-room-b:example.org")
	a, app := newDetailsNavTestApp(
		t,
		&state.Room{ID: roomA, Name: "Alpha", Abbr: "A"},
		&state.Room{ID: roomB, Name: "Beta", Abbr: "B"},
	)

	detailsA := &matrix.RoomDetails{
		ID:                roomA,
		Name:              "Alpha",
		Abbr:              "A",
		JoinRule:          event.JoinRulePublic,
		HistoryVisibility: event.HistoryVisibilityShared,
	}
	detailsB := &matrix.RoomDetails{
		ID:                roomB,
		Name:              "Beta",
		Abbr:              "B",
		JoinRule:          event.JoinRuleInvite,
		HistoryVisibility: event.HistoryVisibilityJoined,
	}

	a.postToRoot(func(cx *core.Scope) {
		a.openDetailsPage(cx, roomA, detailsPageMain)
		a.detailsData.Set(detailsA)
	})
	app.Settle()
	app.Press("role:dialog >> text:Access & Privacy")
	app.Settle()
	if page := a.currentDetailsPage(); page != detailsPageAccess {
		t.Fatalf("detailsPage before switch = %q, want access", page)
	}

	// Switching detailsRoom directly resets the nav stack to root.
	a.postToRoot(func(*core.Scope) {
		a.detailsData.Set(detailsB)
		a.detailsRoom.Set(roomB)
	})
	app.Settle()
	if got := a.detailsNav.Routes(); !slices.Equal(got, []detailsPage{detailsPageMain}) {
		t.Fatalf("routes after direct room switch = %v, want [main]", got)
	}
	if page := a.currentDetailsPage(); page != detailsPageMain || a.detailsRoom.Get() != roomB {
		t.Fatalf("after room switch: page=%q room=%q, want main on %q", page, a.detailsRoom.Get(), roomB)
	}
	app.Find("id:details-page-main >> text:Beta")
	if app.Exists("role:dialog >> text:History Visibility") {
		t.Fatal("subpage content remained visible after switching rooms")
	}
}

func TestDetailsNavDisappearingPermissionSubpageRecoversToMain(t *testing.T) {
	const room = id.RoomID("!nav-perms:example.org")
	a, app := newDetailsNavTestApp(t, &state.Room{ID: room, Name: "PermRoom", Abbr: "P"})
	a.roomSettingsHooks = &roomSettingsTestHooks{
		getPowerLevels: func(id.RoomID) matrix.RoomPowerLevelsSnapshot {
			return matrix.RoomPowerLevelsSnapshot{}
		},
	}

	a.postToRoot(func(cx *core.Scope) {
		a.openDetailsPage(cx, room, detailsPageMain)
		a.detailsData.Set(&matrix.RoomDetails{
			ID:             room,
			Name:           "PermRoom",
			Abbr:           "P",
			HasYourRole:    true,
			YourPowerLevel: 50,
		})
	})
	app.Settle()

	app.Press("role:dialog >> text:Permissions")
	app.Settle()
	if got := a.detailsNav.Routes(); !slices.Equal(got, []detailsPage{detailsPageMain, detailsPagePermissions}) {
		t.Fatalf("routes on permissions = %v, want [main permissions]", got)
	}
	if page := a.currentDetailsPage(); page != detailsPagePermissions {
		t.Fatalf("detailsPage = %q, want permissions", page)
	}
	app.Find("id:details-page-permissions")

	// Removing the permissions capability prunes the invalid route and returns to main.
	a.roomSettingsHooks = nil
	a.postToRoot(func(*core.Scope) {
		a.detailsData.Set(&matrix.RoomDetails{
			ID:             room,
			Name:           "PermRoom",
			Abbr:           "P",
			HasYourRole:    true,
			YourPowerLevel: 50,
		})
	})
	app.Settle()

	if got := a.detailsNav.Routes(); !slices.Equal(got, []detailsPage{detailsPageMain}) {
		t.Fatalf("routes after permissions disappeared = %v, want [main]", got)
	}
	if page := a.currentDetailsPage(); page != detailsPageMain || a.detailsRoom.Get() != room {
		t.Fatalf("after permissions disappeared: page=%q room=%q, want main on %q", page, a.detailsRoom.Get(), room)
	}
	app.Find("id:details-page-main")
	if app.Exists("id:details-page-permissions") {
		t.Fatal("permissions subpage remained mounted after disappearing")
	}
	app.Find("role:dialog >> text:Your Role")
}

func TestDetailsNavDisappearingAdvancedSubpageRecoversToMain(t *testing.T) {
	const room = id.RoomID("!nav-adv:example.org")
	a, app := newDetailsNavTestApp(t, &state.Room{ID: room, Name: "DevRoom", Abbr: "D"})
	a.setDeveloperMode(true)
	a.postToRoot(func(cx *core.Scope) {
		a.openDetailsPage(cx, room, detailsPageMain)
		a.detailsData.Set(&matrix.RoomDetails{
			ID:          room,
			Name:        "DevRoom",
			Abbr:        "D",
			RoomVersion: "11",
		})
	})
	app.Settle()

	app.Press("role:dialog >> text:Advanced")
	app.Settle()
	if got := a.detailsNav.Routes(); !slices.Equal(got, []detailsPage{detailsPageMain, detailsPageAdvanced}) {
		t.Fatalf("routes on advanced = %v, want [main advanced]", got)
	}

	a.setDeveloperMode(false)
	app.Settle()
	app.WaitForGone("id:details-page-advanced", time.Second)
	if got := a.detailsNav.Routes(); !slices.Equal(got, []detailsPage{detailsPageMain}) {
		t.Fatalf("routes after developer mode off = %v, want [main]", got)
	}
	if page := a.currentDetailsPage(); page != detailsPageMain {
		t.Fatalf("detailsPage after developer mode off = %q, want main", page)
	}
	app.Find("id:details-page-main")
	app.Find("role:dialog >> text:Room Version")
}
