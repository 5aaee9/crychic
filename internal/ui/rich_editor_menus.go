// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strings"

	"github.com/caelyreth/untie"
	"github.com/nsgo-dev/nsgo-rich/formula"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/richeditor"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic/internal/locales"
	"crychic/internal/mxrich"
)

type mathPopoverState struct {
	Pos     int // >= 0 edits existing node at Pos; < 0 inserts new math node
	Display bool
	Source  string
	Anchor  core.Bounds
}

func (a *App) richEditorBubbleMenu(
	cx *core.Scope,
	sess *richeditor.Session,
	docRev *core.Signal[int],
	leading core.Node,
	twoRows bool,
	openLink func(),
	openMath func(),
) core.Node {
	btn := func(icon func() *core.SVG, label func() string, active func() bool, onPress func()) core.Node {
		return core.View{
			Role:      core.RoleButton,
			NoFocus:   true,
			LabelFunc: label,
			Tooltip:   a.tooltipFunc(label),
			OnPress: func(core.PressEvent) {
				onPress()
			},
			StyleFunc: func() core.Style {
				p := a.roles()
				st := core.Style{
					Width:          core.Pt(uiPt(28)),
					Height:         core.Pt(uiPt(28)),
					CornerRadius:   uiPt(6),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Cursor:         core.CursorPointer,
					Hover:          &core.Style{Background: p.Hover},
				}
				if active != nil && active() {
					st.Background = p.Active
				}
				return st
			},
			Children: []core.Node{
				core.Icon{
					SVG: icon(),
					StyleFunc: func() core.Style {
						p := a.roles()
						color := p.TextSecondary
						if active != nil && active() {
							color = p.Accent
						}
						return core.Style{FontSize: uiPt(14), Color: color}
					},
				},
			},
		}
	}
	sep := func() core.Node {
		return core.View{
			StyleFunc: func() core.Style {
				return core.Style{
					Width:      core.Pt(1),
					Height:     core.Pt(uiPt(16)),
					Margin:     core.Symmetric(0, uiPt(2)),
					Background: a.roles().Hairline,
				}
			},
		}
	}
	markActive := func(name string) func() bool {
		return func() bool {
			_ = docRev.Get()
			st := sess.State()
			if st.Schema.Marks[name] == nil && st.Schema.Nodes[name] == nil {
				return mxrich.PlainFormatActive(st, name)
			}
			return sess.IsActive(name, nil)
		}
	}
	inlineMarks := []core.Node{
		btn(lucide.Bold, func() string { return locales.InputMenuFormatBold(cx) }, markActive("bold"), func() { sess.RunNamed("toggleBold", nil) }),
		btn(lucide.Italic, func() string { return locales.InputMenuFormatItalic(cx) }, markActive("italic"), func() { sess.RunNamed("toggleItalic", nil) }),
		btn(lucide.Strikethrough, func() string { return locales.InputMenuFormatStrike(cx) }, markActive("strike"), func() { sess.RunNamed("toggleStrike", nil) }),
		btn(lucide.Code, func() string { return locales.InputMenuFormatMonospace(cx) }, markActive("code"), func() { sess.RunNamed("toggleCode", nil) }),
		btn(lucide.EyeOff, func() string { return locales.InputMenuFormatSpoiler(cx) }, markActive(mxrich.MarkSpoiler), func() { sess.RunNamed(mxrich.CmdToggleSpoiler, nil) }),
	}
	blockAndInsert := []core.Node{
		btn(lucide.Quote, func() string { return locales.InputMenuFormatQuote(cx) }, markActive("blockquote"), func() { sess.RunNamed("toggleBlockquote", nil) }),
		btn(lucide.Link, func() string { return locales.InputMenuFormatLink(cx) }, markActive("link"), openLink),
		btn(lucide.Sigma, func() string { return locales.InputMenuFormatMath(cx) }, nil, openMath),
		sep(),
		btn(lucide.RemoveFormatting, func() string { return locales.InputMenuFormatClear(cx) }, nil, func() { sess.RunNamed(mxrich.CmdClearFormatting, nil) }),
	}
	if twoRows {
		topRow := make([]core.Node, 0, len(blockAndInsert)+2)
		if leading != nil {
			topRow = append(topRow, leading, sep())
		}
		topRow = append(topRow, blockAndInsert...)
		return core.View{
			TestID: "rich-editor-bubble-toolbar",
			Style: core.Style{
				Direction:  core.Column,
				AlignItems: core.AlignStart,
				Gap:        uiPt(3),
			},
			Children: []core.Node{
				core.View{
					TestID: "rich-editor-bubble-row-top",
					Style: core.Style{
						Direction:  core.Row,
						AlignItems: core.AlignCenter,
						Gap:        uiPt(2),
					},
					Children: topRow,
				},
				core.View{
					TestID: "rich-editor-bubble-row-bottom",
					Style: core.Style{
						Direction:  core.Row,
						AlignItems: core.AlignCenter,
						Gap:        uiPt(2),
					},
					Children: inlineMarks,
				},
			},
		}
	}
	children := make([]core.Node, 0, 14)
	if leading != nil {
		children = append(children, leading, sep())
	}
	children = append(children, inlineMarks...)
	children = append(children, sep())
	children = append(children, blockAndInsert...)
	return core.View{
		TestID: "rich-editor-bubble-toolbar",
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Gap:        uiPt(2),
		},
		Children: children,
	}
}

func (a *App) composerModeToggle(
	cx *core.Scope,
	markdownMode func() bool,
	setMarkdownMode func(bool),
) core.Node {
	segment := func(testID string, icon func() *core.SVG, label func() string, active func() bool, onPress func()) core.Node {
		return core.View{
			TestID:    testID,
			Role:      core.RoleButton,
			NoFocus:   true,
			LabelFunc: label,
			Tooltip:   a.tooltipFunc(label),
			OnPress: func(core.PressEvent) {
				onPress()
			},
			StyleFunc: func() core.Style {
				p := a.roles()
				st := core.Style{
					Width:          core.Pt(uiPt(26)),
					Height:         core.Pt(uiPt(24)),
					CornerRadius:   uiPt(6),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Cursor:         core.CursorPointer,
				}
				if active() {
					st.Background = p.Card
				} else {
					st.Hover = &core.Style{Background: p.Hover}
				}
				return st
			},
			Children: []core.Node{
				core.Icon{
					SVG: icon(),
					StyleFunc: func() core.Style {
						p := a.roles()
						color := p.TextMuted
						if active() {
							color = p.Text
						}
						return core.Style{FontSize: uiPt(13.5), Color: color}
					},
				},
			},
		}
	}
	return core.View{
		TestID: "composer-mode-toggle",
		StyleFunc: func() core.Style {
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				FlexShrink:   core.NoShrink,
				Padding:      core.All(uiPt(2)),
				Gap:          uiPt(2),
				CornerRadius: uiPt(6),
				Background:   a.roles().Fill,
			}
		},
		Children: []core.Node{
			segment(
				"composer-mode-rich",
				lucide.Type,
				func() string { return locales.ComposerModeRichText(cx) },
				func() bool { return !markdownMode() },
				func() { setMarkdownMode(false) },
			),
			segment(
				"composer-mode-markdown",
				lucide.FileCode,
				func() string { return locales.ComposerModeMarkdown(cx) },
				markdownMode,
				func() { setMarkdownMode(true) },
			),
		},
	}
}

func (a *App) adwRichEditorContextMenu(
	cx *core.Scope,
	style core.Style,
	openSig *core.Signal[bool],
	sess *richeditor.Session,
	docRev *core.Signal[int],
	openLink func(),
	openMath func(),
	trigger core.Node,
) core.Node {
	hasSelection := func() bool {
		_ = docRev.Get()
		return sess != nil && !sess.State().Selection.Empty()
	}
	canNamed := func(cmd string) func() bool {
		return func() bool {
			_ = docRev.Get()
			return sess == nil || !sess.CanNamed(cmd, nil)
		}
	}
	noSel := func() bool { return !hasSelection() }
	items := []core.Node{
		a.adwInputMenuItem(cx, lucide.Undo2, func() string { return locales.InputMenuUndo(cx) }, inputMenuShortcut(cx, false, "Z"), canNamed("undo"), func() { sess.RunNamed("undo", nil) }),
		a.adwInputMenuItem(cx, lucide.Redo2, func() string { return locales.InputMenuRedo(cx) }, inputMenuShortcut(cx, true, "Z"), canNamed("redo"), func() { sess.RunNamed("redo", nil) }),
		a.adwContextMenuSeparator(),
		a.adwInputMenuItem(cx, lucide.Scissors, func() string { return locales.InputMenuCut(cx) }, inputMenuShortcut(cx, false, "X"), noSel, func() {
			if text, html := sess.Cut(); text != "" || html != "" {
				cx.SetClipboard(text)
			}
		}),
		a.adwInputMenuItem(cx, lucide.Copy, func() string { return locales.InputMenuCopy(cx) }, inputMenuShortcut(cx, false, "C"), noSel, func() {
			if text, _ := sess.Copy(); text != "" {
				cx.SetClipboard(text)
			}
		}),
		a.adwInputMenuItem(cx, lucide.ClipboardPaste, func() string { return locales.InputMenuPaste(cx) }, inputMenuShortcut(cx, false, "V"), nil, func() {
			cx.ReadClipboard(func(text string) {
				if text != "" {
					sess.Paste(text, "")
				}
			})
		}),
		a.adwInputMenuItem(cx, lucide.Trash, func() string { return locales.InputMenuDelete(cx) }, "", noSel, func() {
			sess.HandleKey("Backspace")
		}),
		a.adwContextMenuSeparator(),
		a.adwContextMenuSubmenuFunc(
			cx,
			"input-formatting",
			lucide.Type,
			func() string { return locales.InputMenuFormatting(cx) },
			a.adwInputMenuItem(cx, lucide.Bold, func() string { return locales.InputMenuFormatBold(cx) }, inputMenuShortcut(cx, false, "B"), nil, func() { sess.RunNamed("toggleBold", nil) }),
			a.adwInputMenuItem(cx, lucide.Italic, func() string { return locales.InputMenuFormatItalic(cx) }, inputMenuShortcut(cx, false, "I"), nil, func() { sess.RunNamed("toggleItalic", nil) }),
			a.adwInputMenuItem(cx, lucide.Strikethrough, func() string { return locales.InputMenuFormatStrike(cx) }, inputMenuShortcut(cx, true, "X"), nil, func() { sess.RunNamed("toggleStrike", nil) }),
			a.adwInputMenuItem(cx, lucide.Quote, func() string { return locales.InputMenuFormatQuote(cx) }, inputMenuShortcut(cx, true, "."), nil, func() { sess.RunNamed("toggleBlockquote", nil) }),
			a.adwInputMenuItem(cx, lucide.Code, func() string { return locales.InputMenuFormatMonospace(cx) }, inputMenuShortcut(cx, true, "M"), nil, func() { sess.RunNamed("toggleCode", nil) }),
			a.adwInputMenuItem(cx, lucide.EyeOff, func() string { return locales.InputMenuFormatSpoiler(cx) }, inputMenuShortcut(cx, true, "P"), nil, func() { sess.RunNamed(mxrich.CmdToggleSpoiler, nil) }),
			a.adwInputMenuItem(cx, lucide.Sigma, func() string { return locales.InputMenuFormatMath(cx) }, "", nil, openMath),
			a.adwContextMenuSeparator(),
			a.adwInputMenuItem(cx, lucide.Link, func() string { return locales.InputMenuFormatLink(cx) }, inputMenuShortcut(cx, false, "K"), nil, openLink),
			a.adwContextMenuSeparator(),
			a.adwInputMenuItem(cx, lucide.RemoveFormatting, func() string { return locales.InputMenuFormatClear(cx) }, inputMenuShortcut(cx, true, "N"), noSel, func() { sess.RunNamed(mxrich.CmdClearFormatting, nil) }),
		),
		a.adwContextMenuSeparator(),
		a.adwInputMenuItem(cx, lucide.TextCursorInput, func() string { return locales.InputMenuSelectAll(cx) }, inputMenuShortcut(cx, false, "A"), nil, func() { sess.RunNamed("selectAll", nil) }),
	}
	menu := a.adwContextMenu(style, func(open bool, _ base.Reason) {
		if openSig != nil {
			openSig.Set(open)
		}
	}, trigger, items...)
	menu.Disabled = isMobilePlatform(cx)
	return menu
}

func (a *App) richEditorLinkPopover(
	cx *core.Scope,
	sess *richeditor.Session,
	handle *richEditorHandle,
	open *core.Signal[bool],
	anchor *core.Signal[core.Bounds],
	href *core.Signal[string],
	invalid *core.Signal[bool],
) core.Node {
	closePopover := func() {
		open.Set(false)
		invalid.Set(false)
		handle.Focus()
	}
	applyLink := func() {
		raw := strings.TrimSpace(href.GetUntracked())
		if raw == "" {
			sess.RunNamed("unsetLink", nil)
			closePopover()
			return
		}
		if !mxrich.IsSafeLinkURL(raw) {
			invalid.Set(true)
			return
		}
		if sess.State().Selection.Empty() {
			// Insert the URL as linked text when no text is selected.
			if linkType := sess.State().Schema.Marks["link"]; linkType != nil {
				mk := linkType.Create(richeditor.Attrs{"href": raw})
				txt := sess.State().Schema.Text(raw, mk)
				tr := sess.State().Tr().ReplaceSelectionWith(txt, false).ScrollIntoView()
				sess.Dispatch(tr)
			} else {
				sess.RunNamed("setLink", richeditor.Attrs{"href": raw})
			}
		} else {
			sess.RunNamed("setLink", richeditor.Attrs{"href": raw})
		}
		closePopover()
	}
	return core.Show{
		When: open.Get,
		Then: func(popCx *core.Scope) core.Node {
			return core.Overlay{
				AnchorBounds: anchor.Get,
				Placement:    core.PlaceTop,
				Align:        core.AlignStart,
				Offset:       uiPt(6),
				Margin:       uiPt(8),
				HoldToRoom:   true,
				OnCancel:     closePopover,
				TestID:       "rich-editor-link-popover",
				StyleFunc: func() core.Style {
					p := a.roles()
					return core.Style{
						Width:        core.Pt(uiPt(300)),
						Padding:      core.All(uiPt(10)),
						Gap:          uiPt(8),
						CornerRadius: uiPt(10),
						Background:   p.Popover,
						BorderWidth:  1,
						BorderColor:  p.Border,
						Shadows:      []core.BoxShadow{{Offset: core.Point{Y: uiPt(6)}, Blur: uiPt(18), Color: p.Shadow}},
					}
				},
				Children: []core.Node{
					core.Input{
						TestID:          "rich-editor-link-input",
						AutoFocus:       true,
						Value:           href.Get,
						PlaceholderFunc: func() string { return locales.InputMenuLinkPlaceholder(popCx) },
						OnChange: func(v string) {
							href.Set(v)
							invalid.Set(false)
						},
						OnSubmit: func(string) { applyLink() },
						StyleFunc: func() core.Style {
							p := a.roles()
							bc := p.Border
							if invalid.Get() {
								bc = p.Danger
							}
							return core.Style{
								Height:       core.Pt(uiPt(32)),
								Padding:      core.Symmetric(uiPt(4), uiPt(8)),
								CornerRadius: uiPt(6),
								Background:   p.Field,
								BorderWidth:  1,
								BorderColor:  bc,
								FontSize:     uiPt(13),
								Color:        p.Text,
							}
						},
					},
					core.Show{
						When: invalid.Get,
						Then: func(*core.Scope) core.Node {
							return core.Text{
								ContentFunc: func() string { return locales.InputMenuInvalidURL(popCx) },
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(11.5), Color: a.roles().Danger}
								},
							}
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: uiPt(6)},
						Children: []core.Node{
							core.Show{
								When: func() bool { return sess.IsActive("link", nil) },
								Then: func(*core.Scope) core.Node {
									return a.adwCompactButton(popCx, func() string { return locales.InputMenuLinkRemove(popCx) }, adwButtonFlat, func() {
										sess.RunNamed("unsetLink", nil)
										closePopover()
									})
								},
							},
							a.adwCompactButton(popCx, func() string { return locales.CommonCancel(popCx) }, adwButtonFlat, closePopover),
							a.adwCompactButton(popCx, func() string { return locales.InputMenuLinkApply(popCx) }, adwButtonSuggested, applyLink),
						},
					},
				},
			}
		},
	}
}

func (a *App) richEditorMathPopover(
	cx *core.Scope,
	sess *richeditor.Session,
	handle *richEditorHandle,
	stateSig *core.Signal[*mathPopoverState],
) core.Node {
	return core.Show{
		When: func() bool { return stateSig.Get() != nil },
		Then: func(popCx *core.Scope) core.Node {
			init := stateSig.GetUntracked()
			if init == nil {
				return core.Group{}
			}
			src := core.NewSignal(popCx, init.Source)
			closePopover := func() {
				stateSig.Set(nil)
				handle.Focus()
			}
			applyMath := func() {
				tex := strings.TrimSpace(src.GetUntracked())
				if init.Pos >= 0 {
					if tex == "" {
						// Delete emptied formula node.
						if n := sess.State().Doc.NodeAt(init.Pos); n != nil {
							tr := sess.State().Tr().Delete(init.Pos, init.Pos+n.NodeSize()).ScrollIntoView()
							sess.Dispatch(tr)
						}
					} else {
						tr := sess.State().Tr().SetNodeAttribute(init.Pos, "tex", tex).ScrollIntoView()
						sess.Dispatch(tr)
					}
					closePopover()
					return
				}
				if tex != "" {
					if init.Display {
						sess.RunNamed(mxrich.CmdInsertMathBlock, richeditor.Attrs{"tex": tex})
					} else {
						sess.RunNamed(mxrich.CmdInsertMathInline, richeditor.Attrs{"tex": tex})
					}
				}
				closePopover()
			}
			mode := untie.Inline
			if init.Display {
				mode = untie.Display
			}
			valid := func() bool {
				t := strings.TrimSpace(src.Get())
				return t == "" || drawableFormula(t, mode)
			}
			return core.Overlay{
				AnchorBounds: func() core.Bounds { return init.Anchor },
				Placement:    core.PlaceTop,
				Align:        core.AlignStart,
				Offset:       uiPt(6),
				Margin:       uiPt(8),
				HoldToRoom:   true,
				OnCancel:     closePopover,
				TestID:       "rich-editor-math-popover",
				StyleFunc: func() core.Style {
					p := a.roles()
					return core.Style{
						Width:        core.Pt(uiPt(320)),
						Padding:      core.All(uiPt(10)),
						Gap:          uiPt(8),
						CornerRadius: uiPt(10),
						Background:   p.Popover,
						BorderWidth:  1,
						BorderColor:  p.Border,
						Shadows:      []core.BoxShadow{{Offset: core.Point{Y: uiPt(6)}, Blur: uiPt(18), Color: p.Shadow}},
					}
				},
				Children: []core.Node{
					core.Input{
						TestID:          "rich-editor-math-input",
						AutoFocus:       true,
						Multiline:       init.Display,
						Value:           src.Get,
						PlaceholderFunc: func() string { return locales.InputMenuMathPlaceholder(popCx) },
						OnChange:        src.Set,
						OnSubmit:        func(string) { applyMath() },
						StyleFunc: func() core.Style {
							p := a.roles()
							h := uiPt(32)
							if init.Display {
								h = uiPt(68)
							}
							return core.Style{
								Height:       core.Pt(h),
								Padding:      core.Symmetric(uiPt(6), uiPt(8)),
								CornerRadius: uiPt(6),
								Background:   p.Field,
								BorderWidth:  1,
								BorderColor:  p.Border,
								FontFamily:   a.effectiveMonoFontFamily(),
								FontSize:     uiPt(13),
								Color:        p.Text,
							}
						},
					},
					core.Show{
						When: func() bool { return strings.TrimSpace(src.Get()) != "" },
						Then: func(*core.Scope) core.Node {
							return core.View{
								StyleFunc: func() core.Style {
									p := a.roles()
									return core.Style{
										Padding:      core.Symmetric(uiPt(8), uiPt(10)),
										CornerRadius: uiPt(6),
										Background:   p.Fill,
										AlignItems:   core.AlignCenter,
										Color:        p.Text,
										FontSize:     uiPt(14),
									}
								},
								Children: []core.Node{
									core.Show{
										When: valid,
										Then: func(*core.Scope) core.Node {
											return formula.View{
												SourceFunc: func() string { return strings.TrimSpace(src.Get()) },
												Display:    init.Display,
												Streaming:  true,
												ErrorStyle: core.Style{FontFamily: a.effectiveMonoFontFamily()},
											}
										},
										Else: func(*core.Scope) core.Node {
											return core.Text{
												ContentFunc: func() string { return locales.InputMenuInvalidFormula(popCx) },
												StyleFunc: func() core.Style {
													return core.Style{FontSize: uiPt(12), Color: a.roles().Danger}
												},
											}
										},
									},
								},
							}
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: uiPt(6)},
						Children: []core.Node{
							a.adwCompactButton(popCx, func() string { return locales.CommonCancel(popCx) }, adwButtonFlat, closePopover),
							a.adwCompactButton(popCx, func() string { return locales.InputMenuLinkApply(popCx) }, adwButtonSuggested, applyMath),
						},
					},
				},
			}
		},
	}
}
