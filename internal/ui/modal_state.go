// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"

	"crychic/internal/matrix"
	"crychic/internal/state"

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
	visible := core.NewMemo(cx, open)
	cx.Effect(func() {
		if !visible.Get() {
			return
		}
		entry := &modalEntry{back: back}
		s.activeModals.Set(slices.Concat(s.activeModals.GetUntracked(), []*modalEntry{entry}))
		cx.Cleanup(func() {
			stack := s.activeModals.GetUntracked()
			index := slices.Index(stack, entry)
			s.activeModals.Set(slices.Concat(stack[:index], stack[index+1:]))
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
	if !s.hasActiveModalUntracked() {
		return false
	}
	stack := s.activeModals.GetUntracked()
	stack[len(stack)-1].back()
	return true
}

type modalState struct {
	*modalStack
	identityServer   identityServerState
	threePID         threePIDState
	account          accountState
	ownDevices       ownDevicesState
	createRoomOpen   *core.Signal[bool]
	createRoomTarget *core.Signal[createRoomTarget]
	// createRoomPending is true while a creation runs or waits to be opened.
	createRoomPending *core.Signal[bool]
	// spaceLinkTarget is what the open dialog adds to spaces.
	spaceLinkTarget    *core.Signal[spaceLinkTarget]
	globalSearchOpen   *core.Signal[bool]
	globalSearchBlocks *core.Signal[[]paletteBlock]
	globalSearchMode   *core.Signal[paletteMode]
	globalSearchQuery  *core.Signal[string]
	settingsOpen       *core.Signal[bool]
	settingsTab        *core.Signal[string]
	settingsShowPage   *core.Signal[bool]
	// settingsReveal is the title of the settings row to reveal once its
	// page shows.
	settingsReveal *core.Signal[string]
	// changePasswordOpen is true while the password dialog is open.
	changePasswordOpen *core.Signal[bool]
	// loginTokenOpen is true while the dialog with a code for logging in on
	// another device is open.
	loginTokenOpen *core.Signal[bool]
	// reloginOpen is true while the sign-in-again dialog is open.
	reloginOpen *core.Signal[bool]
	// guestUpgradeOpen is true while the guest account upgrade dialog is open.
	guestUpgradeOpen *core.Signal[bool]
	// deactivateOpen is true while the account deactivation dialog is open.
	deactivateOpen     *core.Signal[bool]
	removeLockedTarget *core.Signal[*removeLockedTarget]

	// logoutOpen is true while the dialog confirming logout from this device is open.
	logoutOpen *core.Signal[bool]
	// logoutAllOpen is true while the dialog that signs every session out is open.
	logoutAllOpen *core.Signal[bool]
	deleteTarget  *core.Signal[*state.Message]
	// endPollTarget is the poll whose end is being confirmed.
	endPollTarget       *core.Signal[*state.Message]
	forwardTarget       *core.Signal[*forwardRequest]
	incomingShareTarget *core.Signal[*incomingShareRequest]
	leaveRoomTarget     *core.Signal[id.RoomID]
	roomUpgradeTarget   *core.Signal[*roomUpgradeRequest]
	trustNewKeyTarget   *core.Signal[*trustNewKeyRequest]
	forgetRoomTarget    *core.Signal[id.RoomID]
	// removeSpaceChildTarget is the room the Remove from Space dialog asks about.
	removeSpaceChildTarget *core.Signal[spaceChildRemoval]
	sendLaterTarget        *core.Signal[*sendLaterRequest]
	createPollTarget       *core.Signal[*createPollRequest]
	scheduledListTarget    *core.Signal[*scheduledListRequest]
	blockInviteRoom        *core.Signal[id.RoomID]
	inviteListOpen         *core.Signal[bool]
	msgPropsData           *core.Signal[*matrix.MessageSource]
	userPropsID            *core.Signal[id.UserID]
	// stateChangeTarget is the status whose state change list is open.
	stateChangeTarget *core.Signal[*state.Message]
	sourceDoc         *core.Signal[*sourceDoc]
	// serverDetailsName is the remote server whose details are open.
	serverDetailsName        *core.Signal[string]
	callStatsOpen            *core.Signal[bool]
	roomSourceTarget         *core.Signal[*roomSourceTarget]
	accountDataSourceTarget  *core.Signal[*accountDataSourceTarget]
	roomAccountDataTarget    *core.Signal[*roomAccountDataSourceTarget]
	lightbox                 *core.Signal[*lightboxTarget]
	lightboxOrigin           *core.Signal[*lightboxOrigin] // thumbnail the open lightbox grew out of
	detailsRoom              *core.Signal[id.RoomID]
	detailsData              *core.Signal[*matrix.RoomDetails]
	detailsNav               *base.Nav[detailsPage]
	detailsNavRoom           id.RoomID
	detailsPage              *core.Memo[detailsPage]
	imagePackImport          *core.Signal[*imagePackImportRequest]
	imagePackAction          *core.Signal[*imagePackAction]
	imagePackPreview         *core.Signal[*imagePackPreviewTarget]
	userDetailsID            *core.Signal[id.UserID]
	userDetailsData          *core.Signal[*matrix.UserDetails]
	saveEmojiTarget          *core.Signal[*saveEmojiTarget]
	pinnedOpen               *core.Signal[bool]
	inviteRoomTarget         *core.Signal[id.RoomID]
	modActionTarget          *core.Signal[*moderationTarget]
	powerLevelTarget         *core.Signal[*powerLevelEditTarget]
	bannedRoomTarget         *core.Signal[id.RoomID]
	knockRoomTarget          *core.Signal[id.RoomID]
	pendingInvitesRoomTarget *core.Signal[id.RoomID]
	reportTarget             *core.Signal[*reportTarget]
	roomKeysAction           *core.Signal[*roomKeysAction]
	localEncryptionAction    *core.Signal[*localEncryptionAction]
	passphraseAction         *core.Signal[passphraseVaultActionKind]
	recoveryAction           *core.Signal[recoveryAction]
	ignoreTarget             *core.Signal[id.UserID]
	unignoringUser           *core.Signal[id.UserID]
	linkConfirmTarget        *core.Signal[linkConfirm]
	// shareQRTarget is the user or room whose share QR code is open.
	shareQRTarget *core.Signal[*shareQR]
	// scannedText is a scanned code that names no Matrix user or room.
	scannedText *core.Signal[string]
	// nfcTapOpen controls the NFC tap-to-share and verify page on Android.
	nfcTapOpen *core.Signal[bool]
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
	})
	a.createRoomOpen = core.NewSignal(cx, false)
	a.createRoomTarget = core.NewSignal(cx, createRoomTarget{})
	a.createRoomPending = core.NewSignal(cx, false)
	a.spaceLinkTarget = core.NewSignal(cx, spaceLinkTarget{})
	a.globalSearchOpen = core.NewSignal(cx, false)
	a.globalSearchBlocks = core.NewSignalFunc(cx, []paletteBlock(nil), slices.Equal[[]paletteBlock])
	a.globalSearchMode = core.NewSignal(cx, paletteAll)
	a.globalSearchQuery = core.NewSignal(cx, "")
	a.settingsOpen = core.NewSignal(cx, false)
	a.settingsTab = core.NewSignal(cx, "profile")
	a.settingsShowPage = core.NewSignal(cx, false)
	a.settingsReveal = core.NewSignal(cx, "")
	a.deleteTarget = core.NewSignal[*state.Message](cx, nil)
	a.endPollTarget = core.NewSignal[*state.Message](cx, nil)
	a.forwardTarget = core.NewSignal[*forwardRequest](cx, nil)
	a.incomingShareTarget = core.NewSignal[*incomingShareRequest](cx, nil)
	a.leaveRoomTarget = core.NewSignal[id.RoomID](cx, "")
	a.roomUpgradeTarget = core.NewSignal[*roomUpgradeRequest](cx, nil)
	a.trustNewKeyTarget = core.NewSignal[*trustNewKeyRequest](cx, nil)
	a.forgetRoomTarget = core.NewSignal[id.RoomID](cx, "")
	a.removeSpaceChildTarget = core.NewSignal(cx, spaceChildRemoval{})
	a.sendLaterTarget = core.NewSignal[*sendLaterRequest](cx, nil)
	a.createPollTarget = core.NewSignal[*createPollRequest](cx, nil)
	a.scheduledListTarget = core.NewSignal[*scheduledListRequest](cx, nil)
	a.blockInviteRoom = core.NewSignal[id.RoomID](cx, "")
	a.inviteListOpen = core.NewSignal(cx, false)
	a.msgPropsData = core.NewSignal[*matrix.MessageSource](cx, nil)
	a.userPropsID = core.NewSignal[id.UserID](cx, "")
	a.stateChangeTarget = core.NewSignal[*state.Message](cx, nil)
	a.sourceDoc = core.NewSignal[*sourceDoc](cx, nil)
	a.serverDetailsName = core.NewSignal(cx, "")
	a.callStatsOpen = core.NewSignal(cx, false)
	a.roomSourceTarget = core.NewSignal[*roomSourceTarget](cx, nil)
	a.accountDataSourceTarget = core.NewSignal[*accountDataSourceTarget](cx, nil)
	a.roomAccountDataTarget = core.NewSignal[*roomAccountDataSourceTarget](cx, nil)
	a.lightbox = core.NewSignal[*lightboxTarget](cx, nil)
	a.lightboxOrigin = core.NewSignal[*lightboxOrigin](cx, nil)
	a.detailsRoom = core.NewSignal[id.RoomID](cx, "")
	a.imagePackImport = core.NewSignal[*imagePackImportRequest](cx, nil)
	a.imagePackAction = core.NewSignal[*imagePackAction](cx, nil)
	a.imagePackPreview = core.NewSignal[*imagePackPreviewTarget](cx, nil)
	a.detailsData = core.NewSignal[*matrix.RoomDetails](cx, nil)
	detailsNav := base.NewNav(cx, detailsPageMain)
	a.detailsNav = detailsNav
	a.detailsPage = core.NewMemo(cx, func() detailsPage {
		routes := detailsNav.Routes()
		if len(routes) == 0 {
			return detailsPageMain
		}
		return routes[len(routes)-1]
	})
	a.userDetailsID = core.NewSignal[id.UserID](cx, "")
	a.userDetailsData = core.NewSignal[*matrix.UserDetails](cx, nil)
	a.saveEmojiTarget = core.NewSignal[*saveEmojiTarget](cx, nil)
	a.pinnedOpen = core.NewSignal(cx, false)
	a.inviteRoomTarget = core.NewSignal[id.RoomID](cx, "")
	a.modActionTarget = core.NewSignal[*moderationTarget](cx, nil)
	a.powerLevelTarget = core.NewSignal[*powerLevelEditTarget](cx, nil)
	a.bannedRoomTarget = core.NewSignal[id.RoomID](cx, "")
	a.knockRoomTarget = core.NewSignal[id.RoomID](cx, "")
	a.pendingInvitesRoomTarget = core.NewSignal[id.RoomID](cx, "")
	a.reportTarget = core.NewSignal[*reportTarget](cx, nil)
	a.roomKeysAction = core.NewSignal[*roomKeysAction](cx, nil)
	a.localEncryptionAction = core.NewSignal[*localEncryptionAction](cx, nil)
	a.passphraseAction = core.NewSignal(cx, passphraseVaultActionKind(0))
	a.recoveryAction = core.NewSignal(cx, recoveryActionNone)
	a.ignoreTarget = core.NewSignal[id.UserID](cx, "")
	a.linkConfirmTarget = core.NewSignal(cx, linkConfirm{})
	a.shareQRTarget = core.NewSignal[*shareQR](cx, nil)
	a.scannedText = core.NewSignal(cx, "")
	a.nfcTapOpen = core.NewSignal(cx, false)
	a.userEncRefresh = core.NewSignal(cx, uint64(0))
	a.unignoringUser = core.NewSignal[id.UserID](cx, "")
	a.ownDevices = newOwnDevicesState(cx)
	a.account = newAccountState(cx)
	a.threePID = newThreePIDState(cx)
	a.identityServer = newIdentityServerState(cx)
	a.changePasswordOpen = core.NewSignal(cx, false)
	a.loginTokenOpen = core.NewSignal(cx, false)
	a.reloginOpen = core.NewSignal(cx, false)
	a.guestUpgradeOpen = core.NewSignal(cx, false)
	a.deactivateOpen = core.NewSignal(cx, false)
	a.removeLockedTarget = core.NewSignal[*removeLockedTarget](cx, nil)
	a.logoutOpen = core.NewSignal(cx, false)
	a.logoutAllOpen = core.NewSignal(cx, false)
	return a
}

func (a *App) accountDialogs(cx *core.Scope) core.Node {
	return core.Group{
		a.globalSearchDialog(cx),
		a.createRoomDialog(cx),
		a.spaceLinkDialog(cx),
		a.inviteUserDialog(cx),
		a.settingsDialog(cx),
		a.clearHistoryConfirmDialog(cx),
		a.roomKeysDialog(cx),
		a.localEncryptionDialog(cx),
		a.passphraseVaultDialog(cx),
		a.deviceDetailsDialog(cx),
		a.deviceSignOutDialog(cx),
		a.membersDialog(cx),
		a.attachmentsDialog(cx),
		a.threadsDialog(cx),
		a.detailsDialog(cx),
		a.imagePackImportDialog(cx),
		a.imagePackActionDialog(cx),
		a.imagePackPreviewDialog(cx),
		a.roomSourceDialog(cx),
		a.accountDataSourceDialog(cx),
		a.roomAccountDataSourceDialog(cx),
		a.pinnedMessagesDialog(cx),
		a.leaveRoomDialog(cx),
		a.roomUpgradeDialog(cx),
		a.trustNewKeyDialog(cx),
		a.forgetRoomDialog(cx),
		a.removeSpaceChildDialog(cx),
		a.blockInviterDialog(cx),
		a.inviteListDialog(cx),
		a.moderationConfirmDialog(cx),
		a.powerLevelDialog(cx),
		a.ignoreUserConfirmDialog(cx),
		a.linkConfirmDialog(cx),
		a.shareQRDialog(cx),
		a.scannedTextDialog(cx),
		a.nfcTapDialog(cx),
		a.bannedMembersDialog(cx),
		a.knockRequestsDialog(cx),
		a.pendingInvitesDialog(cx),
		a.reportDialog(cx),
		a.deleteMessageDialog(cx),
		a.endPollDialog(cx),
		a.forwardDialog(cx),
		a.incomingShareDialog(cx),
		a.messagePropertiesDialog(cx),
		a.userPropertiesDialog(cx),
		a.stateChangeDialog(cx),
		a.sourceDialog(cx),
		a.saveCustomEmojiDialog(cx),
		a.userDetailsDialog(cx),
		a.serverDetailsDialog(cx),
		a.callStatsDialog(cx),
		a.imageLightboxDialog(cx),
		a.changePasswordDialog(cx),
		a.loginTokenDialog(cx),
		a.reloginDialog(cx),
		a.guestUpgradeDialog(cx),
		a.addThreePIDDialog(cx),
		a.removeThreePIDDialog(cx),
		a.bindThreePIDDialog(cx),
		a.identityConnectDialog(cx),
		a.identityTermsDialog(cx),
		a.removeLockedAccountDialog(cx),
		a.logoutDialog(cx),
		a.logoutAllDialog(cx),
		a.deactivateDialog(cx),
		a.recoveryDialog(cx),
		a.sendLaterDialog(cx),
		a.createPollDialog(cx),
		a.scheduledListDialog(cx),
	}
}
