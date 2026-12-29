// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"

	"crychic/internal/locales"
	"crychic/internal/matrix"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"
)

type modalEntry struct {
	back func()
}

type modalStack struct {
	activeModals *core.Signal[[]*modalEntry]
}

var activeModalHostKey = core.NewKey[*modalStack]("crychic.active-modals", nil)

func (s *modalStack) trackActiveModal(cx *core.Scope, open func() bool, back func()) {
	if s == nil || open == nil {
		return
	}
	// A dialog can reopen during its exit without remounting. Only a change
	// in visibility, not a change of target, should move it up the stack.
	entry := &modalEntry{back: back}
	visible := core.NewMemo(cx, open)
	cx.Effect(func() {
		if !visible.Get() {
			return
		}
		s.activeModals.Set(slices.Concat(s.activeModals.GetUntracked(), []*modalEntry{entry}))
		cx.Cleanup(func() {
			stack := s.activeModals.GetUntracked()
			if index := slices.Index(stack, entry); index >= 0 {
				s.activeModals.Set(slices.Concat(stack[:index], stack[index+1:]))
			}
		})
	})
}

func (s *modalStack) hasActiveModal() bool {
	return s != nil && len(s.activeModals.Get()) > 0
}

func (s *modalStack) hasActiveModalUntracked() bool {
	return s != nil && len(s.activeModals.GetUntracked()) > 0
}

func (s *modalStack) handleActiveModalBack() bool {
	if s == nil {
		return false
	}
	stack := s.activeModals.GetUntracked()
	if len(stack) == 0 {
		return false
	}
	stack[len(stack)-1].back()
	return true
}

type modalState struct {
	*modalStack
	modalHost          *modalHost
	identityServer     identityServerState
	threePID           threePIDState
	account            accountState
	ownDevices         ownDevicesState
	createRoom         *createRoomSession
	globalSearchOpen   *core.Signal[bool]
	globalSearchBlocks *core.Signal[[]paletteBlock]
	globalSearchMode   *core.Signal[paletteMode]
	globalSearchQuery  *core.Signal[string]
	settingsOpen       *core.Signal[bool]
	settingsTab        *core.Signal[string]
	settingsShowPage   *core.Signal[bool]
	// settingsReveal is the title of the settings row to reveal once its
	// page shows.
	settingsReveal  *core.Signal[string]
	lightbox        *core.Signal[*lightboxTarget]
	lightboxOrigin  *core.Signal[*lightboxOrigin] // thumbnail the open lightbox grew out of
	detailsRoom     *core.Signal[id.RoomID]
	detailsData     *core.Signal[*matrix.RoomDetails]
	roomDetailsNav  *dialogNav[detailsPage]
	detailsNav      *base.Nav[detailsPage] // Same stack for the page actions in details_pages.go.
	detailsNavRoom  id.RoomID
	userDetailsID   *core.Signal[id.UserID]
	userDetailsData *core.Signal[*matrix.UserDetails]
	unignoringUser  *core.Signal[id.UserID]
	// userEncRefresh bumps when out-of-band verification (such as NFC) finishes
	// so an open user details card reloads its encryption status.
	userEncRefresh *core.Signal[uint64]
}

func newModalState(cx *core.Scope) modalState {
	var a modalState
	// Root dialogs survive an account switch; only the account dialogs remount.
	cx.Run(func() {
		a.modalStack = activeModalHostKey.Use(cx)
		if a.modalStack == nil {
			a.modalStack = &modalStack{
				activeModals: core.NewSignalFunc(cx, []*modalEntry(nil), slices.Equal[[]*modalEntry]),
			}
			activeModalHostKey.Provide(cx, a.modalStack)
		}
		a.modalHost = newModalHost(cx)
	})
	a.globalSearchOpen = core.NewSignal(cx, false)
	a.globalSearchBlocks = core.NewSignalFunc(cx, []paletteBlock(nil), slices.Equal[[]paletteBlock])
	a.globalSearchMode = core.NewSignal(cx, paletteAll)
	a.globalSearchQuery = core.NewSignal(cx, "")
	a.settingsOpen = core.NewSignal(cx, false)
	a.settingsTab = core.NewSignal(cx, "profile")
	a.settingsShowPage = core.NewSignal(cx, false)
	a.settingsReveal = core.NewSignal(cx, "")
	a.lightbox = core.NewSignal[*lightboxTarget](cx, nil)
	a.lightboxOrigin = core.NewSignal[*lightboxOrigin](cx, nil)
	a.detailsRoom = core.NewSignal[id.RoomID](cx, "")
	a.detailsData = core.NewSignal[*matrix.RoomDetails](cx, nil)
	// The caller can select a subpage before the lazy dialog mounts.
	a.roomDetailsNav = newDialogNav(cx, detailsPageMain)
	a.detailsNav = a.roomDetailsNav.stack
	a.userDetailsID = core.NewSignal[id.UserID](cx, "")
	a.userDetailsData = core.NewSignal[*matrix.UserDetails](cx, nil)
	a.userEncRefresh = core.NewSignal(cx, uint64(0))
	a.unignoringUser = core.NewSignal[id.UserID](cx, "")
	a.ownDevices = newOwnDevicesState(cx)
	a.account = newAccountState(cx)
	a.threePID = newThreePIDState(cx)
	a.identityServer = newIdentityServerState(cx)
	return a
}

// accountDialogs hosts all account-scoped dialogs dynamically on modalHost so
// zero dialog controllers mount at startup and each disposes its scope on close.
func (a *App) accountDialogs(cx *core.Scope) core.Node {
	modalHostKey.Provide(cx, a.modalHost)
	a.bindGlobalSearchShortcuts(cx)
	a.bindRightPanePopups(cx)
	bindLazyModal(a, cx, "global-search", a.globalSearchOpen.Get, a.globalSearchDialog)
	bindLazyModal(a, cx, "settings", a.settingsOpen.Get, a.settingsDialog)
	bindLazyModal(a, cx, "room-details", func() bool { return a.detailsRoom.Get() != "" }, a.detailsDialog)
	bindLazyModal(a, cx, "user-details", func() bool { return a.userDetailsID.Get() != "" }, a.userDetailsDialog)
	bindLazyModal(a, cx, "lightbox", func() bool { return a.lightbox.Get() != nil }, a.imageLightboxDialog)
	return a.modalHost.Node(cx)
}

func (a *App) bindRightPanePopups(cx *core.Scope) {
	cx.Effect(func() {
		pane := ""
		if a.rightPopup != nil {
			pane = a.rightPopup.Get()
		}
		allows := a.allowsRightPane()
		cx.Untrack(func() {
			for _, name := range []string{"members", "attachments", "threads"} {
				if allows || pane != name {
					a.dismissModal("right-pane-" + name)
				}
			}
			if allows || pane == "" {
				return
			}
			a.presentRightPanePopup(pane)
		})
	})
}

func (a *App) presentRightPanePopup(pane string) {
	key := "right-pane-" + pane
	presentPopup(a, key, struct{}{}, func(cx *core.Scope, _ func() struct{}, dismiss func()) adwPopupSpec {
		spec := adwPopupSpec{
			OnOpenChange: func(open bool, _ base.Reason) {
				if !open {
					if a.rightPopup != nil && a.rightPopup.GetUntracked() == pane {
						a.rightPopup.Set("")
					}
					dismiss()
				}
			},
			MobileFullScreen: true,
		}
		switch pane {
		case "members":
			spec.TitleFunc = func() string { return locales.MembersTitle(cx) }
			spec.Width = uiPt(340)
			spec.Height = uiPt(520)
			spec.Body = a.memberListChildren(cx, true)
		case "attachments":
			spec.TitleFunc = func() string { return locales.AttachTitle(cx) }
			spec.Width = uiPt(460)
			spec.Height = uiPt(540)
			spec.Body = a.attachmentsPaneBody(cx, func() core.Points { return uiPt(138) })
		case "threads":
			spec.TitleFunc = func() string { return locales.ThreadsTitle(cx) }
			spec.Width = uiPt(460)
			spec.Height = uiPt(540)
			spec.Body = []core.Node{a.threadsPaneBody(cx)}
		}
		return spec
	})
}
