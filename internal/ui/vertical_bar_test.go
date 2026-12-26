// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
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
			a.createRoomOpen.Set(false)
			settleMobileFullScreenDialog(t, app)

			// A dialog that stays a card at every size.
			a.leaveRoomTarget.Set(barTestRoom)
			settleMobileFullScreenDialog(t, app)
			centered("leaving a room", app.Find(dialog).WindowFrame())
		})
	}
}

// The viewer in full screen reaches under the strip, but its buttons do not.
func TestFullScreenViewerButtonsStayClearOfTheVerticalBar(t *testing.T) {
	resetUIScale(t)
	for _, tc := range []struct {
		name string
		size core.Size
		edge core.VerticalBarEdge
		want core.Points
	}{
		{"folded", duoFolded, core.VerticalBarTrailing, 466 - 84 - 12},
		{"unfolded", duoUnfolded, core.VerticalBarTrailing, 951 - 84 - 12},
		{"unfolded, bar on the left", duoUnfolded, core.VerticalBarLeading, 951 - 12},
		{"unfolded upright", duoUpright, core.VerticalBarUnspecified, 669 - 12},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, app := newMobileFullScreenTestApp(t, duoEnv(tc.edge), tc.size.Width, tc.size.Height, seedBarTest)
			a.lightbox.Set(barTestPicture())
			settleMobileFullScreenDialog(t, app)
			app.Key("f")
			settleMobileFullScreenDialog(t, app)
			f := app.Find("id:lightbox-fullscreen-controls").WindowFrame()
			if got := f.Origin.X + f.Size.Width; got != tc.want {
				t.Errorf("the buttons end at %v, want %v", got, tc.want)
			}
		})
	}
}
