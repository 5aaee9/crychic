// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/mxrich"
	"crychic/internal/state"
	"math"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/richeditor"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"
)

func composerEditorTestID(cs *composerState) string {
	if cs != nil && !cs.isMain() {
		return "thread-composer-editor"
	}
	return "composer-editor"
}

const (
	// composerSideInset is the composer's margin from the conversation's sides.
	composerSideInset core.Points = 18
	// composerKeyboardGap separates the composer card from the keyboard, or
	// from the emoji panel standing in its place.
	composerKeyboardGap core.Points = 8
)

const (
	composerButtonSize = 32
	composerInputPadX  = 4
)

type composerHeightState struct {
	stacked         bool
	inputHeight     core.Points
	dragging        bool
	scheduled       bool
	replying        bool
	editing         bool
	commandWarning  bool
	emoteChoice     bool
	translation     bool
	uploadCount     int
	voice           bool
	voiceTranscript bool
}

// Keep the input in flow at both widths. Only the controls move into the
// extra bottom padding, so the native field keeps its selection and IME.
func (a *App) composerBar(cx *core.Scope, cs *composerState, handle *richEditorHandle, composing *core.Signal[bool], contentHeight *core.Signal[core.Points], stackedOut *core.Signal[bool], attach, input core.Node, actions ...core.Node) core.Node {
	side, vertical, gap := uiPt(8), uiPt(6), uiPt(4)
	buttonSize := uiPt(composerButtonSize)
	barWidth := core.NewSignal(cx, core.Points(0))
	actionsWidth := core.NewSignal(cx, core.Points(0))
	barReady := core.NewMemo(cx, func() bool {
		return barWidth.Get() > 0 && actionsWidth.Get() > 0
	})
	stacked := core.NewMemo(cx, func() bool {
		text := cs.text.Get()
		isComposing := composing != nil && composing.Get()
		if handle != nil && handle.docRev != nil {
			_ = handle.docRev.Get()
		}
		// Use the view's mounted session (handle.editorRef.Session()) so
		// document positions always match the session PageBounds resolves
		// against during Rich Text <-> Markdown swaps.
		var singlePara *richeditor.Node
		var docSize int
		if handle != nil && handle.editorRef != nil {
			if sess := handle.editorRef.Session(); sess != nil {
				if doc := sess.State().Doc; doc != nil {
					docSize = doc.Content.Size
					if doc.ChildCount() > 1 {
						return true
					}
					if doc.ChildCount() == 1 {
						child := doc.Child(0)
						if child.Type.Name != "paragraph" {
							return true
						}
						for i := range child.ChildCount() {
							if child.Child(i).Type.Name == "hardBreak" {
								return true
							}
						}
						singlePara = child
					}
				}
			}
		}
		if text == "" && !isComposing {
			return false
		}
		if strings.Contains(text, "\n") {
			return true
		}
		_, lineH, _, _ := composerMetrics(a.chatTextScaleFactor())
		if contentHeight != nil && contentHeight.Get() > lineH*1.45 {
			return true
		}
		width, controls := barWidth.Get(), actionsWidth.Get()
		if width == 0 || controls == 0 {
			return false
		}
		// Always compare against the compact row width, even when the editor
		// has the whole row to itself and fits back onto one line.
		compactWidth := width - buttonSize - controls - 2*(side+gap+uiPt(composerInputPadX))
		if compactWidth <= 0 {
			return true
		}
		if singlePara != nil && handle != nil {
			endPos := 1 + singlePara.Content.Size
			if endPos > docSize {
				endPos = docSize
			}
			start := handle.PageBounds(1)
			end := handle.PageBounds(endPos)
			if start.Size.Height > 0 && end.Size.Height > 0 {
				if math.Abs(float64(end.Origin.Y-start.Origin.Y)) > float64(lineH)*0.5 {
					return true
				}
				usedWidth := core.Points(math.Abs(float64(end.Origin.X - start.Origin.X)))
				return usedWidth > compactWidth
			}
		}
		fontSize, _, _, _ := composerMetrics(a.chatTextScaleFactor())
		font := core.Font{Family: a.effectiveChatFontFamily(), Size: fontSize}
		return core.Points(cx.MeasureText(text, font).Width) > compactWidth
	})

	if stackedOut != nil {
		cx.Effect(func() {
			if !barReady.Get() {
				return
			}
			stackedOut.Set(stacked.Get())
		})
	}

	return core.View{
		OnLayout: func(b core.Bounds) { barWidth.Set(b.Size.Width) },
		StyleFunc: func() core.Style {
			padding := edgesXY(side, vertical)
			if stacked.Get() {
				padding.Bottom += buttonSize + gap
			}
			return core.Style{Direction: core.Row, AlignItems: core.AlignEnd, Padding: padding, Gap: gap}
		},
		Children: []core.Node{
			core.View{
				StyleFunc: func() core.Style {
					s := core.Style{FlexShrink: core.NoShrink}
					if stacked.Get() {
						s.Position, s.Left, s.Bottom = core.Absolute, core.Pt(side), core.Pt(vertical)
					}
					return s
				},
				Children: []core.Node{attach},
			},
			input,
			core.View{
				OnLayout: func(b core.Bounds) { actionsWidth.Set(b.Size.Width) },
				StyleFunc: func() core.Style {
					s := core.Style{Direction: core.Row, AlignItems: core.AlignEnd, Gap: gap, FlexShrink: core.NoShrink}
					if stacked.Get() {
						s.Position, s.Right, s.Bottom = core.Absolute, core.Pt(side), core.Pt(vertical)
					}
					return s
				},
				Children: actions,
			},
		},
	}
}

func (a *App) chatComposer(cx *core.Scope, cs *composerState, currentRoom func() state.Room, canSend func() bool, sendCurrent func(formatted bool), onSent func(id.RoomID)) core.Node {
	cs.onSent = onSent
	composerHandle := newRichEditorHandle()
	cs.editor = composerHandle
	composerCardRef := new(core.Ref)
	composerFocused := core.NewSignal(cx, false)
	composing := core.NewSignal(cx, false)
	composerHeight := core.NewSignal(cx, uiPt(composerMinH))
	composerContentH := core.NewSignal(cx, core.Points(0))
	barStacked := core.NewSignal(cx, false)
	cardReady := core.NewSignal(cx, false)
	replyMenuOpen := core.NewSignal(cx, false)

	// Reuse the last line count until the input reports wrapping at the new scale.
	var contentAtBase core.Points
	updateHeight := func() {
		scale := a.chatTextScaleFactor()
		composerHeight.Set(composerHeightForContentScaled(scalePt(contentAtBase, scale), scale))
	}
	cx.Effect(func() {
		if cs.text.Get() == "" && !composing.Get() {
			contentAtBase = 0
			composerContentH.Set(0)
		}
		updateHeight()
	})
	effectiveInputHeight := core.NewMemo(cx, func() core.Points {
		_, _, h, _ := composerMetrics(a.chatTextScaleFactor())
		if cs.text.Get() != "" || composing.Get() {
			h = composerHeight.Get()
		}
		return h
	})
	emojiPickerOpen := core.NewSignal(cx, false)
	translateMenuOpen := core.NewSignal(cx, false)
	cx.Cleanup(cs.cancelDraftTranslation)
	isFileDragging := func() bool { return a.fileDragOver != nil && a.fileDragOver.Get() }
	heightState := core.NewMemo(cx, func() composerHeightState {
		var rid id.RoomID
		if a.selectedRoom != nil {
			rid = a.selectedRoom.Get()
		}
		target := composerTarget{Room: rid, Thread: cs.threadRoot()}
		orig := cs.translationOriginal.Get()
		cur := cs.text.Get()
		return composerHeightState{
			stacked:         barStacked.Get(),
			inputHeight:     effectiveInputHeight.Get(),
			dragging:        isFileDragging(),
			scheduled:       len(a.scheduledFor(rid, target.Thread)) > 0,
			replying:        cs.replyTo.Get() != nil,
			editing:         cs.editing.Get() != nil,
			commandWarning:  cs.commandWarning.Get() != nil,
			emoteChoice:     cs.emoteChoice.Get() != nil,
			translation:     orig != "" && cur != "" && cur != orig,
			uploadCount:     len(a.roomUploadIDs(target)),
			voice:           cs.voiceNow().active(),
			voiceTranscript: showVoiceTranscriptBanner(cs),
		}
	})
	var (
		hasTarget       bool
		prevTarget      composerTarget
		wasReady        bool
		prevHeightState composerHeightState
		switchingTarget bool
		switchGen       uint64
	)
	cx.Cleanup(func() { switchGen++ })
	cx.Effect(func() {
		var target composerTarget
		if a.selectedRoom != nil {
			target = a.composerTargetOf(cs)
		}
		ready := cardReady.Get()
		now := heightState.Get()
		cx.Untrack(func() {
			if !hasTarget || target != prevTarget {
				hasTarget = true
				prevTarget = target
				prevHeightState = now
				wasReady = ready
				switchingTarget = true
				switchGen++
				gen := switchGen
				// Wait two post ticks so a restored draft's initial Measure /
				// OnContentSizeChange settles without triggering a motion on room switch.
				cx.Post(func() {
					if switchGen != gen {
						return
					}
					cx.Post(func() {
						if switchGen == gen {
							switchingTarget = false
							prevHeightState = heightState.GetUntracked()
						}
					})
				})
				return
			}
			if !ready {
				wasReady = false
				prevHeightState = now
				return
			}
			if !wasReady || switchingTarget {
				wasReady = true
				prevHeightState = now
				return
			}
			if now != prevHeightState {
				prevHeightState = now
				if cx.Env().ReduceMotion() {
					return
				}
				if cs.emojiPanel != nil && cs.emojiPanel.closing.GetUntracked() {
					return
				}
				cx.AnimateLayout(motionSurfaceLayoutAnim())
			}
		})
	})
	cx.Effect(func() {
		if cs.replyTo.Get() != nil || cs.editing.Get() != nil {
			cx.Post(func() {
				if cs.replyTo.GetUntracked() != nil || cs.editing.GetUntracked() != nil {
					cs.focusEditor()
				}
			})
		}
	})
	cx.Effect(func() {
		if !cs.isMain() || a.composerFocus == nil {
			return
		}
		seq := a.composerFocus.Get()
		if seq == 0 {
			return
		}
		cx.Post(func() {
			if a.composerFocus.GetUntracked() == seq && a.selectedRoom.GetUntracked() != "" &&
				!a.selectedRoomComposerHidden() && !a.threadPageOpen() {
				cs.focusEditor()
			}
		})
	})
	// Editing the draft or switching rooms makes a command warning stale.
	cx.Effect(func() {
		text := strings.TrimSpace(cs.text.Get())
		if w := cs.commandWarning.GetUntracked(); w != nil && w.text != text {
			cs.commandWarning.Set(nil)
		}
		if c := cs.emoteChoice.GetUntracked(); c != nil && c.text != text {
			cs.emoteChoice.Set(nil)
		}
	})
	cx.Effect(func() {
		_ = a.selectedRoom.Get()
		cs.commandWarning.Set(nil)
		cs.emoteChoice.Set(nil)
		cs.emojiPanel.close()
		cx.Untrack(cs.leaveVoice)
	})
	cx.Cleanup(cs.leaveVoice)
	suggestPlugins, suggestPopup, suggestShown := a.composerRichSuggest(cx, composerHandle, composing, func(trigger, query string) []composerSuggestItem {
		switch trigger {
		case "/":
			return a.slashSuggestItems(cx, a.selectedRoom.Get(), query)
		case "@":
			return a.mentionSuggestItems(cx, a.selectedRoom.Get(), query)
		case "#":
			return a.roomSuggestItems(cx, query)
		case ":":
			return a.emojiSuggestItems(cx, a.selectedRoom.Get(), query)
		default:
			return nil
		}
	})
	sendModified := func(formatted bool) {
		if !composing.GetUntracked() && !suggestShown() {
			sendCurrent(formatted)
		}
	}
	// The rich editor binds Mod+Enter, which is Command+Enter on macOS.
	keyOpts := core.KeyOptions{When: core.KeyAlways, FocusWithin: composerCardRef}
	if cx.Env().OS() == core.OSMacOS {
		cx.OnKeyWith("ctrl+enter", keyOpts, func() {
			if composerFocused.Get() {
				sendModified(a.sendKeyMode() == config.SendKeyCtrlEnter)
			}
		})
	}
	cx.OnKeyWith("ctrl+shift+enter", keyOpts, func() {
		if composerFocused.Get() && a.sendKeyMode() == config.SendKeyCtrlEnter {
			sendModified(false)
		}
	})
	cx.OnKeyWith("mod+shift+t", keyOpts, func() {
		a.triggerComposerTranslate(cx, cs, translateMenuOpen)
	})
	cx.OnKey("ctrl+v", func() {
		if !cs.isMain() || a.threadPageOpen() || composerFocused.Get() || a.selectedRoom.Get() == "" {
			return
		}
		if a.selectedRoomComposerHidden() || a.imagePackPreview.Get() != nil || a.imagePackAction.Get() != nil || a.imagePackImport.Get() != nil || a.createRoomOpen.Get() || a.spaceLinkTarget.Get().open() || a.globalSearchOpen.Get() || a.settingsOpen.Get() || a.deleteTarget.Get() != nil || a.forwardTarget.Get() != nil || a.incomingShareTarget.Get() != nil || a.saveEmojiTarget.Get() != nil || a.leaveRoomTarget.Get() != "" || a.forgetRoomTarget.Get() != "" || a.removeSpaceChildTarget.Get().Room != "" {
			return
		}
		a.pasteClipboardMediaIfPresent(cx, cs)
	})
	cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways, FocusWithin: composerCardRef}, func() {
		if !composerFocused.Get() || suggestShown() {
			return
		}
		if cs.emoteChoice.Get() != nil {
			cs.emoteChoice.Set(nil)
			return
		}
		if cs.editing.Get() != nil {
			cs.editing.Set(nil)
			cs.clearDraftTranslation()
			cs.text.Set("")
			return
		}
		if cs.commandWarning.Get() != nil {
			cs.commandWarning.Set(nil)
			return
		}
		if cs.replyTo.Get() != nil {
			cs.replyTo.Set(nil)
			return
		}
		if cs.isMain() {
			a.handleBack(cx)
		}
	})
	composerSide := func() core.Points {
		if cs.isMain() {
			return a.chatComposerSideInset()
		}
		return uiPt(composerSideInset)
	}
	return core.View{
		TestID: "chat-composer",
		StyleFunc: func() core.Style {
			kb := cx.Env().KeyboardHeight()
			searchingWithKB := cs.emojiPanel != nil && cs.emojiPanel.searchOpen.Get() && kb > 0
			panelStandsIn := a.usesEmojiPanel() && cs.emojiPanel != nil && cs.emojiPanel.open.Get() && !cs.emojiPanel.closing.Get() && !searchingWithKB
			bottom := uiPt(core.Points(16))
			paddingEnv := core.EnvEdges{Bottom: core.EnvKeyboard}
			if panelStandsIn {
				// The open emoji panel sits flush with the window bottom
				// (and on mobile SetKeyboardFloor keeps root EnvSafeArea.Bottom
				// at 0 and suppresses LayoutKeyboard across swaps).
				bottom = 0
				paddingEnv = core.EnvEdges{}
			} else if isMobilePlatform(cx) || kb > 0 {
				bottom = uiPt(composerKeyboardGap)
			}
			side := composerSide()
			st := core.Style{
				FlexShrink: core.NoShrink,
				Padding:    core.Edges{Left: side, Top: uiPt(6), Right: side, Bottom: bottom},
				PaddingEnv: paddingEnv,
			}
			if cs.emojiPanel != nil {
				if cs.emojiPanel.open.Get() {
					st.Background = a.roles().View
				}
				if m := cs.emojiPanel.composerTopMargin(); m != 0 {
					st.Margin.Top = m
				}
				st.Animated = &core.AnimatedStyle{TranslateY: cs.emojiPanel.composerY()}
			}
			return st
		},
		Children: []core.Node{
			// Unified Libadwaita composer card (Drop zone + Reply/Edit banner + uploads + single-row bar)
			core.View{
				Ref:      composerCardRef,
				OnLayout: func(b core.Bounds) { cardReady.Set(b.Size.Width > 0 && b.Size.Height > 0) },
				StyleFunc: func() core.Style {
					p := a.roles()
					bc := p.Border
					if isFileDragging() || composerFocused.Get() {
						bc = p.Accent
					}
					return core.Style{
						FlexShrink:   core.NoShrink,
						Background:   p.Card,
						BorderWidth:  1,
						BorderColor:  bc,
						CornerRadius: uiPt(14),
						Overflow:     core.Hidden,
					}
				},
				Children: []core.Node{
					// Expanded drag-and-drop prompt when files are dragged into the window
					core.Show{
						When: isFileDragging,
						Then: func(*core.Scope) core.Node {
							return core.View{
								TestID: "composer-drop-zone",
								StyleFunc: func() core.Style {
									p := a.roles()
									return core.Style{
										MinHeight:      core.Pt(uiPt(144)),
										Padding:        edgesXY(uiPt(20), uiPt(24)),
										Gap:            uiPt(8),
										Background:     p.Sidebar,
										Borders:        core.Edges{Bottom: 1},
										BorderColor:    p.Hairline,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
									}
								},
								Children: []core.Node{
									core.Icon{
										SVG: lucide.Upload(),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(26), Color: a.roles().TextSecondary}
										},
									},
									core.Text{
										ContentFunc: func() string { return locales.ChatDropTitle(cx) },
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize:   uiPt(15),
												FontWeight: core.FontWeightSemibold,
												Color:      a.roles().Text,
											}
										},
									},
									core.Text{
										ContentFunc: func() string { return locales.ChatDropDesc(cx) },
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize: uiPt(12.5),
												Color:    a.roles().TextMuted,
											}
										},
									},
								},
							}
						},
					},
					// Scheduled messages for this room or thread, listed on press.
					a.scheduledBar(cx, cs),
					// Reply banner (seamlessly integrated with 1px bottom hairline)
					core.Show{
						When: func() bool { return cs.replyTo.Get() != nil },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								StyleFunc: func() core.Style {
									p := a.roles()
									return core.Style{
										Direction:      core.Row,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifySpaceBetween,
										Padding:        edgesXY(uiPt(12), uiPt(7)),
										Background:     p.Sidebar,
										Borders:        core.Edges{Bottom: 1},
										BorderColor:    p.Hairline,
									}
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{
											Direction:  core.Row,
											AlignItems: core.AlignCenter,
											Gap:        uiPt(6),
											FlexGrow:   1,
											MinWidth:   core.Pt(0),
										},
										Children: []core.Node{
											core.Icon{
												SVG: lucide.Reply(),
												StyleFunc: func() core.Style {
													return core.Style{
														FlexShrink: core.NoShrink,
														FontSize:   uiPt(13),
														Color:      a.roles().TextMuted,
													}
												},
											},
											core.Show{
												When: func() bool {
													r := cs.replyTo.Get()
													return r != nil && r.Sender != ""
												},
												Then: func(cx *core.Scope) core.Node {
													return a.adwUserPill(cx, adwUserPillOptions{
														UserID: func() id.UserID {
															if r := cs.replyTo.Get(); r != nil {
																return r.Sender
															}
															return ""
														},
														FallbackName: func() string {
															if r := cs.replyTo.Get(); r != nil {
																return formatReplySenderName(locales.For(cx), r)
															}
															return ""
														},
														FallbackAbbr: func() string {
															if r := cs.replyTo.Get(); r != nil {
																return r.SenderAbbr
															}
															return ""
														},
														FallbackMXC: func() id.ContentURIString {
															if r := cs.replyTo.Get(); r != nil {
																return r.SenderAvatarMXC
															}
															return ""
														},
														FallbackColor: func() int {
															if r := cs.replyTo.Get(); r != nil {
																return r.ColorIndex
															}
															return 0
														},
														LabelFormat: func(name string) string { return locales.ChatReplyingToLabel(cx, name) },
													})
												},
											},
											a.adwReplySnippetContextMenu(
												cx,
												core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
												func(open bool, _ base.Reason) {
													replyMenuOpen.Set(open)
												},
												core.View{
													LabelFunc: func() string { return locales.ChatJumpToReplied(cx) },
													Tooltip:   a.tooltipFunc(func() string { return locales.ChatJumpToMessage(cx) }),
													OnPress: func(core.PressEvent) {
														if r := cs.replyTo.Get(); r != nil && r.EventID != "" {
															a.jumpToMessage(a.selectedRoom.Get(), r.EventID)
														}
													},
													StyleFunc: func() core.Style {
														p := a.roles()
														bg := core.Transparent
														hoverBG := p.Hover
														if replyMenuOpen.Get() {
															bg = p.Active
															hoverBG = p.Active
														}
														return core.Style{
															Width:        core.Pct(100),
															Padding:      edgesXY(uiPt(6), uiPt(2)),
															CornerRadius: uiPt(6),
															Background:   bg,
															Cursor:       core.CursorPointer,
															Hover:        &core.Style{Background: hoverBG},
														}
													},
													Children: []core.Node{
														a.richPreviewTextView(
															func() (textview.Document, []state.PreviewThumb) {
																r := cs.replyTo.Get()
																if r == nil {
																	return textview.Document{}, nil
																}
																rid := a.selectedRoom.Get()
																if target, ok := a.resolveReplyTargetMessage(rid, r); ok {
																	r = state.ReplyRefFromMessage(target)
																}
																p := a.roles()
																return a.replyPreviewDoc(locales.For(cx), rid, r, p.Sidebar, p.TextMuted)
															},
															1,
															func() core.Style {
																return core.Style{
																	FlexGrow: 1,
																	MinWidth: core.Pt(0),
																	FontSize: uiPt(12.5),
																	Color:    a.roles().TextMuted,
																}
															},
															uiPt(16),
														),
													},
												},
												func() (*state.Message, bool) {
													return a.resolveReplyTargetMessage(a.selectedRoom.Get(), cs.replyTo.Get())
												},
												nil,
											),
										},
									},
									core.View{
										LabelFunc: func() string { return locales.ChatCancelReply(cx) },
										Tooltip:   a.tooltipFunc(func() string { return locales.ChatCancelReply(cx) }),
										OnPress:   func(core.PressEvent) { cs.replyTo.Set(nil) },
										StyleFunc: func() core.Style {
											return core.Style{
												Width:          core.Pt(uiPt(24)),
												Height:         core.Pt(uiPt(24)),
												CornerRadius:   uiPt(999),
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
												Cursor:         core.CursorPointer,
												Hover:          &core.Style{Background: a.roles().Hover},
											}
										},
										Children: []core.Node{
											core.Icon{
												SVG: lucide.X(),
												StyleFunc: func() core.Style {
													return core.Style{FontSize: uiPt(13), Color: a.roles().TextMuted}
												},
											},
										},
									},
								},
							}
						},
					},

					// Editing banner (seamlessly integrated with 1px bottom hairline)
					core.Show{
						When: func() bool { return cs.editing.Get() != nil },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								StyleFunc: func() core.Style {
									p := a.roles()
									return core.Style{
										Direction:      core.Row,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifySpaceBetween,
										Padding:        edgesXY(uiPt(12), uiPt(7)),
										Background:     p.Sidebar,
										Borders:        core.Edges{Bottom: 1},
										BorderColor:    p.Hairline,
									}
								},
								Children: []core.Node{
									core.View{
										LabelFunc: func() string { return locales.ChatJumpToEdited(cx) },
										Tooltip:   a.tooltipFunc(func() string { return locales.ChatJumpToMessage(cx) }),
										OnPress: func(core.PressEvent) {
											if e := cs.editing.Get(); e != nil && e.EventID != "" {
												a.jumpToMessage(a.selectedRoom.Get(), e.EventID)
											}
										},
										StyleFunc: func() core.Style {
											return core.Style{
												FlexGrow:     1,
												MinWidth:     core.Pt(0),
												Direction:    core.Row,
												AlignItems:   core.AlignCenter,
												Gap:          uiPt(6),
												Padding:      edgesXY(uiPt(6), uiPt(2)),
												CornerRadius: uiPt(6),
												Cursor:       core.CursorPointer,
												Hover:        &core.Style{Background: a.roles().Hover},
											}
										},
										Children: []core.Node{
											core.Icon{
												SVG: lucide.Pencil(),
												StyleFunc: func() core.Style {
													return core.Style{FontSize: uiPt(13), Color: a.roles().TextMuted, FlexShrink: core.NoShrink}
												},
											},
											a.richPreviewTextView(
												func() (textview.Document, []state.PreviewThumb) {
													p := a.roles()
													return a.editPreviewDoc(cs.editing.Get(), p.Sidebar, p.TextMuted)
												},
												1,
												func() core.Style {
													return core.Style{
														FlexGrow: 1,
														MinWidth: core.Pt(0),
														FontSize: uiPt(12.5),
														Color:    a.roles().TextMuted,
													}
												},
												uiPt(16),
											),
										},
									},
									core.View{
										LabelFunc: func() string { return locales.ChatCancelEdit(cx) },
										Tooltip:   a.tooltipFunc(func() string { return locales.ChatCancelEditTooltip(cx) }),
										OnPress: func(core.PressEvent) {
											cs.editing.Set(nil)
											cs.clearDraftTranslation()
											cs.text.Set("")
										},
										StyleFunc: func() core.Style {
											return core.Style{
												Width:          core.Pt(uiPt(24)),
												Height:         core.Pt(uiPt(24)),
												CornerRadius:   uiPt(999),
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
												Cursor:         core.CursorPointer,
												Hover:          &core.Style{Background: a.roles().Hover},
											}
										},
										Children: []core.Node{
											core.Icon{
												SVG: lucide.X(),
												StyleFunc: func() core.Style {
													return core.Style{FontSize: uiPt(13), Color: a.roles().TextMuted}
												},
											},
										},
									},
								},
							}
						},
					},

					// Why the draft did not run as a slash command; it stays in the input.
					core.Show{
						When: func() bool { return cs.commandWarning.Get() != nil },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID: "composer-command-warning",
								StyleFunc: func() core.Style {
									p := a.roles()
									return core.Style{
										Direction:   core.Row,
										AlignItems:  core.AlignCenter,
										Gap:         uiPt(8),
										Padding:     edgesXY(uiPt(12), uiPt(7)),
										Background:  p.Sidebar,
										Borders:     core.Edges{Bottom: 1},
										BorderColor: p.Hairline,
									}
								},
								Children: []core.Node{
									core.Icon{
										SVG: lucide.CircleAlert(),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(13), Color: a.roles().TextMuted, FlexShrink: core.NoShrink}
										},
									},
									core.Text{
										ContentFunc: func() string {
											if w := cs.commandWarning.Get(); w != nil {
												return formatMatrixError(locales.For(cx), w.err)
											}
											return ""
										},
										StyleFunc: func() core.Style {
											return core.Style{
												FlexGrow: 1,
												MinWidth: core.Pt(0),
												FontSize: uiPt(12.5),
												Color:    a.roles().Text,
											}
										},
									},
									core.View{
										LabelFunc: func() string { return locales.ChatDismissWarning(cx) },
										Tooltip:   a.tooltipFunc(func() string { return locales.ChatDismissWarning(cx) }),
										OnPress:   func(core.PressEvent) { cs.commandWarning.Set(nil) },
										StyleFunc: func() core.Style {
											return core.Style{
												Width:          core.Pt(uiPt(24)),
												Height:         core.Pt(uiPt(24)),
												FlexShrink:     core.NoShrink,
												CornerRadius:   uiPt(999),
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
												Cursor:         core.CursorPointer,
												Hover:          &core.Style{Background: a.roles().Hover},
											}
										},
										Children: []core.Node{
											core.Icon{
												SVG: lucide.X(),
												StyleFunc: func() core.Style {
													return core.Style{FontSize: uiPt(13), Color: a.roles().TextMuted}
												},
											},
										},
									},
								},
							}
						},
					},

					// Which image an ambiguous :shortcode: in the draft means.
					a.composerEmoteChoiceBar(cx, cs),

					// Expanded upward area for active/pending file & image uploads
					a.composerTranslationBanner(cx, cs),

					a.composerUploadsTray(cx, cs),

					a.composerLinkPreview(cx, cs),

					a.voiceTranscriptBanner(cx, cs),

					core.Show{
						When: func() bool { return cs.voiceNow().active() },
						// The composer's scope outlives the bar, so a recording's
						// callbacks still land once the bar goes.
						Then: func(*core.Scope) core.Node { return a.voiceRecordingBar(cx, cs, onSent) },
						Else: func(barCx *core.Scope) core.Node {
							return a.composerBar(barCx, cs, composerHandle, composing, composerContentH, barStacked,
								// Add menu (.flat circular) for uploading files or creating a poll.
								a.attachMenu(cx, cs, core.View{
									Tooltip: a.tooltipFunc(func() string { return locales.ChatAttachTooltip(cx) }),
									HitSlop: touchHitSlop(cx, composerButtonSize),
									StyleFunc: func() core.Style {
										p := a.roles()
										return core.Style{
											Width:          core.Pt(uiPt(composerButtonSize)),
											Height:         core.Pt(uiPt(composerButtonSize)),
											FlexShrink:     core.NoShrink,
											CornerRadius:   uiPt(999),
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifyCenter,
											Cursor:         core.CursorPointer,
											Hover:          &core.Style{Background: p.Hover},
										}
									},
									Children: []core.Node{
										core.Icon{
											SVG: lucide.Plus(),
											StyleFunc: func() core.Style {
												return core.Style{FontSize: uiPt(16), Color: a.roles().TextSecondary}
											},
										},
									},
								}),
								// Unified Matrix rich-text / Markdown message editor.
								a.richEditor(cx, richEditorOptions{
									Profile:              mxrich.ProfileMessage,
									TestID:               composerEditorTestID(cs),
									Handle:               composerHandle,
									RoomID:               a.selectedRoom.Get,
									Value:                cs.text.Get,
									ExtraPlugins:         suggestPlugins,
									BubbleMenuSuppressed: suggestShown,
									BubbleMenuClampRef:   composerCardRef,
									ReturnKeyTypeFunc: func() core.ReturnKeyType {
										if a.sendKeyMode() != config.SendKeyEnter {
											return core.ReturnKeyDefault
										}
										return core.ReturnKeySend
									},
									PlaceholderFunc: func() string {
										if !cs.isMain() {
											return locales.ThreadReplyPlaceholder(cx)
										}
										if r := currentRoom(); r.Name != "" {
											return locales.ChatMessagePlaceholder(cx, r.Name)
										}
										return locales.ChatWriteMessage(cx)
									},
									EnterSends: func() bool {
										return a.sendKeyMode() == config.SendKeyEnter && !composing.GetUntracked() && !suggestShown()
									},
									ShiftEnterSends: func() bool {
										return a.sendKeyMode() == config.SendKeyShiftEnter && !composing.GetUntracked() && !suggestShown()
									},
									OnSubmit: func() { sendCurrent(true) },
									OnModEnter: func() {
										sendModified(cx.Env().OS() != core.OSMacOS && a.sendKeyMode() == config.SendKeyCtrlEnter)
									},
									OnEmptyUp: func() bool {
										if composing.GetUntracked() || cs.editing.GetUntracked() != nil {
											return false
										}
										a.startEditMessage(cs, a.lastEditableMessage(a.selectedRoom.Get(), cs.threadRoot()))
										return true
									},
									OnPageScroll: func(dir int) bool {
										if !cs.isMain() {
											return false
										}
										a.chatView.PageScroll(cx, dir)
										return true
									},
									OnChange: func(s string) {
										a.noteInput()
										if s == "" {
											cs.clearDraftTranslation()
										} else if cs.translating.GetUntracked() {
											cs.cancelDraftTranslation()
										}
										cs.text.Set(s)
										if a.matrix != nil && a.selectedRoom.Get() != "" {
											a.matrix.Presence().SetTyping(context.Background(), a.selectedRoom.Get(), len(s) > 0)
										}
									},
									OnContentSizeChange: func(sz core.Size) {
										if cs.text.Get() == "" && !composing.GetUntracked() {
											contentAtBase = 0
											composerContentH.Set(0)
										} else {
											contentAtBase = sz.Height / core.Points(a.chatTextScaleFactor())
											composerContentH.Set(sz.Height)
										}
										updateHeight()
									},
									OnFocus: func() {
										composerFocused.Set(true)
										cs.emojiPanel.yieldToKeyboard(cx)
									},
									OnBlur:              func() { composerFocused.Set(false) },
									OnCompositionChange: func(c core.Composition) { composing.Set(c.Composing) },
									OnPaste: func(pe core.PasteEvent) bool {
										if len(pe.Files) > 0 || len(pe.URIs) > 0 {
											a.handleComposerPaste(cx, cs, pe)
											return true
										}
										return false
									},
									FontFamily: a.effectiveChatFontFamily,
									FontSize: func() core.Points {
										fs, _, _, _ := composerMetrics(a.chatTextScaleFactor())
										return fs
									},
									LineHeight: func() core.Points {
										_, lh, _, _ := composerMetrics(a.chatTextScaleFactor())
										return lh
									},
									TextScale: a.chatTextScaleFactor,
									ContentPadding: func() core.Edges {
										return edgesXY(uiPt(composerInputPadX), uiPt(6))
									},
									StyleFunc: func() core.Style {
										return core.Style{
											MinWidth: core.Pt(0),
											Height:   core.Pt(effectiveInputHeight.Get()),
										}
									},
									ContextMenuStyle: core.Style{
										FlexGrow:   1,
										FlexShrink: core.Shrink(1),
										MinWidth:   core.Pt(0),
										MinHeight:  core.Pt(0),
									},
								}),
								// Draft translation button (.flat circular, left-click translates, right-click picks language)
								a.composerTranslateButton(cx, cs, translateMenuOpen),
								// Emojis & stickers picker (.flat circular, right-anchored)
								a.composerEmojiButton(cx, cs, emojiPickerOpen),
								// Circular Send / Save Edit button (.suggested-action when active, calm .flat when empty),
								// or the microphone while there is nothing to send.
								// Its context menu offers sending as plain text and sending later.
								core.Show{
									When: func() bool { return a.composerOffersVoice(cs) },
									Then: func(*core.Scope) core.Node { return a.voiceMicButton(cx, cs) },
									Else: func(*core.Scope) core.Node {
										return a.sendButtonMenu(cx, cs, canSend, sendCurrent, core.View{
											LabelFunc: func() string {
												if cs.editing.Get() != nil {
													return locales.ChatSaveEdit(cx)
												}
												return locales.ChatSendMessage(cx)
											},
											Tooltip: a.tooltipFunc(func() string {
												if cs.editing.Get() == nil {
													_, active, failed := a.roomUploadReadiness(a.composerTargetOf(cs))
													if failed > 0 {
														return locales.ChatUploadFailedFirst(cx)
													}
													if active > 0 {
														return locales.ChatUploadWait(cx)
													}
												}
												switch a.sendKeyMode() {
												case config.SendKeyShiftEnter:
													return locales.ChatSendTooltipShiftEnter(cx)
												case config.SendKeyCtrlEnter:
													return locales.ChatSendTooltipCtrlEnter(cx)
												}
												return locales.ChatSendTooltip(cx)
											}),
											HitSlop: rowTouchHitSlop(cx, composerButtonSize, 4),
											OnPress: func(core.PressEvent) { sendCurrent(true) },
											StyleFunc: func() core.Style {
												p := a.roles()
												active := canSend()
												st := core.Style{
													Width:          core.Pt(uiPt(composerButtonSize)),
													Height:         core.Pt(uiPt(composerButtonSize)),
													FlexShrink:     core.NoShrink,
													CornerRadius:   uiPt(999),
													Background:     core.Transparent,
													AlignItems:     core.AlignCenter,
													JustifyContent: core.JustifyCenter,
												}
												if active {
													st.Background = p.Accent
													st.Cursor = core.CursorPointer
													st.Hover = &core.Style{Opacity: core.Alpha(0.90)}
												}
												return st
											},
											Children: []core.Node{
												core.Show{
													When: func() bool { return a.galleryMode(a.composerTargetOf(cs)) == gallerySending },
													Then: func(*core.Scope) core.Node {
														return nsui.Spinner{Size: uiPt(15), LineWidth: uiPt(2), Tint: func() core.Color { return a.roles().TextSecondary }}
													},
													Else: func(*core.Scope) core.Node {
														return core.Icon{
															SVGFunc: func() *core.SVG {
																if cs.editing.Get() != nil {
																	return lucide.Check()
																}
																return lucide.SendHorizontal()
															},
															StyleFunc: func() core.Style {
																p := a.roles()
																color := p.TextFaint
																if canSend() {
																	color = p.OnAccent
																}
																return core.Style{FontSize: uiPt(15), Color: color}
															},
														}
													},
												},
											},
										})
									},
								},
							)
						},
					},
				},
			},
			// Emojis & stickers below the card on mobile, in the keyboard's place.
			a.composerEmojiPanel(cx, cs, composerSide),
			suggestPopup,
		},
	}
}
