// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
	"crychic/internal/theme"
)

const (
	subpageMatrixEncryption = "matrix-encryption"
	subpagePackPreview      = "pack-preview"
)

// The zero route stays mounted and follows the selected sidebar section.
type settingsSubpageRoute struct {
	section string
	key     string
}

func settingsSubpage(key string) settingsSubpageRoute {
	var section string
	switch key {
	case "translation", "translation-service", "transcription", "transcription-models":
		section = "general"
	case "devices", "server":
		section = "account"
	case "licenses", "license-detail":
		section = "about"
	case subpageFontInterface, subpageFontChat, subpageFontMonospace:
		section = "interface"
	case "storage-chats", "storage-history-chats":
		section = "storage"
	case subpageMatrixEncryption, subpageCredentialStorage, subpageDataEncryption:
		section = "privacy"
	case subpagePackPreview:
		section = "stickers"
	case subpageMediaFormats:
		section = "development"
	default:
		return settingsSubpageRoute{}
	}
	return settingsSubpageRoute{section: section, key: key}
}

type subpageNav struct {
	*dialogNav[settingsSubpageRoute]
	compactShowPage      *core.Signal[bool]
	target               *core.Memo[settingsSubpageRoute]
	matrixEncryptionOpen *core.Signal[bool]
	previewPack          *core.Signal[*matrix.ImagePackSubscription]
	selectedLicense      *core.Signal[*licenseEntry]
}

func newSettingsSubpageNav(cx *core.Scope, a *App) subpageNav {
	return subpageNav{
		dialogNav:            newDialogNav(cx, settingsSubpageRoute{}),
		target:               core.NewMemo(cx, func() settingsSubpageRoute { return a.resolveSettingsTarget(a.settingsTab.Get()) }),
		compactShowPage:      a.settingsShowPage,
		matrixEncryptionOpen: core.NewSignal(cx, false),
		previewPack:          core.NewSignal[*matrix.ImagePackSubscription](cx, nil),
		selectedLicense:      core.NewSignal[*licenseEntry](cx, nil),
	}
}

// Depth counts only subpages above the retained section root.
func (n *subpageNav) Depth() int { return n.dialogNav.Depth() - 1 }

func (a *App) resolveSettingsTarget(tab string) settingsSubpageRoute {
	switch tab {
	case "appearance":
		tab = "interface"
	case "network":
		tab = "storage"
	case "translation", "translation-service", "transcription", "transcription-models", "devices", "server":
		return settingsSubpage(tab)
	}
	for _, def := range settingsSections {
		if def.key == tab && (!def.developer || a.developerMode.Get()) {
			return settingsSubpageRoute{section: tab}
		}
	}
	return settingsSubpageRoute{section: "profile"}
}

func (n *subpageNav) activeSection() string {
	return n.target.Get().section
}

func (n *subpageNav) resetToTarget(target settingsSubpageRoute) {
	n.resetSubpageState()
	root := settingsSubpageRoute{}
	switch target.key {
	case "":
		n.ResetTo()
	case "translation-service":
		n.ResetTo(root, settingsSubpage("translation"), target)
	case "transcription-models":
		n.ResetTo(root, settingsSubpage("transcription"), target)
	default:
		n.ResetTo(root, target)
	}
}

func (s *settingsState) installSubpageNavigation() {
	s.cx.Effect(func() {
		var target settingsSubpageRoute
		if s.app.settingsOpen.Get() {
			target = s.target.Get()
		}
		s.cx.Untrack(func() { s.resetToTarget(target) })
	})

	// These pages open from their own signals. Unsubscribing from a pack can
	// also close its preview without a Back action.
	s.cx.Effect(func() {
		if !s.app.settingsOpen.Get() {
			return
		}
		var key string
		switch {
		case s.showMatrixEncryption():
			key = subpageMatrixEncryption
		case s.showPackPreview():
			key = subpagePackPreview
		}
		s.cx.Untrack(func() {
			if key != "" {
				s.pushSubpage(key)
			} else if current := s.currentSubpage(); current == subpageMatrixEncryption || current == subpagePackPreview {
				s.popSubpage()
			}
		})
	})
}

func (n *subpageNav) currentSubpage() string {
	if n.Depth() == 0 {
		return ""
	}
	route := n.Current()
	if route.section != n.activeSection() {
		return ""
	}
	return route.key
}

func (n *subpageNav) pushSubpage(key string) {
	route := settingsSubpage(key)
	if route.section == n.activeSection() {
		n.compactShowPage.Set(true)
		n.Push(route)
	}
}

func (n *subpageNav) popSubpage() bool {
	if !n.Pop() {
		return false
	}
	n.resetSubpageState()
	return true
}

func (n *subpageNav) clearSubpages() {
	n.resetToTarget(settingsSubpageRoute{})
}

func (n *subpageNav) resetSubpageState() {
	n.matrixEncryptionOpen.Set(false)
	n.previewPack.Set(nil)
	n.selectedLicense.Set(nil)
}

func (n *subpageNav) showDevices() bool {
	return n.currentSubpage() == "devices"
}

func (n *subpageNav) showServer() bool {
	return n.currentSubpage() == "server"
}

func (n *subpageNav) showLicenseDetail() bool {
	return n.currentSubpage() == "license-detail" && n.selectedLicense.Get() != nil
}

func (n *subpageNav) showSettingsSubpage() bool {
	return n.currentSubpage() != ""
}

func (s *settingsState) subpageTitle(cx *core.Scope, key string) string {
	switch key {
	case subpageMatrixEncryption:
		return locales.SettingsSecurityMatrixEncryption(cx)
	case subpagePackPreview:
		if pack := s.previewPack.Get(); pack != nil {
			return pack.Name
		}
		return ""
	case "translation":
		return locales.TranslationTitle(cx)
	case "translation-service":
		return locales.TranslationService(cx)
	case "transcription":
		return locales.TranscriptionTitle(cx)
	case "transcription-models":
		return locales.TranscriptionModels(cx)
	case "devices":
		return locales.SettingsTabDevices(cx)
	case "server":
		return locales.SettingsTabServer(cx)
	case "licenses":
		return locales.SettingsAboutLicense(cx)
	case "license-detail":
		return s.licenseEntryTitle(cx, s.selectedLicense.Get())
	case subpageFontInterface:
		return locales.SettingsFontInterface(cx)
	case subpageFontChat:
		return locales.SettingsFontChat(cx)
	case subpageFontMonospace:
		return locales.SettingsFontMonospace(cx)
	case "storage-chats":
		return locales.SettingsStorageChats(cx)
	case "storage-history-chats":
		return locales.SettingsStorageGroupHistory(cx)
	case subpageCredentialStorage:
		return locales.SettingsSecurityLocalCredentials(cx)
	case subpageDataEncryption:
		return locales.SettingsSecurityLocalEncryption(cx)
	case subpageMediaFormats:
		return locales.SettingsDevMediaFormats(cx)
	default:
		return s.sectionTitle(cx, s.activeSection())
	}
}

func (s *settingsState) sectionTitle(cx *core.Scope, sec string) string {
	for _, def := range settingsSections {
		if def.key == sec {
			return def.label(locales.For(cx))
		}
	}
	return locales.SettingsTabProfile(cx)
}

// singlePaneLayout reports whether settings shows one pane at a time (mobile
// and narrow layout modes).
func (s *settingsState) singlePaneLayout() bool {
	return s.app.isSinglePane()
}

func (s *settingsState) back() bool {
	if s.cx.Env().KeyboardHeight() > 0 {
		s.cx.DismissKeyboard()
		return true
	}
	if s.popSubpage() {
		return true
	}
	if s.singlePaneLayout() && s.compactShowPage.GetUntracked() {
		s.backToSections()
		return true
	}
	return false
}

func (s *settingsState) backToSections() { s.compactShowPage.Set(false) }

func (s *settingsState) selectSection(key string) {
	s.clearSubpages()
	s.app.settingsTab.Set(key)
	s.compactShowPage.Set(true)
}

func (s *settingsState) singlePaneBody(cx *core.Scope) core.Node {
	return s.app.pushPopOverlay(
		cx,
		s.compactShowPage.Get,
		settingsSidebar{settingsState: s, compact: true}.view(cx),
		func(cx *core.Scope) core.Node { return s.buildContentPane(cx, true) },
		pushPopBack{
			onBack:  s.backToSections,
			canBack: func() bool { return cx.Env().KeyboardHeight() == 0 && !s.subpageNav.CanPop() },
		},
	)
}

func (s *settingsState) splitPaneBody(cx *core.Scope) core.Node {
	return core.View{
		Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Direction: core.Row},
		Children: []core.Node{
			settingsSidebar{settingsState: s}.view(cx),
			s.buildContentPane(cx, false),
		},
	}
}

func (s *settingsState) nativeHeader() bool {
	return s.useNativeHeader(s.currentSubpage())
}

// Only leaf pages without header actions or text input can hand Back to UIKit.
func (s *settingsState) useNativeHeader(key string) bool {
	switch key {
	case subpageMatrixEncryption, subpagePackPreview, "storage-chats", "storage-history-chats":
		return s.nativeHeaders
	}
	return false
}

func (s *settingsState) settingsNavPage(cx *core.Scope, route settingsSubpageRoute) base.NavPage {
	key := route.key
	if key == "" {
		key = "root"
	}
	page := base.NavPage{
		HeaderHidden: true,
		TestID:       "settings-page-" + key,
		TitleFunc:    func() string { return s.subpageTitle(cx, route.key) },
		OnDismiss:    s.resetSubpageState,
		Style:        core.Style{Background: theme.ColorView},
		Children:     []core.Node{s.subpageContent(cx, route.key)},
	}
	if s.useNativeHeader(route.key) {
		s.app.useNativeDialogHeader(&page, s.closePopup)
	}
	return page
}

type settingsSidebar struct {
	*settingsState
	compact bool
}

func (s settingsSidebar) mobile() bool {
	return s.compact && s.app.isMobileLayout()
}

func (s settingsSidebar) view(cx *core.Scope) core.Node {
	style := core.Style{Direction: core.Column, Background: theme.ColorSidebar}
	if s.compact {
		style.Width = core.Pct(100)
		style.FlexGrow = 1
		style.FlexShrink = core.Shrink(1)
	} else {
		style.Width = core.Pt(uiPt(208))
		style.FlexShrink = core.NoShrink
		style.Borders = core.Edges{Right: 1}
		style.BorderColor = theme.ColorHairline
	}
	return core.View{
		Style: style,
		Children: []core.Node{
			core.Show{When: s.mobile, Then: s.header},
			core.View{
				StyleFunc: func() core.Style {
					padding := edgesXY(uiPt(10), uiPt(12))
					gap := uiPt(core.Points(10))
					if s.mobile() {
						padding = core.Edges{Left: uiPt(16), Top: uiPt(14), Right: uiPt(16), Bottom: uiPt(16)}
						gap = uiPt(12)
					} else if s.compact {
						padding = core.Edges{Left: uiPt(14), Top: uiPt(14), Right: uiPt(14), Bottom: uiPt(12)}
					}
					return core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinHeight: core.Pt(0), Direction: core.Column, Padding: padding, Gap: gap}
				},
				Children: []core.Node{
					s.identity(),
					s.sections(),
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(6)},
						Children: []core.Node{
							core.View{
								Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(0)},
								Children: []core.Node{
									s.app.adwCompactButtonBusy(cx, func() string { return locales.CommonLogOut(cx) }, adwButtonDestructive, nil, s.app.loggingOut.Get, s.app.openLogoutDialog),
								},
							},
						},
					},
				},
			},
		},
	}
}

func (s settingsSidebar) header(cx *core.Scope) core.Node {
	return core.View{
		StyleFunc: func() core.Style {
			padLeft := uiPt(headerBackInset)
			if s.app.verticalBar.holdsBack() {
				padLeft = uiPt(16)
			}
			return core.Style{
				Height:      core.Pt(uiPt(headerBarHeight)),
				FlexShrink:  core.NoShrink,
				Direction:   core.Row,
				AlignItems:  core.AlignCenter,
				Gap:         uiPt(6),
				Padding:     core.Edges{Left: padLeft, Right: uiPt(16)},
				Borders:     core.Edges{Bottom: 1},
				BorderColor: theme.ColorHairline,
			}
		},
		Children: []core.Node{
			core.Show{
				When: func() bool { return !s.app.verticalBar.holdsBack() },
				Then: func(cx *core.Scope) core.Node {
					return s.app.adwIconButtonFunc(cx, lucide.ArrowLeft, func() string {
						if s.compactShowPage.Get() {
							return ""
						}
						return locales.CommonBack(cx)
					}, nil, s.closePopup)
				},
			},
			paneTitle(cx, func() string { return locales.SidebarAccountSettings(cx) }),
		},
	}
}

func (s settingsSidebar) identity() core.Node {
	syncDotColor := func() core.Color {
		switch s.accountSnapshot().SyncStatus {
		case state.SyncWaiting:
			return theme.ColorWarning
		case state.SyncErroring, state.SyncFailed:
			return theme.ColorDanger
		default:
			return theme.ColorSuccess
		}
	}
	avatar := func(cx *core.Scope, size, fontSize core.Points) core.Node {
		return s.app.adwAvatar(
			cx,
			func() id.ContentURIString { return s.accountSnapshot().AvatarMXC },
			func() string { return state.AbbrFor(s.accountSnapshot().DisplayName) },
			func() int { return state.ColorIndexFor(string(s.accountSnapshot().UserID)) },
			uiPt(size), uiPt(999), uiPt(fontSize),
		)
	}
	return core.View{
		OnPress: func(core.PressEvent) { s.selectSection("profile") },
		StyleFunc: func() core.Style {
			padLeft, padY, padRight, gap := uiPt(core.Points(8)), uiPt(core.Points(6)), uiPt(core.Points(8)), uiPt(core.Points(10))
			if s.mobile() {
				padLeft, padY, padRight, gap = uiPt(12), uiPt(10), uiPt(12), uiPt(14)
			} else if s.compact {
				padRight = uiPt(44) // clear floating close button in narrow single-column mode
			}
			st := core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          gap,
				Padding:      core.Edges{Left: padLeft, Top: padY, Right: padRight, Bottom: padY},
				CornerRadius: uiPt(10),
				Cursor:       core.CursorPointer,
			}
			if !s.compact && s.activeSection() == "profile" {
				st.Background = theme.ColorActive
			} else {
				st.Hover = &core.Style{Background: theme.ColorHover}
			}
			return st
		},
		Children: []core.Node{
			core.Show{
				When: s.mobile,
				Then: func(cx *core.Scope) core.Node { return avatar(cx, 48, 18) },
				Else: func(cx *core.Scope) core.Node { return avatar(cx, 36, 14) },
			},
			core.View{
				Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: uiPt(2)},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string {
							if n := s.accountSnapshot().DisplayName; n != "" {
								return n
							}
							return locales.CommonUser(s.cx)
						},
						MaxLines: 1,
						StyleFunc: func() core.Style {
							sz := uiPt(core.Points(13.5))
							if s.mobile() {
								sz = uiPt(16)
							}
							return core.Style{FontSize: sz, FontWeight: core.FontWeightBold, Color: theme.ColorText}
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(5), MinWidth: core.Pt(0)},
						Children: []core.Node{
							core.View{
								StyleFunc: func() core.Style {
									return core.Style{
										Width:        core.Pt(uiPt(6)),
										Height:       core.Pt(uiPt(6)),
										CornerRadius: uiPt(3),
										Background:   syncDotColor(),
										FlexShrink:   core.NoShrink,
									}
								},
							},
							core.Text{
								ContentFunc: func() string {
									localpart := string(s.accountSnapshot().UserID)
									if idx := strings.IndexByte(localpart, ':'); idx > 0 {
										localpart = localpart[:idx]
									}
									return localpart
								},
								MaxLines: 1,
								StyleFunc: func() core.Style {
									sz := uiPt(core.Points(11.5))
									if s.mobile() {
										sz = uiPt(13)
									}
									return core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), FontFamily: s.app.effectiveMonoFontFamily(), FontSize: sz, Color: theme.ColorTextMuted}
								},
							},
						},
					},
				},
			},
			core.Show{
				When: s.mobile,
				Then: func(cx *core.Scope) core.Node {
					return core.Icon{
						SVG:   lucide.ChevronRight(),
						Style: core.Style{FontSize: uiPt(17), Color: theme.ColorTextSubtle, FlexShrink: core.NoShrink},
					}
				},
			},
		},
	}
}

func (s settingsSidebar) sections() core.Node {
	navNodes := make([]core.Node, 0, len(settingsSections))
	for _, item := range settingsSections {
		if item.header {
			continue
		}
		if item.developer {
			navNodes = append(navNodes, core.Show{When: s.app.developerMode.Get, Then: func(*core.Scope) core.Node { return s.row(item) }})
		} else {
			navNodes = append(navNodes, s.row(item))
		}
	}
	return core.Scroll{
		Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(0), MinHeight: core.Pt(0)},
		Children: []core.Node{
			core.View{
				StyleFunc: func() core.Style {
					gap := uiPt(core.Points(2))
					if s.mobile() {
						gap = uiPt(4)
					}
					return core.Style{Direction: core.Column, Gap: gap}
				},
				Children: navNodes,
			},
		},
	}
}

func (s settingsSidebar) row(item settingsSection) core.Node {
	selected := func() bool { return !s.compact && s.activeSection() == item.key }
	return core.View{
		OnPress: func(core.PressEvent) { s.selectSection(item.key) },
		StyleFunc: func() core.Style {
			bg := core.Transparent
			var hover *core.Style
			if selected() {
				bg = theme.ColorActive
			} else {
				hover = &core.Style{Background: theme.ColorHover}
			}
			h, gap, padX, radius := uiPt(core.Points(36)), uiPt(core.Points(10)), uiPt(core.Points(10)), uiPt(core.Points(8))
			if s.mobile() {
				h, gap, padX, radius = uiPt(48), uiPt(14), uiPt(14), uiPt(10)
			}
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          gap,
				Height:       core.Pt(h),
				Padding:      edgesXY(padX, 0),
				CornerRadius: radius,
				Background:   bg,
				Cursor:       core.CursorPointer,
				Hover:        hover,
			}
		},
		Children: []core.Node{
			core.Icon{
				SVG: item.icon(),
				StyleFunc: func() core.Style {
					c := theme.ColorTextSecondary
					if selected() {
						c = theme.ColorText
					}
					sz := uiPt(core.Points(16))
					if s.mobile() {
						sz = uiPt(19)
					}
					return core.Style{FontSize: sz, Color: c, FlexShrink: core.NoShrink}
				},
			},
			core.Text{
				ContentFunc: func() string { return item.label(locales.For(s.cx)) },
				MaxLines:    1,
				StyleFunc: func() core.Style {
					c := theme.ColorTextSecondary
					w := core.FontWeightMedium
					sz := uiPt(core.Points(13.5))
					if s.mobile() {
						c = theme.ColorText
						sz = uiPt(15)
					} else if selected() {
						c = theme.ColorText
						w = core.FontWeightSemibold
					}
					return core.Style{
						FlexGrow:   1,
						FlexShrink: core.Shrink(1),
						FlexBasis:  core.Pt(0),
						MinWidth:   core.Pt(0),
						FontSize:   sz,
						FontWeight: w,
						Color:      c,
					}
				},
			},
			core.Show{
				When: func() bool { return s.compact },
				Then: func(cx *core.Scope) core.Node {
					return core.Icon{
						SVG: lucide.ChevronRight(),
						StyleFunc: func() core.Style {
							sz := uiPt(core.Points(15))
							if s.mobile() {
								sz = uiPt(17)
							}
							return core.Style{FontSize: sz, Color: theme.ColorTextSubtle, FlexShrink: core.NoShrink}
						},
					}
				},
			},
		},
	}
}

func (s *settingsState) buildContentPane(cx *core.Scope, compact bool) core.Node {
	settingsAnchorsKey.Provide(cx, &settingsAnchors{reveal: s.app.settingsReveal, flash: s.flash})
	return core.View{
		Style: core.Style{
			FlexGrow:   1,
			FlexShrink: core.Shrink(1),
			FlexBasis:  core.Pt(0),
			MinWidth:   core.Pt(0),
			MinHeight:  core.Pt(0),
			Direction:  core.Column,
			Background: theme.ColorView,
		},
		Children: []core.Node{
			core.Show{When: s.nativeHeader, Else: func(cx *core.Scope) core.Node { return s.contentHeader(cx, compact) }},
			s.subpageNav.viewWithHeaders(s.settingsNavPage),
		},
	}
}

func (s *settingsState) contentHeader(cx *core.Scope, compact bool) core.Node {
	arrow := func() bool {
		if s.app.isMobileLayout() && s.app.verticalBar.holdsBack() {
			return false
		}
		return compact || s.showSettingsSubpage()
	}
	return core.View{
		StyleFunc: func() core.Style {
			padLeft := uiPt(core.Points(20))
			if arrow() {
				padLeft = uiPt(headerBackInset)
			}
			padRight := uiPt(core.Points(52))
			if s.app.isMobileLayout() {
				padRight = uiPt(16)
			}
			return core.Style{
				Height:         core.Pt(uiPt(headerBarHeight)),
				FlexShrink:     core.NoShrink,
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Padding:        core.Edges{Left: padLeft, Right: padRight},
				Gap:            uiPt(8),
			}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(6), FlexGrow: 1, MinWidth: core.Pt(0)},
				Children: []core.Node{
					core.Show{
						When: arrow,
						Then: func(cx *core.Scope) core.Node {
							return s.app.adwIconButtonFunc(cx, lucide.ArrowLeft, func() string { return locales.CommonBack(cx) }, nil, func() { s.back() })
						},
					},
					paneTitle(cx, func() string { return s.subpageTitle(cx, s.currentSubpage()) }),
				},
			},
			s.refreshControl(func() bool { return s.activeSection() == "account" && !s.showSettingsSubpage() }, s.accountLoading, locales.SettingsAccountRefresh, s.refreshAccountTab),
			s.refreshControl(s.showDevices, s.app.ownDevices.loading.Get, locales.SettingsDevicesRefresh, s.refreshDevices),
			s.refreshControl(s.showServer, s.serverView.loading.Get, locales.SettingsServerRefresh, func() {
				s.app.refreshServerInfo(s.cx, s.serverView)
			}),
			s.refreshControl(s.showLocalSecuritySubpage, s.localSecurity.loading.Get, locales.SettingsSecurityRefresh, s.refreshLocalSecurity),
			core.Show{
				When: func() bool { return s.activeSection() == "development" },
				Then: func(cx *core.Scope) core.Node {
					btn := s.app.adwIconButtonFunc(
						cx,
						lucide.RotateCcw,
						func() string { return locales.SettingsDevReset(cx) },
						nil,
						s.app.resetDevelopmentSettings,
					)
					btn.TestID = "settings-dev-reset"
					btn.Role = core.RoleButton
					btn.Disabled = func() bool { return !s.developmentSettingsModified() }
					return btn
				},
			},
			core.Show{
				When: s.showFontPicker,
				Then: func(cx *core.Scope) core.Node {
					btn := s.app.adwIconButtonFunc(
						cx,
						lucide.RotateCcw,
						func() string { return locales.SettingsFontReset(cx) },
						nil,
						func() { s.setFontTargetValue(s.activeFontTarget(), "") },
					)
					btn.TestID = "settings-font-reset"
					btn.Role = core.RoleButton
					btn.Disabled = func() bool { return s.fontTargetValue(s.activeFontTarget()) == "" }
					return btn
				},
			},
			core.Show{
				When: s.showLicenseDetail,
				Then: func(cx *core.Scope) core.Node {
					return s.app.adwIconButtonFunc(
						cx,
						lucide.Copy,
						func() string { return locales.SettingsAboutCopyLicense(cx) },
						nil,
						func() {
							if doc := s.selectedLicense.GetUntracked(); doc != nil && doc.text != "" {
								cx.SetClipboard(doc.text)
								s.app.showToast(locales.SettingsAboutCopiedLicense(cx))
							}
						},
					)
				},
			},
		},
	}
}

func (s *settingsState) refreshControl(when func() bool, loading func() bool, label func(*core.Scope) string, refresh func()) core.Node {
	return core.Show{
		When: when,
		Then: func(cx *core.Scope) core.Node {
			return core.Show{
				When: loading,
				Then: func(cx *core.Scope) core.Node {
					return adwRowTrailingIcon(nsui.Spinner{Size: uiPt(14), LineWidth: uiPt(2), Tint: func() core.Color { return s.app.roles().Accent }})
				},
				Else: func(cx *core.Scope) core.Node {
					return s.app.adwIconButtonFunc(cx, lucide.RefreshCw, func() string { return label(cx) }, nil, refresh)
				},
			}
		},
	}
}
