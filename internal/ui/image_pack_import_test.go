// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"encoding/base64"
	"fmt"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/matrix"
)

func TestImagePackPreviewOpensLightboxGallery(t *testing.T) {
	a := &App{}
	data, err := base64.StdEncoding.DecodeString("R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7")
	if err != nil {
		t.Fatal(err)
	}
	pic := matrix.ImagePackPreviewImage{Data: data, MIME: "image/gif"}
	d := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.lightbox = core.NewSignal[*lightboxTarget](cx, nil)
		a.rev = core.NewSignal[uint64](cx, 0)
		return core.View{
			Style: core.Style{FlexGrow: 1, Height: core.Pt(740)},
			Children: []core.Node{
				a.imagePackImportPreview(cx, "Practice Room", "Cats", matrix.ImagePackImportPreview{
					Name: "Cats", Replace: true, Replaced: []string{"wave"},
					Before: map[string]matrix.ImagePackPreviewImage{"wave": pic},
					After:  map[string]matrix.ImagePackPreviewImage{"wave": pic},
				}),
				a.imageLightboxDialog(cx, nil),
			},
		}
	}, nsgotest.Size(900, 740))
	original := d.Find("label:Original: wave").Bounds()
	incoming := d.Find("label:Incoming: wave").Bounds()
	if original.Origin.Y != incoming.Origin.Y || original.Origin.X >= incoming.Origin.X {
		t.Fatalf("replacement previews are not side by side: %v and %v", original, incoming)
	}
	d.Press("label:Original: wave")
	d.Settle()
	d.Find("text:Original: wave")
	d.Press("label:Next")
	d.Settle()
	d.Find("text:Incoming: wave")
	d.Press("label:Previous")
	d.Settle()
	d.Find("text:Original: wave")
}

func TestImagePackImportPreviewGroups(t *testing.T) {
	for _, test := range []struct {
		name  string
		width core.Points
	}{{"compact", 390}, {"desktop", 1024}} {
		t.Run(test.name, func(t *testing.T) {
			a := &App{}
			driver := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				return core.View{
					Style: core.Style{Width: core.Pt(test.width), Height: core.Pt(740)},
					Children: []core.Node{a.imagePackImportPreview(cx, "Practice Room", "Old Cats", matrix.ImagePackImportPreview{
						Name: "Cats", Replace: true, Encrypted: true, Added: []string{"new_cat"}, Replaced: []string{"wave"}, Removed: []string{"old_cat"},
					})},
				}
			}, nsgotest.Size(test.width, 740))
			var last core.Points
			for _, label := range []string{"Cats", "Practice Room", "Replaces Old Cats", "Pack images are stored unencrypted on the homeserver, even in encrypted rooms.", "Added (1)", ":new_cat:", "Replaced (1)", ":wave:", "Removed (1)", ":old_cat:"} {
				bounds := driver.Find("text:" + fmt.Sprintf("%q", label)).Bounds()
				if bounds.Origin.Y < last || bounds.Origin.X < 0 || bounds.Origin.X+bounds.Size.Width > test.width {
					t.Fatalf("%s out of order or bounds: %+v", label, bounds)
				}
				last = bounds.Origin.Y
			}
		})
	}
}
