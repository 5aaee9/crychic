// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build ios

package ui

import (
	"sync"

	"github.com/ebitengine/purego/objc"
	"github.com/nsgo-dev/nsgo/apple"
	"github.com/nsgo-dev/nsgo/core"
)

// systemBarBack stretches a hidden view from the corner of the window to where
// UIKit starts a bar on edge. The size of the view then tells the place, and
// UIKit lays the view out again whenever the clock, the camera or a fold moves
// the bar.
func systemBarBack(edge core.VerticalBarEdge, moved func(core.Point)) (stop func()) {
	var view objc.ID
	apple.OnMain(func() { view = followBar(edge, moved) })
	return func() {
		apple.OnMain(func() {
			delete(barFollowers, view)
			view.Send(objc.RegisterName("removeFromSuperview"))
		})
	}
}

// barFollowers holds what each hidden view reports to. Only the main thread
// touches it.
var barFollowers = map[objc.ID]func(core.Point){}

var barFollowerClass = sync.OnceValues(func() (objc.Class, error) {
	type size struct{ Width, Height float64 }
	type rect struct {
		X, Y float64
		Size size
	}
	boundsSize := func(view objc.ID) (width, height core.Points) {
		s := objc.Send[rect](view, objc.RegisterName("bounds")).Size
		return core.Points(s.Width), core.Points(s.Height)
	}
	return objc.RegisterClass("CrychicBarFollower", objc.GetClass("UIView"), nil, nil, []objc.MethodDef{{
		Cmd: objc.RegisterName("layoutSubviews"),
		Fn: func(self objc.ID, _ objc.SEL) {
			moved := barFollowers[self]
			if moved == nil {
				return
			}
			x, y := boundsSize(self)
			window, _ := boundsSize(self.Send(objc.RegisterName("superview")))
			// With nothing above it, a bar starts at the very top, and UIKit
			// keeps its buttons as far from there as from the side.
			side := min(x, window-x-barBackSize)
			moved(core.Point{X: x, Y: max(y, side)})
		},
	}})
})

// followBar adds the hidden view to the app's root view, which outlives the
// window the system may take from an app in the background.
func followBar(edge core.VerticalBarEdge, moved func(core.Point)) objc.ID {
	const leading, trailing = 1 << 1, 1 << 3 // NSDirectionalRectEdge
	directional := uint(trailing)
	if edge == core.VerticalBarLeading {
		directional = leading
	}
	regions, onEdge := objc.ID(objc.GetClass("UIViewLayoutRegion")), objc.RegisterName("layoutRegionForBarOnDirectionalEdge:extent:")
	root := appRootView()
	if root == 0 || regions == 0 || !respondsTo(regions, onEdge) {
		return 0
	}
	class, err := barFollowerClass()
	if err != nil {
		return 0
	}
	bar := root.Send(objc.RegisterName("layoutGuideForLayoutRegion:"), regions.Send(onEdge, directional, float64(barBackSize)))
	view := objc.ID(class).Send(objc.RegisterName("alloc")).Send(objc.RegisterName("init"))
	barFollowers[view] = moved
	view.Send(objc.RegisterName("setHidden:"), true)
	view.Send(objc.RegisterName("setUserInteractionEnabled:"), false)
	view.Send(objc.RegisterName("setTranslatesAutoresizingMaskIntoConstraints:"), false)
	root.Send(objc.RegisterName("addSubview:"), view)
	view.Send(objc.RegisterName("release"))
	for _, side := range []struct {
		of     string
		to     objc.ID
		anchor string
	}{
		{"leftAnchor", root, "leftAnchor"},
		{"topAnchor", root, "topAnchor"},
		{"rightAnchor", bar, "leftAnchor"},
		{"bottomAnchor", bar, "topAnchor"},
	} {
		view.Send(objc.RegisterName(side.of)).
			Send(objc.RegisterName("constraintEqualToAnchor:"), side.to.Send(objc.RegisterName(side.anchor))).
			Send(objc.RegisterName("setActive:"), true)
	}
	return view
}

// appRootView returns the view that fills the app's window, or 0.
func appRootView() objc.ID {
	keyWindow := objc.RegisterName("keyWindow")
	scenes := objc.ID(objc.GetClass("UIApplication")).
		Send(objc.RegisterName("sharedApplication")).
		Send(objc.RegisterName("connectedScenes")).
		Send(objc.RegisterName("allObjects"))
	for i := range objc.Send[uint](scenes, objc.RegisterName("count")) {
		scene := scenes.Send(objc.RegisterName("objectAtIndex:"), i)
		if !respondsTo(scene, keyWindow) {
			continue
		}
		window := scene.Send(keyWindow)
		if window == 0 {
			window = scene.Send(objc.RegisterName("windows")).Send(objc.RegisterName("firstObject"))
		}
		if root := window.Send(objc.RegisterName("rootViewController")).Send(objc.RegisterName("view")); root != 0 {
			return root
		}
	}
	return 0
}

func respondsTo(obj objc.ID, sel objc.SEL) bool {
	return objc.Send[bool](obj, objc.RegisterName("respondsToSelector:"), sel)
}
