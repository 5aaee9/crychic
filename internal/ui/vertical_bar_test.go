// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

const (
	barTestRoom   = id.RoomID("!lobby:example.org")
	barTestInvite = id.RoomID("!invite:example.org")
)

// An iPhone Duo keeps a strip 84 points wide on edge for its clock and
// signal, except unfolded upright.
var (
	duoFolded   = core.Size{Width: 466, Height: 678}
	duoUnfolded = core.Size{Width: 951, Height: 669}
	duoUpright  = core.Size{Width: 669, Height: 951}
)

func duoEnv(edge core.VerticalBarEdge) core.Environment {
	env := core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, Locale: "en-US", VerticalBarEdge: edge}
	env.SafeArea.Bottom = 34
	switch edge {
	case core.VerticalBarLeading:
		env.SafeArea.Left = 84
	case core.VerticalBarTrailing:
		env.SafeArea.Right = 84
	default:
		env.SafeArea.Top = 82
	}
	return env
}

func seedBarTest(s *state.Store) {
	s.Rooms[barTestRoom] = &state.Room{ID: barTestRoom, Name: "Lobby"}
	s.Invites[barTestInvite] = state.Invite{RoomID: barTestInvite, Name: "Club", Abbr: "C"}
	s.Timelines[barTestRoom] = openTestMessages(barTestRoom, 2)
}

func barTestPicture() *lightboxTarget {
	return lightboxTargetFromMessage(&state.Message{
		EventID: "$picture", RoomID: barTestRoom, MsgType: "m.image", MediaMXC: "mxc://example.org/1",
		Body: "Sunset", Sender: "@bob:example.org", SenderName: "Bob",
	})
}

func TestVerticalBarLeavesTheLayoutWhatItDoesNotTake(t *testing.T) {
	resetUIScale(t)
	sideways := core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, Locale: "en-US", SafeArea: core.Edges{Left: 62, Right: 62, Bottom: 20}}
	for _, tc := range []struct {
		name  string
		size  core.Size
		env   core.Environment
		width float32
		want  layoutMode
	}{
		{"folded", duoFolded, duoEnv(core.VerticalBarTrailing), 382, layoutMobile},
		{"unfolded", duoUnfolded, duoEnv(core.VerticalBarTrailing), 867, layoutHalf},
		{"unfolded, bar on the left", duoUnfolded, duoEnv(core.VerticalBarLeading), 867, layoutHalf},
		{"unfolded upright", duoUpright, duoEnv(core.VerticalBarUnspecified), 669, layoutNarrow},
		{"another iPhone on its side", core.Size{Width: 874, Height: 402}, sideways, 874, layoutHalf},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := newMobileFullScreenTestApp(t, tc.env, tc.size.Width, tc.size.Height, nil)
			if got := a.logicalWidth(); got != tc.width {
				t.Errorf("logicalWidth = %v, want %v", got, tc.width)
			}
			if got := a.layoutMode(); got != tc.want {
				t.Errorf("layoutMode = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestDialogsStayClearOfTheVerticalBar(t *testing.T) {
	resetUIScale(t)
	const dialog = "role:dialog >> role:dialog"
	for _, tc := range []struct {
		name   string
		size   core.Size
		edge   core.VerticalBarEdge
		page   bool // the dialogs that can fill the window do
		usable core.Bounds
	}{
		{"folded", duoFolded, core.VerticalBarTrailing, true, core.Bounds{Size: core.Size{Width: 382, Height: 678}}},
		{"unfolded", duoUnfolded, core.VerticalBarTrailing, false, core.Bounds{Size: core.Size{Width: 867, Height: 669}}},
		{"unfolded, bar on the left", duoUnfolded, core.VerticalBarLeading, false, core.Bounds{Origin: core.Point{X: 84}, Size: core.Size{Width: 867, Height: 669}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, app := newMobileFullScreenTestApp(t, duoEnv(tc.edge), tc.size.Width, tc.size.Height, seedBarTest)
			clear := func(name string, b core.Bounds) {
				t.Helper()
				if left, right := b.Origin.X, b.Origin.X+b.Size.Width; left < tc.usable.Origin.X || right > tc.usable.Origin.X+tc.usable.Size.Width {
					t.Errorf("%s spans %v to %v, want inside %+v", name, left, right, tc.usable)
				}
			}
			centered := func(name string, b core.Bounds) {
				t.Helper()
				clear(name, b)
				if got, want := b.Origin.X+b.Size.Width/2, tc.usable.Origin.X+tc.usable.Size.Width/2; got < want-1 || got > want+1 {
					t.Errorf("%s is centered at %v, want %v", name, got, want)
				}
			}

			a.openCreateRoom(createRoomTarget{})
			settleMobileFullScreenDialog(t, app)
			frame := app.Find(dialog).WindowFrame()
			if tc.page {
				if frame.Size != tc.size {
					t.Errorf("room creation covers %v, want the window %v", frame.Size, tc.size)
				}
				clear("room creation submit", app.Find("id:create-room-submit").WindowFrame())
			} else {
				centered("room creation", frame)
			}
			a.dismissModal("create-room")
			settleMobileFullScreenDialog(t, app)

			// A dialog that stays a card at every size.
			a.openLeaveRoom(barTestRoom)
			settleMobileFullScreenDialog(t, app)
			centered("leaving a room", app.Find(dialog).WindowFrame())
		})
	}
}

// placeBarBack stands in for the system, which puts the back button at at,
// then at each corner that move reports.
func placeBarBack(t *testing.T, at core.Point) (move func(core.Point), edges *[]core.VerticalBarEdge) {
	t.Helper()
	var report func(core.Point)
	edges = new([]core.VerticalBarEdge)
	system := followBarBack
	t.Cleanup(func() { followBarBack = system })
	followBarBack = func(edge core.VerticalBarEdge, moved func(core.Point)) func() {
		*edges = append(*edges, edge)
		report = moved
		moved(at)
		return func() { report = nil }
	}
	return func(at core.Point) { report(at) }, edges
}

const barBack = "id:vertical-bar-back"

var (
	foldedBack   = core.Point{X: 394, Y: 174}
	unfoldedBack = core.Point{X: 879, Y: 124}
)

// wantBarBack checks that the button in the strip is the one way back shown.
func wantBarBack(t *testing.T, app *nsgotest.App, label string, at core.Point) {
	t.Helper()
	want := core.Bounds{Origin: at, Size: core.Size{Width: barBackSize, Height: barBackSize}}
	b := app.Find(barBack)
	if got := b.WindowFrame(); got != want {
		t.Errorf("the back button is at %+v, want %+v", got, want)
	}
	if b.Props.Label != label {
		t.Errorf("the back button is labeled %q, want %q", b.Props.Label, label)
	}
	for _, arrow := range []string{`label:"Back"`, `label:"Back to rooms"`, `label:"Back to chat"`} {
		for _, v := range app.Query(arrow) {
			if v.Props.TestID != "vertical-bar-back" {
				t.Errorf("%s is also shown at %+v", arrow, v.WindowFrame())
			}
		}
	}
}

func pressBarBack(t *testing.T, app *nsgotest.App) {
	t.Helper()
	app.Press(barBack)
	settleMobileFullScreenDialog(t, app)
}

func TestVerticalBarHoldsTheBackButtonOfPages(t *testing.T) {
	resetUIScale(t)
	placeBarBack(t, foldedBack)
	a, app := newMobileFullScreenTestApp(t, duoEnv(core.VerticalBarTrailing), duoFolded.Width, duoFolded.Height, seedBarTest)
	if app.Exists(barBack) {
		t.Fatal("the room list has a back button")
	}

	a.selectRoom(barTestRoom)
	settleMobileFullScreenDialog(t, app)
	wantBarBack(t, app, "Back to rooms", foldedBack)

	a.toggleMessageSelection("$m0")
	settleMobileFullScreenDialog(t, app)
	if app.Exists(barBack) {
		t.Fatal("selection still offers Back to rooms in the vertical bar")
	}
	app.Press("id:message-selection-header >> label:Cancel Selection")
	settleMobileFullScreenDialog(t, app)
	wantBarBack(t, app, "Back to rooms", foldedBack)

	a.openThread(barTestRoom, openTestMessages(barTestRoom, 1)[0].EventID)
	settleMobileFullScreenDialog(t, app)
	wantBarBack(t, app, "Back to chat", foldedBack)
	pressBarBack(t, app)
	if a.threadPageOpen() || a.selectedRoom.Get() != barTestRoom {
		t.Fatalf("back from the thread: thread open = %v, room = %q", a.threadPageOpen(), a.selectedRoom.Get())
	}

	wantBarBack(t, app, "Back to rooms", foldedBack)
	pressBarBack(t, app)
	if a.selectedRoom.Get() != "" || a.activePane.Get() != paneRooms {
		t.Fatalf("back from the chat: room = %q, pane = %v", a.selectedRoom.Get(), a.activePane.Get())
	}
	if app.Exists(barBack) {
		t.Fatal("the back button stayed on the room list")
	}

	a.selectInvite(barTestInvite)
	settleMobileFullScreenDialog(t, app)
	wantBarBack(t, app, "Back to rooms", foldedBack)
	pressBarBack(t, app)
	if a.activePane.Get() != paneRooms || a.invitePreviewOpen() || app.Exists(barBack) {
		t.Fatalf("back from the invite: pane = %v, button = %v", a.activePane.Get(), app.Exists(barBack))
	}

	a.addingAccount.Set(true)
	settleMobileFullScreenDialog(t, app)
	wantBarBack(t, app, "Back", foldedBack)
	pressBarBack(t, app)
	if a.addingAccount.Get() || app.Exists(barBack) {
		t.Fatalf("back from adding an account: adding = %v, button = %v", a.addingAccount.Get(), app.Exists(barBack))
	}
}

func TestVerticalBarHoldsTheBackButtonOfDialogs(t *testing.T) {
	resetUIScale(t)
	placeBarBack(t, foldedBack)
	a, app := newMobileFullScreenTestApp(t, duoEnv(core.VerticalBarTrailing), duoFolded.Width, duoFolded.Height, seedBarTest)

	t.Run("dialog", func(t *testing.T) {
		a.openCreateRoom(createRoomTarget{})
		settleMobileFullScreenDialog(t, app)
		wantBarBack(t, app, "Back", foldedBack)
		pressBarBack(t, app)
		if a.hasModal("create-room") || app.Exists(barBack) {
			t.Fatal("back did not close the dialog")
		}
	})

	t.Run("settings", func(t *testing.T) {
		a.openSettings()
		settleMobileFullScreenDialog(t, app)
		wantBarBack(t, app, "Back", foldedBack)
		app.Press(`role:dialog >> text:"General"`)
		settleMobileFullScreenDialog(t, app)
		wantBarBack(t, app, "Back", foldedBack)
		pressBarBack(t, app)
		if !a.settingsOpen.Get() || app.Exists("id:settings-language-select") {
			t.Fatal("back from a section did not lead to the list of sections")
		}
		wantBarBack(t, app, "Back", foldedBack)
		pressBarBack(t, app)
		if a.settingsOpen.Get() || app.Exists(barBack) {
			t.Fatal("back from the list of sections did not close settings")
		}
	})

	t.Run("details", func(t *testing.T) {
		app.Post(func() { a.openDetailsPage(a.rootCx, barTestRoom, detailsPageAdvanced) })
		settleMobileFullScreenDialog(t, app)
		wantBarBack(t, app, "Back", foldedBack)
		pressBarBack(t, app)
		if page := a.currentDetailsPage(); a.detailsRoom.Get() != barTestRoom || page != detailsPageMain {
			t.Fatalf("back from a details page: room = %q, page = %v", a.detailsRoom.Get(), page)
		}
		pressBarBack(t, app)
		if a.detailsRoom.Get() != "" || app.Exists(barBack) {
			t.Fatal("back from the details did not close them")
		}
	})

	t.Run("user details", func(t *testing.T) {
		app.Post(func() { a.openUserDetails(a.rootCx, "@bob:example.org", barTestRoom) })
		settleMobileFullScreenDialog(t, app)
		wantBarBack(t, app, "Back", foldedBack)
		pressBarBack(t, app)
		if app.Exists("role:dialog") || app.Exists(barBack) {
			t.Fatal("back did not close the user details")
		}
	})

	t.Run("picture", func(t *testing.T) {
		a.lightbox.Set(barTestPicture())
		settleMobileFullScreenDialog(t, app)
		wantBarBack(t, app, "Back", foldedBack)
		app.Key("f")
		settleMobileFullScreenDialog(t, app)
		if app.Exists(barBack) {
			t.Fatal("the picture in full screen has a back button beside it")
		}
		app.Key("escape")
		settleMobileFullScreenDialog(t, app)
		wantBarBack(t, app, "Back", foldedBack)
		pressBarBack(t, app)
		if a.lightbox.Get() != nil || app.Exists(barBack) {
			t.Fatal("back did not close the picture")
		}
	})

	t.Run("search", func(t *testing.T) {
		app.Press("id:sidebar-search")
		settleMobileFullScreenDialog(t, app)
		wantBarBack(t, app, "Back", foldedBack)
		pressBarBack(t, app)
		if app.Exists("id:global-search-input") || app.Exists(barBack) {
			t.Fatal("back did not close the search")
		}
	})
}

// Beside the room list, only what covers the open room has something to go
// back to.
func TestVerticalBarBackButtonBesideTheRoomList(t *testing.T) {
	resetUIScale(t)
	placeBarBack(t, unfoldedBack)
	a, app := newMobileFullScreenTestApp(t, duoEnv(core.VerticalBarTrailing), duoUnfolded.Width, duoUnfolded.Height, seedBarTest)

	a.selectInvite(barTestInvite)
	settleMobileFullScreenDialog(t, app)
	if app.Exists(barBack) {
		t.Fatal("an invite with no room under it has a back button")
	}
	a.selectRoom(barTestRoom)
	settleMobileFullScreenDialog(t, app)
	if app.Exists(barBack) {
		t.Fatal("the chat beside the room list has a back button")
	}

	a.openThread(barTestRoom, openTestMessages(barTestRoom, 1)[0].EventID)
	settleMobileFullScreenDialog(t, app)
	wantBarBack(t, app, "Back to chat", unfoldedBack)
	pressBarBack(t, app)
	if a.threadPageOpen() || app.Exists(barBack) {
		t.Fatal("back did not close the thread")
	}

	a.selectInvite(barTestInvite)
	settleMobileFullScreenDialog(t, app)
	wantBarBack(t, app, "Back", unfoldedBack)
	pressBarBack(t, app)
	if a.selectedInvite.Get() != "" || a.selectedRoom.Get() != barTestRoom || app.Exists(barBack) {
		t.Fatalf("back from the invite: invite = %q, room = %q", a.selectedInvite.Get(), a.selectedRoom.Get())
	}

	// Dialogs stay cards here and keep their close buttons.
	a.openSettings()
	settleMobileFullScreenDialog(t, app)
	if closes := app.Exists(`role:dialog >> label:"Close"`); app.Exists(barBack) || !closes {
		t.Fatalf("settings: back button = %v, close button = %v", app.Exists(barBack), closes)
	}
}

// The viewer in full screen reaches under the strip, but its buttons do not.
func TestFullScreenViewerButtonsStayClearOfTheVerticalBar(t *testing.T) {
	resetUIScale(t)
	for _, tc := range []struct {
		name  string
		size  core.Size
		edge  core.VerticalBarEdge
		right core.Points
	}{
		{"folded", duoFolded, core.VerticalBarTrailing, 466 - 84},
		{"unfolded", duoUnfolded, core.VerticalBarTrailing, 951 - 84},
		{"unfolded, bar on the left", duoUnfolded, core.VerticalBarLeading, 951},
		{"unfolded upright", duoUpright, core.VerticalBarUnspecified, 669},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, app := newMobileFullScreenTestApp(t, duoEnv(tc.edge), tc.size.Width, tc.size.Height, seedBarTest)
			a.lightbox.Set(barTestPicture())
			settleMobileFullScreenDialog(t, app)
			app.Key("f")
			settleMobileFullScreenDialog(t, app)
			f := app.Find("id:lightbox-fullscreen-controls").WindowFrame()
			if got, want := f.Origin.X+f.Size.Width, tc.right-uiPt(12); !near(got, want) {
				t.Errorf("the buttons end at %v, want %v", got, want)
			}
		})
	}
}

// A room left while the list was beside it leaves a blank page once folded.
func TestVerticalBarBackButtonLeavesABlankPage(t *testing.T) {
	resetUIScale(t)
	placeBarBack(t, foldedBack)
	a, app := newMobileFullScreenTestApp(t, duoEnv(core.VerticalBarTrailing), duoFolded.Width, duoFolded.Height, seedBarTest)
	a.selectRoom(barTestRoom)
	settleMobileFullScreenDialog(t, app)

	app.Resize(duoUnfolded.Width, duoUnfolded.Height)
	settleMobileFullScreenDialog(t, app)
	app.Post(a.deselectRoom)
	settleMobileFullScreenDialog(t, app)
	app.Resize(duoFolded.Width, duoFolded.Height)
	settleMobileFullScreenDialog(t, app)
	wantBarBack(t, app, "Back to rooms", foldedBack)
	pressBarBack(t, app)
	if a.activePane.Get() != paneRooms || app.Exists(barBack) {
		t.Fatalf("back from the blank page: pane = %v, button = %v", a.activePane.Get(), app.Exists(barBack))
	}
}

// A dialog covers the button of the page under it, also when the strip comes
// after the dialog.
func TestVerticalBarBackButtonUnderDialogs(t *testing.T) {
	for _, tc := range []struct {
		name string
		edge core.VerticalBarEdge
		size core.Size
	}{
		{"opened folded", core.VerticalBarTrailing, duoFolded},
		{"opened upright, then folded", core.VerticalBarUnspecified, duoUpright},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resetUIScale(t)
			placeBarBack(t, foldedBack)
			a, app := newMobileFullScreenTestApp(t, duoEnv(tc.edge), tc.size.Width, tc.size.Height, seedBarTest)
			a.selectRoom(barTestRoom)
			settleMobileFullScreenDialog(t, app)
			a.openSettings()
			settleMobileFullScreenDialog(t, app)
			app.SetEnvironment(duoEnv(core.VerticalBarTrailing))
			app.Resize(duoFolded.Width, duoFolded.Height)
			settleMobileFullScreenDialog(t, app)

			finger := app.Touch("role:dialog >> nth=0", core.Point{X: foldedBack.X + barBackSize/2, Y: foldedBack.Y + barBackSize/2})
			finger.Lift()
			settleMobileFullScreenDialog(t, app)
			if a.settingsOpen.Get() || a.selectedRoom.Get() != barTestRoom {
				t.Fatalf("back from settings over a chat: settings = %v, room = %q", a.settingsOpen.Get(), a.selectedRoom.Get())
			}
			wantBarBack(t, app, "Back to rooms", foldedBack)
		})
	}
}

// The chevron is as large as the system's, whatever the text size, and swells
// with the glass under a finger.
func TestVerticalBarBackButtonChevron(t *testing.T) {
	resetUIScale(t)
	placeBarBack(t, foldedBack)
	env := duoEnv(core.VerticalBarTrailing)
	env.FontScale = 2
	a, app := newMobileFullScreenTestApp(t, env, duoFolded.Width, duoFolded.Height, seedBarTest)
	a.selectRoom(barTestRoom)
	settleMobileFullScreenDialog(t, app)

	chevron := func() *nsgotest.View { return app.Find(barBack).Children[0] }
	if got := chevron().Frame.Size.Height; got != 17 {
		t.Errorf("the chevron is %v high, want 17", got)
	}
	middle := core.Point{X: barBackSize / 2, Y: barBackSize / 2}
	finger := app.Touch(barBack, middle)
	app.Settle()
	if got := chevron().Style.Transform.Scale; got <= 1 {
		t.Errorf("under a finger, the chevron has scale %v, want more than 1", got)
	}
	finger.Lift()
	settleMobileFullScreenDialog(t, app)
	if a.selectedRoom.Get() != "" || app.Exists(barBack) {
		t.Fatalf("back from the chat: room = %q, button = %v", a.selectedRoom.Get(), app.Exists(barBack))
	}
}

func TestVerticalBarBackButtonFollowsTheSystem(t *testing.T) {
	resetUIScale(t)
	move, edges := placeBarBack(t, foldedBack)
	a, app := newMobileFullScreenTestApp(t, duoEnv(core.VerticalBarTrailing), duoFolded.Width, duoFolded.Height, seedBarTest)
	a.selectRoom(barTestRoom)
	settleMobileFullScreenDialog(t, app)

	lower := core.Point{X: 394, Y: 210}
	move(lower)
	app.Settle()
	wantBarBack(t, app, "Back to rooms", lower)

	// Unfolded upright, the window has no strip, and the arrow is back.
	app.SetEnvironment(duoEnv(core.VerticalBarUnspecified))
	app.Resize(duoUpright.Width, duoUpright.Height)
	settleMobileFullScreenDialog(t, app)
	if arrow := app.Exists(`label:"Back to rooms"`); app.Exists(barBack) || !arrow {
		t.Fatalf("without a strip: button = %v, arrow = %v", app.Exists(barBack), arrow)
	}

	app.SetEnvironment(duoEnv(core.VerticalBarTrailing))
	app.Resize(duoFolded.Width, duoFolded.Height)
	settleMobileFullScreenDialog(t, app)
	wantBarBack(t, app, "Back to rooms", lower)
	if len(*edges) != 1 {
		t.Fatalf("asked the system for the edges %v, want one", *edges)
	}

	app.SetEnvironment(duoEnv(core.VerticalBarLeading))
	settleMobileFullScreenDialog(t, app)
	wantBarBack(t, app, "Back to rooms", foldedBack)
	if len(*edges) != 2 || (*edges)[1] != core.VerticalBarLeading {
		t.Fatalf("asked the system for the edges %v, want the leading one last", *edges)
	}
}

// Until the system says where the button goes, pages keep the arrows in their
// headers.
func TestArrowsStayWithoutAPlaceInTheVerticalBar(t *testing.T) {
	resetUIScale(t)
	a, app := newMobileFullScreenTestApp(t, duoEnv(core.VerticalBarTrailing), duoFolded.Width, duoFolded.Height, seedBarTest)
	var firstArrow core.Bounds
	want := func(name, arrow string) {
		t.Helper()
		settleMobileFullScreenDialog(t, app)
		if app.Exists(barBack) {
			t.Errorf("%s has a button in the strip", name)
		}
		// The chat has a larger touch target. Compare the icons themselves.
		got := app.Find(arrow).Children[0].WindowFrame()
		center := uiPt(headerBarHeight) / 2
		want := core.Bounds{Origin: core.Point{X: center - got.Size.Width/2, Y: center - got.Size.Height/2}, Size: got.Size}
		if !nearBounds(got, want, 1) {
			t.Errorf("%s has its arrow at %v, want near %v", name, got, want)
		}
		if firstArrow == (core.Bounds{}) {
			firstArrow = got
		} else if !nearBounds(got, firstArrow, 1) {
			t.Errorf("%s has its arrow at %v, want aligned with %v", name, got, firstArrow)
		}
	}
	a.selectRoom(barTestRoom)
	want("the chat", `label:"Back to rooms"`)
	a.openThread(barTestRoom, openTestMessages(barTestRoom, 1)[0].EventID)
	want("the thread", `label:"Back to chat"`)
	a.openSettings()
	want("settings", `role:dialog >> label:"Back"`)
}
