// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func (s *settingsState) profilePage(cx *core.Scope) core.Node {
	presenceOptions := []adwToggleOption{
		s.presenceModeOption(func() string { return locales.SettingsPresenceAutomatic(cx) }, config.PresenceAutomatic),
		s.presenceModeOption(func() string { return locales.DetailsPresenceOnline(cx) }, config.PresenceOnline),
		s.presenceModeOption(func() string { return locales.SettingsPresenceAway(cx) }, config.PresenceAway),
		s.presenceModeOption(func() string { return locales.DetailsPresenceOffline(cx) }, config.PresenceOffline),
	}
	var acc state.AccountState
	s.app.store.WithRLock(func(st *state.Store) { acc = st.Account })
	uidStr := string(acc.UserID)
	devStr := string(acc.DeviceID)

	return core.View{
		Style: core.Style{Padding: core.Edges{Left: uiPt(20), Top: uiPt(4), Right: uiPt(20), Bottom: uiPt(20)}, Gap: uiPt(18)},
		Children: []core.Node{
			// Profile card: banner (click to change), clickable avatar, inline
			// editable name, @user : [server], connection and status.
			s.app.adwProfileCard(cx, profileCard{
				Banner:  func() id.ContentURIString { return s.accountSnapshot().BannerMXC },
				Seed:    uidStr,
				Rounded: true,
				Inset:   uiPt(4),
				OnBanner: func(bool) {
					if s.serverCaps().CanSetBanner {
						s.pickBanner()
					}
				},
				BannerTooltip: func() string {
					if s.serverCaps().CanSetBanner {
						return locales.SettingsChangeBanner(cx)
					}
					return ""
				},
				BannerBusy:   s.uploadingBanner.Get,
				AvatarRadius: uiPt(profileAvatarSize / 2),
				Avatar: core.View{
					Tooltip: core.Show{
						When: func() bool { return s.serverCaps().CanSetAvatar },
						Then: func(cx *core.Scope) core.Node {
							return s.app.tooltipFunc(func() string { return locales.SettingsChangeAvatar(cx) })
						},
					},
					OnPress: func(core.PressEvent) { s.pickAvatar() },
					StyleFunc: func() core.Style {
						st := core.Style{Position: core.Relative, FlexShrink: core.NoShrink}
						if s.serverCaps().CanSetAvatar {
							st.Hover = &core.Style{Opacity: core.Alpha(0.85)}
						}
						return st
					},
					Children: []core.Node{
						s.app.adwAvatar(
							cx,
							func() id.ContentURIString { return s.accountSnapshot().AvatarMXC },
							func() string { return state.AbbrFor(s.accountSnapshot().DisplayName) },
							func() int { return state.ColorIndexFor(string(s.accountSnapshot().UserID)) },
							uiPt(profileAvatarSize), uiPt(999), uiPt(28),
						),
						core.Show{
							When: s.uploadingAvatar.Get,
							Then: func(cx *core.Scope) core.Node {
								return core.View{
									Style: core.Style{
										Position:       core.Absolute,
										Top:            core.Pt(0),
										Left:           core.Pt(0),
										Width:          core.Pt(uiPt(profileAvatarSize)),
										Height:         core.Pt(uiPt(profileAvatarSize)),
										CornerRadius:   uiPt(profileAvatarSize / 2),
										Background:     core.RGBA(0x000000, 0.45),
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
									},
									Children: []core.Node{
										nsui.Spinner{Size: uiPt(18), LineWidth: uiPt(2), Tint: func() core.Color { return s.app.roles().Accent }},
									},
								}
							},
						},
					},
				},
				Meta: []core.Node{
					core.Show{
						When: s.editingName.Get,
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(6), MinWidth: core.Pt(0)},
								Children: []core.Node{
									core.Func(func(*core.Scope) core.Node {
										nameInputRef := new(core.Ref)
										return core.View{
											NoFocus: true,
											OnPress: func(core.PressEvent) { nameInputRef.Focus() },
											StyleFunc: func() core.Style {
												p := s.app.roles()
												return core.Style{
													FlexGrow:       1,
													FlexShrink:     core.Shrink(1),
													FlexBasis:      core.Pt(0),
													MinWidth:       core.Pt(0),
													Height:         core.Pt(uiPt(32)),
													Padding:        edgesXY(uiPt(10), 0),
													CornerRadius:   uiPt(7),
													Background:     p.Field,
													BorderWidth:    1,
													BorderColor:    p.Focus,
													JustifyContent: core.JustifyCenter,
												}
											},
											Children: []core.Node{
												s.app.adwTextInputMenu(cx, textInputMenuOptions{
													Ref: nameInputRef,
												}, core.Input{
													Ref:             nameInputRef,
													Value:           s.displayNameInput.Get,
													PlaceholderFunc: func() string { return locales.SettingsDisplayName(cx) },
													OnChange:        func(v string) { s.displayNameInput.Set(v) },
													OnSubmit:        func(string) { s.saveDisplayName() },
													StyleFunc: func() core.Style {
														return core.Style{FontSize: uiPt(14), FontWeight: core.FontWeightSemibold, Color: s.app.roles().Text}
													},
												}),
											},
										}
									}),
									core.Show{
										When: s.savingName.Get,
										Then: func(cx *core.Scope) core.Node {
											return adwRowTrailingIcon(nsui.Spinner{Size: uiPt(15), LineWidth: uiPt(2), Tint: func() core.Color { return s.app.roles().Accent }})
										},
										Else: func(cx *core.Scope) core.Node {
											return core.View{
												LabelFunc: func() string { return locales.SettingsSaveDisplayName(cx) },
												Tooltip:   s.app.tooltipFunc(func() string { return locales.SettingsSaveDisplayName(cx) }),
												OnPress:   func(core.PressEvent) { s.saveDisplayName() },
												StyleFunc: func() core.Style {
													p := s.app.roles()
													bg := p.Hover
													if s.hasNameChanges() {
														bg = p.Accent
													}
													return core.Style{
														Width:          core.Pt(uiPt(32)),
														Height:         core.Pt(uiPt(32)),
														CornerRadius:   uiPt(7),
														Background:     bg,
														FlexShrink:     core.NoShrink,
														AlignItems:     core.AlignCenter,
														JustifyContent: core.JustifyCenter,
													}
												},
												Children: []core.Node{
													core.Icon{
														SVG: lucide.Check(),
														StyleFunc: func() core.Style {
															p := s.app.roles()
															c := p.TextMuted
															if s.hasNameChanges() {
																c = p.OnAccent
															}
															return core.Style{FontSize: uiPt(15), Color: c}
														},
													},
												},
											}
										},
									},
									s.app.adwIconButtonFunc(cx, lucide.X, func() string { return locales.CommonCancel(cx) }, nil, s.cancelEditName),
								},
							}
						},
						Else: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(4), MinWidth: core.Pt(0)},
								Children: []core.Node{
									core.View{
										OnPress: func(core.PressEvent) { s.startEditName() },
										Style:   core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string {
													if n := s.accountSnapshot().DisplayName; n != "" {
														return n
													}
													return locales.CommonUser(cx)
												},
												MaxLines: 1,
												StyleFunc: func() core.Style {
													return core.Style{FontSize: uiPt(17), FontWeight: core.FontWeightBold, Color: s.app.roles().Text}
												},
											},
										},
									},
									core.Show{
										When: func() bool { return s.serverCaps().CanSetDisplayName },
										Then: func(cx *core.Scope) core.Node {
											return core.View{
												LabelFunc: func() string { return locales.SettingsEditDisplayName(cx) },
												Tooltip:   s.app.tooltipFunc(func() string { return locales.SettingsEditDisplayName(cx) }),
												OnPress:   func(core.PressEvent) { s.startEditName() },
												StyleFunc: func() core.Style {
													return core.Style{
														Width:          core.Pt(uiPt(26)),
														Height:         core.Pt(uiPt(26)),
														CornerRadius:   uiPt(6),
														FlexShrink:     core.NoShrink,
														AlignItems:     core.AlignCenter,
														JustifyContent: core.JustifyCenter,
														Hover:          &core.Style{Background: s.app.roles().Hover},
													}
												},
												Children: []core.Node{
													core.Icon{
														SVG: lucide.Pencil(),
														StyleFunc: func() core.Style {
															return core.Style{FontSize: uiPt(13.5), Color: s.app.roles().TextMuted}
														},
													},
												},
											}
										},
									},
								},
							}
						},
					},
					s.app.adwProfileAddressLine(s.app.adwMatrixIDHandle(uidStr), s.app.adwProfilePresence(s.app.userPresenceLabel(cx, acc.UserID), s.app.userPresenceDot(acc.UserID))),
					s.app.adwProfileStatusLine(s.ownStatus),
				},
			}),
			// Avatar, Time Zone & Identity rows
			core.Func(func(cx *core.Scope) core.Node {
				canSetAvatar := core.NewMemo(cx, func() bool { return s.serverCaps().CanSetAvatar })
				canSetBanner := core.NewMemo(cx, func() bool { return s.serverCaps().CanSetBanner })
				canSetBio := core.NewMemo(cx, func() bool { return s.serverCaps().CanSetBio })
				hasReadOnlyBio := core.NewMemo(cx, func() bool { return !canSetBio.Get() && strings.TrimSpace(s.ownBio()) != "" })
				canSetPronouns := core.NewMemo(cx, func() bool { return s.serverCaps().CanSetPronouns })
				hasReadOnlyPronouns := core.NewMemo(cx, func() bool { return !canSetPronouns.Get() && s.ownPronouns() != "" })
				canSetTZ := core.NewMemo(cx, func() bool { return s.serverCaps().CanSetTimeZone })
				hasReadOnlyTZ := core.NewMemo(cx, func() bool { return !canSetTZ.Get() && s.ownTimeZone() != "" })
				bioRow := func(cx *core.Scope) core.Node {
					bioHandle := newRichEditorHandle()
					return core.View{
						NoFocus: true,
						OnPress: func(core.PressEvent) { bioHandle.Focus() },
						StyleFunc: func() core.Style {
							return core.Style{
								Padding: core.Edges{Left: uiPt(14), Right: uiPt(10), Top: uiPt(8), Bottom: uiPt(8)},
								Gap:     uiPt(4),
								Hover:   &core.Style{Background: s.app.roles().Hover},
							}
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{
									Direction:      core.Row,
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifySpaceBetween,
									Gap:            uiPt(8),
								},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return locales.SettingsBio(cx) },
										MaxLines:    1,
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize:   uiPt(11.5),
												FontWeight: core.FontWeightMedium,
												Color:      s.app.roles().TextMuted,
												FlexShrink: core.NoShrink,
											}
										},
									},
									core.Show{
										When: func() bool { return s.bioErr.Get() != "" },
										Then: func(cx *core.Scope) core.Node {
											return core.View{
												Tooltip: s.app.tooltipFunc(s.bioErr.Get),
												Style:   core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
												Children: []core.Node{
													core.Text{
														TestID:      "settings-bio-error",
														ContentFunc: s.bioErr.Get,
														MaxLines:    1,
														StyleFunc: func() core.Style {
															return core.Style{
																FontSize:   uiPt(11.5),
																FontWeight: core.FontWeightMedium,
																Color:      s.app.roles().Danger,
															}
														},
													},
												},
											}
										},
									},
								},
							},
							core.View{
								Style: core.Style{
									Direction:  core.Row,
									AlignItems: core.AlignCenter,
									Gap:        uiPt(8),
								},
								Children: []core.Node{
									s.app.compactRichEditor(cx, compactRichEditorOptions{
										TestID:          "settings-bio-input",
										Handle:          bioHandle,
										Value:           s.bioInput.Get,
										PlaceholderFunc: func() string { return locales.SettingsBioPlaceholder(cx) },
										OnChange: func(v string) {
											s.bioDirty = true
											s.bioErr.Set("")
											s.bioInput.Set(v)
										},
									}),
									core.Show{
										When: s.savingBio.Get,
										Then: func(cx *core.Scope) core.Node {
											return adwRowTrailingIcon(nsui.Spinner{Size: uiPt(15), LineWidth: uiPt(2), Tint: func() core.Color { return s.app.roles().Accent }})
										},
										Else: func(cx *core.Scope) core.Node {
											return core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(2), FlexShrink: core.NoShrink},
												Children: []core.Node{
													core.Show{
														When: func() bool { return strings.TrimSpace(s.bioInput.Get()) != strings.TrimSpace(s.ownBio()) },
														Then: func(cx *core.Scope) core.Node {
															return s.app.adwIconButtonFunc(
																cx,
																lucide.Check,
																func() string { return locales.SettingsSaveBio(cx) },
																nil,
																func() { s.saveBio(s.bioInput.Get()) },
															)
														},
													},
													core.Show{
														When: func() bool { return strings.TrimSpace(s.ownBio()) != "" },
														Then: func(cx *core.Scope) core.Node {
															return s.app.adwIconButtonFunc(
																cx,
																lucide.X,
																func() string { return locales.SettingsClearBio(cx) },
																nil,
																func() { s.saveBio("") },
															)
														},
													},
												},
											}
										},
									},
								},
							},
						},
					}
				}
				pronounsRow := func(cx *core.Scope) core.Node {
					inputRef := new(core.Ref)
					return core.View{
						NoFocus: true,
						OnPress: func(core.PressEvent) { inputRef.Focus() },
						StyleFunc: func() core.Style {
							return core.Style{
								Padding: core.Edges{Left: uiPt(14), Right: uiPt(10), Top: uiPt(8), Bottom: uiPt(8)},
								Gap:     uiPt(4),
								Hover:   &core.Style{Background: s.app.roles().Hover},
							}
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{
									Direction:      core.Row,
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifySpaceBetween,
									Gap:            uiPt(8),
								},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return locales.SettingsPronouns(cx) },
										MaxLines:    1,
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize:   uiPt(11.5),
												FontWeight: core.FontWeightMedium,
												Color:      s.app.roles().TextMuted,
												FlexShrink: core.NoShrink,
											}
										},
									},
									core.Show{
										When: func() bool { return s.pronounsErr.Get() != "" },
										Then: func(cx *core.Scope) core.Node {
											return core.View{
												Tooltip: s.app.tooltipFunc(s.pronounsErr.Get),
												Style:   core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
												Children: []core.Node{
													core.Text{
														TestID:      "settings-pronouns-error",
														ContentFunc: s.pronounsErr.Get,
														MaxLines:    1,
														StyleFunc: func() core.Style {
															return core.Style{
																FontSize:   uiPt(11.5),
																FontWeight: core.FontWeightMedium,
																Color:      s.app.roles().Danger,
															}
														},
													},
												},
											}
										},
									},
								},
							},
							core.View{
								Style: core.Style{
									Direction:  core.Row,
									AlignItems: core.AlignCenter,
									Gap:        uiPt(8),
								},
								Children: []core.Node{
									s.app.adwTextInputMenu(cx, textInputMenuOptions{
										Ref: inputRef,
										Style: core.Style{
											FlexGrow:   1,
											FlexShrink: core.Shrink(1),
											FlexBasis:  core.Pt(0),
											MinWidth:   core.Pt(0),
										},
									}, core.Input{
										Ref:             inputRef,
										TestID:          "settings-pronouns-input",
										Value:           s.pronounsInput.Get,
										PlaceholderFunc: func() string { return locales.SettingsPronounsPlaceholder(cx) },
										OnChange: func(v string) {
											s.pronounsDirty = true
											s.pronounsErr.Set("")
											s.pronounsInput.Set(v)
										},
										OnSubmit: func(string) { s.savePronouns(s.pronounsInput.Get()) },
										StyleFunc: func() core.Style {
											return core.Style{
												Height:   core.Pt(uiPt(24)),
												FontSize: uiPt(14),
												Color:    s.app.roles().Text,
											}
										},
									}),
									core.Show{
										When: s.savingPronouns.Get,
										Then: func(cx *core.Scope) core.Node {
											return adwRowTrailingIcon(nsui.Spinner{Size: uiPt(15), LineWidth: uiPt(2), Tint: func() core.Color { return s.app.roles().Accent }})
										},
										Else: func(cx *core.Scope) core.Node {
											return core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(2), FlexShrink: core.NoShrink},
												Children: []core.Node{
													core.Show{
														When: func() bool { return strings.TrimSpace(s.pronounsInput.Get()) != "" },
														Then: func(cx *core.Scope) core.Node {
															return s.app.adwIconButtonFunc(cx, lucide.Check, func() string { return locales.SettingsSavePronouns(cx) }, nil, func() { s.savePronouns(s.pronounsInput.Get()) })
														},
													},
													core.Show{
														When: func() bool { return s.ownPronouns() != "" },
														Then: func(cx *core.Scope) core.Node {
															return s.app.adwIconButtonFunc(cx, lucide.X, func() string { return locales.SettingsClearPronouns(cx) }, nil, func() { s.savePronouns("") })
														},
													},
												},
											}
										},
									},
								},
							},
						},
					}
				}
				timeZoneRow := func(cx *core.Scope) core.Node {
					rowRef := new(core.Ref)
					inputRef := new(core.Ref)
					sysTZ := s.app.detectSystemTimeZone()
					placeholder := func() string {
						if sysTZ != "" {
							return sysTZ
						}
						return "Europe/London"
					}
					tzFocused := core.NewSignal(cx, false)
					tzDismissed := core.NewSignal(cx, false)
					tzComposing := core.NewSignal(cx, false)
					tzHighlight := core.NewSignal(cx, 0)
					tzOptions := core.NewMemoFunc(cx, func() []matrix.TimeZoneOption {
						if !tzFocused.Get() || tzDismissed.Get() {
							return nil
						}
						q := strings.TrimSpace(s.timeZoneInput.Get())
						if q == "" {
							return nil
						}
						opts := matrix.SearchTimeZones(q, s.app.now(), 8)
						if len(opts) == 1 && strings.EqualFold(opts[0].Name, q) {
							return nil
						}
						return opts
					}, nil)
					tzSuggestShown := func() bool { return len(tzOptions.Get()) > 0 }
					cx.Effect(func() {
						_ = tzOptions.Get()
						cx.Untrack(func() { tzHighlight.Set(0) })
					})
					stepTZHighlight := func(delta int) {
						opts := tzOptions.GetUntracked()
						if len(opts) == 0 {
							return
						}
						next := (tzHighlight.GetUntracked() + delta) % len(opts)
						if next < 0 {
							next += len(opts)
						}
						tzHighlight.Set(next)
					}
					acceptTZAt := func(idx int) {
						opts := tzOptions.GetUntracked()
						if idx < 0 || idx >= len(opts) {
							return
						}
						s.timeZoneDirty = true
						s.timeZoneErr.Set("")
						s.timeZoneInput.Set(opts[idx].Name)
						tzDismissed.Set(true)
						inputRef.Focus()
					}
					tzKeys := core.Show{
						When: func() bool { return tzSuggestShown() && !tzComposing.Get() },
						Then: func(keyCx *core.Scope) core.Node {
							keyCx.OnKeyWith("tab", core.KeyOptions{When: core.KeyAlways, Repeat: true}, func() { stepTZHighlight(1) })
							keyCx.OnKeyWith("shift+tab", core.KeyOptions{When: core.KeyAlways, Repeat: true}, func() { stepTZHighlight(-1) })
							keyCx.OnKeyWith("down", core.KeyOptions{When: core.KeyAlways, Repeat: true}, func() { stepTZHighlight(1) })
							keyCx.OnKeyWith("up", core.KeyOptions{When: core.KeyAlways, Repeat: true}, func() { stepTZHighlight(-1) })
							keyCx.OnKeyWith("enter", core.KeyOptions{When: core.KeyAlways}, func() { acceptTZAt(tzHighlight.GetUntracked()) })
							keyCx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, func() { tzDismissed.Set(true) })
							return nil
						},
					}
					tzPopup := core.Show{
						When: tzSuggestShown,
						Then: func(popCx *core.Scope) core.Node {
							return core.Overlay{
								Anchor:     rowRef,
								Placement:  core.PlaceBottom,
								Align:      core.AlignStart,
								Offset:     uiPt(4),
								Margin:     uiPt(8),
								HoldToRoom: true,
								OnCancel:   func() { tzDismissed.Set(true) },
								TestID:     "settings-timezone-suggest",
								Role:       core.RoleListbox,
								StyleFunc: func() core.Style {
									p := s.app.roles()
									return core.Style{
										Width:        core.Pt(uiPt(320)),
										MaxHeight:    core.Pt(uiPt(248)),
										Padding:      core.All(uiPt(5)),
										CornerRadius: uiPt(10),
										Background:   p.Popover,
										BorderWidth:  1,
										BorderColor:  p.Border,
										Overflow:     core.Hidden,
										Shadows:      []core.BoxShadow{{Offset: core.Point{Y: uiPt(6)}, Blur: uiPt(18), Color: p.Shadow}},
										Transition:   motionTransitionSuggest(),
									}
								},
								Children: []core.Node{
									core.Scroll{
										Style:    core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
										Behavior: core.ScrollBehavior{KeyboardShouldPersistTaps: core.KeyboardTapsHandled},
										Children: []core.Node{
											core.Each(
												tzOptions.Get,
												func(it matrix.TimeZoneOption) string { return it.Name },
												func(itemCx *core.Scope, itemFn func() matrix.TimeZoneOption, idxFn func() int) core.Node {
													var optRef core.Ref
													itemCx.Effect(func() {
														if tzHighlight.Get() == idxFn() {
															optRef.Reveal(core.RevealOptions{Vertical: core.ScrollAlignNearest})
														}
													})
													desktop := !core.Untracked(itemCx, func() bool { return touchInput(itemCx) })
													downed := false
													return core.View{
														Ref:       &optRef,
														LabelFunc: func() string { return itemFn().Name },
														Role:      core.RoleOption,
														NoFocus:   true,
														OnPressDown: func(core.PressEvent) {
															if desktop {
																downed = true
																acceptTZAt(idxFn())
															}
														},
														OnPress: func(core.PressEvent) {
															if !downed {
																acceptTZAt(idxFn())
															}
															downed = false
														},
														StyleFunc: func() core.Style {
															p := s.app.roles()
															bg := core.Transparent
															if tzHighlight.Get() == idxFn() {
																bg = p.Active
															}
															return core.Style{
																Direction:      core.Row,
																AlignItems:     core.AlignCenter,
																JustifyContent: core.JustifySpaceBetween,
																Gap:            uiPt(10),
																Padding:        edgesXY(uiPt(10), uiPt(6)),
																CornerRadius:   uiPt(7),
																Background:     bg,
																Cursor:         core.CursorPointer,
																Hover:          &core.Style{Background: p.Hover},
															}
														},
														Children: []core.Node{
															core.Text{
																ContentFunc: func() string { return itemFn().Name },
																MaxLines:    1,
																StyleFunc: func() core.Style {
																	return core.Style{
																		FontSize:   uiPt(13),
																		FontWeight: core.FontWeightMedium,
																		Color:      s.app.roles().Text,
																		FlexShrink: core.Shrink(1),
																	}
																},
															},
															core.Text{
																ContentFunc: func() string { return itemFn().Offset },
																MaxLines:    1,
																StyleFunc: func() core.Style {
																	return core.Style{
																		FontSize:   uiPt(12),
																		Color:      s.app.roles().TextMuted,
																		FlexShrink: core.NoShrink,
																	}
																},
															},
														},
													}
												},
											),
										},
									},
								},
							}
						},
					}
					return core.View{
						Ref:     rowRef,
						NoFocus: true,
						OnPress: func(core.PressEvent) { inputRef.Focus() },
						StyleFunc: func() core.Style {
							return core.Style{
								Padding: core.Edges{Left: uiPt(14), Right: uiPt(10), Top: uiPt(8), Bottom: uiPt(8)},
								Hover:   &core.Style{Background: s.app.roles().Hover},
							}
						},
						Children: []core.Node{
							tzKeys,
							tzPopup,
							core.View{
								Style: core.Style{
									Direction:  core.Row,
									AlignItems: core.AlignCenter,
									Gap:        uiPt(8),
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: uiPt(2)},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string { return locales.SettingsTimeZone(cx) },
												StyleFunc: func() core.Style {
													return core.Style{
														FontSize:   uiPt(11.5),
														FontWeight: core.FontWeightMedium,
														Color:      s.app.roles().TextMuted,
													}
												},
											},
											s.app.adwTextInputMenu(cx, textInputMenuOptions{
												Ref: inputRef,
											}, core.Input{
												Ref:             inputRef,
												TestID:          "settings-timezone-input",
												Value:           s.timeZoneInput.Get,
												PlaceholderFunc: placeholder,
												OnFocus: func() {
													tzFocused.Set(true)
													tzDismissed.Set(false)
												},
												OnBlur: func() {
													tzFocused.Set(false)
												},
												OnCompositionChange: func(c core.Composition) {
													tzComposing.Set(c.Composing)
												},
												OnChange: func(v string) {
													s.timeZoneDirty = true
													s.timeZoneErr.Set("")
													tzDismissed.Set(false)
													s.timeZoneInput.Set(v)
												},
												OnSubmit: func(string) { s.saveTimeZone(s.timeZoneInput.Get()) },
												StyleFunc: func() core.Style {
													return core.Style{
														Height:   core.Pt(uiPt(24)),
														FontSize: uiPt(14),
														Color:    s.app.roles().Text,
													}
												},
											}),
										},
									},
									core.View{
										TestID: "settings-timezone-status",
										Style: core.Style{
											Direction:      core.Row,
											JustifyContent: core.JustifyEnd,
											Width:          core.Pt(uiPt(timeZoneStatusWidth)),
											FlexShrink:     core.NoShrink,
										},
										Children: []core.Node{
											core.Show{
												When: func() bool { return s.timeZoneErr.Get() != "" },
												Then: func(cx *core.Scope) core.Node {
													return core.View{
														Tooltip: s.app.tooltipFunc(s.timeZoneErr.Get),
														Style:   core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
														Children: []core.Node{
															core.Text{
																TestID:      "settings-timezone-error",
																ContentFunc: s.timeZoneErr.Get,
																MaxLines:    1,
																StyleFunc: func() core.Style {
																	return core.Style{
																		FontSize:   uiPt(11.5),
																		FontWeight: core.FontWeightMedium,
																		Color:      s.app.roles().Danger,
																	}
																},
															},
														},
													}
												},
												Else: func(cx *core.Scope) core.Node {
													return core.Show{
														When: func() bool {
															_, ok := matrix.ParseTimeZone(strings.TrimSpace(s.timeZoneInput.Get()))
															return ok
														},
														Then: func(cx *core.Scope) core.Node {
															return core.Text{
																TestID: "settings-timezone-preview",
																ContentFunc: func() string {
																	loc, ok := matrix.ParseTimeZone(strings.TrimSpace(s.timeZoneInput.Get()))
																	if !ok {
																		return ""
																	}
																	nowInLoc := s.app.now().In(loc)
																	_, offsetSec := nowInLoc.Zone()
																	return locales.SettingsTimeZonePreview(
																		cx,
																		locales.TimeShort(cx, nowInLoc),
																		matrix.FormatUTCOffset(offsetSec),
																	)
																},
																MaxLines: 1,
																StyleFunc: func() core.Style {
																	return core.Style{
																		FontSize:   uiPt(11.5),
																		Color:      s.app.roles().TextMuted,
																		FlexShrink: core.Shrink(1),
																		MinWidth:   core.Pt(0),
																	}
																},
															}
														},
													}
												},
											},
										},
									},
									core.Show{
										When: s.savingTimeZone.Get,
										Then: func(cx *core.Scope) core.Node {
											return adwRowTrailingIcon(nsui.Spinner{Size: uiPt(15), LineWidth: uiPt(2), Tint: func() core.Color { return s.app.roles().Accent }})
										},
										Else: func(cx *core.Scope) core.Node {
											return core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(2), FlexShrink: core.NoShrink},
												Children: []core.Node{
													core.Show{
														When: func() bool {
															return sysTZ != "" && strings.TrimSpace(s.timeZoneInput.Get()) != sysTZ
														},
														Then: func(cx *core.Scope) core.Node {
															return s.app.adwIconButtonFunc(
																cx,
																lucide.LocateFixed,
																func() string { return locales.SettingsUseSystemTimeZoneNamed(cx, sysTZ) },
																nil,
																s.useSystemTimeZone,
															)
														},
													},
													core.Show{
														When: func() bool { return strings.TrimSpace(s.timeZoneInput.Get()) != s.ownTimeZone() },
														Then: func(cx *core.Scope) core.Node {
															return s.app.adwIconButtonFunc(
																cx,
																lucide.Check,
																func() string { return locales.SettingsSaveTimeZone(cx) },
																nil,
																func() { s.saveTimeZone(s.timeZoneInput.Get()) },
															)
														},
													},
													core.Show{
														When: func() bool { return s.ownTimeZone() != "" },
														Then: func(cx *core.Scope) core.Node {
															return s.app.adwIconButtonFunc(
																cx,
																lucide.X,
																func() string { return locales.SettingsClearTimeZone(cx) },
																nil,
																func() { s.saveTimeZone("") },
															)
														},
													},
												},
											}
										},
									},
								},
							},
						},
					}
				}
				return core.Dynamic(func(cx *core.Scope) core.Node {
					rows := make([]core.Node, 0, 5)
					if canSetAvatar.Get() {
						rows = append(rows, s.app.adwActionRowFunc(
							cx,
							func() string { return locales.SettingsAvatar(cx) },
							func() string { return locales.SettingsAvatarDesc(cx) },
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(4), FlexShrink: core.NoShrink},
								Children: []core.Node{
									core.Show{
										When: func() bool { return s.accountSnapshot().AvatarMXC != "" },
										Then: func(cx *core.Scope) core.Node {
											return s.app.adwIconButtonFunc(cx, lucide.Trash, func() string { return locales.SettingsRemoveAvatar(cx) }, nil, s.clearAvatar)
										},
									},
									core.Show{
										When: s.uploadingAvatar.Get,
										Then: func(cx *core.Scope) core.Node {
											return adwRowTrailingIcon(nsui.Spinner{Size: uiPt(15), LineWidth: uiPt(2), Tint: func() core.Color { return s.app.roles().Accent }})
										},
										Else: func(cx *core.Scope) core.Node {
											return s.app.adwIconButtonFunc(cx, lucide.Upload, func() string { return locales.SettingsChangeAvatar(cx) }, nil, s.pickAvatar)
										},
									},
								},
							},
							nil,
						))
					}
					if canSetBanner.Get() {
						rows = append(rows, s.app.adwActionRowFunc(
							cx,
							func() string { return locales.SettingsBanner(cx) },
							func() string { return locales.SettingsBannerDesc(cx) },
							s.app.bannerRowControls(cx, func() bool { return s.accountSnapshot().BannerMXC != "" }, s.uploadingBanner.Get, s.pickBanner, s.clearBanner),
							nil,
						))
					}
					if canSetBio.Get() {
						rows = append(rows, bioRow(cx))
					} else if hasReadOnlyBio.Get() {
						rows = append(rows, s.app.adwActionRowFunc(
							cx,
							func() string { return locales.SettingsBio(cx) },
							s.ownBio,
							nil,
							nil,
						))
					}
					if canSetPronouns.Get() {
						rows = append(rows, pronounsRow(cx))
					} else if hasReadOnlyPronouns.Get() {
						rows = append(rows, s.app.adwActionRowFunc(
							cx,
							func() string { return locales.SettingsPronouns(cx) },
							s.ownPronouns,
							nil,
							nil,
						))
					}
					if canSetTZ.Get() {
						rows = append(rows, timeZoneRow(cx))
					} else if hasReadOnlyTZ.Get() {
						rows = append(rows, s.app.adwActionRowFunc(
							cx,
							func() string { return locales.DetailsLocalTime(cx) },
							func() string {
								_, zoneText, ok := formatUserLocalTime(locales.For(cx), s.ownTimeZone(), s.app.now())
								if !ok {
									return ""
								}
								return zoneText
							},
							core.Text{
								ContentFunc: func() string {
									clockText, _, ok := formatUserLocalTime(locales.For(cx), s.ownTimeZone(), s.app.now())
									if !ok {
										return ""
									}
									return clockText
								},
								MaxLines: 1,
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(14), FontWeight: core.FontWeightSemibold, Color: s.app.roles().Text, FlexShrink: core.NoShrink}
								},
							},
							nil,
						))
					}
					rows = append(rows,
						s.app.adwMonoActionRowFunc(
							cx,
							func() string { return locales.SettingsMatrixID(cx) },
							func() string { return uidStr },
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(2), FlexShrink: core.NoShrink},
								Children: []core.Node{
									s.app.shareQRButton(cx, func() *shareQR { return s.app.ownShareQR() }),
									s.app.adwIconButtonFunc(cx, lucide.Copy, func() string { return locales.SidebarCopyMatrixID(cx) }, nil, func() {
										s.cx.SetClipboard(uidStr)
										s.app.showToast(locales.SidebarCopiedMatrixID(cx))
									}),
								},
							},
							nil,
						),
						s.app.adwMonoActionRowFunc(
							cx,
							func() string { return locales.SettingsCurrentDevice(cx) },
							func() string { return devStr },
							s.app.adwIconButtonFunc(cx, lucide.Copy, func() string { return locales.SettingsCopyDeviceID(cx) }, nil, func() {
								s.cx.SetClipboard(devStr)
								s.app.showToast(locales.SettingsCopiedDeviceID(cx))
							}),
							nil,
						),
					)
					return s.app.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsGroupAccount(cx) }, nil, rows...)
				})
			}),
			s.app.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsGroupPresence(cx) }, nil,
				s.app.adwEntryRowWithSuffixFunc(
					cx,
					func() string { return locales.SettingsStatusMessage(cx) },
					func() string { return locales.SettingsStatusPlaceholder(cx) },
					s.statusInput, false,
					func() { s.saveStatus(s.statusInput.Get()) },
					core.Show{
						When: s.savingStatus.Get,
						Then: func(cx *core.Scope) core.Node {
							return adwRowTrailingIcon(nsui.Spinner{Size: uiPt(15), LineWidth: uiPt(2), Tint: func() core.Color { return s.app.roles().Accent }})
						},
						Else: func(cx *core.Scope) core.Node {
							return core.Show{
								When: func() bool { return strings.TrimSpace(s.statusInput.Get()) != s.ownStatus() },
								Then: func(cx *core.Scope) core.Node {
									return s.app.adwIconButtonFunc(cx, lucide.Check, func() string { return locales.SettingsSetStatus(cx) }, nil, func() { s.saveStatus(s.statusInput.Get()) })
								},
								Else: func(cx *core.Scope) core.Node {
									return core.Show{
										When: func() bool { return s.ownStatus() != "" },
										Then: func(cx *core.Scope) core.Node {
											return s.app.adwIconButtonFunc(cx, lucide.X, func() string { return locales.SettingsClearStatus(cx) }, nil, func() { s.saveStatus("") })
										},
									}
								},
							}
						},
					},
				),
				core.View{
					Children: []core.Node{
						s.app.lockable(cx, "presence.mode", func() string { return locales.SettingsPresenceMode(cx) }, activeToggleLabel(presenceOptions), s.app.adwTitledToggleRow(cx, func() string { return locales.SettingsPresenceMode(cx) }, presenceOptions)),
						core.Show{
							When: func() bool { return s.app.presenceMode.Get() == config.PresenceAutomatic },
							Then: func(cx *core.Scope) core.Node {
								choiceLabel := func(minutes int) string {
									if minutes == 0 {
										return locales.SettingsAutoAwayNever(cx)
									}
									return locales.SettingsAutoAwayMinutes(cx, minutes)
								}
								items := make([]core.Node, 0, len(config.AutoAwayChoices))
								for _, minutes := range config.AutoAwayChoices {
									items = append(items, s.app.adwContextMenuRadioItemFunc(
										nil,
										func() string { return choiceLabel(minutes) },
										func() bool { return s.app.autoAwayMinutes.Get() == minutes },
										func() { s.app.setPresencePrefs(s.app.presenceMode.Get(), minutes) },
									))
								}
								trigger := core.View{
									StyleFunc: func() core.Style {
										p := s.app.roles()
										return core.Style{
											Direction:  core.Row,
											AlignItems: core.AlignCenter,
											Width:      core.Pct(100),
											MinHeight:  core.Pt(uiPt(48)),
											Padding:    edgesXY(uiPt(14), uiPt(10)),
											Gap:        uiPt(12),
											Hover:      &core.Style{Background: p.Hover},
											Active:     &core.Style{Background: p.Active},
										}
									},
									Children: []core.Node{
										core.Text{
											ContentFunc: func() string { return locales.SettingsAutoAway(cx) },
											StyleFunc: func() core.Style {
												return core.Style{
													FlexGrow:   1,
													FlexShrink: core.Shrink(1),
													FontSize:   uiPt(13.5),
													FontWeight: core.FontWeightMedium,
													Color:      s.app.roles().Text,
												}
											},
										},
										core.Text{
											ContentFunc: func() string { return choiceLabel(s.app.autoAwayMinutes.Get()) },
											MaxLines:    1,
											StyleFunc: func() core.Style {
												return core.Style{FontSize: uiPt(13.5), Color: s.app.roles().TextSecondary, FlexShrink: core.NoShrink}
											},
										},
										core.Icon{
											SVG: lucide.ChevronDown(),
											StyleFunc: func() core.Style {
												return core.Style{FontSize: uiPt(15), Color: s.app.roles().TextSecondary, FlexShrink: core.NoShrink}
											},
										},
									},
								}
								return core.Group{
									core.View{
										StyleFunc: func() core.Style {
											return core.Style{Height: core.Pt(1), Background: s.app.roles().Hairline}
										},
									},
									s.app.lockable(cx, "presence.auto_away_minutes", func() string { return locales.SettingsAutoAway(cx) },
										func() string { return choiceLabel(s.app.autoAwayMinutes.Get()) },
										s.app.adwDropdownMenu(
											core.Style{Width: core.Pct(100)},
											core.AlignEnd,
											func() string { return locales.SettingsAutoAway(cx) },
											"settings-auto-away-select",
											trigger,
											items...,
										),
									),
								}
							},
						},
					},
				},
			),
		},
	}
}
