// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic/internal/matrix/media"

	"crychic/internal/locales"
	"crychic/internal/matrix"
)

// emoteCandidateLabels names each candidate by its pack, adding the pack's
// room where two candidates come from packs with the same name.
func emoteCandidateLabels(cands []matrix.EmoteCandidate) []string {
	names := make(map[string]int, len(cands))
	for _, c := range cands {
		if c.Unicode == "" {
			names[c.PackName]++
		}
	}
	labels := make([]string, len(cands))
	for i, c := range cands {
		if c.Unicode != "" {
			continue
		}
		labels[i] = c.PackName
		if names[c.PackName] > 1 && c.RoomName != "" && c.RoomName != c.PackName {
			labels[i] += " · " + c.RoomName
		}
	}
	return labels
}

type emoteChoiceItem struct {
	cand  matrix.EmoteCandidate
	label string
}

// composerEmoteChoiceBar sits above the input while a send waits for the
// user to pick which image an ambiguous :shortcode: means.
func (a *App) composerEmoteChoiceBar(cx *core.Scope, cs *composerState) core.Node {
	return core.Show{
		When: func() bool { return cs.emoteChoice.Get() != nil },
		Then: func(cx *core.Scope) core.Node {
			items := core.NewMemoFunc(cx, func() []emoteChoiceItem {
				pending := cs.emoteChoice.Get()
				if pending == nil {
					return nil
				}
				labels := emoteCandidateLabels(pending.choice.Candidates)
				emojiLabel := locales.PickerTabEmoji(cx)
				out := make([]emoteChoiceItem, len(labels))
				for i, c := range pending.choice.Candidates {
					label := labels[i]
					if c.Unicode != "" {
						label = emojiLabel
					}
					out[i] = emoteChoiceItem{cand: c, label: label}
				}
				return out
			}, nil)
			return core.View{
				TestID: "composer-emote-choice",
				StyleFunc: func() core.Style {
					p := a.roles()
					return core.Style{
						Direction:   core.Column,
						Gap:         uiPt(6),
						Padding:     edgesXY(uiPt(12), uiPt(7)),
						Background:  p.Sidebar,
						Borders:     core.Edges{Bottom: 1},
						BorderColor: p.Hairline,
					}
				},
				Children: []core.Node{
					core.View{
						StyleFunc: func() core.Style {
							return core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(8)}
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
									if pending := cs.emoteChoice.Get(); pending != nil {
										return locales.ChatEmoteChoiceTitle(cx, pending.choice.Token)
									}
									return ""
								},
								StyleFunc: func() core.Style {
									return core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontSize: uiPt(12.5), Color: a.roles().Text}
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
									core.View{
										LabelFunc: func() string { return locales.ChatEmoteChoiceSendPlain(cx) },
										Role:      core.RoleButton,
										TestID:    "composer-emote-choice-plain",
										OnPress:   func(core.PressEvent) { a.sendEmoteChoiceAsPlainText(cx, cs) },
										StyleFunc: func() core.Style {
											return core.Style{
												Height:         core.Pt(uiPt(24)),
												Padding:        edgesXY(uiPt(8), 0),
												CornerRadius:   uiPt(6),
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
												Cursor:         core.CursorPointer,
												Hover:          &core.Style{Background: a.roles().Hover},
											}
										},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string { return locales.ChatEmoteChoiceSendPlain(cx) },
												StyleFunc: func() core.Style {
													return core.Style{
														FontSize:   uiPt(12),
														FontWeight: core.FontWeightMedium,
														Color:      a.roles().TextSecondary,
													}
												},
											},
										},
									},
									core.View{
										LabelFunc: func() string { return locales.ChatDismissWarning(cx) },
										Tooltip:   a.tooltipFunc(func() string { return locales.ChatDismissWarning(cx) }),
										Role:      core.RoleButton,
										TestID:    "composer-emote-choice-dismiss",
										OnPress:   func(core.PressEvent) { cs.emoteChoice.Set(nil) },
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
							},
						},
					},
					core.View{
						StyleFunc: func() core.Style {
							return core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: uiPt(4)}
						},
						Children: []core.Node{
							core.Each(items.Get, func(it emoteChoiceItem) string {
								if it.cand.Unicode != "" {
									return "unicode:" + it.cand.Unicode
								}
								return it.cand.Token
							}, func(cx *core.Scope, itemAt func() emoteChoiceItem, _ func() int) core.Node {
								return a.emoteChoiceButton(cx, cs, itemAt)
							}),
						},
					},
				},
			}
		},
	}
}

func (a *App) emoteChoiceButton(cx *core.Scope, cs *composerState, itemAt func() emoteChoiceItem) core.Node {
	image := a.trackMedia(cx, func() media.Ref {
		c := itemAt().cand
		if c.Unicode != "" {
			return media.Ref{}
		}
		em := c.Emoji
		return media.Ref{MXC: em.URL, MIME: em.MIME, Use: media.Emoji, Size: customEmojiThumbMaxEdge}
	}, nil)
	tooltip := func() string {
		c := itemAt().cand
		if c.Unicode != "" {
			if em, ok := base.EmojiByString(c.Unicode, cx.Env().Locale()); ok && em.Name != "" {
				return em.Name
			}
			return c.Unicode
		}
		return ":" + c.Token + ":"
	}
	return core.View{
		LabelFunc: func() string { return itemAt().label },
		Tooltip:   a.tooltipFunc(tooltip),
		Role:      core.RoleButton,
		TestID:    "composer-emote-choice-option",
		OnPress:   func(core.PressEvent) { a.chooseEmote(cx, cs, itemAt().cand) },
		StyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          uiPt(6),
				Padding:      edgesXY(uiPt(8), uiPt(4)),
				CornerRadius: uiPt(7),
				MinWidth:     core.Pt(0),
				Cursor:       core.CursorPointer,
				Hover:        &core.Style{Background: p.Hover},
			}
		},
		Children: []core.Node{
			core.Show{
				When: func() bool { return itemAt().cand.Unicode != "" },
				Then: func(*core.Scope) core.Node {
					return core.View{
						Style: core.Style{
							Width:          core.Pt(uiPt(24)),
							Height:         core.Pt(uiPt(24)),
							FlexShrink:     core.NoShrink,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
						},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return itemAt().cand.Unicode },
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(18), LineHeight: uiPt(22)}
								},
							},
						},
					}
				},
				Else: func(*core.Scope) core.Node {
					return image.View(mediaViewSpec{
						Fit:    core.Contain,
						Style:  core.Style{Width: core.Pt(uiPt(24)), Height: core.Pt(uiPt(24)), FlexShrink: core.NoShrink},
						Failed: a.mediaFailedIcon(uiPt(14)),
						Placeholder: func(*core.Scope) core.Node {
							return core.Icon{
								SVG: lucide.Image(),
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(14), Color: a.roles().TextMuted}
								},
							}
						},
					})
				},
			},
			core.Text{
				ContentFunc: func() string { return itemAt().label },
				MaxLines:    1,
				StyleFunc: func() core.Style {
					return core.Style{FontSize: uiPt(12.5), Color: a.roles().Text, MinWidth: core.Pt(0), FlexShrink: core.Shrink(1)}
				},
			},
		},
	}
}
