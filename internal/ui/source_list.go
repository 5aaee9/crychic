// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/locales"
)

// sourceListItem is one row of a developer source list. Open is nil for a
// row that only summarizes.
type sourceListItem struct {
	Key      string
	Title    string
	Subtitle string
	Open     func()
}

// sourceListDialogSpec describes a developer source list popup. T is the
// dialog target and D is the loaded data the list is built from.
type sourceListDialogSpec[T any, D any] struct {
	TestID string
	// Target returns the open target, or nil while the dialog is closed.
	Target func() *T
	// Title is the popup title for the open target.
	Title func(*T) string
	// Close closes the popup.
	Close func()
	// Loader prepares the background load for target. Preparing on the UI
	// goroutine lets callers capture UI-owned values such as the active
	// service; the returned function runs off the UI goroutine and must not
	// touch UI state.
	Loader func(*T) func(context.Context) (*D, error)
	// Items turns loaded data into rows on the UI goroutine.
	Items func(*T, *D) []sourceListItem
	// Empty is the text shown when loaded data has no rows.
	Empty func(*T) string
}

func sourceListDialog[T any, D any](a *App, cx *core.Scope, spec sourceListDialogSpec[T, D]) core.Node {
	data := core.NewSignal[*D](cx, nil)
	loadErr := core.NewSignal(cx, "")
	cx.Effect(func() {
		target := spec.Target()
		cx.Untrack(func() {
			data.Set(nil)
			loadErr.Set("")
			if target == nil {
				return
			}
			load := spec.Loader(target)
			go func() {
				loaded, err := load(context.Background())
				cx.Post(func() {
					if spec.Target() != target {
						return
					}
					if err != nil {
						loadErr.Set(a.inlineMatrixError(locales.For(cx), err))
						return
					}
					data.Set(loaded)
				})
			}()
		})
	})
	items := core.NewMemoFunc(cx, func() []sourceListItem {
		target := spec.Target()
		loaded := data.Get()
		if target == nil || loaded == nil {
			return nil
		}
		return spec.Items(target, loaded)
	}, nil)
	itemAt := func(i int) (sourceListItem, bool) {
		list := items.Get()
		if i < 0 || i >= len(list) {
			return sourceListItem{}, false
		}
		return list[i], true
	}
	testID := spec.TestID
	if testID == "" {
		testID = "source-list"
	}
	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return spec.Target() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				spec.Close()
			}
		},
		TitleFunc: func() string {
			if target := spec.Target(); target != nil {
				return spec.Title(target)
			}
			return ""
		},
		Width:  uiPt(480),
		Height: uiPt(560),
		Body: []core.Node{
			core.Show{
				When: func() bool { return data.Get() != nil && len(items.Get()) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.List{
						TestID:        testID,
						Style:         core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Padding: edgesXY(uiPt(10), uiPt(8))},
						EstimatedSize: uiPt(48),
						Count:         func() int { return len(items.Get()) },
						Key: func(i int) any {
							if it, ok := itemAt(i); ok {
								return it.Key
							}
							return i
						},
						Row: func(cx *core.Scope, row core.ListRow) core.Node {
							item := func() sourceListItem {
								it, _ := itemAt(row.Index())
								return it
							}
							return a.sourceListRow(cx, item)
						},
					}
				},
				Else: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Padding: core.All(uiPt(32)), AlignItems: core.AlignCenter},
						Children: []core.Node{
							core.Show{
								When: func() bool { return loadErr.Get() != "" },
								Then: func(cx *core.Scope) core.Node {
									return core.Text{
										ContentFunc: loadErr.Get,
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(13), Color: a.roles().Danger}
										},
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return core.Show{
										When: func() bool { return data.Get() != nil },
										Then: func(cx *core.Scope) core.Node {
											return core.Text{
												ContentFunc: func() string {
													if target := spec.Target(); target != nil && spec.Empty != nil {
														return spec.Empty(target)
													}
													return ""
												},
												StyleFunc: func() core.Style {
													return core.Style{FontSize: uiPt(13), Color: a.roles().TextMuted}
												},
											}
										},
										Else: func(cx *core.Scope) core.Node {
											return nsui.Spinner{Size: uiPt(22), LineWidth: uiPt(2.5), Tint: func() core.Color { return a.roles().Accent }}
										},
									}
								},
							},
						},
					}
				},
			},
		},
	})
}

func (a *App) sourceListRow(cx *core.Scope, item func() sourceListItem) core.Node {
	opens := func() bool { return item().Open != nil }
	return core.View{
		OnPress: func(core.PressEvent) {
			if open := item().Open; open != nil {
				open()
			}
		},
		StyleFunc: func() core.Style {
			st := core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          uiPt(10),
				Padding:      edgesXY(uiPt(10), uiPt(7)),
				CornerRadius: uiPt(8),
			}
			if opens() {
				st.Hover = &core.Style{Background: a.roles().Hover}
				st.Cursor = core.CursorPointer
			}
			return st
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: uiPt(2)},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return item().Title },
						MaxLines:    1,
						StyleFunc: func() core.Style {
							return core.Style{FontFamily: a.effectiveMonoFontFamily(), FontSize: uiPt(13), Color: a.roles().Text}
						},
					},
					core.Show{
						When: func() bool { return item().Subtitle != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								ContentFunc: func() string { return item().Subtitle },
								MaxLines:    1,
								StyleFunc: func() core.Style {
									return core.Style{FontFamily: a.effectiveMonoFontFamily(), FontSize: uiPt(12), Color: a.roles().TextMuted}
								},
							}
						},
					},
				},
			},
			core.Show{
				When: opens,
				Then: func(cx *core.Scope) core.Node {
					return core.Icon{
						SVG: lucide.ChevronRight(),
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(15), Color: a.roles().TextSecondary, FlexShrink: core.NoShrink}
						},
					}
				},
			},
		},
	}
}
