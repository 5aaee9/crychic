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
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/mxrich"
	"crychic/internal/state"
)

type mathPopoverState struct {
	Pos     int // >= 0 edits existing node at Pos; < 0 inserts new math node
	Display bool
	Source  string
	Anchor  core.Bounds
}

func (a *App) richEditorBubbleMenu(
	cx *core.Scope,
	getSess func() *richeditor.Session,
	docRev *core.Signal[int],
	leading core.Node,
	twoRows bool,
	openLink func(),
	openMath func(),
	openEmoji func(),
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
			sess := getSess()
			if sess == nil {
				return false
			}
			st := sess.State()
			if st.Schema.Marks[name] == nil && st.Schema.Nodes[name] == nil {
				return mxrich.PlainFormatActive(st, name)
			}
			return sess.IsActive(name, nil)
		}
	}
	runCmd := func(name string) func() {
		return func() {
			if sess := getSess(); sess != nil {
				sess.RunNamed(name, nil)
			}
		}
	}
	inlineMarks := []core.Node{
		btn(lucide.Bold, func() string { return locales.InputMenuFormatBold(cx) }, markActive("bold"), runCmd("toggleBold")),
		btn(lucide.Italic, func() string { return locales.InputMenuFormatItalic(cx) }, markActive("italic"), runCmd("toggleItalic")),
		btn(lucide.Strikethrough, func() string { return locales.InputMenuFormatStrike(cx) }, markActive("strike"), runCmd("toggleStrike")),
		btn(lucide.Code, func() string { return locales.InputMenuFormatMonospace(cx) }, markActive("code"), runCmd("toggleCode")),
		btn(lucide.EyeOff, func() string { return locales.InputMenuFormatSpoiler(cx) }, markActive(mxrich.MarkSpoiler), runCmd(mxrich.CmdToggleSpoiler)),
	}
	blockAndInsert := []core.Node{
		btn(lucide.Quote, func() string { return locales.InputMenuFormatQuote(cx) }, markActive("blockquote"), runCmd("toggleBlockquote")),
		btn(lucide.Link, func() string { return locales.InputMenuFormatLink(cx) }, markActive("link"), openLink),
		btn(lucide.Sigma, func() string { return locales.InputMenuFormatMath(cx) }, nil, openMath),
	}
	if openEmoji != nil {
		blockAndInsert = append(blockAndInsert,
			btn(lucide.FaceSlightlySmiling, func() string { return locales.PickerTabEmoji(cx) }, nil, openEmoji),
		)
	}
	blockAndInsert = append(blockAndInsert,
		sep(),
		btn(lucide.RemoveFormatting, func() string { return locales.InputMenuFormatClear(cx) }, nil, runCmd(mxrich.CmdClearFormatting)),
	)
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
	getSess func() *richeditor.Session,
	docRev *core.Signal[int],
	trigger core.Node,
) core.Node {
	hasSelection := func() bool {
		_ = docRev.Get()
		sess := getSess()
		return sess != nil && !sess.State().Selection.Empty()
	}
	canNamed := func(cmd string) func() bool {
		return func() bool {
			_ = docRev.Get()
			sess := getSess()
			return sess == nil || !sess.CanNamed(cmd, nil)
		}
	}
	noSel := func() bool { return !hasSelection() }
	items := []core.Node{
		a.adwInputMenuItem(cx, lucide.Undo2, func() string { return locales.InputMenuUndo(cx) }, inputMenuShortcut(cx, false, "Z"), canNamed("undo"), func() {
			if sess := getSess(); sess != nil {
				sess.RunNamed("undo", nil)
			}
		}),
		a.adwInputMenuItem(cx, lucide.Redo2, func() string { return locales.InputMenuRedo(cx) }, inputMenuShortcut(cx, true, "Z"), canNamed("redo"), func() {
			if sess := getSess(); sess != nil {
				sess.RunNamed("redo", nil)
			}
		}),
		a.adwContextMenuSeparator(),
		a.adwInputMenuItem(cx, lucide.Scissors, func() string { return locales.InputMenuCut(cx) }, inputMenuShortcut(cx, false, "X"), noSel, func() {
			if sess := getSess(); sess != nil {
				if text, html := sess.Cut(); text != "" || html != "" {
					cx.SetClipboard(text)
				}
			}
		}),
		a.adwInputMenuItem(cx, lucide.Copy, func() string { return locales.InputMenuCopy(cx) }, inputMenuShortcut(cx, false, "C"), noSel, func() {
			if sess := getSess(); sess != nil {
				if text, _ := sess.Copy(); text != "" {
					cx.SetClipboard(text)
				}
			}
		}),
		a.adwInputMenuItem(cx, lucide.ClipboardPaste, func() string { return locales.InputMenuPaste(cx) }, inputMenuShortcut(cx, false, "V"), nil, func() {
			cx.ReadClipboard(func(text string) {
				if sess := getSess(); sess != nil && text != "" {
					sess.Paste(text, "")
				}
			})
		}),
		a.adwInputMenuItem(cx, lucide.Trash, func() string { return locales.InputMenuDelete(cx) }, "", noSel, func() {
			if sess := getSess(); sess != nil {
				sess.HandleKey("Backspace")
			}
		}),
		a.adwContextMenuSeparator(),
		a.adwInputMenuItem(cx, lucide.TextCursorInput, func() string { return locales.InputMenuSelectAll(cx) }, inputMenuShortcut(cx, false, "A"), nil, func() {
			if sess := getSess(); sess != nil {
				sess.RunNamed("selectAll", nil)
			}
		}),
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
		sess := handle.Session()
		if sess == nil {
			closePopover()
			return
		}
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
								When: func() bool {
									sess := handle.Session()
									return sess != nil && sess.IsActive("link", nil)
								},
								Then: func(*core.Scope) core.Node {
									return a.adwCompactButton(popCx, func() string { return locales.InputMenuLinkRemove(popCx) }, adwButtonFlat, func() {
										if sess := handle.Session(); sess != nil {
											sess.RunNamed("unsetLink", nil)
										}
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
				sess := handle.Session()
				if sess == nil {
					closePopover()
					return
				}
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

func (a *App) richEditorEmojiPopover(
	cx *core.Scope,
	handle *richEditorHandle,
	roomIDFn func() id.RoomID,
	open *core.Signal[bool],
	anchor *core.Signal[core.Bounds],
) core.Node {
	closePopover := func() {
		open.Set(false)
		handle.Focus()
	}
	roomID := func() id.RoomID {
		if roomIDFn != nil {
			return roomIDFn()
		}
		return ""
	}
	return core.Show{
		When: open.Get,
		Then: func(popCx *core.Scope) core.Node {
			w := emojiPickerDefaultW
			if vw := core.Points(a.logicalWidth()); vw > 0 {
				w = min(w, max(vw-uiPt(16), uiPt(240)))
			}
			h := emojiPickerDefaultH
			return core.Overlay{
				AnchorBounds:   anchor.Get,
				Placement:      core.PlaceTop,
				Align:          core.AlignStart,
				Offset:         uiPt(6),
				Margin:         uiPt(8),
				HoldToRoom:     true,
				OnCancel:       closePopover,
				OnPressOutside: func(core.Point) { open.Set(false) },
				TestID:         "rich-editor-emoji-popover",
				StyleFunc: func() core.Style {
					p := a.roles()
					return core.Style{
						CornerRadius: uiPt(12),
						Background:   p.Popover,
						BorderWidth:  1,
						BorderColor:  p.Border,
						Overflow:     core.Hidden,
						Shadows:      []core.BoxShadow{{Offset: core.Point{Y: uiPt(6)}, Blur: uiPt(18), Color: p.Shadow}},
					}
				},
				Children: []core.Node{
					a.emojiPickerPanel(popCx, emojiPickerOptions{
						RoomID:           roomID,
						AllowCustomPacks: true,
						AllowStickers:    false,
						Width:            w,
						Height:           h,
						OnCancel:         closePopover,
						OnBackspace: func() {
							handle.DeleteBackward()
						},
						OnSelect: func(emoji string) {
							handle.InsertText(emoji)
							closePopover()
						},
						OnSelectCustom: func(pack state.CustomEmojiPack, em state.CustomEmoji) {
							token := matrix.NewEmoteIndex(a.customEmojiPacks(roomID())).TokenFor(pack, em)
							if token == "" {
								token = matrix.SanitizeEmojiShortcode(em.Shortcode)
							}
							handle.InsertCustomEmote(em.URL, token, em.Body)
							closePopover()
						},
					}),
				},
			}
		},
	}
}
