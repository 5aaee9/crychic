// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/theme"
)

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

const pickerGridPadding core.Points = 8

// pickerGridFor lays a docked grid out across width: its tiles grow from
// base until one more column fits at base, up to extra more columns than the
// popover's cols, and then keep growing. The popover keeps its fixed grid.
func pickerGridFor(docked bool, width, base, gap core.Points, cols, extra int) pickerGrid {
	fixed := pickerGrid{cols: cols, tile: base}
	if !docked {
		return fixed
	}
	metrics := gridMetrics{
		Padding: uiPt(2 * pickerGridPadding), Gap: gap, Pitch: base + gap,
		MinCols: cols, MaxCols: cols + extra, Fallback: fixed,
	}
	return metrics.Fit(width)
}

func pickerSectionHeader(r core.ListRow, gap core.Points, label func() string) core.Node {
	return core.View{
		StyleFunc: func() core.Style {
			topPad := uiPt(core.Points(8))
			if r.Index() == 0 {
				topPad = uiPt(6)
			}
			return core.Style{Padding: core.Edges{Left: uiPt(4), Right: uiPt(4), Top: topPad, Bottom: uiPt(4) - gap}}
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: label,
				MaxLines:    1,
				Style: core.Style{
					FontSize:   uiPt(11.5),
					FontWeight: core.FontWeightSemibold,
					Color:      theme.ColorTextMuted,
				},
			},
		},
	}
}

// sectionGridSpec configures a responsive virtualized 2D grid with full-width
// section headers, active-section scroll tracking, and filter-clear recovery.
type sectionGridSpec[K comparable, Item any] struct {
	TestID        string
	BaseTile      core.Points
	Gap           core.Points
	Cols          int
	ExtraCols     int
	Items         func() []Item
	Query         *core.Signal[string]
	Active        *core.Signal[K]
	ItemKey       func(Item) any
	IsHeader      func(Item) bool
	ItemSection   func(Item) (K, bool)
	HeaderIndex   func([]Item, K) int
	HeaderLabel   func(*core.Scope, func() Item) string
	Empty         func(*core.Scope) core.Node
	RenderTile    func(rowCx *core.Scope, edge func() core.Points, item func() (Item, bool)) core.Node
	OnSectionSave func(K)
}

// newSectionGrid mounts a Matrix-free virtualized section grid over core.List
// and returns a selectSection callback for jumping to a section header.
func newSectionGrid[K comparable, Item any](cx *core.Scope, spec sectionGridSpec[K, Item]) (func(K), core.Node) {
	listRef := new(core.Ref)
	pinned := spec.Active.GetUntracked()
	hasPinned := true
	pinnedSeen := false

	selectSection := func(sec K) {
		if spec.Query != nil && spec.Query.GetUntracked() != "" {
			spec.Query.Set("")
		}
		pinned = sec
		hasPinned = true
		pinnedSeen = false
		spec.Active.Set(sec)
		if spec.OnSectionSave != nil {
			spec.OnSectionSave(sec)
		}
		if idx := spec.HeaderIndex(core.Untracked(cx, spec.Items), sec); idx >= 0 {
			if idx == 0 {
				pinnedSeen = true
			}
			listRef.ScrollToIndexAt(idx, 0, 0, false)
		}
	}

	if spec.Query != nil {
		filtering := false
		cx.Effect(func() {
			was := filtering
			filtering = strings.TrimSpace(spec.Query.Get()) != ""
			if was && !filtering {
				cx.Untrack(func() { selectSection(spec.Active.GetUntracked()) })
			}
		})
	}

	body := core.Show{
		When: func() bool { return len(spec.Items()) == 0 },
		Then: spec.Empty,
		Else: func(*core.Scope) core.Node {
			return core.LayoutBuilder{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Build: func(cx *core.Scope, box core.LayoutBox) core.Node {
					gap := spec.Gap
					grid := core.NewMemo(cx, func() pickerGrid {
						return pickerGridFor(true, box.Width(), spec.BaseTile, gap, spec.Cols, spec.ExtraCols)
					})
					columns := core.NewMemo(cx, func() int { return grid.Get().cols })
					cells := pickerGridCells{
						columns: columns.Get,
						isHeader: func(index int) bool {
							items := core.Untracked(cx, spec.Items)
							return index >= 0 && index < len(items) && spec.IsHeader(items[index])
						},
					}
					tileEdge := func() core.Points { return grid.Get().tile }
					initial := spec.HeaderIndex(core.Untracked(cx, spec.Items), spec.Active.GetUntracked())
					pinnedSeen = initial <= 0
					return core.List{
						Ref:                listRef,
						TestID:             spec.TestID,
						InitialScrollIndex: max(0, initial),
						EstimatedSize:      spec.BaseTile,
						RetainNearbyRows:   true,
						Count:              func() int { return len(spec.Items()) },
						Key: func(index int) any {
							items := core.Untracked(cx, spec.Items)
							if index < 0 || index >= len(items) {
								return index
							}
							return spec.ItemKey(items[index])
						},
						NumColumnsFunc: columns.Get,
						ColumnGap:      gap,
						Gap:            gap,
						ColumnSpan:     cells.columnSpan,
						RowType:        cells.rowType,
						Style: core.Style{
							FlexGrow:  1,
							MinHeight: core.Pt(0),
							Padding:   core.Edges{Left: uiPt(pickerGridPadding), Right: uiPt(pickerGridPadding), Bottom: gap},
						},
						OnViewableItemsChange: func(vi core.ViewableItems) {
							if (spec.Query != nil && strings.TrimSpace(spec.Query.GetUntracked()) != "") || len(vi.Viewable) == 0 {
								return
							}
							items := core.Untracked(cx, spec.Items)
							if hasPinned {
								for _, tok := range vi.Viewable {
									if tok.Index >= 0 && tok.Index < len(items) {
										if sec, ok := spec.ItemSection(items[tok.Index]); ok && sec == pinned {
											pinnedSeen = true
											return
										}
									}
								}
								if !pinnedSeen {
									return
								}
								hasPinned = false
								pinnedSeen = false
							}
							minIdx := vi.Viewable[0].Index
							for _, tok := range vi.Viewable[1:] {
								if tok.Index < minIdx {
									minIdx = tok.Index
								}
							}
							if minIdx >= 0 && minIdx < len(items) {
								if sec, ok := spec.ItemSection(items[minIdx]); ok && spec.Active.GetUntracked() != sec {
									spec.Active.Set(sec)
									if spec.OnSectionSave != nil {
										spec.OnSectionSave(sec)
									}
								}
							}
						},
						Row: func(rowCx *core.Scope, row core.ListRow) core.Node {
							itemAt := func() (Item, bool) {
								items, index := spec.Items(), row.Index()
								if index < 0 || index >= len(items) {
									var zero Item
									return zero, false
								}
								return items[index], true
							}
							if row.Type() == "header" {
								return pickerSectionHeader(row, gap, func() string {
									return spec.HeaderLabel(rowCx, func() Item {
										it, _ := itemAt()
										return it
									})
								})
							}
							return spec.RenderTile(rowCx, tileEdge, itemAt)
						},
					}
				},
			}
		},
	}
	return selectSection, body
}
