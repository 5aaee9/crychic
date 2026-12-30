// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/mxrich"
	"crychic/internal/translation"

	"crychic/internal/theme"
)

func (a *App) sendTranslationTarget(roomID id.RoomID) (effective, explicit, roomSource string) {
	if roomID == "" {
		return "", "", ""
	}
	room := a.roomTranslationPrefs(roomID)
	explicit = room.SendTargetLanguage
	roomSource = room.SourceLanguage
	effective = explicit
	if effective == "" {
		effective = roomSource
	}
	return effective, explicit, roomSource
}

func (a *App) saveRoomSendTargetLanguage(roomID id.RoomID, code string) {
	if roomID == "" {
		return
	}
	cfg := a.roomTranslationPrefs(roomID)
	cfg.SendTargetLanguage = code
	a.saveRoomTranslationPrefs(roomID, cfg)
}

// composerTranslateShown reports whether the composer has a translation button.
func (a *App) composerTranslateShown() bool {
	return a.translationPrefs != nil && a.translationPrefs.Get().Enabled
}

func (a *App) canTranslateComposerDraft(cs *composerState) bool {
	if !a.composerTranslateShown() {
		return false
	}
	draft := cs.draft.Get()
	if draft.IsBlank() {
		return false
	}
	trimmed := strings.TrimSpace(draft.RawText())
	if _, _, isCmd := matrix.ParseSlashCommand(trimmed); isCmd && !cs.commandWarning.Get().sendsAsText(trimmed) {
		return false
	}
	return true
}

func (a *App) restoreComposerOriginal(cs *composerState) {
	cs.cancelDraftTranslation()
	orig := cs.translationOriginal.GetUntracked()
	cs.translationOriginal.Set(mxrich.Draft{})
	cs.translationResult.Set(mxrich.Draft{})
	if !orig.IsEmpty() {
		cs.setDraft(orig)
	}
}

func (a *App) translateComposerDraft(cx *core.Scope, cs *composerState, targetOverride string) {
	if a.translationPrefs == nil || !a.translationPrefs.GetUntracked().Enabled {
		return
	}
	rid := a.selectedRoom.GetUntracked()
	if rid == "" {
		return
	}
	target := strings.TrimSpace(targetOverride)
	if target == "" {
		target, _, _ = a.sendTranslationTarget(rid)
	}
	if target == "" {
		return
	}
	currentDraft := cs.draft.GetUntracked()
	sourceDraft := currentDraft
	if orig := cs.translationOriginal.GetUntracked(); !orig.IsEmpty() && currentDraft.Equal(cs.translationResult.GetUntracked()) {
		sourceDraft = orig
	}
	if sourceDraft.IsBlank() {
		return
	}
	trimmed := strings.TrimSpace(sourceDraft.RawText())
	if _, _, isCmd := matrix.ParseSlashCommand(trimmed); isCmd && !cs.commandWarning.GetUntracked().sendsAsText(trimmed) {
		return
	}
	sourceMD := sourceDraft.MarkdownText()

	// Preserve a leading // command-escape prefix so restored text never turns
	// into a slash command.
	leadingLen := len(sourceMD) - len(strings.TrimLeft(sourceMD, " \t\r\n"))
	leadPrefix := sourceMD[:leadingLen]
	bodyToMask := sourceMD[leadingLen:]
	slashPrefix := ""
	if strings.HasPrefix(bodyToMask, "//") {
		slashPrefix = "//"
		bodyToMask = bodyToMask[2:]
	}
	protected := translation.ProtectDraft(bodyToMask)
	if !protected.HasTranslatableText() {
		return
	}

	if a.translator == nil {
		a.showToast(a.translationError(cx, a.translationInitErr))
		return
	}

	cs.cancelDraftTranslation()
	cs.translationSeq++
	seq := cs.translationSeq
	cs.translating.Set(true)
	originTarget := a.composerTargetOf(cs)
	draftSnapshot := currentDraft
	ctx, cancel := context.WithCancel(context.Background())
	cs.translationCancel = cancel

	provider := a.defaultTranslationProvider()
	translator := a.translator
	request := translation.Request{
		Languages: translation.LanguagePair{Target: translation.Language(target)},
		Format:    translation.TextPlain,
		Segments:  []translation.Segment{{Text: protected.MaskedText()}},
	}

	go func() {
		result, err := translator.TranslateText(ctx, provider, request)
		a.postToRoot(func(root *core.Scope) {
			if ctx.Err() != nil || cs.translationSeq != seq {
				return
			}
			cs.translationCancel = nil
			cs.translating.Set(false)
			// Never clobber newer user input or a different room/thread draft.
			if a.composerTargetOf(cs) != originTarget || !cs.draft.GetUntracked().Equal(draftSnapshot) {
				return
			}
			if err != nil {
				a.showToast(a.translationError(root, err))
				return
			}
			if validationErr := result.ValidateAgainst(request); validationErr != nil {
				a.showToast(a.translationError(root, validationErr))
				return
			}
			restored := mxrich.MarkdownDraft(leadPrefix + slashPrefix + protected.Restore(result.Segments[0].Text))
			cs.translationOriginal.Set(sourceDraft)
			cs.translationResult.Set(restored)
			cs.setDraft(restored)
		})
	}()
}

func (a *App) composerTranslationBanner(cx *core.Scope, cs *composerState) core.Node {
	return core.Show{
		When: func() bool {
			orig := cs.translationOriginal.Get()
			cur := cs.draft.Get()
			return !orig.IsEmpty() && !cur.IsEmpty() && !cur.Equal(orig)
		},
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "composer-translation-banner",
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Gap:            uiPt(8),
					Padding:        edgesXY(uiPt(12), uiPt(6)),
					Background:     theme.ColorSidebar,
					Borders:        core.Edges{Bottom: 1},
					BorderColor:    theme.ColorHairline,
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
								SVG:   lucide.Languages(),
								Style: core.Style{FontSize: uiPt(13), Color: theme.ColorTextMuted, FlexShrink: core.NoShrink},
							},
							core.Text{
								ContentFunc: func() string {
									orig := strings.ReplaceAll(strings.TrimSpace(cs.translationOriginal.Get().PlainText()), "\n", " ")
									return locales.TranslationDraftOriginal(cx, orig)
								},
								MaxLines:      1,
								EllipsizeMode: core.EllipsizeTail,
								Style: core.Style{
									FlexGrow: 1,
									MinWidth: core.Pt(0),
									FontSize: uiPt(12.5),
									Color:    theme.ColorTextMuted,
								},
							},
						},
					},
					core.View{
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        uiPt(4),
							FlexShrink: core.NoShrink,
						},
						Children: []core.Node{
							withTestID(
								a.adwCompactButton(cx, func() string { return locales.TranslationDraftRestore(cx) }, adwButtonFlat, func() {
									a.restoreComposerOriginal(cs)
								}),
								"composer-translate-restore",
							),
							core.View{
								TestID:    "composer-translate-dismiss",
								LabelFunc: func() string { return locales.TranslationDraftDismiss(cx) },
								Tooltip:   a.tooltipFunc(func() string { return locales.TranslationDraftDismiss(cx) }),
								OnPress: func(core.PressEvent) {
									cs.translationOriginal.Set(mxrich.Draft{})
									cs.translationResult.Set(mxrich.Draft{})
								},
								Style: core.Style{
									Width:          core.Pt(uiPt(24)),
									Height:         core.Pt(uiPt(24)),
									CornerRadius:   uiPt(999),
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
									Cursor:         core.CursorPointer,
									Hover:          &core.Style{Background: theme.ColorHover},
								},
								Children: []core.Node{
									core.Icon{
										SVG:   lucide.X(),
										Style: core.Style{FontSize: uiPt(13), Color: theme.ColorTextMuted},
									},
								},
							},
						},
					},
				},
			}
		},
	}
}

func (a *App) triggerComposerTranslate(cx *core.Scope, cs *composerState, menuOpen *core.Signal[bool]) {
	if a.translationPrefs == nil || !a.translationPrefs.GetUntracked().Enabled {
		return
	}
	if cs.translating.GetUntracked() {
		cs.cancelDraftTranslation()
		return
	}
	if target, _, _ := a.sendTranslationTarget(a.selectedRoom.GetUntracked()); target != "" {
		if a.canTranslateComposerDraft(cs) {
			a.translateComposerDraft(cx, cs, "")
		}
		return
	}
	menuOpen.Set(true)
}

func (a *App) composerTranslateButton(cx *core.Scope, cs *composerState, menuOpen *core.Signal[bool]) core.Node {
	buildMenuItems := func(menuCx *core.Scope) []core.Node {
		rid := func() id.RoomID { return a.selectedRoom.Get() }
		selected := func() string {
			effective, _, _ := a.sendTranslationTarget(rid())
			return effective
		}
		list := make([]core.Node, 0, len(translationLanguageOptions))
		for _, opt := range translationLanguageOptions {
			code := opt.Code
			label := opt.Label
			list = append(list, a.adwContextMenuRadioItemFunc(
				nil,
				func() string { return label },
				func() bool { return selected() == code },
				func() {
					a.saveRoomSendTargetLanguage(rid(), code)
					a.translateComposerDraft(menuCx, cs, code)
				},
			))
		}
		return []core.Node{
			a.adwContextMenuHeading(func() string { return locales.TranslationDraftTarget(menuCx) }),
			core.Show{
				When: func() bool {
					_, _, src := a.sendTranslationTarget(rid())
					return src != ""
				},
				Then: func(followCx *core.Scope) core.Node {
					return core.Group{
						a.adwContextMenuRadioItemFunc(
							nil,
							func() string {
								_, _, src := a.sendTranslationTarget(rid())
								return locales.TranslationDraftFollowSource(followCx, translationLanguageLabel(src))
							},
							func() bool {
								_, explicit, _ := a.sendTranslationTarget(rid())
								return explicit == ""
							},
							func() {
								room := rid()
								_, _, src := a.sendTranslationTarget(room)
								a.saveRoomSendTargetLanguage(room, "")
								a.translateComposerDraft(followCx, cs, src)
							},
						),
						a.adwContextMenuSeparator(),
					}
				},
			},
			core.Scroll{
				Style:    core.Style{MaxHeight: core.Pt(uiPt(240))},
				Children: list,
			},
		}
	}

	labelFunc := func() string {
		if cs.translating.Get() {
			return locales.TranslationDraftCancel(cx)
		}
		if target, _, _ := a.sendTranslationTarget(a.selectedRoom.Get()); target != "" {
			return locales.TranslationDraftTo(cx, translationLanguageLabel(target))
		}
		return locales.TranslationDraftAction(cx)
	}

	return core.Show{
		When: a.composerTranslateShown,
		Then: func(btnCx *core.Scope) core.Node {
			menu := a.adwDropdownMenu(
				core.Style{FlexShrink: core.NoShrink},
				core.AlignEnd,
				labelFunc,
				"composer-translate-button",
				core.Show{
					When: cs.translating.Get,
					Then: func(*core.Scope) core.Node {
						return nsui.Spinner{Size: uiPt(15), LineWidth: uiPt(1.75), Tint: func() core.Color { return a.roles().Text }}
					},
					Else: func(*core.Scope) core.Node {
						return core.Icon{
							SVG: lucide.Languages(),
							StyleFunc: func() core.Style {
								p := a.roles()
								c := p.TextFaint
								if menuOpen.Get() {
									c = p.Text
								} else if a.canTranslateComposerDraft(cs) {
									c = p.TextSecondary
								}
								return core.Style{FontSize: uiPt(16), Color: c}
							},
						}
					},
				},
				buildMenuItems(btnCx)...,
			)
			menu.Placement = core.PlaceTop
			menu.Open = menuOpen.Get
			menu.Tooltip = a.tooltipFunc(labelFunc)
			menu.OnOpenChange = func(next bool, reason base.Reason) {
				if reason == base.ReasonTriggerPress && next {
					a.triggerComposerTranslate(btnCx, cs, menuOpen)
					return
				}
				menuOpen.Set(next)
			}
			menu.StyleFunc = func() core.Style {
				p := a.roles()
				bg := core.Transparent
				if menuOpen.Get() || cs.translating.Get() {
					bg = p.Active
				}
				return core.Style{
					Width:          core.Pt(uiPt(composerButtonSize)),
					Height:         core.Pt(uiPt(composerButtonSize)),
					FlexShrink:     core.NoShrink,
					CornerRadius:   uiPt(999),
					Background:     bg,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Cursor:         core.CursorPointer,
					Hover:          &core.Style{Background: p.Hover},
				}
			}
			return a.adwContextMenu(
				core.Style{FlexShrink: core.NoShrink},
				nil,
				menu,
				buildMenuItems(btnCx)...,
			)
		},
	}
}
