// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic/internal/locales"
)

// openSettings opens the settings dialog on the default overview (or General
// in two-pane layouts).
func (a *App) openSettings() {
	if a.settingsTab != nil {
		a.settingsTab.Set("general")
	}
	if a.settingsShowPage != nil {
		a.settingsShowPage.Set(false)
	}
	if a.settingsOpen != nil {
		a.settingsOpen.Set(true)
	}
}

// openSettingsTab opens the settings dialog directly to tab (including
// secondary sections and subpages in single-pane layouts).
func (a *App) openSettingsTab(tab string) {
	switch tab {
	case "appearance":
		tab = "interface"
	case "network":
		tab = "storage"
		if a.settingsReveal != nil && a.settingsReveal.GetUntracked() == "" {
			a.settingsReveal.Set(locales.NetworkProxyMode(a.rootCx))
		}
	}
	if a.settingsTab != nil {
		a.settingsTab.Set(tab)
	}
	if a.settingsShowPage != nil {
		a.settingsShowPage.Set(true)
	}
	if a.settingsOpen != nil {
		a.settingsOpen.Set(true)
	}
}

type settingsState struct {
	app *App
	cx  *core.Scope
	settingsProfile
	subpageNav

	// versionTaps counts taps on the About Version row in the current
	// sequence; lastVersionTap is when the latest one landed.
	versionTaps    int
	lastVersionTap time.Time

	storage             *storageState
	fonts               *fontPickerState
	savingBlockInvites  *core.Signal[bool]
	pendingBlockInvites *core.Signal[*bool]
	serverView          *serverInfoView
	localSecurity       *localSecurityView
	stickersTab         *core.Signal[string]
	stickersQuery       *core.Signal[string]
	// flash is the title of the row a search found.
	flash *core.Signal[string]
	// nativePassedOpen expands the passed native component checks.
	nativePassedOpen       *core.Signal[bool]
	transcriptionModelsRev *core.Signal[uint64]
}

func newSettingsState(cx *core.Scope, a *App) *settingsState {
	return &settingsState{
		app:                    a,
		cx:                     cx,
		settingsProfile:        newSettingsProfile(cx, a),
		subpageNav:             newSettingsSubpageNav(cx, a),
		storage:                newStorageState(cx),
		fonts:                  newFontPickerState(cx),
		savingBlockInvites:     core.NewSignal(cx, false),
		pendingBlockInvites:    core.NewSignal[*bool](cx, nil),
		serverView:             newServerInfoView(cx),
		localSecurity:          newLocalSecurityView(cx),
		stickersTab:            core.NewSignal(cx, "subscribed"),
		stickersQuery:          core.NewSignal(cx, ""),
		flash:                  core.NewSignal(cx, ""),
		nativePassedOpen:       core.NewSignal(cx, false),
		transcriptionModelsRev: core.NewSignal(cx, uint64(0)),
	}
}

func (s *settingsState) installEffects() {
	s.cx.Effect(func() {
		if s.app.settingsOpen.Get() {
			s.cx.Untrack(func() {
				s.openProfile()
				s.resetStorageUsage()
				s.resetSystemFonts()
			})
		}
	})
	s.installSubpageNavigation()
	s.installSectionEffects()
}

func (s *settingsState) closePopup() {
	s.closeProfile()
	s.compactShowPage.Set(false)
	s.app.settingsOpen.Set(false)
}

func (a *App) settingsDialog(cx *core.Scope, onClosed func()) core.Node {
	a.threePID.bindSettings(cx)
	s := newSettingsState(cx, a)
	s.installEffects()
	singlePane := core.NewMemo(cx, s.singlePaneLayout)
	change := s.subpageNav.OnOpenChange(s.closePopup)

	return a.adwPopup(cx, adwPopupSpec{
		Open: a.settingsOpen.Get,
		OnOpenChange: func(open bool, reason base.Reason) {
			if open {
				a.settingsOpen.Set(true)
				return
			}
			if reason == base.ReasonCancel {
				if s.subpageNav.CanPop() {
					defer s.resetSubpageState()
				} else if s.backToSections() {
					return
				}
			}
			change(false, reason)
		},
		OnClosed:         onClosed,
		OnBack:           s.back,
		LabelFunc:        func() string { return locales.SidebarAccountSettings(cx) },
		Width:            uiPt(680),
		Height:           uiPt(520),
		Immersive:        true,
		CustomMobileBack: true,
		MobileFullScreen: true,
		Body: []core.Node{core.Show{
			When: singlePane.Get,
			Then: s.singlePaneBody,
			Else: s.splitPaneBody,
		}},
	})
}

type settingsSection struct {
	key   string
	label func(locales.Messages) string
	icon  func() *core.SVG
	page  func(*settingsState, *core.Scope) core.Node
	// developer sections are listed only in developer mode.
	developer bool
	// header sections open from the identity header instead of a list row.
	header bool
}

var settingsSections = []settingsSection{
	{key: "profile", label: locales.Messages.SettingsTabProfile, icon: lucide.User, page: (*settingsState).profilePage, header: true},
	{key: "general", label: locales.Messages.SettingsTabGeneral, icon: lucide.SlidersHorizontal, page: (*settingsState).generalPage},
	{key: "interface", label: locales.Messages.SettingsTabInterface, icon: lucide.Palette, page: (*settingsState).interfacePage},
	{key: "account", label: locales.Messages.SettingsTabAccount, icon: lucide.UserCog, page: (*settingsState).accountPage},
	{key: "stickers", label: locales.Messages.SettingsTabStickers, icon: lucide.Sticker, page: (*settingsState).stickersPage},
	{key: "voice", label: locales.Messages.SettingsTabVoice, icon: lucide.Mic, page: (*settingsState).voicePage},
	{key: "notifications", label: locales.Messages.SettingsTabNotifications, icon: lucide.Bell, page: (*settingsState).notificationsPage},
	{key: "privacy", label: locales.Messages.SettingsTabPrivacy, icon: lucide.Shield, page: (*settingsState).privacyPage},
	{key: "storage", label: locales.Messages.SettingsTabStorage, icon: lucide.HardDrive, page: (*settingsState).storagePage},
	{key: "development", label: locales.Messages.SettingsTabDevelopment, icon: lucide.Code, page: (*settingsState).developmentPage, developer: true},
	{key: "about", label: locales.Messages.SettingsTabAbout, icon: lucide.Info, page: (*settingsState).aboutPage},
}

func (s *settingsState) sectionPage(cx *core.Scope) core.Node {
	// A deep link can change the target without changing the mounted section.
	section := core.NewMemo(cx, s.activeSection)
	return core.Dynamic(func(cx *core.Scope) core.Node {
		key := section.Get()
		for _, def := range settingsSections {
			if def.key != key {
				continue
			}
			build := func(cx *core.Scope) core.Node { return def.page(s, cx) }
			if key == "stickers" {
				return core.Func(build)
			}
			// Each section owns its scroll offset. Mount the page outside the route observer.
			return core.Scroll{
				TestID:   "settings-scroll-" + key,
				Style:    core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{core.Func(build)},
			}
		}
		return nil
	})
}

func (s *settingsState) subpageContent(cx *core.Scope, key string) core.Node {
	scroll := func(page core.Node) core.Node {
		return core.Scroll{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{page}}
	}
	switch key {
	case "":
		return s.sectionPage(cx)
	case subpageMatrixEncryption:
		return s.matrixEncryptionPage(cx)
	case subpageCredentialStorage:
		return s.credentialStoragePage(cx)
	case subpageDataEncryption:
		return s.dataEncryptionPage(cx)
	case "translation":
		return scroll(s.translationPage(cx))
	case "translation-service":
		return s.translationServicePage(cx)
	case "transcription":
		return scroll(s.transcriptionPage(cx))
	case "transcription-models":
		return s.transcriptionModelsPage(cx)
	case "devices":
		return scroll(s.devicesPage(cx))
	case "server":
		return scroll(s.app.serverInfoPage(cx, s.serverView))
	case subpagePackPreview:
		return s.packPreviewPage(cx)
	case "licenses":
		return scroll(s.licensesPage(cx))
	case subpageFontInterface, subpageFontChat, subpageFontMonospace:
		return s.fontPickerPage(cx)
	case "license-detail":
		return s.licenseDetailPage(cx)
	case "storage-chats":
		return s.storageChatsPage(cx)
	case "storage-history-chats":
		return s.storageHistoryChatsPage(cx)
	case subpageMediaFormats:
		return s.mediaFormatsPage(cx)
	}
	return nil
}
