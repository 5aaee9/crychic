// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/richeditor"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/mxrich"
	"crychic/internal/state"
	"crychic/internal/theme"
)

func composerEditorTestID(cs *composerState) string {
	if cs != nil && !cs.isMain() {
		return "thread-composer-editor"
	}
	return "composer-editor"
}

// composerSideInset is the composer's margin from the conversation's sides.
const composerSideInset core.Points = 18

const (
	composerButtonSize      = 32
	composerButtonGap       = 4
	composerInputPadX       = 4
	composerLineH           = core.Points(20)
	composerPadV            = core.Points(12)
	composerMinH            = composerLineH + composerPadV
	composerMaxH            = core.Points(160)
	composerSingleLineLimit = 1.45
)

// composerHeightForContent quantizes the multiline input's reported content
// height into whole-line steps so CJK/emoji/Latin fallback font-metric
// differences never cause single-line height jitter.
func composerHeightForContent(contentH core.Points) core.Points {
	return composerHeightForContentScaled(contentH, 1)
}

func composerMetrics(scale float32) (fontSize, lineH, minH, maxH core.Points) {
	lineH = messagePt(composerLineH, scale)
	return messagePt(messageBodySize, scale), lineH, lineH + uiPt(composerPadV), messagePt(composerMaxH, scale)
}

func composerHeightForContentScaled(contentH core.Points, scale float32) core.Points {
	_, lineH, minH, maxH := composerMetrics(scale)
	if contentH <= lineH*composerSingleLineLimit {
		return minH
	}
	lines := max(2, int(math.Round(float64(contentH)/float64(lineH))))
	return min(maxH, uiPt(composerPadV)+core.Points(lines)*lineH)
}

func appendComposerCustomEmoji(existing, shortcode string) string {
	token := ":" + shortcode + ":"
	if strings.HasSuffix(existing, " ") || strings.HasSuffix(existing, "\n") || strings.HasSuffix(existing, "\t") {
		return existing + token + " "
	}
	return existing + " " + token + " "
}

func (cs *composerState) cancelEdit() {
	cs.editing.Set(nil)
	cs.editOrigDraft = mxrich.Draft{}
	cs.clearDraftTranslation()
	cs.clearDraft()
}

func (a *App) composerDraftChanged(cs *composerState, draft mxrich.Draft) {
	a.noteInput()
	empty := draft.IsEmpty()
	if empty {
		cs.clearDraftTranslation()
	} else if cs.translating.GetUntracked() {
		cs.cancelDraftTranslation()
	}
	cs.setDraft(draft)
	if a.matrix == nil {
		return
	}
	if rid := a.selectedRoom.GetUntracked(); rid != "" {
		a.matrix.Presence().SetTyping(context.Background(), rid, !empty)
	}
}

type composerHeightState struct {
	stacked         bool
	inputHeight     core.Points
	linkPreview     bool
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

func composerRoundButton(cx *core.Scope) core.Style {
	size := core.Pt(touchTargetSize(cx, composerButtonSize))
	return core.Style{
		Width:          size,
		Height:         size,
		FlexShrink:     core.NoShrink,
		CornerRadius:   uiPt(999),
		AlignItems:     core.AlignCenter,
		JustifyContent: core.JustifyCenter,
	}
}

func composerBarSpacing(cx *core.Scope, gap core.Points) (side, vertical, spacing core.Points) {
	if touchInput(cx) {
		return uiPt(2), uiPt(2), 0
	}
	return uiPt(8), uiPt(6), uiPt(gap)
}

// composerActionsWidth is the width of the buttons after the input: emoji,
// send or microphone, and translation while it is on.
func (a *App) composerActionsWidth(buttonSize, gap core.Points) core.Points {
	n := core.Points(2)
	if a.composerTranslateShown() {
		n++
	}
	return n*buttonSize + (n-1)*gap
}

// Keep the input in flow at both widths. Only the controls move into the
// extra bottom padding, so the native field keeps its selection and IME.
func (a *App) composerBar(cs *composerState, handle *richEditorHandle, composing *core.Signal[bool], contentAtBase *core.Signal[core.Points], stackedOut *core.Signal[bool], attach, input, translate, emoji, send core.Node) core.Node {
	return core.LayoutBuilder{Build: func(cx *core.Scope, box core.LayoutBox) core.Node {
		stacked := core.NewMemo(cx, func() bool {
			draft := cs.draft.Get()
			isComposing := composing != nil && composing.Get()
			if handle != nil && handle.editorRef != nil {
				_ = handle.editorRef.Revision()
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
			scale := a.chatTextScaleFactor()
			fontSize, lineH, _, _ := composerMetrics(scale)
			// Compare against the compact row even when the editor has the
			// whole row to itself. On touch, leave room for six em before
			// the first keystroke, including at large text sizes.
			width := box.Width()
			side, _, gap := composerBarSpacing(cx, composerButtonGap)
			buttonSize := touchTargetSize(cx, composerButtonSize)
			compactWidth := width - buttonSize - a.composerActionsWidth(buttonSize, gap) - 2*(side+gap+uiPt(composerInputPadX))
			if width > 0 && touchInput(cx) && compactWidth < 6*fontSize {
				return true
			}
			if draft.IsEmpty() && !isComposing {
				return false
			}
			raw := draft.RawText()
			if strings.Contains(raw, "\n") {
				return true
			}
			if contentAtBase != nil && scalePt(contentAtBase.Get(), scale) > lineH*composerSingleLineLimit {
				return true
			}
			if width == 0 {
				return false
			}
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
			font := core.Font{Family: a.effectiveChatFontFamily(), Size: fontSize}
			return core.Points(cx.MeasureText(raw, font).Width) > compactWidth
		})

		if stackedOut != nil {
			cx.Effect(func() {
				if box.Width() <= 0 {
					return
				}
				stackedOut.Set(stacked.Get())
			})
		}

		return core.View{
			StyleFunc: func() core.Style {
				side, vertical, gap := composerBarSpacing(cx, composerButtonGap)
				padding := edgesXY(side, vertical)
				align := core.AlignEnd
				if stacked.Get() {
					padding.Bottom += touchTargetSize(cx, composerButtonSize) + gap
				} else if touchInput(cx) {
					align = core.AlignCenter
				}
				return core.Style{Direction: core.Row, AlignItems: align, Padding: padding, Gap: gap}
			},
			Children: []core.Node{
				core.View{
					StyleFunc: func() core.Style {
						s := core.Style{FlexShrink: core.NoShrink}
						if stacked.Get() {
							side, vertical, _ := composerBarSpacing(cx, composerButtonGap)
							s.Position, s.Left, s.Bottom = core.Absolute, core.Pt(side), core.Pt(vertical)
						}
						return s
					},
					Children: []core.Node{attach},
				},
				input,
				core.View{
					StyleFunc: func() core.Style {
						side, vertical, gap := composerBarSpacing(cx, composerButtonGap)
						s := core.Style{Direction: core.Row, AlignItems: core.AlignEnd, Gap: gap, FlexShrink: core.NoShrink}
						if stacked.Get() {
							s.Position, s.Right, s.Bottom = core.Absolute, core.Pt(side), core.Pt(vertical)
						}
						return s
					},
					Children: []core.Node{translate, emoji, send},
				},
			},
		}
	}}
}

type composerLayout struct {
	column      *core.Ref
	motionHeld  func() bool
	hidden      func() bool
	replacement core.Node
}

func (a *App) chatComposer(cx *core.Scope, cs *composerState, layout composerLayout, currentRoom func() state.Room, canSend func() bool, sendCurrent func(formatted bool), onSent func(id.RoomID)) core.Node {
	cs.onSent = onSent
	composerHandle := newRichEditorHandle()
	cs.editor = composerHandle
	composerRootRef, composerCardRef := new(core.Ref), new(core.Ref)
	area := new(core.Ref)
	reveal := core.NewMotion(cx, nil)
	isFileDragging := func() bool { return a.fileDragOver != nil && a.fileDragOver.Get() }
	// Width changes can rewrap the editor after the resize itself commits.
	window := core.Untracked(cx, cx.Env().Window)
	resizing := false
	cx.Effect(func() {
		if size := cx.Env().Window(); size != window {
			window, resizing = size, true
			cx.RequestAnimationFrame(func(time.Time) { resizing = false })
		}
	})
	composerFocused := core.NewSignal(cx, false)
	composing := core.NewSignal(cx, false)
	barStacked := core.NewSignal(cx, false)

	// Keep one measurement at the base text scale until the editor reports
	// how the draft wraps at the new scale.
	contentAtBase := core.NewSignal(cx, core.Points(0))
	cx.Effect(func() {
		if cs.draft.Get().IsEmpty() && !composing.Get() {
			contentAtBase.Set(0)
		}
	})
	effectiveInputHeight := core.NewMemo(cx, func() core.Points {
		scale := a.chatTextScaleFactor()
		var contentH core.Points
		if !cs.draft.Get().IsEmpty() || composing.Get() {
			contentH = scalePt(contentAtBase.Get(), scale)
		}
		return composerHeightForContentScaled(contentH, scale)
	})
	emojiPickerOpen := core.NewSignal(cx, false)
	translateMenuOpen := core.NewSignal(cx, false)
	cx.Cleanup(cs.cancelDraftTranslation)
	preview := a.composerLinkPreview(cx, cs)
	heightState := core.NewMemo(cx, func() composerHeightState {
		target := a.composerTargetOf(cs)
		orig, cur := cs.translationOriginal.Get(), cs.draft.Get()
		return composerHeightState{
			stacked:         barStacked.Get(),
			inputHeight:     effectiveInputHeight.Get(),
			linkPreview:     preview.When(),
			scheduled:       len(a.scheduledFor(target.Room, target.Thread)) > 0,
			replying:        cs.replyTo.Get() != nil,
			editing:         cs.editing.Get() != nil,
			commandWarning:  cs.commandWarning.Get() != nil,
			emoteChoice:     cs.emoteChoice.Get() != nil,
			translation:     !orig.IsEmpty() && !cur.IsEmpty() && !cur.Equal(orig),
			uploadCount:     len(a.targetUploads(target)),
			voice:           cs.voiceNow().active(),
			voiceTranscript: showVoiceTranscriptBanner(cs),
		}
	})
	var (
		laidOut         bool
		laidOutTarget   composerTarget
		laidOutDraft    mxrich.Draft
		prevHeightState composerHeightState
		wasHidden       = core.Untracked(cx, layout.hidden)
		previousTarget  composerTarget
	)
	// A restored draft can change the editor height after the room-switch
	// commit, so layout animations stay suppressed until the editor reports
	// that draft's layout for the current target.
	draftLaidOut := func(richeditor.ContentLayout) {
		laidOut = true
		laidOutTarget, laidOutDraft = a.composerTargetOf(cs), cs.draft.GetUntracked()
		prevHeightState = heightState.GetUntracked()
	}
	cx.Effect(func() {
		target, now, hidden := a.composerTargetOf(cs), heightState.Get(), layout.hidden()
		cx.Untrack(func() {
			settled := laidOut && target == laidOutTarget
			if laidOut && !settled && cs.draft.Get().Equal(laidOutDraft) {
				// The editor keeps an equal draft and reports no new layout.
				laidOutTarget = target
			}
			swapped := target == previousTarget && hidden != wasHidden
			changed := settled && !hidden && now != prevHeightState
			previousTarget, wasHidden, prevHeightState = target, hidden, now
			if resizing || a.resizingPane || layout.motionHeld() || a.selection.dragging() || isFileDragging() || cx.Env().ReduceMotion() {
				return
			}
			if swapped {
				// A hidden composer has no frame, so moving it would grow
				// it out of the corner; it fades in where it lands instead.
				anim := motionSurfaceLayoutAnim()
				anim.Update = nil
				area.AnimateLayout(anim)
				if !hidden {
					reveal.Play(presenceMotionSpec{enterDur: motionQuick}.enterSpec(), nil)
				}
			} else if changed {
				composerRootRef.AnimateLayout(motionSurfaceLayoutAnim())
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
		draft := cs.draft.Get()
		raw := strings.TrimSpace(draft.RawText())
		if w := cs.commandWarning.GetUntracked(); w != nil && w.text != raw {
			cs.commandWarning.Set(nil)
		}
		if c := cs.emoteChoice.GetUntracked(); c != nil && !c.draft.Equal(draft) {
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
	onPaste := a.bindComposerPaste(cx, cs, composerFocused.Get)
	cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways, FocusWithin: composerCardRef}, func() {
		if !composerFocused.Get() || suggestShown() {
			return
		}
		if cs.emoteChoice.Get() != nil {
			cs.emoteChoice.Set(nil)
			return
		}
		if cs.editing.Get() != nil {
			cs.cancelEdit()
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
		if cs.isMain() || a.threadPageOpen() {
			core.TriggerBack(cx)
		}
	})
	composerSide := func() core.Points {
		if cs.isMain() {
			return a.chatComposerSideInset()
		}
		return uiPt(composerSideInset)
	}
	composer := core.View{
		TestID: "chat-composer",
		Ref:    composerRootRef,
		StyleFunc: func() core.Style {
			side, bottom := composerSide(), uiPt(composerRestGap)
			panelOpen := cs.emojiPanel.open.Get()
			if panelOpen || isMobilePlatform(cx) || cx.Env().KeyboardHeight() > 0 {
				bottom = uiPt(composerKeyboardGap)
			}
			st := core.Style{
				FlexShrink: core.NoShrink,
				Padding:    core.Edges{Left: side, Top: uiPt(6), Right: side, Bottom: bottom},
			}
			if panelOpen {
				st.Background = theme.ColorView
			}
			return st
		},
		Children: []core.Node{
			core.View{
				Ref: composerCardRef,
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
					core.Show{When: isFileDragging, Then: composerDropZone},
					a.scheduledBar(cx, cs),
					a.composerReplyBanner(cs),
					a.composerEditBanner(cs),
					a.composerCommandWarning(cs),
					a.composerEmoteChoiceBar(cx, cs),
					a.composerTranslationBanner(cx, cs),
					a.composerUploadsTray(cx, cs),
					preview,
					a.voiceTranscriptBanner(cx, cs),
					core.Show{
						When: func() bool { return cs.voiceNow().active() },
						// The composer's scope outlives the bar, so a recording's
						// callbacks still land once the bar goes.
						Then: func(*core.Scope) core.Node { return a.voiceRecordingBar(cx, cs, onSent) },
						Else: func(*core.Scope) core.Node {
							return a.composerBar(cs, composerHandle, composing, contentAtBase, barStacked,
								a.composerAttachButton(cx, cs),
								a.richEditor(cx, richEditorOptions{
									Profile:              mxrich.ProfileMessage,
									TestID:               composerEditorTestID(cs),
									Handle:               composerHandle,
									RoomID:               a.selectedRoom.Get,
									Draft:                cs.draft.Get,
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
									OnDraftChange: func(draft mxrich.Draft) { a.composerDraftChanged(cs, draft) },
									OnContentSizeChange: func(sz core.Size) {
										if cs.draft.GetUntracked().IsEmpty() && !composing.GetUntracked() {
											contentAtBase.Set(0)
											return
										}
										contentAtBase.Set(sz.Height / core.Points(a.chatTextScaleFactor()))
									},
									OnContentLayout: draftLaidOut,
									OnFocus: func() {
										composerFocused.Set(true)
										cs.emojiPanel.yieldToKeyboard(cx)
									},
									OnBlur:              func() { composerFocused.Set(false) },
									OnCompositionChange: func(c core.Composition) { composing.Set(c.Composing) },
									OnPaste:             onPaste,
									FontFamily:          a.effectiveChatFontFamily,
									BaseFontSize:        messageBodySize,
									BaseLineHeight:      composerLineH,
									TextScale:           a.chatTextScaleFactor,
									ContentPadding: func() core.Edges {
										return edgesXY(uiPt(composerInputPadX), uiPt(composerPadV/2))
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
								a.composerTranslateButton(cx, cs, translateMenuOpen),
								a.composerEmojiButton(cx, cs, emojiPickerOpen),
								a.composerSendButton(cx, cs, canSend, sendCurrent),
							)
						},
					},
				},
			},
			suggestPopup,
		},
	}
	// Keep the editor mounted so a temporary toolbar preserves the draft and selection.
	return core.View{
		Ref:   area,
		Style: core.Style{FlexShrink: core.NoShrink},
		Children: []core.Node{
			layout.replacement,
			core.View{
				TestID: "chat-composer-dock",
				StyleFunc: func() core.Style {
					if layout.hidden() {
						return core.Style{Display: core.DisplayNone}
					}
					return core.Style{Animated: reveal.Style()}
				},
				Children: []core.Node{a.composerDock(cx, cs, layout.column, composer)},
			},
		},
	}
}

func composerBannerPadding(cx *core.Scope) core.Edges {
	if touchInput(cx) {
		return edgesXY(uiPt(6), uiPt(2))
	}
	return edgesXY(uiPt(12), uiPt(7))
}

func (a *App) composerDismissButton(cx *core.Scope, label, tooltip func() string, dismiss func()) core.Node {
	return core.View{
		LabelFunc: label,
		Tooltip:   a.tooltipFunc(tooltip),
		OnPress:   func(core.PressEvent) { dismiss() },
		StyleFunc: func() core.Style {
			size := core.Pt(touchTargetSize(cx, 24))
			return core.Style{
				Width:          size,
				Height:         size,
				FlexShrink:     core.NoShrink,
				CornerRadius:   uiPt(999),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Cursor:         core.CursorPointer,
				Hover:          &core.Style{Background: theme.ColorHover},
			}
		},
		Children: []core.Node{
			core.Icon{
				SVG:   lucide.X(),
				Style: core.Style{FontSize: uiPt(13), Color: theme.ColorTextMuted},
			},
		},
	}
}

func (a *App) composerTargetBanner(cx *core.Scope, content core.Node, label, tooltip func() string, dismiss func()) core.Node {
	return core.View{
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Padding:        composerBannerPadding(cx),
			Background:     theme.ColorSidebar,
			Borders:        core.Edges{Bottom: 1},
			BorderColor:    theme.ColorHairline,
		},
		Children: []core.Node{content, a.composerDismissButton(cx, label, tooltip, dismiss)},
	}
}

func (a *App) composerReplyBanner(cs *composerState) core.Node {
	return core.Show{
		When: func() bool { return cs.replyTo.Get() != nil },
		Then: func(cx *core.Scope) core.Node {
			replyMenuOpen := core.NewSignal(cx, false)
			content := core.View{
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
						Style: core.Style{
							FlexShrink: core.NoShrink,
							FontSize:   uiPt(13),
							Color:      theme.ColorTextMuted,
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
									Width:          core.Pct(100),
									MinHeight:      core.Pt(touchTargetSize(cx, 0)),
									JustifyContent: core.JustifyCenter,
									Padding:        edgesXY(uiPt(6), uiPt(2)),
									CornerRadius:   uiPt(6),
									Background:     bg,
									Cursor:         core.CursorPointer,
									Hover:          &core.Style{Background: hoverBG},
								}
							},
							Children: []core.Node{
								a.replySnippet(
									func() (textview.Document, []state.PreviewThumb) {
										r := cs.replyTo.Get()
										if r == nil {
											return textview.Document{}, nil
										}
										rid := a.selectedRoom.Get()
										r = a.composerReplyRef(rid, r)
										p := a.roles()
										return a.replyPreviewDoc(locales.For(cx), rid, r, p.Sidebar, p.TextMuted)
									},
									snippetComposer,
								),
							},
						},
						func() (*state.Message, bool) {
							return a.resolveReplyTargetMessage(a.selectedRoom.Get(), cs.replyTo.Get())
						},
						nil,
					),
				},
			}
			cancel := func() string { return locales.ChatCancelReply(cx) }
			return a.composerTargetBanner(cx, content, cancel, cancel, func() { cs.replyTo.Set(nil) })
		},
	}
}

func (a *App) composerEditBanner(cs *composerState) core.Node {
	return core.Show{
		When: func() bool { return cs.editing.Get() != nil },
		Then: func(cx *core.Scope) core.Node {
			content := core.View{
				LabelFunc: func() string { return locales.ChatJumpToEdited(cx) },
				Tooltip:   a.tooltipFunc(func() string { return locales.ChatJumpToMessage(cx) }),
				OnPress: func(core.PressEvent) {
					if e := cs.editing.Get(); e != nil && e.EventID != "" {
						a.jumpToMessage(a.selectedRoom.Get(), e.EventID)
					}
				},
				Style: core.Style{
					FlexGrow:     1,
					MinWidth:     core.Pt(0),
					MinHeight:    core.Pt(touchTargetSize(cx, 0)),
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          uiPt(6),
					Padding:      edgesXY(uiPt(6), uiPt(2)),
					CornerRadius: uiPt(6),
					Cursor:       core.CursorPointer,
					Hover:        &core.Style{Background: theme.ColorHover},
				},
				Children: []core.Node{
					core.Icon{
						SVG:   lucide.Pencil(),
						Style: core.Style{FontSize: uiPt(13), Color: theme.ColorTextMuted, FlexShrink: core.NoShrink},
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
			}
			return a.composerTargetBanner(cx, content,
				func() string { return locales.ChatCancelEdit(cx) },
				func() string { return locales.ChatCancelEditTooltip(cx) },
				cs.cancelEdit,
			)
		},
	}
}

func (a *App) composerCommandWarning(cs *composerState) core.Node {
	return core.Show{
		When: func() bool { return cs.commandWarning.Get() != nil },
		Then: func(cx *core.Scope) core.Node {
			dismiss := func() string { return locales.ChatDismissWarning(cx) }
			return core.View{
				TestID: "composer-command-warning",
				Style: core.Style{
					Direction:   core.Row,
					AlignItems:  core.AlignCenter,
					Gap:         uiPt(8),
					Padding:     composerBannerPadding(cx),
					Background:  theme.ColorSidebar,
					Borders:     core.Edges{Bottom: 1},
					BorderColor: theme.ColorHairline,
				},
				Children: []core.Node{
					core.Icon{
						SVG:   lucide.CircleAlert(),
						Style: core.Style{FontSize: uiPt(13), Color: theme.ColorTextMuted, FlexShrink: core.NoShrink},
					},
					core.Text{
						ContentFunc: func() string {
							if w := cs.commandWarning.Get(); w != nil {
								return formatMatrixError(locales.For(cx), w.err)
							}
							return ""
						},
						Style: core.Style{
							FlexGrow: 1,
							MinWidth: core.Pt(0),
							FontSize: uiPt(12.5),
							Color:    theme.ColorText,
						},
					},
					a.composerDismissButton(cx, dismiss, dismiss, func() { cs.commandWarning.Set(nil) }),
				},
			}
		},
	}
}

func (a *App) composerSendButton(cx *core.Scope, cs *composerState, canSend func() bool, sendCurrent func(bool)) core.Node {
	return core.Show{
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
				OnPress: func(core.PressEvent) { sendCurrent(true) },
				StyleFunc: func() core.Style {
					st := composerRoundButton(cx)
					st.Background = core.Transparent
					if canSend() {
						st.Background = theme.ColorAccent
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
									color := theme.ColorTextFaint
									if canSend() {
										color = theme.ColorOnAccent
									}
									return core.Style{FontSize: uiPt(15), Color: color}
								},
							}
						},
					},
				},
			})
		},
	}
}
