// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package pixel

import (
	"image"
	"image/color"
	"testing"
)

func TestAreaScaleAveragesFineDetail(t *testing.T) {
	t.Parallel()
	// One-pixel black and white columns at a ratio between 1 and 2, where
	// point-sampling scalers alias into stripes.
	src := image.NewRGBA(image.Rect(0, 0, 1401, 3))
	for y := range 3 {
		for x := range 1401 {
			if x%2 == 0 {
				src.SetRGBA(x, y, color.RGBA{0xff, 0xff, 0xff, 0xff})
			} else {
				src.SetRGBA(x, y, color.RGBA{0, 0, 0, 0xff})
			}
		}
	}
	got := AreaScale(src, 720, 2)
	for x := range 720 {
		if v := got.RGBAAt(x, 1).R; v < 0x60 || v > 0xa0 {
			t.Fatalf("column %d = %d, want mid gray", x, v)
		}
	}
}
