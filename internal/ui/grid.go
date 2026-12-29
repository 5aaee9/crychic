// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import "github.com/nsgo-dev/nsgo/core"

type pickerGrid struct {
	cols int
	tile core.Points
}

// All lengths are already scaled. Callers supply the column pitch because
// scaling base + gap together can round differently at a column boundary.
type gridMetrics struct {
	Padding, Gap, Pitch core.Points
	MinCols, MaxCols    int
	Fallback            pickerGrid
}

func (metrics gridMetrics) Fit(width core.Points) pickerGrid {
	inner := width - metrics.Padding
	if inner <= 0 {
		return metrics.Fallback
	}
	cols := max(metrics.MinCols, min(int((inner+metrics.Gap)/metrics.Pitch), metrics.MaxCols))
	tile := (inner - metrics.Gap*core.Points(cols-1)) / core.Points(cols)
	return pickerGrid{cols: cols, tile: tile}
}

type pickerGridCells struct {
	columns  func() int
	isHeader func(index int) bool
}

func (cells pickerGridCells) columnSpan(index int) int {
	if cells.isHeader(index) {
		return cells.columns()
	}
	return 1
}

func (cells pickerGridCells) rowType(index int) any {
	if cells.isHeader(index) {
		return "header"
	}
	return "tile"
}
