// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func checkHeaderTargets(t *testing.T, app *nsgotest.App, size core.Points, actions ...string) {
	t.Helper()
	bar := app.Find("id:chat-header").WindowFrame()
	right := bar.Origin.X
	for _, selector := range append([]string{"label:Back to rooms", "label:Room details"}, actions...) {
		frame := app.Find("id:chat-header >> " + selector).WindowFrame()
		if selector == "label:Room details" {
			if frame.Size.Width < size || frame.Size.Height < size {
				t.Errorf("room details too small: %v", frame)
			}
		} else if frame.Size.Width != size || frame.Size.Height != size {
			t.Errorf("%s: got %v, want %v square", selector, frame, size)
		}
		if frame.Origin.X < right || frame.Origin.X+frame.Size.Width > bar.Origin.X+bar.Size.Width ||
			frame.Origin.Y < bar.Origin.Y || frame.Origin.Y+frame.Size.Height > bar.Origin.Y+bar.Size.Height {
			t.Errorf("%s: %v overlaps previous edge %v or exceeds header %v", selector, frame, right, bar)
		}
		right = frame.Origin.X + frame.Size.Width
	}
}

func TestChatHeaderTouchFolding(t *testing.T) {
	for _, tc := range []struct {
		os   core.OS
		size core.Points
	}{
		{core.OSIOS, 44},
		{core.OSAndroid, 48},
	} {
		t.Run(string(tc.os), func(t *testing.T) {
			env := core.Environment{OS: tc.os, Idiom: core.IdiomPhone, Locale: "en-US", ReduceMotion: true}
			_, app := newHeaderTestAppIn(t, 320, env)
			checkHeaderTargets(t, app, tc.size, "id:chat-header-more")
			// At 500pt the phone scale is 1.1. The title budget leaves room
			// for three 44pt slots but only two 48dp slots, including overflow.
			app.Resize(500, 600)
			app.Settle()
			if tc.os == core.OSIOS {
				checkHeaderTargets(t, app, tc.size, "id:chat-jump-date", "label:Search this room", "id:chat-header-more")
			} else {
				checkHeaderTargets(t, app, tc.size, "id:chat-jump-date", "id:chat-header-more")
				if app.Exists("id:chat-header >> label:Search this room") {
					t.Fatal("search should fold on Android")
				}
			}
			app.Resize(630, 600)
			app.Settle()
			checkHeaderTargets(t, app, tc.size, "id:chat-jump-date", "label:Search this room", "id:chat-room-translate", "id:chat-header-more")
			app.Touch("id:chat-jump-date", core.Point{X: tc.size - 1, Y: tc.size / 2}).Lift()
			app.Settle()
			app.Find("id:chat-jump-date-calendar")
			app.Key("escape")
			app.Settle()
			app.Resize(390, 600)
			app.Settle()
			checkHeaderTargets(t, app, tc.size, "id:chat-header-more")
			// Folded popovers keep a disabled anchor over overflow. Tap the
			// outer edge and verify that the menu still owns the whole target.
			app.Touch("id:chat-header-more", core.Point{X: 1, Y: tc.size / 2}).Lift()
			app.Settle()
			app.Press("role:menu >> label:Jump to date")
			app.Settle()
			app.Find("id:chat-jump-date-calendar")
		})
	}
}

func TestChatHeaderLargeText(t *testing.T) {
	env := core.Environment{OS: core.OSAndroid, Idiom: core.IdiomPhone, Locale: "en-US", ReduceMotion: true}
	a, app := newHeaderTestAppIn(t, 320, env)
	const name = "id:chat-header >> text:A room with a rather long name"
	normal := app.Find(name).WindowFrame().Size.Height
	env.FontScale = 2
	app.SetEnvironment(env)
	app.Settle()
	checkHeaderTargets(t, app, 48, "id:chat-header-more")
	title := app.Find("id:chat-header >> label:Room details").WindowFrame()
	line := app.Find(name).WindowFrame()
	topic := app.Find("id:chat-header >> text:Topic").WindowFrame()
	if line.Size.Height < 1.8*normal || line.Size.Height > 2.2*normal || line.Size.Width <= 0 {
		t.Fatalf("expected one line at double the text size, normal height %v, got %v", normal, line)
	}
	if line.Origin.Y < title.Origin.Y || line.Origin.Y+line.Size.Height > topic.Origin.Y ||
		topic.Origin.Y+topic.Size.Height > title.Origin.Y+title.Size.Height {
		t.Fatalf("name %v and topic %v must fit in order inside %v", line, topic, title)
	}
	app.Touch("id:chat-header >> label:Back to rooms", core.Point{X: 47, Y: 24}).Lift()
	app.Settle()
	if a.selectedRoom.GetUntracked() != "" {
		t.Fatal("back button's trailing edge did not leave the room")
	}
}
