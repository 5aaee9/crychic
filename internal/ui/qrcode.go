// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"
	"github.com/makiuchi-d/gozxing/qrcode/decoder"
	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/theme"
)

// qrQuietZone is the light border, in modules, that scanners need around a code.
const qrQuietZone = 4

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

// clearQRAvatar clears whole modules intersecting the avatar and its half-module
// margin. The diameter stays within the old 22% square, leaving most of level H's
// error correction for glare and tilt. It returns the avatar diameter in modules.
func clearQRAvatar(code *gozxing.BitMatrix) int {
	const diameterShare = 0.22
	n := code.GetWidth()
	diameter := int(float64(n)*diameterShare) | 1
	start := (n - diameter) / 2
	// Measure from the center to the nearest point of each cell in half-modules.
	nearest := func(pos int) int { return max(0, n-2*(pos+1), 2*pos-n) }
	for y := start; y < start+diameter; y++ {
		for x := start; x < start+diameter; x++ {
			dx, dy := nearest(x), nearest(y)
			if dx*dx+dy*dy < diameter*diameter {
				code.Unset(x, y)
			}
		}
	}
	return diameter - 1
}

// drawQR joins each row into runs. Only corners exposed on both sides curve,
// so neighboring modules share a straight edge even at fractional display scales.
func drawQR(d *core.Drawing, code *gozxing.BitMatrix, cell float32, rounded bool) {
	n := code.GetWidth()
	d.SetFillColor(core.RGBA(0x000000, 1))
	const finder = 7
	if rounded {
		d.BeginPath()
		// Keep the 1:1:3:1:1 cross section through each finder.
		addFinder := func(x, y float32) {
			d.RoundRect(x, y, finder*cell, finder*cell, 1.6*cell)
			d.RoundRect(x+cell, y+cell, 5*cell, 5*cell, cell)
			d.RoundRect(x+2*cell, y+2*cell, 3*cell, 3*cell, 0.7*cell)
		}
		far := float32(n-finder) * cell
		addFinder(0, 0)
		addFinder(far, 0)
		addFinder(0, far)
	}
	corner := func(x, y int) float32 {
		if y >= 0 && y < n && code.Get(x, y) {
			return 0
		}
		return 0.38 * cell
	}
	for y := range n {
		left, right := 0, n
		if rounded && (y < finder || y >= n-finder) {
			left = finder
		}
		if rounded && y < finder {
			right -= finder
		}
		for x := left; x < right; {
			if !code.Get(x, y) {
				x++
				continue
			}
			start := x
			for x < right && code.Get(x, y) {
				x++
			}
			px, py, width := float32(start)*cell, float32(y)*cell, float32(x-start)*cell
			if rounded {
				d.RoundRectCorners(px, py, width, cell,
					corner(start, y-1), corner(x-1, y-1), corner(x-1, y+1), corner(start, y+1))
			} else {
				d.FillRect(px, py, width, cell)
			}
		}
	}
	if rounded {
		d.FillEvenOdd()
	}
}

// A non-nil share selects the rounded share code, with or without an avatar.
func (a *App) qrCodeView(cx *core.Scope, data []byte, label func() string, maxSide core.Points, share *shareQRAvatar) core.Node {
	level := decoder.ErrorCorrectionLevel_L
	if share != nil && share.MXC != "" {
		level = decoder.ErrorCorrectionLevel_H
	}
	code, err := encodeQR(data, level)
	if err != nil {
		return core.Text{
			ContentFunc: func() string { return locales.QrCodeUnavailable(cx) },
			Style:       core.Style{FontSize: uiPt(13.5), Color: theme.ColorDanger, TextAlign: core.TextAlignCenter},
		}
	}
	avatarModules := 0
	if share != nil && share.MXC != "" {
		avatarModules = clearQRAvatar(code)
	}
	n := code.GetWidth()
	cellSize := func(width core.Points) int { return max(1, int(width)/(n+2*qrQuietZone)) }
	if share == nil {
		return qrCard(code, label, cellSize(maxSide), false, nil)
	}
	return core.LayoutBuilder{
		Style: core.Style{Width: core.Pct(100)},
		Build: func(cx *core.Scope, box core.LayoutBox) core.Node {
			cell := core.NewMemo(cx, func() int { return cellSize(min(maxSide, box.Width()-2)) })
			return core.Dynamic(func(cx *core.Scope) core.Node {
				var avatar core.Node
				if avatarModules > 0 {
					size := core.Points(cell.Get() * avatarModules)
					avatar = a.adwAvatar(cx,
						func() id.ContentURIString { return share.MXC },
						func() string { return share.Abbr },
						func() int { return share.ColorIndex },
						size, uiPt(999), size*2/5,
					)
				}
				return qrCard(code, label, cell.Get(), true, avatar)
			})
		},
	}
}

func qrCard(code *gozxing.BitMatrix, label func() string, cell int, rounded bool, avatar core.Node) core.Node {
	side := core.Points(cell * code.GetWidth())
	children := []core.Node{
		core.Canvas{
			LabelFunc: label,
			Style:     core.Style{Width: core.Pt(side), Height: core.Pt(side)},
			Draw:      func(d *core.Drawing, _ core.Size) { drawQR(d, code, float32(cell), rounded) },
		},
	}
	if avatar != nil {
		children = append(children, core.View{
			Style: core.Style{
				Position: core.Absolute, Width: core.Pct(100), Height: core.Pct(100),
				AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter,
			},
			Children: []core.Node{avatar},
		})
	}
	return core.View{
		Style: core.Style{
			AlignSelf:    core.AlignCenter,
			Padding:      core.All(core.Points(cell * qrQuietZone)),
			CornerRadius: uiPt(12),
			Background:   core.RGBA(0xffffff, 1),
			BorderWidth:  1,
			BorderColor:  theme.ColorBorder,
		},
		Children: []core.Node{
			core.View{
				Style:    core.Style{Width: core.Pt(side), Height: core.Pt(side), Position: core.Relative},
				Children: children,
			},
		},
	}
}
