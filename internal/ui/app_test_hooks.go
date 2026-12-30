// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/matrix/calls"
	"crychic/internal/matrix/media"
	"crychic/internal/matrix/roomstate"
	"crychic/internal/matrix/trust"
	"crychic/internal/matrix/uia"
	"crychic/internal/mxrich"
	"crychic/internal/netproxy"
	"crychic/internal/state"
)

type roomTestHooks struct {
	createRoomHook func(context.Context, matrix.CreateRoomOptions) (id.RoomID, error)
	// canEditSpaceChildrenHook replaces the space permission check in tests.
	canEditSpaceChildrenHook  func(id.RoomID) bool
	addSpaceChildHook         func(ctx context.Context, spaceID, childID id.RoomID, admitMembers bool) error
	removeSpaceChildHook      func(ctx context.Context, spaceID, childID id.RoomID, revokeMembers bool) error
	canRevokeSpaceMembersHook func(roomID, spaceID id.RoomID) bool
	moveSpaceChildHook        func(ctx context.Context, spaceID, childID id.RoomID, delta int) error
	// markSpaceReadFn replaces the Matrix call in tests.
	markSpaceReadFn        func(context.Context, id.RoomID) (matrix.SpaceReadResult, error)
	setRoomNotifyLevelFn   func(ctx context.Context, roomID id.RoomID, level state.RoomNotifyLevel) error
	roomToggleRemoteFn     func(ctx context.Context, roomID id.RoomID, t roomToggle, on bool) error
	roomSettingsHooks      *roomSettingsTestHooks
	roomProfileHooks       *roomProfileTestHooks
	roomSummaryFn          func(ctx context.Context, target string, via []string) (*state.SpaceChildRoom, error)
	roomJoinRuleFn         func(roomID id.RoomID) event.JoinRule
	leaveRoomFn            func(ctx context.Context, roomID id.RoomID) error
	leaveAndForgetRoomFn   func(ctx context.Context, roomID id.RoomID) error
	forgetRoomFn           func(ctx context.Context, roomID id.RoomID) error
	joinRoomFn             func(ctx context.Context, target string, via []string) (id.RoomID, error)
	getRoomSourceFn        func(ctx context.Context, roomID id.RoomID) (*matrix.RoomSource, error)
	getRoomAccountDataFn   func(ctx context.Context, roomID id.RoomID) (*matrix.AccountDataSource, error)
	reorderTopLevelSpaceFn func(ctx context.Context, spaceID id.RoomID, toIndex int) error
}

type peopleTestHooks struct {
	knockHooks             *knockTestHooks
	thirdPartyInviteHooks  *thirdPartyInviteTestHooks
	inviteTargetFn         func(ctx context.Context, roomID id.RoomID, target, locale string) error
	historySharingFn       func(roomID id.RoomID) matrix.HistorySharing
	acceptInviteFn         func(ctx context.Context, roomID id.RoomID) error
	rejectInviteFn         func(ctx context.Context, roomID id.RoomID) error
	rejectInviteAndBlockFn func(ctx context.Context, roomID id.RoomID) error
	setBlockInvitesFn      func(ctx context.Context, block bool) error
	ignoreUserFn           func(ctx context.Context, userID id.UserID) error
	unignoreUserFn         func(ctx context.Context, userID id.UserID) error
	mutualRoomsFn          func(ctx context.Context, userID id.UserID) (*matrix.MutualRoomsResult, error)
	// adminWhoisFn replaces matrix.Service.AdminWhois in tests.
	adminWhoisFn        func(ctx context.Context, userID id.UserID) ([]matrix.WhoisSession, bool, error)
	getUserProfileFn    func(ctx context.Context, userID id.UserID, roomID id.RoomID) (matrix.UserProfile, error)
	getUserPropertiesFn func(ctx context.Context, userID id.UserID) (string, error)
	kickUserFn          func(ctx context.Context, roomID id.RoomID, userID id.UserID, reason string, redactEvents bool) error
	banUserFn           func(ctx context.Context, roomID id.RoomID, userID id.UserID, reason string, redactEvents bool) error
	// accountModerationAPI replaces the server for locking and suspending accounts in tests.
	accountModerationAPI accountModerationBackend
}

type messageTestHooks struct {
	// reloadTimelineFn replaces the Matrix call in tests.
	reloadTimelineFn  func(context.Context, id.RoomID) error
	reactionDetailsFn func(roomID id.RoomID, eventID id.EventID, key string) matrix.ReactionDetails
	pinMessageFn      func(ctx context.Context, roomID id.RoomID, eventID id.EventID, pin bool) error
	// historyPreviewFn replaces matrix.Service.PreviewRoomHistory in tests.
	historyPreviewFn func(ctx context.Context, roomID id.RoomID, from string) (*matrix.HistoryPreview, error)
	// eventContextPreviewFn replaces matrix.Service.PreviewRoomEventContext in tests.
	eventContextPreviewFn func(ctx context.Context, roomID id.RoomID, eventID id.EventID) (*matrix.HistoryPreview, error)
	jumpToDateFn          func(ctx context.Context, roomID id.RoomID, day time.Time) (id.EventID, error)
	composerSendHook      composerSender
	voiceSendHook         voiceSender
	// canSendInRoomFn stands in for the room's send-message power level in tests.
	canSendInRoomFn func(roomID id.RoomID) bool
	// sendPollFn and canCreatePollFn stand in for the homeserver in tests.
	sendPollFn        func(ctx context.Context, roomID id.RoomID, draft matrix.PollDraft, rel matrix.Relation) error
	canCreatePollFn   func(roomID id.RoomID) bool
	scheduleTextFn    func(ctx context.Context, roomID id.RoomID, text string, rel matrix.Relation, previews []*event.BeeperLinkPreview, at time.Time) error
	scheduledActionFn func(ctx context.Context, action scheduledAction, roomID id.RoomID, delayID id.DelayID) error
	forwardSendableFn func(ctx context.Context, roomID id.RoomID, evtTypes []string) bool
	forwardMessagesFn func(ctx context.Context, to, from id.RoomID, events []id.EventID) error
	sendSharedFileFn  func(ctx context.Context, to id.RoomID, file *shareFileRequest) error
	// botCommandsFn replaces the room state's BotCommands in tests.
	botCommandsFn func(id.RoomID) []roomstate.BotCommand
}

type runtimeTestHooks struct {
	// nfcSupportedOverride replaces nfc.Supported in UI tests.
	nfcSupportedOverride func(*core.Scope) bool
	systemFontsLoader    func() []core.SystemFontFamily
	testProxyConnFn      func(ctx context.Context, prefs config.ProxyPrefs, password, targetURL string) netproxy.TestResult
	mediaPreviewHook     mediaPreviewPolicy
	urlPreviewHook       urlPreviewService
	// mediaMgrFn overrides a.matrix.Media() in tests.
	mediaMgrFn func() *media.Manager
	// voiceFileFn replaces MediaManager.MediaFile in tests.
	voiceFileFn func(ctx context.Context, ref media.FileRef) (string, error)
	// videoFileFn replaces MediaManager.MediaFile for videoStage in tests.
	videoFileFn func(ctx context.Context, ref media.FileRef) (string, error)
	// audioOutputFn replaces audio.NewOutput in headless tests where pull
	// PCM output is unavailable.
	audioOutputFn          func(cx *core.Scope, cfg audio.OutputConfig) (audioOutput, error)
	serverCapsFn           func() matrix.ServerCapabilities
	rtcSupportFn           func() calls.RTCSupport
	fetchServerInfoFn      func(ctx context.Context, serverName string) (matrix.ServerInfo, error)
	detectSystemTimeZoneFn func() string
	nowFn                  func() time.Time
	fetchSchemeBytesFn     func(ctx context.Context, mxc id.ContentURIString, encFile *event.EncryptedFileInfo, maxBytes int64) ([]byte, error)
	// connOverride replaces the active account's connection in tests.
	connOverride connService
	// Optional hook used in tests to supply MSC2545 custom emoji packs without a live DB.
	customEmojiPacksFn func(id.RoomID) []state.CustomEmojiPack
	stickerPacksFn     func(id.RoomID) []state.CustomEmojiPack
}

type accountTestHooks struct {
	getAccountDataSourceFn func(ctx context.Context) (*matrix.AccountDataSource, error)
	getOwnTimeZoneFn       func(ctx context.Context) (string, error)
	setOwnTimeZoneFn       func(ctx context.Context, tz string) error
	setOwnBioFn            func(ctx context.Context, bio mxrich.Draft) error
	setOwnPronounsFn       func(ctx context.Context, summary string) error
	accessTokenFn          func() string
	accountManagementFn    func(ctx context.Context) (*matrix.AccountManagement, error)
	upgradeGuestFn         func(ctx context.Context, req matrix.RegisterRequest) error
	changePasswordFn       func(ctx context.Context, newPassword string, logoutDevices bool, auth *uia.Auth) error
	generateLoginTokenFn   func(ctx context.Context, auth *uia.Auth) (matrix.LoginToken, error)
	reloginOverride        reloginService
	loginAuthOverride      loginAuthService
	registerAvailDebounce  time.Duration
	deactivateAccountFn    func(ctx context.Context, erase bool, auth *uia.Auth) error
	// logoutAllFn replaces matrix.Service.LogoutAll in tests.
	logoutAllFn func(ctx context.Context) error
	// threePIDAPI replaces the server for the email and phone groups in tests.
	threePIDAPI threePIDBackend
	// emailNotifyAPI replaces the server for email notification settings in tests.
	emailNotifyAPI emailNotifyBackend
	// identityServerAPI replaces the server for identity server settings in tests.
	identityServerAPI    identityServerBackend
	identityDiscoveryAPI identityDiscoveryBackend
}

type trustTestHooks struct {
	getUserEncryptionInfoFn  func(ctx context.Context, userID id.UserID) (*matrix.UserEncryptionInfo, error)
	resetUserMasterKeyTOFUFn func(ctx context.Context, userID id.UserID, masterKey string) (*matrix.UserEncryptionInfo, error)
	rerequestSessionFn       func(ctx context.Context, roomID id.RoomID, sessionID id.SessionID, sender id.UserID) error
	getOwnDevicesFn          func(ctx context.Context) ([]matrix.OwnDeviceInfo, error)
	renameOwnDeviceFn        func(ctx context.Context, deviceID id.DeviceID, name string) error
	// startDeviceVerificationFn replaces matrix.Service.StartSelfVerification in tests.
	startDeviceVerificationFn func(ctx context.Context) error
	deleteOwnDevicesFn        func(ctx context.Context, deviceIDs []id.DeviceID, auth *uia.Auth) error
	// resetEncryptionFn replaces matrix.Service.ResetEncryption in tests.
	resetEncryptionFn func(ctx context.Context, r *trust.EncryptionReset, auth *uia.Auth) error
	// changeRecoveryKeyFn and canChangeRecoveryKeyFn replace
	// matrix.Service.ChangeRecoveryKey and CanChangeRecoveryKey in tests.
	changeRecoveryKeyFn    func(ctx context.Context, key *trust.RecoveryKey) error
	canChangeRecoveryKeyFn func() bool
}
