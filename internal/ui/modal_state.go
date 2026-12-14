// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"crychic/internal/matrix"
	"crychic/internal/state"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"
)

// modalState holds the open state and targets of App dialogs.
type modalState struct {
	createRoomOpen   *core.Signal[bool]
	createRoomTarget *core.Signal[createRoomTarget]
	// createRoomPending is true while a creation runs or waits to be opened.
	createRoomPending *core.Signal[bool]
	// spaceLinkTarget is what the open dialog adds to spaces.
	spaceLinkTarget    *core.Signal[spaceLinkTarget]
	globalSearchOpen   *core.Signal[bool]
	globalSearchScopes *core.Signal[[]searchScopeRef]
	globalSearchMode   *core.Signal[paletteMode]
	globalSearchQuery  *core.Signal[string]
	settingsOpen       *core.Signal[bool]
	settingsTab        *core.Signal[string]
	// settingsReveal is the title of the settings row to reveal once its
	// page shows.
	settingsReveal   *core.Signal[string]
	loginProxyOpen   *core.Signal[bool]
	loginProxyTarget *core.Signal[string]
	downloadsOpen    *core.Signal[bool]
	// changePasswordOpen is true while the password dialog is open.
	changePasswordOpen *core.Signal[bool]
	// deactivateOpen is true while the account deactivation dialog is open.
	deactivateOpen *core.Signal[bool]
	deleteTarget   *core.Signal[*state.Message]
	// endPollTarget is the poll whose end is being confirmed.
	endPollTarget    *core.Signal[*state.Message]
	forwardTarget    *core.Signal[*forwardRequest]
	leaveRoomTarget  *core.Signal[id.RoomID]
	forgetRoomTarget *core.Signal[id.RoomID]
	// removeSpaceChildTarget is the room the Remove from Space dialog asks about.
	removeSpaceChildTarget *core.Signal[spaceChildRemoval]
	sendLaterTarget        *core.Signal[*sendLaterRequest]
	createPollTarget       *core.Signal[*createPollRequest]
	scheduledListTarget    *core.Signal[*scheduledListRequest]
	blockInviteRoom        *core.Signal[id.RoomID]
	msgPropsData           *core.Signal[*matrix.MessageSource]
	// stateChangeTarget is the status whose state change list is open.
	stateChangeTarget *core.Signal[*state.Message]
	sourceDoc         *core.Signal[*sourceDoc]
	// serverDetailsName is the remote server whose details are open.
	serverDetailsName        *core.Signal[string]
	roomSourceTarget         *core.Signal[*roomSourceTarget]
	lightbox                 *core.Signal[*lightboxTarget]
	detailsRoom              *core.Signal[id.RoomID]
	detailsData              *core.Signal[*matrix.RoomDetails]
	detailsPage              *core.Signal[detailsPage]
	imagePackImport          *core.Signal[*imagePackImportRequest]
	imagePackUploads         *core.Signal[map[imagePackUploadKey]*imagePackUpload]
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
	recoveryAction           *core.Signal[recoveryAction]
	ignoreTarget             *core.Signal[id.UserID]
	unignoringUser           *core.Signal[id.UserID]
	linkConfirmTarget        *core.Signal[linkConfirm]
}
