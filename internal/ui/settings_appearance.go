// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/config"
	"crychic/internal/locales"
)

func (s *settingsState) interfacePage(cx *core.Scope) core.Node {
	styleOptions := []adwToggleOption{
		{
			LabelFunc: func() string { return locales.AppearanceSystem(cx) },
			Active:    func() bool { return s.app.appearance.Get() == config.AppearanceSystem },
			OnPress:   func() { s.app.setAppearance(config.AppearanceSystem) },
		},
		{
			LabelFunc: func() string { return locales.AppearanceLight(cx) },
			Active:    func() bool { return s.app.appearance.Get() == config.AppearanceLight },
			OnPress:   func() { s.app.setAppearance(config.AppearanceLight) },
		},
		{
			LabelFunc: func() string { return locales.AppearanceDark(cx) },
			Active:    func() bool { return s.app.appearance.Get() == config.AppearanceDark },
			OnPress:   func() { s.app.setAppearance(config.AppearanceDark) },
		},
	}
	return core.View{
		Style: core.Style{Padding: core.Edges{Left: uiPt(20), Top: uiPt(4), Right: uiPt(20), Bottom: uiPt(20)}, Gap: uiPt(18)},
		Children: []core.Node{
			s.app.adwPreferencesGroupFunc(cx, func() string { return locales.AppearanceMode(cx) }, nil,
				s.app.lockable(cx, "appearance.style", nil, activeToggleLabel(styleOptions),
					core.View{
						Style:    core.Style{Padding: edgesXY(uiPt(14), uiPt(12))},
						Children: []core.Node{s.app.adwToggleGroup(cx, styleOptions...)},
					},
				),
			),
			s.interfaceScaleSection(cx),
			s.schemeSection(cx),
			s.accentSection(cx),
			s.fontsSection(cx),
			s.app.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsChat(cx) }, nil,
				s.chatScaleRow(cx, "chat.text_scale", "settings-chat-text-scale", func() string { return locales.SettingsChatTextScale(cx) },
					config.MinChatTextScale, config.MaxChatTextScale, config.ChatTextScaleStep,
					s.app.chatTextScalePct, s.app.setChatTextScale),
				s.chatScaleRow(cx, "chat.image_scale", "settings-chat-image-scale", func() string { return locales.SettingsChatImageScale(cx) },
					config.MinChatImageScale, config.MaxChatImageScale, config.ChatImageScaleStep,
					s.app.chatImageScalePct, s.app.setChatImageScale),
				s.chatSliderRow(cx, "chat.message_group_gap", "settings-chat-message-group-gap",
					func() string { return locales.SettingsChatMessageGroupGap(cx) },
					func() string { return locales.SettingsChatResetMessageGroupGap(cx) },
					config.MinChatMessageGroupGap, config.MaxChatMessageGroupGap, config.ChatMessageGroupGapStep,
					config.DefaultChatMessageGroupGap,
					func(v float64) string {
						return locales.SettingsChatMessageGroupGapValue(cx, strconv.Itoa(int(math.Round(v))))
					},
					s.app.chatMessageGroupGapVal, s.app.setChatMessageGroupGap),
			),
			s.app.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsSidebar(cx) }, nil,
				s.app.lockableSwitch(cx, "accounts.background_unread_badge", withTestID(
					s.app.adwSwitchRowFunc(
						cx,
						func() string { return locales.SettingsBackgroundAccountUnreadBadge(cx) },
						func() string { return locales.SettingsBackgroundAccountUnreadBadgeDesc(cx) },
						s.app.showBackgroundAccountUnreadBadge,
						nil,
						s.app.setShowBackgroundAccountUnreadBadge,
					),
					"settings-background-account-unread-badge",
				), func() string { return locales.SettingsBackgroundAccountUnreadBadge(cx) }),
			),
		},
	}
}

// interfaceScaleSection picks the size of the whole interface. Picking a
// scale builds the interface again, so it is a menu and not a slider.
func (s *settingsState) interfaceScaleSection(cx *core.Scope) core.Node {
	a := s.app
	label := func(pct int) string { return fmt.Sprintf("%d%%", pct) }
	var items []core.Node
	for pct := config.MinInterfaceScale; pct <= config.MaxInterfaceScale; pct += config.InterfaceScaleStep {
		items = append(items, a.adwContextMenuRadioItemFunc(
			nil,
			func() string { return label(pct) },
			func() bool { return a.interfaceScalePct() == pct },
			func() { a.setInterfaceScale(pct) },
		))
	}
	title := func() string { return locales.SettingsInterfaceScale(cx) }
	value := func() string { return label(a.interfaceScalePct()) }
	trigger := core.View{
		StyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Width:          core.Pct(100),
				MinHeight:      core.Pt(uiPt(48)),
				Padding:        edgesXY(uiPt(14), uiPt(10)),
				Gap:            uiPt(12),
				Hover:          &core.Style{Background: p.Hover},
				Active:         &core.Style{Background: p.Active},
			}
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: value,
				MaxLines:    1,
				StyleFunc: func() core.Style {
					return core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), FontSize: uiPt(14), FontWeight: core.FontWeightMedium, FontVariant: core.FontTabularNums, Color: a.roles().Text}
				},
			},
			core.Icon{
				SVG: lucide.ChevronDown(),
				StyleFunc: func() core.Style {
					return core.Style{FontSize: uiPt(15), Color: a.roles().TextSecondary, FlexShrink: core.NoShrink}
				},
			},
		},
	}
	return a.adwPreferencesGroupFunc(cx, title, nil,
		a.lockable(cx, "appearance.interface_scale", nil, value,
			a.adwDropdownMenu(core.Style{Width: core.Pct(100)}, core.AlignEnd, title, "settings-interface-scale", trigger, items...),
		),
	)
}

func (s *settingsState) generalPage(cx *core.Scope) core.Node {
	langItem := func(lang string) core.Node {
		return s.app.adwContextMenuRadioItemFunc(
			nil,
			func() string { return s.app.languageDisplayName(cx, lang) },
			func() bool { return s.app.language.Get() == lang },
			func() { s.app.setLanguage(lang) },
		)
	}
	langItems := []core.Node{langItem(""), s.app.adwContextMenuSeparator()}
	for _, lang := range locales.Catalog.Languages() {
		langItems = append(langItems, langItem(lang))
	}
	langTrigger := core.View{
		StyleFunc: func() core.Style {
			p := s.app.roles()
			return core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Width:          core.Pct(100),
				MinHeight:      core.Pt(uiPt(48)),
				Padding:        edgesXY(uiPt(14), uiPt(10)),
				Gap:            uiPt(12),
				Hover:          &core.Style{Background: p.Hover},
				Active:         &core.Style{Background: p.Active},
			}
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: func() string { return s.app.languageDisplayName(cx, s.app.language.Get()) },
				MaxLines:    1,
				StyleFunc: func() core.Style {
					return core.Style{
						FlexGrow:   1,
						FlexShrink: core.Shrink(1),
						FontSize:   uiPt(14),
						FontWeight: core.FontWeightMedium,
						Color:      s.app.roles().Text,
					}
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

	sendKeyTitle := func() string { return locales.SettingsSendKey(cx) }
	sendKeyHWOptions := []adwToggleOption{
		{
			LabelFunc: func() string { return locales.SettingsSendKeyEnter(cx) },
			Active:    func() bool { return s.app.sendKeyMode() == config.SendKeyEnter },
			OnPress:   func() { s.app.setSendKey(config.SendKeyEnter) },
		},
		{
			LabelFunc: func() string { return locales.SettingsSendKeyShiftEnter(cx) },
			Active:    func() bool { return s.app.sendKeyMode() == config.SendKeyShiftEnter },
			OnPress:   func() { s.app.setSendKey(config.SendKeyShiftEnter) },
		},
		{
			LabelFunc: func() string { return locales.SettingsSendKeyCtrlEnter(cx) },
			Active:    func() bool { return s.app.sendKeyMode() == config.SendKeyCtrlEnter },
			OnPress:   func() { s.app.setSendKey(config.SendKeyCtrlEnter) },
		},
	}
	sendKeyTouchOptions := []adwToggleOption{
		{
			LabelFunc: func() string { return locales.SettingsSendKeyKeyboard(cx) },
			Active:    func() bool { return s.app.sendKeyMode() == config.SendKeyEnter },
			OnPress:   func() { s.app.setSendKey(config.SendKeyEnter) },
		},
		{
			LabelFunc: func() string { return locales.SettingsSendKeyButton(cx) },
			Active:    func() bool { return s.app.sendKeyMode() != config.SendKeyEnter },
			OnPress:   func() { s.app.setSendKey(config.SendKeyShiftEnter) },
		},
	}
	sendKeyOptions := func() []adwToggleOption {
		if hardwareKeyboard(cx) {
			return sendKeyHWOptions
		}
		return sendKeyTouchOptions
	}
	sendKeyValue := func() string { return activeToggleLabel(sendKeyOptions())() }
	publicSearchOptions := []adwToggleOption{
		{
			LabelFunc: func() string { return locales.SettingsPublicRoomSearchServer(cx) },
			Active:    func() bool { return s.app.publicRoomSearchMode() == config.PublicRoomSearchServer },
			OnPress:   func() { s.app.setPublicRoomSearch(config.PublicRoomSearchServer) },
		},
		{
			LabelFunc: func() string { return locales.SettingsPublicRoomSearchLocal(cx) },
			Active:    func() bool { return s.app.publicRoomSearchMode() == config.PublicRoomSearchLocal },
			OnPress:   func() { s.app.setPublicRoomSearch(config.PublicRoomSearchLocal) },
		},
	}
	return core.View{
		Style: core.Style{Padding: core.Edges{Left: uiPt(20), Top: uiPt(4), Right: uiPt(20), Bottom: uiPt(20)}, Gap: uiPt(18)},
		Children: []core.Node{
			s.app.adwPreferencesGroupFunc(cx, func() string { return locales.Language(cx) }, nil,
				s.app.lockable(cx, "appearance.language", nil,
					func() string { return s.app.languageDisplayName(cx, s.app.language.Get()) },
					s.app.adwDropdownMenu(
						core.Style{Width: core.Pct(100)},
						core.AlignEnd,
						func() string { return locales.Language(cx) },
						"settings-language-select",
						langTrigger,
						langItems...,
					),
				),
				withTestID(
					s.app.adwActionRowFunc(
						cx,
						func() string { return locales.TranslationTitle(cx) },
						func() string { return s.translationSummary(cx) },
						adwRowTrailingIcon(core.Icon{
							SVG:       lucide.ChevronRight(),
							StyleFunc: func() core.Style { return core.Style{FontSize: uiPt(15), Color: s.app.roles().TextSecondary} },
						}),
						func() { s.pushSubpage("translation") },
					),
					"settings-translation-row",
				),
				withTestID(
					s.app.adwActionRowFunc(
						cx,
						func() string { return locales.TranscriptionTitle(cx) },
						func() string { return s.transcriptionSummary(cx) },
						adwRowTrailingIcon(core.Icon{
							SVG:       lucide.ChevronRight(),
							StyleFunc: func() core.Style { return core.Style{FontSize: uiPt(15), Color: s.app.roles().TextSecondary} },
						}),
						func() { s.pushSubpage("transcription") },
					),
					"settings-transcription-row",
				),
			),
			s.app.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsGroupChat(cx) }, nil,
				s.app.lockable(cx, "chat.send_key", sendKeyTitle, sendKeyValue,
					core.Dynamic(func(cx *core.Scope) core.Node {
						return withTestID(s.app.adwInlineToggleRow(cx, sendKeyTitle, sendKeyOptions()), "settings-send-key")
					}),
				),
				s.app.lockable(cx, "chat.public_room_search", func() string { return locales.SettingsPublicRoomSearch(cx) }, activeToggleLabel(publicSearchOptions),
					withTestID(s.app.adwInlineToggleRow(cx, func() string { return locales.SettingsPublicRoomSearch(cx) }, publicSearchOptions), "settings-public-room-search"),
				),
				s.app.lockableSwitch(cx, "chat.name_disambiguation", withTestID(
					s.app.adwSwitchRowFunc(
						cx,
						func() string { return locales.SettingsNameDisambiguation(cx) },
						func() string { return locales.SettingsNameDisambiguationDesc(cx) },
						s.app.nameDisambiguation.Get,
						nil,
						s.app.setNameDisambiguation,
					),
					"settings-name-disambiguation",
				), func() string { return locales.SettingsNameDisambiguation(cx) }),
				s.app.lockableSwitch(cx, "chat.auto_spacing", withTestID(
					s.app.adwSwitchRowFunc(
						cx,
						func() string { return locales.SettingsAutoSpacing(cx) },
						func() string { return locales.SettingsAutoSpacingDesc(cx) },
						s.app.autoSpacing.Get,
						nil,
						s.app.setAutoSpacing,
					),
					"settings-auto-spacing",
				), func() string { return locales.SettingsAutoSpacing(cx) }),
				s.app.lockableSwitch(cx, "chat.join_leaves", withTestID(
					s.app.adwSwitchRowFunc(
						cx,
						func() string { return locales.SettingsShowJoinLeaves(cx) },
						func() string { return locales.SettingsShowJoinLeavesDesc(cx) },
						s.app.showJoinLeaves.Get,
						nil,
						s.app.setShowJoinLeaves,
					),
					"settings-show-join-leaves",
				), func() string { return locales.SettingsShowJoinLeaves(cx) }),
				s.app.lockableSwitch(cx, "chat.deleted_messages", withTestID(
					s.app.adwSwitchRowFunc(
						cx,
						func() string { return locales.SettingsShowDeletedMessages(cx) },
						func() string { return locales.SettingsShowDeletedMessagesDesc(cx) },
						s.app.showDeletedMessages.Get,
						nil,
						s.app.setShowDeletedMessages,
					),
					"settings-show-deleted-messages",
				), func() string { return locales.SettingsShowDeletedMessages(cx) }),
			),
			s.searchServersGroup(cx),
		},
	}
}

const maxDirectoryServers = 8

// validSearchServerName validates a Matrix server name (hostname[:port] or
// [ipv6][:port]) for federated publicRooms queries, rejecting URLs, paths,
// whitespace, and control characters.
func validSearchServerName(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > 255 {
		return "", false
	}
	if strings.Contains(s, "://") || strings.Contains(s, "..") || strings.ContainsAny(s, "/?#@\\ \t\r\n") {
		return "", false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x21 || c > 0x7e {
			return "", false
		}
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '-' || c == ':' || c == '[' || c == ']' {
			continue
		}
		return "", false
	}
	return strings.ToLower(s), true
}

// searchServerFromInput reads what the user typed into the search server
// field. Besides a bare server name it takes a pasted homeserver address such
// as https://matrix.org/, keeping only its host and a non-default port.
func searchServerFromInput(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" {
			return "", false
		}
		if u.Path != "" && u.Path != "/" {
			return "", false
		}
		scheme := strings.ToLower(u.Scheme)
		if scheme != "https" && scheme != "http" {
			return "", false
		}
		host := u.Host
		if port := u.Port(); (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
			host = strings.TrimSuffix(host, ":"+port)
		}
		s = host
	} else {
		s = strings.TrimSuffix(s, "/")
	}
	return validSearchServerName(s)
}

func (s *settingsState) searchServersGroup(cx *core.Scope) core.Node {
	a := s.app
	draft := core.NewSignal(cx, "")
	errMsg := core.NewSignal(cx, "")
	homeServer := func() string {
		return strings.ToLower(strings.TrimSpace(a.selfUserID().Homeserver()))
	}
	serverList := core.NewMemoFunc(cx, func() []string {
		return a.accountSnapshot.Get().DirectoryServers
	}, slices.Equal[[]string])
	addServer := func() {
		raw := draft.GetUntracked()
		if strings.TrimSpace(raw) == "" {
			return
		}
		srv, ok := searchServerFromInput(raw)
		if !ok {
			errMsg.Set(locales.SettingsSearchServersInvalid(cx))
			return
		}
		errMsg.Set("")
		if srv == homeServer() {
			draft.Set("")
			return
		}
		a.saveAccountPrefs(func(p *config.AccountPreferences) {
			if slices.Contains(p.DirectoryServers, srv) || len(p.DirectoryServers) >= maxDirectoryServers {
				return
			}
			p.DirectoryServers = append(p.DirectoryServers, srv)
		})
		draft.Set("")
	}
	removeServer := func(target string) {
		a.saveAccountPrefs(func(p *config.AccountPreferences) {
			p.DirectoryServers = slices.DeleteFunc(slices.Clone(p.DirectoryServers), func(v string) bool { return v == target })
		})
	}
	return core.View{
		Style: core.Style{Gap: uiPt(6)},
		Children: []core.Node{
			core.Dynamic(func(grpCx *core.Scope) core.Node {
				servers := serverList.Get()
				var rows []core.Node
				if home := homeServer(); home != "" {
					rows = append(rows, a.adwActionRowFunc(
						grpCx,
						func() string { return home },
						func() string { return locales.SettingsSearchServersDefault(grpCx) },
						nil,
						nil,
					))
				}
				for _, srv := range servers {
					host := srv
					rows = append(rows, a.adwActionRowFunc(
						grpCx,
						func() string { return host },
						nil,
						a.adwIconButtonFunc(grpCx, lucide.Trash, func() string { return locales.GlobalSearchRemoveServer(grpCx, host) }, nil, func() {
							removeServer(host)
						}),
						nil,
					))
				}
				if len(servers) < maxDirectoryServers {
					rows = append(rows, withTestID(
						a.adwEntryRowFunc(
							grpCx,
							func() string { return locales.SettingsSearchServersAdd(grpCx) },
							func() string { return "matrix.org" },
							draft,
							false,
							addServer,
						),
						"settings-search-server-input",
					))
				}
				return a.adwPreferencesGroupFunc(grpCx, func() string { return locales.SettingsSearchServers(grpCx) }, nil, rows...)
			}),
			a.inlineError(errMsg),
		},
	}
}

func (s *settingsState) chatScaleRow(cx *core.Scope, key, id string, title func() string, lo, hi, step int, value func() int, set func(int)) core.Node {
	return s.chatSliderRow(
		cx, key, id, title,
		func() string { return locales.SettingsChatResetScale(cx) },
		lo, hi, step, 100,
		func(v float64) string { return fmt.Sprintf("%d%%", int(math.Round(v))) },
		value, set,
	)
}

func (s *settingsState) chatSliderRow(
	cx *core.Scope,
	key, id string,
	title func() string,
	resetLabel func() string,
	lo, hi, step, def int,
	format func(float64) string,
	value func() int,
	set func(int),
) core.Node {
	a := s.app
	reset := a.adwIconButtonFunc(cx, lucide.RotateCcw, resetLabel, nil, func() { set(def) })
	reset.TestID = id + "-reset"
	reset.Role = core.RoleButton
	reset.Disabled = func() bool { return value() == def }
	return a.lockable(cx, key, title, func() string { return format(float64(value())) }, a.settingsAnchor(cx, title, core.View{
		Style: core.Style{Padding: edgesXY(uiPt(14), uiPt(8))},
		Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(6)}, Children: []core.Node{
				core.Text{ContentFunc: title, StyleFunc: func() core.Style {
					return core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontSize: uiPt(13.5), FontWeight: core.FontWeightMedium, Color: a.roles().Text}
				}},
				core.Text{ContentFunc: func() string { return format(float64(value())) }, StyleFunc: func() core.Style {
					return core.Style{MinWidth: core.Pt(uiPt(44)), TextAlign: core.TextAlignRight, FontSize: uiPt(13.5), FontVariant: core.FontTabularNums, Color: a.roles().TextSecondary}
				}},
				reset,
			}},
			nsui.Slider{
				TestID:    id,
				Min:       float64(lo),
				Max:       float64(hi),
				Step:      float64(step),
				LabelFunc: title,
				ValueText: format,
				Value:     func() float64 { return float64(value()) },
				OnChange:  func(v float64) { set(int(math.Round(v))) },
			},
		},
	}, true))
}
