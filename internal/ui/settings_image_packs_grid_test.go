// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/state"
)

func TestImagePackGridResize(t *testing.T) {
	app := &App{}
	items := make([]state.CustomEmoji, 13)
	for index := range items {
		items[index].Shortcode = fmt.Sprintf("cat_%02d", index)
	}
	driver := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return app.imagePackItemsView(cx, "pack-preview-list", func() string { return "Empty" }, func() []state.CustomEmoji { return items }, nil)
	}, nsgotest.Size(278, 800))

	// The card has a one-point border on each side of the list.
	for _, test := range []struct {
		width core.Points
		cols  int
		edge  core.Points
	}{
		{278, 3, 80},
		{430, 4, 96},
		{534, 5, 96},
		{638, 6, 96},
		{782, 6, 120},
		{326, 3, 96},
	} {
		driver.Resize(test.width, 800)
		list := driver.Find("id:pack-preview-list").WindowFrame()
		for index, item := range items {
			tile := driver.Find("label::" + item.Shortcode + ":").WindowFrame()
			wantX := list.Origin.X + 10 + core.Points(index%test.cols)*(test.edge+8)
			wantY := list.Origin.Y + 10 + core.Points(index/test.cols)*(test.edge+20+8)
			if tile.Origin.X != wantX || tile.Origin.Y != wantY || tile.Size.Width != test.edge || tile.Size.Height != test.edge+20 {
				t.Fatalf("width %v, %s: got %v, want (%v, %v) size %vx%v", test.width, item.Shortcode, tile, wantX, wantY, test.edge, test.edge+20)
			}
		}
	}
}

func TestImagePackGridActionsAfterResize(t *testing.T) {
	app := &App{}
	items := []state.CustomEmoji{
		{Shortcode: "dog", URL: "mxc://example.org/dog"},
		{Shortcode: "cat_1", URL: "mxc://example.org/one"},
		{Shortcode: "cat_2", URL: "mxc://example.org/two"},
		{Shortcode: "cat_3", URL: "mxc://example.org/three"},
		{Shortcode: "cat_4", URL: "mxc://example.org/four"},
	}
	var removed state.CustomEmoji
	driver := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app.lightbox = core.NewSignal[*lightboxTarget](cx, nil)
		return app.imagePackItemsView(cx, "personal-sticker-list", func() string { return "Empty" }, func() []state.CustomEmoji { return items }, func(item state.CustomEmoji, done func(error)) {
			removed = item
			done(nil)
		})
	}, nsgotest.Size(638, 520))
	driver.Type("label:Search stickers", "cat")
	driver.Resize(326, 520)
	driver.Press("label::cat_4:")
	target := app.lightbox.Get()
	if target == nil || target.MXC != items[4].URL || target.GalleryIndex != 3 || len(target.Gallery) != 4 {
		t.Fatalf("wrong filtered gallery selection: %+v", target)
	}
	driver.Resize(638, 520)
	driver.RightClick("text::cat_4:")
	driver.Press("label:Remove cat_4")
	if removed != items[4] {
		t.Fatalf("removed %+v, want %+v", removed, items[4])
	}
}
