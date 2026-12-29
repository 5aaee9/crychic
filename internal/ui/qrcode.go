// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"
	"github.com/makiuchi-d/gozxing/qrcode/decoder"
	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/locales"
)

// qrQuietZone is the light border, in modules, that scanners need around a code.
const qrQuietZone = 4

// qrHoleShare is the part of a code's side left light for an avatar. Level H
// restores about 30% of the codewords; a hole of about 5% of the modules
// leaves the rest for glare and tilt.
const qrHoleShare = 0.22

// encodeQR encodes binary data as a QR code without quiet zone.
func encodeQR(data []byte, level decoder.ErrorCorrectionLevel) (*gozxing.BitMatrix, error) {
	// The writer takes a string and converts it to bytes in the given
	// charset; ISO-8859-1 maps each rune below 256 back to one byte.
	latin1 := make([]rune, len(data))
	for i, b := range data {
		latin1[i] = rune(b)
	}
	return qrcode.NewQRCodeWriter().Encode(string(latin1), gozxing.BarcodeFormat_QR_CODE, 0, 0, map[gozxing.EncodeHintType]any{
		gozxing.EncodeHintType_CHARACTER_SET:    "ISO-8859-1",
		gozxing.EncodeHintType_ERROR_CORRECTION: level,
		gozxing.EncodeHintType_MARGIN:           0,
	})
}

// qrHole is the light square, first module and side, in the middle of a code
// n modules wide. Its side is odd, as n is, so it sits on the module grid.
func qrHole(n int) (start, side int) {
	side = int(float64(n) * qrHoleShare)
	if side%2 == 0 {
		side++
	}
	return (n - side) / 2, side
}

// qrCodeView draws data as a QR code with whole-point modules, so no seams
// appear between them, on a white card that also forms the quiet zone. A
// non-nil avatar returns the node, size points wide, shown in a light hole
// in the middle of the code.
func (a *App) qrCodeView(cx *core.Scope, data []byte, label func() string, maxSide core.Points, avatar func(size core.Points) core.Node) core.Node {
	level := decoder.ErrorCorrectionLevel_L
	if avatar != nil {
		level = decoder.ErrorCorrectionLevel_H
	}
	code, err := encodeQR(data, level)
	if err != nil {
		return core.Text{
			ContentFunc: func() string { return locales.QrCodeUnavailable(cx) },
			StyleFunc: func() core.Style {
				return core.Style{FontSize: uiPt(13.5), Color: a.roles().Danger, TextAlign: core.TextAlignCenter}
			},
		}
	}
	n := code.GetWidth()
	cell := max(1, int(maxSide)/(n+2*qrQuietZone))
	side := core.Points(cell * n)
	holeStart, holeSide := 0, 0
	if avatar != nil {
		holeStart, holeSide = qrHole(n)
	}
	dark := func(x, y int) bool {
		inHole := x >= holeStart && x < holeStart+holeSide && y >= holeStart && y < holeStart+holeSide
		return code.Get(x, y) && !inHole
	}
	children := []core.Node{
		core.Canvas{
			LabelFunc: label,
			Style:     core.Style{Width: core.Pt(side), Height: core.Pt(side)},
			Draw: func(d *core.Drawing, _ core.Size) {
				d.SetFillColor(core.RGBA(0x000000, 1))
				c := float32(cell)
				for y := range n {
					for x := 0; x < n; {
						if !dark(x, y) {
							x++
							continue
						}
						run := x
						for run < n && dark(run, y) {
							run++
						}
						d.FillRect(float32(x)*c, float32(y)*c, float32(run-x)*c, c)
						x = run
					}
				}
			},
		},
	}
	if avatar != nil {
		// One light module separates the avatar from the modules around it.
		inset := core.Points(cell * (holeStart + 1))
		children = append(children, core.View{
			Style:    core.Style{Position: core.Absolute, Left: core.Pt(inset), Top: core.Pt(inset)},
			Children: []core.Node{avatar(core.Points(cell * (holeSide - 2)))},
		})
	}
	return core.View{
		StyleFunc: func() core.Style {
			return core.Style{
				AlignSelf:    core.AlignCenter,
				Padding:      core.All(core.Points(cell * qrQuietZone)),
				CornerRadius: uiPt(12),
				Background:   core.RGBA(0xffffff, 1),
				BorderWidth:  1,
				BorderColor:  a.roles().Border,
			}
		},
		Children: []core.Node{
			core.View{
				Style:    core.Style{Width: core.Pt(side), Height: core.Pt(side), Position: core.Relative},
				Children: children,
			},
		},
	}
}
