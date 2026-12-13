// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
)

type roomTranslationPopover struct {
	a    *App
	cx   *core.Scope
	open *core.Signal[bool]
}

func (a *App) newRoomTranslationPopover(cx *core.Scope) *roomTranslationPopover {
	p := &roomTranslationPopover{
		a:    a,
		cx:   cx,
		open: core.NewSignal(cx, false),
	}
	cx.Effect(func() {
		_ = a.selectedRoom.Get()
		cx.Untrack(func() { p.open.Set(false) })
	})
	return p
}

func (p *roomTranslationPopover) SetOpen(v bool) {
	p.open.Set(v)
}

func (p *roomTranslationPopover) popupStyle() core.Style {
	pal := p.a.palette()
	return core.Style{
		Width:        core.Pt(300),
		MaxWidth:     core.Pct(92),
		Padding:      core.All(12),
		Gap:          10,
		CornerRadius: 12,
		Background:   pal.PopoverBG,
		BorderWidth:  1,
		BorderColor:  pal.CardBorder,
		Shadows:      []core.BoxShadow{{Offset: core.Point{Y: 6}, Blur: 18, Color: pal.ShadowColor}},
		Transition: core.Transition{
			Duration:   140 * time.Millisecond,
			Easing:     snappyCurve,
			Properties: core.TransitionOpacity | core.TransitionTransform,
		},
	}
}

func (p *roomTranslationPopover) content() core.Node {
	a := p.a
	return core.Show{
		When: p.open.Get,
		Then: func(popCx *core.Scope) core.Node {
			roomID := func() id.RoomID { return a.selectedRoom.Get() }
			roomPrefs := func() (id.RoomID, string, string, bool) {
				rid := roomID()
				cfg := a.roomTranslationPrefs(rid)
				return rid, cfg.SourceLanguage, cfg.TargetLanguage, cfg.AutoTranslate
			}
			return core.Show{
				When: func() bool { return a.translationPrefs.Get().Enabled },
				Then: func(bodyCx *core.Scope) core.Node {
					sourceItems := a.translationLanguageMenuItems(
						func() string { _, src, _, _ := roomPrefs(); return src },
						func() string { return locales.TranslationAutoDetect(bodyCx) },
						func(code string) {
							rid := roomID()
							cfg := a.roomTranslationPrefs(rid)
							cfg.SourceLanguage = code
							a.saveRoomTranslationPrefs(rid, cfg)
						},
					)
					targetItems := a.translationLanguageMenuItems(
						func() string { _, _, dst, _ := roomPrefs(); return dst },
						func() string { return locales.TranslationFollowDefault(bodyCx) },
						func(code string) {
							rid := roomID()
							cfg := a.roomTranslationPrefs(rid)
							cfg.TargetLanguage = code
							a.saveRoomTranslationPrefs(rid, cfg)
						},
					)
					active := func() bool { return a.isRoomTranslationActive(roomID()) }
					return core.View{
						Style: core.Style{Gap: 10},
						Children: []core.Node{
							a.adwBoxedList(bodyCx,
								a.adwComboRowFunc(bodyCx,
									func() string { return locales.TranslationSource(bodyCx) },
									func() string {
										if _, src, _, _ := roomPrefs(); src != "" {
											return translationLanguageLabel(src)
										}
										return locales.TranslationAutoDetect(bodyCx)
									},
									nil,
									"room-translation-source",
									sourceItems...,
								),
								a.adwComboRowFunc(bodyCx,
									func() string { return locales.TranslationTarget(bodyCx) },
									func() string {
										if _, _, dst, _ := roomPrefs(); dst != "" {
											return translationLanguageLabel(dst)
										}
										return locales.TranslationFollowDefault(bodyCx)
									},
									nil,
									"room-translation-target",
									targetItems...,
								),
								a.adwSwitchRowFunc(bodyCx,
									func() string { return locales.TranslationAutoRoom(bodyCx) },
									nil,
									func() bool { _, _, _, auto := roomPrefs(); return auto },
									nil,
									func(on bool) { a.setRoomAutoTranslate(roomID(), on) },
								),
							),
							withTestID(
								a.adwCompactButtonKindFunc(
									bodyCx,
									func() string {
										if active() {
											return locales.TranslationRoomStop(bodyCx)
										}
										return locales.TranslationRoomStart(bodyCx)
									},
									func() adwButtonKind {
										if active() {
											return adwButtonRegular
										}
										return adwButtonSuggested
									},
									nil,
									func() {
										rid := roomID()
										if active() {
											a.stopRoomTranslation(rid)
										} else {
											a.startRoomTranslation(rid)
										}
										p.SetOpen(false)
									},
								),
								"room-translation-toggle",
							),
						},
					}
				},
				Else: func(offCx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Gap: 10},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return locales.TranslationDisabledHint(offCx) },
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 13, LineHeight: 19, Color: a.palette().Subtext0}
								},
							},
							withTestID(
								a.adwCompactButton(offCx, func() string { return locales.TranslationOpenSettings(offCx) }, adwButtonSuggested, func() {
									p.SetOpen(false)
									a.openSettingsTab("translation")
								}),
								"room-translation-open-settings",
							),
						},
					}
				},
			}
		},
	}
}

func (a *App) roomTranslationButton(cx *core.Scope, p *roomTranslationPopover) core.Node {
	active := func() bool {
		return p.open.Get() || a.isRoomTranslationActive(a.selectedRoom.Get())
	}
	pop := a.roomTranslationPopoverNode(cx, p)
	pop.Tooltip = a.tooltipFunc(pop.LabelFunc)
	pop.StyleFunc = func() core.Style {
		pal := a.palette()
		bg := core.Transparent
		if active() {
			bg = pal.ActiveBG
		}
		return core.Style{
			Width:          core.Pt(headerButtonSize),
			Height:         core.Pt(headerButtonSize),
			CornerRadius:   7,
			Background:     bg,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Cursor:         core.CursorPointer,
			Hover:          &core.Style{Background: pal.HoverBG},
		}
	}
	pop.Trigger = core.Icon{
		SVG: lucide.Languages(),
		StyleFunc: func() core.Style {
			pal := a.palette()
			c := pal.Subtext1
			if active() {
				c = pal.Text
			}
			return core.Style{FontSize: 16, Color: c}
		},
	}
	return pop
}

func (a *App) roomTranslationAnchor(cx *core.Scope, p *roomTranslationPopover) core.Node {
	pop := a.roomTranslationPopoverNode(cx, p)
	pop.Disabled = func() bool { return true }
	pop.Trigger = core.Group{}
	pop.Style = core.Style{
		Position:      core.Absolute,
		Left:          core.Pt(0),
		Top:           core.Pt(0),
		Right:         core.Pt(0),
		Bottom:        core.Pt(0),
		PointerEvents: core.PointerEventsNone,
	}
	return pop
}

func (a *App) roomTranslationPopoverNode(cx *core.Scope, p *roomTranslationPopover) base.Popover {
	return base.Popover{
		Open:           p.open.Get,
		OnOpenChange:   func(v bool, _ base.Reason) { p.SetOpen(v) },
		Placement:      core.PlaceBottom,
		Align:          core.AlignEnd,
		Offset:         4,
		Margin:         8,
		LabelFunc:      func() string { return locales.TranslationRoomAction(cx) },
		TestID:         "chat-room-translate",
		StartingStyle:  jumpDateStartingStyle,
		EndingStyle:    jumpDateEndingStyle,
		PopupStyleFunc: p.popupStyle,
		Children:       []core.Node{p.content()},
	}
}
