// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/locales"
)

const (
	subpageFontInterface = "font-interface"
	subpageFontChat      = "font-chat"
	subpageFontMonospace = "font-monospace"
)

type fontLoadStatus uint8

const (
	fontLoadIdle fontLoadStatus = iota
	fontLoadLoading
	fontLoadReady
)

type fontPickerState struct {
	status     *core.Signal[fontLoadStatus]
	fonts      *core.Signal[[]core.SystemFontFamily]
	query      *core.Signal[string]
	monoAll    *core.Signal[bool]
	lastTarget string
	gen        uint64
}

func newFontPickerState(cx *core.Scope) *fontPickerState {
	return &fontPickerState{
		status:  core.NewSignal(cx, fontLoadIdle),
		fonts:   core.NewSignalFunc(cx, []core.SystemFontFamily(nil), nil),
		query:   core.NewSignal(cx, ""),
		monoAll: core.NewSignal(cx, false),
	}
}

func (s *settingsState) activeFontTarget() string {
	switch sub := s.currentSubpage(); sub {
	case subpageFontInterface, subpageFontChat, subpageFontMonospace:
		return sub
	default:
		return ""
	}
}

func (s *settingsState) showFontPicker() bool {
	return s.activeSection() == "interface" && s.activeFontTarget() != ""
}

func (s *settingsState) fontTargetValue(target string) string {
	switch target {
	case subpageFontInterface:
		return s.app.uiFontFamilyName()
	case subpageFontChat:
		return s.app.chatFontFamilyName()
	case subpageFontMonospace:
		return s.app.monoFontFamilyName()
	default:
		return ""
	}
}

func (s *settingsState) setFontTargetValue(target, name string) {
	switch target {
	case subpageFontInterface:
		s.app.setUIFontFamily(name)
	case subpageFontChat:
		s.app.setChatFontFamily(name)
	case subpageFontMonospace:
		s.app.setMonoFontFamily(name)
	}
}

func (s *settingsState) fontTargetEffectiveStack(target string) string {
	switch target {
	case subpageFontInterface:
		return s.app.effectiveUIFontFamily()
	case subpageFontChat:
		return s.app.effectiveChatFontFamily()
	case subpageFontMonospace:
		return s.app.effectiveMonoFontFamily()
	default:
		return ""
	}
}

func (s *settingsState) fontTargetDefaultLabel(cx *core.Scope, target string) string {
	if target == subpageFontChat {
		return locales.SettingsFontMatchInterface(cx)
	}
	return locales.SettingsFontSystemDefault(cx)
}

func (s *settingsState) fontTargetSummary(cx *core.Scope, target string) string {
	if v := s.fontTargetValue(target); v != "" {
		return v
	}
	return s.fontTargetDefaultLabel(cx, target)
}

func (s *settingsState) resetSystemFonts() {
	if s.fonts == nil {
		return
	}
	s.fonts.gen++
	s.fonts.lastTarget = ""
	s.fonts.status.Set(fontLoadIdle)
	s.fonts.fonts.Set(nil)
	s.fonts.query.Set("")
	s.fonts.monoAll.Set(false)
}

func (s *settingsState) ensureSystemFonts() {
	if s.fonts == nil || s.fonts.status.GetUntracked() != fontLoadIdle {
		return
	}
	s.fonts.gen++
	gen := s.fonts.gen
	s.fonts.status.Set(fontLoadLoading)
	loader := s.app.loadSystemFonts
	go func() {
		list := loader()
		s.cx.Post(func() {
			if s.fonts.gen != gen {
				return
			}
			s.fonts.fonts.Set(list)
			s.fonts.status.Set(fontLoadReady)
		})
	}()
}

// fontSettingKeys are the settings each font row changes.
var fontSettingKeys = map[string]string{
	subpageFontInterface: "fonts.interface",
	subpageFontChat:      "fonts.chat",
	subpageFontMonospace: "fonts.monospace",
}

// systemFontsListed reports whether the platform lists its fonts to pick
// from. NSGo has no font lister on Android.
func systemFontsListed(cx *core.Scope) bool { return cx.Env().OS() != core.OSAndroid }

func (s *settingsState) fontsSection(cx *core.Scope) core.Node {
	if !systemFontsListed(cx) {
		return nil
	}
	a := s.app
	chevron := func() core.Node {
		return adwRowTrailingIcon(core.Icon{
			SVG: lucide.ChevronRight(),
			StyleFunc: func() core.Style {
				return core.Style{FontSize: uiPt(15), Color: a.roles().TextSecondary}
			},
		})
	}
	row := func(testID, target string, title func(*core.Scope) string) core.Node {
		return a.lockable(cx, fontSettingKeys[target], func() string { return title(cx) }, func() string { return s.fontTargetSummary(cx, target) }, withTestID(
			a.adwActionRowFunc(
				cx,
				func() string { return title(cx) },
				func() string { return s.fontTargetSummary(cx, target) },
				chevron(),
				func() { s.pushSubpage(target) },
			),
			testID,
		))
	}
	return a.adwPreferencesGroupFunc(
		cx,
		func() string { return locales.SettingsFonts(cx) },
		nil,
		row("settings-font-interface-row", subpageFontInterface, locales.SettingsFontInterface),
		row("settings-font-chat-row", subpageFontChat, locales.SettingsFontChat),
		row("settings-font-monospace-row", subpageFontMonospace, locales.SettingsFontMonospace),
	)
}

type fontPickerRow struct {
	family    string
	label     string
	subtitle  string
	isDefault bool
}

func (s *settingsState) filteredFontRows(cx *core.Scope) []fontPickerRow {
	target := s.activeFontTarget()
	if target == "" {
		return nil
	}
	cur := s.fontTargetValue(target)
	q := strings.ToLower(strings.TrimSpace(s.fonts.query.Get()))
	all := s.fonts.fonts.Get()
	monoOnly := target == subpageFontMonospace && !s.fonts.monoAll.Get()

	defaultLabel := s.fontTargetDefaultLabel(cx, target)
	var defaultSub string
	if target == subpageFontChat {
		defaultSub = s.app.uiFontFamilyName()
	}

	var rows []fontPickerRow
	if q == "" ||
		strings.Contains(strings.ToLower(defaultLabel), q) ||
		(defaultSub != "" && strings.Contains(strings.ToLower(defaultSub), q)) {
		rows = append(rows, fontPickerRow{
			label:     defaultLabel,
			subtitle:  defaultSub,
			isDefault: true,
		})
	}

	var prefixMatches, otherMatches []fontPickerRow
	curSeen := cur == ""
	for _, f := range all {
		isCur := cur != "" && strings.EqualFold(f.Name, cur)
		if isCur {
			curSeen = true
		}
		if monoOnly && !f.Monospace && !isCur {
			continue
		}
		if q == "" {
			otherMatches = append(otherMatches, fontPickerRow{family: f.Name, label: f.Name})
			continue
		}
		lower := strings.ToLower(f.Name)
		if !strings.Contains(lower, q) {
			continue
		}
		row := fontPickerRow{family: f.Name, label: f.Name}
		if strings.HasPrefix(lower, q) {
			prefixMatches = append(prefixMatches, row)
		} else {
			otherMatches = append(otherMatches, row)
		}
	}

	// Keep a persisted font visible if it is no longer installed on the system.
	if !curSeen && (q == "" || strings.Contains(strings.ToLower(cur), q)) {
		rows = append(rows, fontPickerRow{family: cur, label: cur})
	}
	rows = append(rows, prefixMatches...)
	rows = append(rows, otherMatches...)
	return rows
}

func (s *settingsState) fontPickerPage(cx *core.Scope) core.Node {
	a := s.app
	st := s.fonts
	rows := core.NewMemoFunc(cx, func() []fontPickerRow { return s.filteredFontRows(cx) }, slices.Equal)
	rowAt := func(i int) fontPickerRow {
		list := rows.Get()
		if i < 0 || i >= len(list) {
			return fontPickerRow{}
		}
		return list[i]
	}

	previewTitle := func() string {
		target := s.activeFontTarget()
		return s.fontTargetSummary(cx, target)
	}
	previewSample := func() string {
		switch s.activeFontTarget() {
		case subpageFontChat:
			return locales.SettingsFontPreviewChat(cx)
		case subpageFontMonospace:
			return `0O 1lI {} [] () => != "hello"`
		default:
			return locales.SettingsFontPreviewInterface(cx)
		}
	}

	previewCard := core.View{
		TestID: "settings-font-preview",
		StyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				Background:   p.Card,
				CornerRadius: uiPt(12),
				BorderWidth:  1,
				BorderColor:  p.Border,
				Padding:      edgesXY(uiPt(14), uiPt(12)),
				Gap:          uiPt(4),
				FlexShrink:   core.NoShrink,
			}
		},
		Children: []core.Node{
			core.Text{
				TestID:      "settings-font-preview-title",
				ContentFunc: previewTitle,
				MaxLines:    1,
				StyleFunc: func() core.Style {
					return core.Style{
						FontFamily: s.fontTargetEffectiveStack(s.activeFontTarget()),
						FontSize:   uiPt(13.5),
						LineHeight: uiPt(19),
						FontWeight: core.FontWeightSemibold,
						Color:      a.roles().Text,
					}
				},
			},
			core.View{
				Style: core.Style{MinHeight: core.Pt(uiPt(40)), JustifyContent: core.JustifyCenter},
				Children: []core.Node{
					core.Text{
						TestID:      "settings-font-preview-sample",
						ContentFunc: previewSample,
						MaxLines:    2,
						StyleFunc: func() core.Style {
							return core.Style{
								FontFamily: s.fontTargetEffectiveStack(s.activeFontTarget()),
								FontSize:   uiPt(14),
								LineHeight: uiPt(20),
								Color:      a.roles().TextSecondary,
							}
						},
					},
				},
			},
		},
	}

	searchBar := core.View{
		Style: core.Style{
			Direction:  core.Row,
			Wrap:       core.Wrap,
			AlignItems: core.AlignCenter,
			Gap:        uiPt(8),
			FlexShrink: core.NoShrink,
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(uiPt(160))},
				Children: []core.Node{
					withTestID(
						a.adwSearchField(
							cx,
							st.query,
							func() string { return locales.SettingsFontSearch(cx) },
							func() string { return locales.SettingsFontSearch(cx) },
							false,
							nil,
							func(q string) { st.query.Set(q) },
							core.Edges{},
						),
						"settings-font-search",
					),
				},
			},
			core.Show{
				When: func() bool { return s.activeFontTarget() == subpageFontMonospace },
				Then: func(cx *core.Scope) core.Node {
					return withTestID(
						a.adwInlineToggleGroup(
							cx,
							func() string { return locales.SettingsFontMonospace(cx) },
							adwToggleOption{
								LabelFunc: func() string { return locales.SettingsFontFilterMonospace(cx) },
								Active:    func() bool { return !st.monoAll.Get() },
								OnPress:   func() { st.monoAll.Set(false) },
							},
							adwToggleOption{
								LabelFunc: func() string { return locales.SettingsFontFilterAll(cx) },
								Active:    st.monoAll.Get,
								OnPress:   func() { st.monoAll.Set(true) },
							},
						),
						"settings-font-mono-filter",
					)
				},
			},
		},
	}

	list := core.List{
		TestID:        "settings-font-list",
		Style:         core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinHeight: core.Pt(0)},
		EstimatedSize: uiPt(43),
		Count:         func() int { return len(rows.Get()) },
		Key: func(i int) any {
			if list := rows.GetUntracked(); i < len(list) {
				if list[i].isDefault {
					return "__default__"
				}
				return list[i].family
			}
			return i
		},
		Row: func(cx *core.Scope, row core.ListRow) core.Node {
			item := func() fontPickerRow { return rowAt(row.Index()) }
			isSelected := func() bool {
				it := item()
				cur := s.fontTargetValue(s.activeFontTarget())
				if it.isDefault {
					return cur == ""
				}
				return strings.EqualFold(cur, it.family)
			}
			return core.View{
				Role:      core.RoleRadio,
				LabelFunc: func() string { return item().label },
				OnPress: func(core.PressEvent) {
					s.setFontTargetValue(s.activeFontTarget(), item().family)
				},
				Children: []core.Node{
					core.View{
						StyleFunc: func() core.Style {
							style := core.Style{Height: core.Pt(1), Background: a.roles().Hairline}
							if row.Index() == 0 {
								style.Display = core.DisplayNone
							}
							return style
						},
					},
					core.View{
						StyleFunc: func() core.Style {
							p := a.roles()
							return core.Style{
								Direction:      core.Row,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifySpaceBetween,
								MinHeight:      core.Pt(uiPt(42)),
								Padding:        edgesXY(uiPt(14), uiPt(8)),
								Gap:            uiPt(12),
								Cursor:         core.CursorPointer,
								Hover:          &core.Style{Background: p.Hover},
								Active:         &core.Style{Background: p.Active},
							}
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 1},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return item().label },
										MaxLines:    1,
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize:   uiPt(14),
												FontWeight: core.FontWeightMedium,
												Color:      a.roles().Text,
											}
										},
									},
									core.Text{
										ContentFunc: func() string { return item().subtitle },
										MaxLines:    1,
										StyleFunc: func() core.Style {
											st := core.Style{
												FontSize: uiPt(12),
												Color:    a.roles().TextMuted,
											}
											if item().subtitle == "" {
												st.Display = core.DisplayNone
											}
											return st
										},
									},
								},
							},
							core.View{
								Style: core.Style{
									Width:          core.Pt(uiPt(20)),
									Height:         core.Pt(uiPt(20)),
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
									FlexShrink:     core.NoShrink,
								},
								Children: []core.Node{
									core.Icon{
										SVG: lucide.Check(),
										StyleFunc: func() core.Style {
											st := core.Style{FontSize: uiPt(15), Color: a.roles().Accent}
											if !isSelected() {
												st.Display = core.DisplayNone
											}
											return st
										},
									},
								},
							},
						},
					},
				},
			}
		},
	}

	listBody := core.View{
		StyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				FlexGrow:     1,
				FlexShrink:   core.Shrink(1),
				MinHeight:    core.Pt(0),
				Background:   p.Card,
				CornerRadius: uiPt(12),
				BorderWidth:  1,
				BorderColor:  p.Border,
				Overflow:     core.Hidden,
			}
		},
		Children: []core.Node{
			core.Show{
				When: func() bool { return st.status.Get() != fontLoadReady },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
						Children: []core.Node{
							nsui.Spinner{
								Size:      uiPt(20),
								LineWidth: uiPt(2),
								Tint:      func() core.Color { return a.roles().TextSubtle },
							},
						},
					}
				},
				Else: func(cx *core.Scope) core.Node {
					return core.Show{
						When: func() bool { return len(rows.Get()) > 0 },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinHeight: core.Pt(0)},
								Children: []core.Node{
									list,
									core.Show{
										When: func() bool { return len(st.fonts.Get()) == 0 && strings.TrimSpace(st.query.Get()) == "" },
										Then: func(cx *core.Scope) core.Node {
											return core.View{
												Style: core.Style{Padding: edgesXY(uiPt(14), uiPt(16)), AlignItems: core.AlignCenter},
												Children: []core.Node{
													core.Text{
														ContentFunc: func() string { return locales.SettingsFontEmpty(cx) },
														StyleFunc: func() core.Style {
															return core.Style{FontSize: uiPt(13), Color: a.roles().TextMuted}
														},
													},
												},
											}
										},
									},
								},
							}
						},
						Else: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
								Children: []core.Node{
									a.adwStatusPageFunc(cx, lucide.Search, func() string { return locales.SettingsFontNoMatches(cx) }, nil),
								},
							}
						},
					}
				},
			},
		},
	}

	return core.View{
		TestID: "settings-font-picker-page",
		Style: core.Style{
			FlexGrow:  1,
			MinHeight: core.Pt(0),
			Padding:   core.Edges{Left: uiPt(20), Top: uiPt(4), Right: uiPt(20), Bottom: uiPt(20)},
			Gap:       uiPt(12),
		},
		Children: []core.Node{
			previewCard,
			searchBar,
			listBody,
		},
	}
}
