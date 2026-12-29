// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"math"
	"slices"
	"sync"
	"time"

	"crychic/internal/matrix/media"
	"crychic/internal/matrix/roomstate"
	"crychic/internal/matrix/trust"

	"crychic/internal/matrix/uia"

	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/rs/zerolog"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/custody"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/calls"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/netfault"
	"crychic/internal/netproxy"
	"crychic/internal/secretstore"
	"crychic/internal/state"
	"crychic/internal/theme"
	"crychic/internal/uiprof"
)

type windowWidth interface {
	Get() float32
	GetUntracked() float32
}

// App coordinates Crychic's UI with the Matrix backend.
type App struct {
	dirs       config.Dirs
	prefsStore *config.PrefsStore
	// overrides reads settings.json, which sets settings the app cannot change.
	overrides *config.OverridesWatcher
	// prefs is the device's preferences as shown; publishPrefs sets it. The
	// memos below read one setting each.
	prefs *core.Signal[config.Preferences]
	// accentPreview is an accent shown before it is saved, nil for none.
	accentPreview *core.Signal[*config.AccentChoice]
	// proxyApplied is the proxy the network last switched to.
	proxyApplied      config.ProxyPrefs
	accounts          *matrix.AccountManager
	accountPrefsStore *config.AccountPrefsStore
	accountPreferenceState
	*accountWorkspace
	workspaces     map[string]*accountWorkspace
	store          *state.Store
	matrix         *matrix.Service
	createRoomHook func(context.Context, matrix.CreateRoomOptions) (id.RoomID, error)
	// canEditSpaceChildrenHook replaces the space permission check in tests.
	canEditSpaceChildrenHook  func(id.RoomID) bool
	addSpaceChildHook         func(ctx context.Context, spaceID, childID id.RoomID, admitMembers bool) error
	removeSpaceChildHook      func(ctx context.Context, spaceID, childID id.RoomID, revokeMembers bool) error
	canRevokeSpaceMembersHook func(roomID, spaceID id.RoomID) bool
	moveSpaceChildHook        func(ctx context.Context, spaceID, childID id.RoomID, delta int) error
	// nfcSupportedOverride replaces nfc.Supported in UI tests.
	nfcSupportedOverride func(*core.Scope) bool
	prof                 *uiprof.Recorder

	scopeMu sync.RWMutex
	rootCx  *core.Scope

	startupState        *core.Signal[string]
	startupMode         string
	startupMigration    custody.DatabaseMode
	startupMigrationSig *core.Signal[custody.DatabaseMode]
	startupRetry        func()
	startupDowngrade    DowngradeInfo
	// loggingOut is true while a logout runs.
	loggingOut        *core.Signal[bool]
	activeAccountID   *core.Signal[string]
	addingAccount     *core.Signal[bool]
	loginSessionErr   *core.Signal[error] // why nobody can sign in, or nil
	accountRev        *core.Signal[uint64]
	pendingCommitBusy bool

	initialRoom id.RoomID

	roomOpen roomOpenRequest

	typingService *matrix.Service
	typingNames   *core.Signal[[]string]

	// Navigation hooks wired by App shell so lower UI modules never depend on shell methods.
	onSelectSpace  func(id.RoomID)
	onSelectRoom   func(id.RoomID)
	onSelectInvite func(id.RoomID)

	// Reactive signals driving fine-grained UI updates
	appearance                       *core.Memo[config.AppearanceMode]
	lightScheme                      *core.Memo[string]
	darkScheme                       *core.Memo[string]
	contrast                         *core.Memo[config.Contrast]
	accentColor                      *core.Memo[config.AccentChoice]
	schemes                          *core.Signal[theme.Registry]
	schemeImports                    *core.Signal[map[id.ContentURIString]bool]
	shownRoles                       *core.Memo[theme.Roles]
	language                         *core.Memo[string]
	sendKey                          *core.Memo[config.SendKeyMode]
	publicRoomSearch                 *core.Memo[config.PublicRoomSearchMode]
	autoSpacing                      *core.Memo[bool]
	nameDisambiguation               *core.Memo[bool]
	showJoinLeaves                   *core.Memo[bool]
	showDeletedMessages              *core.Memo[bool]
	interfaceScale                   *core.Memo[int]
	effectiveUIScale                 *core.Memo[float32]
	chatTextScale                    *core.Memo[int]
	chatImageScale                   *core.Memo[int]
	chatMessageGroupGap              *core.Memo[int]
	uiFontFamily                     *core.Memo[string]
	chatFontFamily                   *core.Memo[string]
	monoFontFamily                   *core.Memo[string]
	systemFontsLoader                func() []core.SystemFontFamily
	proxyPrefs                       *core.Memo[config.ProxyPrefs]
	proxyRouteRev                    *core.Signal[uint64]
	proxySecrets                     secretstore.Store
	testProxyConnFn                  func(ctx context.Context, prefs config.ProxyPrefs, password, targetURL string) netproxy.TestResult
	mediaCacheMB                     *core.Memo[int]
	mediaCacheMaxAgeDays             *core.Memo[int]
	historyMaxAgeDays                *core.Memo[int]
	clearHistoryConfirm              *core.Signal[bool]
	historyStatsRev                  *core.Signal[uint64]
	keepSentMedia                    *core.Memo[bool]
	memoryCacheMB                    *core.Memo[int]
	memoryCacheItems                 *core.Memo[int]
	memoryLimitEnabled               *core.Memo[bool]
	idleReclaimEnabled               *core.Memo[bool]
	reclaim                          idleReclaim
	memoryLimitMB                    *core.Memo[int]
	notifyPermission                 *core.Signal[core.NotificationPermission]
	developerMode                    *core.Memo[bool]
	showProperties                   *core.Memo[bool]
	netFault                         *core.Signal[netfault.Config]
	logLevel                         *core.Signal[zerolog.Level]
	keepIdentifiersInReports         *core.Memo[bool]
	hideBackgroundAccountUnreadBadge *core.Memo[bool]
	previewURLEnabled                *core.Signal[bool]
	mediaRetryGen                    *core.Signal[uint64]
	linkPreviewRetryGen              *core.Signal[uint64]
	activity                         inputActivity
	rev                              *core.Signal[uint64]
	roomListRev                      *core.Signal[uint64]
	activeRoomTimelineRev            *core.Signal[uint64]
	explicitStateChange              bool
	rawWidth                         windowWidth
	verticalBar                      verticalBar
	activePane                       *core.Signal[singlePane] // paneRooms or paneChat (used in layoutMobile and layoutNarrow)
	selectedSpace                    *core.Signal[id.RoomID]
	selectedRoom                     *core.Signal[id.RoomID]
	previewRoom                      *core.Signal[*roomPreview]
	selectedInvite                   *core.Signal[id.RoomID] // invite shown in place of the selected room
	rightPane                        *core.Signal[string]    // inline right sidebar: "", "members", "attachments", "thread", "threads"
	rightPopup                       *core.Signal[string]    // explicit narrow-window popup: "", "members", "attachments"
	popupInstantCloseGen             uint64                  // bumped to suppress mobile popup slide-out animation during handoffs
	rootViewRef                      core.Ref                // root view ref used as the uncovered layer for fullscreen mobile predictive back
	leftRoomWidth                    *core.Signal[core.Points]
	spaceRailCollapsed               *core.Signal[bool]
	composerMarkdownMode             *core.Signal[bool]
	rightSidebarWidth                *core.Signal[core.Points]
	inviteCollapsed                  *core.Signal[bool]
	// headerActions mirrors prefs.RoomHeaderActions.
	headerActions  *core.Signal[[]headerAction]
	memberQuery    *core.Signal[string]
	composer       *composerState
	threadComposer *composerState
	// keyboardHeightPortrait and keyboardHeightLandscape remember the software
	// keyboard's last settled height for each orientation, which the mobile
	// emoji panel matches.
	keyboardHeightPortrait  core.Points
	keyboardHeightLandscape core.Points
	composerFocus           *core.Signal[uint64]     // bumps to focus the main composer input
	threadRoot              *core.Signal[id.EventID] // open thread of the selected room
	notifications           notificationTracker
	selection               messageSelection
	// batchDelete counts the redactions of a running multi-message delete.
	batchDelete          *core.Signal[batchDeleteProgress]
	exportJob            *core.Signal[*messageExportJob]
	fileDragOver         *core.Signal[bool]
	pendingIncomingShare *core.Signal[*incomingShareRequest]
	userDeck             *core.Signal[userDeckMode]

	// dismissedPins holds the newest pin of each room whose pin bar is hidden.
	dismissedPins *keyedValues[accountRoomKey, id.EventID]
	// dismissedTimelineOrder hides the out-of-order timeline banner per room.
	dismissedTimelineOrder *keyedValues[accountRoomKey, bool]
	galleryModes           *keyedValues[accountTarget, galleryMode]
	// composerDrafts holds the unsent text of each composer target whose
	// composer shows something else.
	composerDrafts *keyedValues[accountTarget, string]

	mentionCursorRoom id.RoomID
	mentionCursorID   id.EventID

	roomNotifyPending *keyedValues[accountRoomKey, pendingRoomNotify]
	// pendingOps counts in-flight room and rail actions.
	pendingOps *keyedValues[accountRoomKey, int]
	// markSpaceReadFn replaces the Matrix call in tests.
	markSpaceReadFn func(context.Context, id.RoomID) (matrix.SpaceReadResult, error)
	// reloadTimelineFn replaces the Matrix call in tests.
	reloadTimelineFn func(context.Context, id.RoomID) error
	// messageOps counts in-flight pins, reaction toggles and resends.
	messageOps *keyedValues[messageOp, int]
	// reactionPillTouchActive is set while a touch started on a reaction pill so
	// the enclosing message row does not also arm its long-touch selection timer.
	reactionPillTouchActive bool

	// pendingLoads tracks active cancellable loading overlays (UI thread only)
	// so system Back, Escape, and room exits cancel them cleanly from frame 0.
	pendingLoadsSeq uint64
	pendingLoads    []pendingLoadCancel

	// Optional hooks used in UI tests when a.matrix is nil.
	reactionDetailsFn      func(roomID id.RoomID, eventID id.EventID, key string) matrix.ReactionDetails
	setRoomNotifyLevelFn   func(ctx context.Context, roomID id.RoomID, level state.RoomNotifyLevel) error
	roomToggleRemoteFn     func(ctx context.Context, roomID id.RoomID, t roomToggle, on bool) error
	pinMessageFn           func(ctx context.Context, roomID id.RoomID, eventID id.EventID, pin bool) error
	roomSettingsHooks      *roomSettingsTestHooks
	roomProfileHooks       *roomProfileTestHooks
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
	mediaPreviewHook       mediaPreviewPolicy
	urlPreviewHook         urlPreviewService
	// mediaMgrFn overrides a.matrix.Media() in tests.
	mediaMgrFn    func() *media.Manager
	mutualRoomsFn func(ctx context.Context, userID id.UserID) (*matrix.MutualRoomsResult, error)
	roomSummaryFn func(ctx context.Context, target string, via []string) (*state.SpaceChildRoom, error)
	// historyPreviewFn replaces matrix.Service.PreviewRoomHistory in tests.
	historyPreviewFn func(ctx context.Context, roomID id.RoomID, from string) (*matrix.HistoryPreview, error)
	// eventContextPreviewFn replaces matrix.Service.PreviewRoomEventContext in tests.
	eventContextPreviewFn func(ctx context.Context, roomID id.RoomID, eventID id.EventID) (*matrix.HistoryPreview, error)
	// adminWhoisFn replaces matrix.Service.AdminWhois in tests.
	adminWhoisFn     func(ctx context.Context, userID id.UserID) ([]matrix.WhoisSession, bool, error)
	jumpToDateFn     func(ctx context.Context, roomID id.RoomID, day time.Time) (id.EventID, error)
	composerSendHook composerSender
	voiceSendHook    voiceSender
	// voicePlay plays voice messages; made on first use.
	voicePlay *voicePlayer
	// voiceFileFn replaces MediaManager.MediaFile in tests.
	voiceFileFn func(ctx context.Context, ref media.FileRef) (string, error)
	// videoFileFn replaces MediaManager.MediaFile for videoStage in tests.
	videoFileFn func(ctx context.Context, ref media.FileRef) (string, error)
	// videoVolume and videoMuted preserve video audio settings across clips in one session.
	videoVolume    float64
	videoVolumeSet bool
	videoMuted     bool
	// audioOutputFn replaces audio.NewOutput in headless tests where pull
	// PCM output is unavailable.
	audioOutputFn func(cx *core.Scope, cfg audio.OutputConfig) (audioOutput, error)
	// canSendInRoomFn stands in for the room's send-message power level in tests.
	canSendInRoomFn func(roomID id.RoomID) bool
	// sendPollFn and canCreatePollFn stand in for the homeserver in tests.
	sendPollFn               func(ctx context.Context, roomID id.RoomID, draft matrix.PollDraft, rel matrix.Relation) error
	canCreatePollFn          func(roomID id.RoomID) bool
	scheduleTextFn           func(ctx context.Context, roomID id.RoomID, text string, rel matrix.Relation, previews []*event.BeeperLinkPreview, at time.Time) error
	scheduledActionFn        func(ctx context.Context, action scheduledAction, roomID id.RoomID, delayID id.DelayID) error
	serverCapsFn             func() matrix.ServerCapabilities
	rtcSupportFn             func() calls.RTCSupport
	roomJoinRuleFn           func(roomID id.RoomID) event.JoinRule
	getUserEncryptionInfoFn  func(ctx context.Context, userID id.UserID) (*matrix.UserEncryptionInfo, error)
	resetUserMasterKeyTOFUFn func(ctx context.Context, userID id.UserID, masterKey string) (*matrix.UserEncryptionInfo, error)
	leaveRoomFn              func(ctx context.Context, roomID id.RoomID) error
	leaveAndForgetRoomFn     func(ctx context.Context, roomID id.RoomID) error
	forgetRoomFn             func(ctx context.Context, roomID id.RoomID) error
	joinRoomFn               func(ctx context.Context, target string, via []string) (id.RoomID, error)
	fetchServerInfoFn        func(ctx context.Context, serverName string) (matrix.ServerInfo, error)
	getRoomSourceFn          func(ctx context.Context, roomID id.RoomID) (*matrix.RoomSource, error)
	getAccountDataSourceFn   func(ctx context.Context) (*matrix.AccountDataSource, error)
	getRoomAccountDataFn     func(ctx context.Context, roomID id.RoomID) (*matrix.AccountDataSource, error)
	getUserTimeZoneFn        func(ctx context.Context, userID id.UserID) (string, error)
	getOwnTimeZoneFn         func(ctx context.Context) (string, error)
	setOwnTimeZoneFn         func(ctx context.Context, tz string) error
	getUserBioFn             func(ctx context.Context, userID id.UserID) (matrix.UserBio, error)
	getUserPronounsFn        func(ctx context.Context, userID id.UserID, roomID id.RoomID) (string, error)
	getUserPropertiesFn      func(ctx context.Context, userID id.UserID) (string, error)
	getOwnBioFn              func(ctx context.Context) (matrix.UserBio, error)
	setOwnBioFn              func(ctx context.Context, bio string) error
	getOwnPronounsFn         func(ctx context.Context) (string, error)
	setOwnPronounsFn         func(ctx context.Context, summary string) error
	accessTokenFn            func() string
	detectSystemTimeZoneFn   func() string
	nowFn                    func() time.Time
	forwardSendableFn        func(ctx context.Context, roomID id.RoomID, evtTypes []string) bool
	forwardMessagesFn        func(ctx context.Context, to, from id.RoomID, events []id.EventID) error
	sendSharedFileFn         func(ctx context.Context, to id.RoomID, file *shareFileRequest) error
	fetchSchemeBytesFn       func(ctx context.Context, mxc id.ContentURIString, encFile *event.EncryptedFileInfo, maxBytes int64) ([]byte, error)
	reorderTopLevelSpaceFn   func(ctx context.Context, spaceID id.RoomID, toIndex int) error
	rerequestSessionFn       func(ctx context.Context, roomID id.RoomID, sessionID id.SessionID, sender id.UserID) error
	kickUserFn               func(ctx context.Context, roomID id.RoomID, userID id.UserID, reason string, redactEvents bool) error
	banUserFn                func(ctx context.Context, roomID id.RoomID, userID id.UserID, reason string, redactEvents bool) error

	chatView *chatView

	getOwnDevicesFn   func(ctx context.Context) ([]matrix.OwnDeviceInfo, error)
	renameOwnDeviceFn func(ctx context.Context, deviceID id.DeviceID, name string) error
	// startDeviceVerificationFn replaces matrix.Service.StartSelfVerification in tests.
	startDeviceVerificationFn func(ctx context.Context) error
	accountManagementFn       func(ctx context.Context) (*matrix.AccountManagement, error)
	deleteOwnDevicesFn        func(ctx context.Context, deviceIDs []id.DeviceID, auth *uia.Auth) error
	upgradeGuestFn            func(ctx context.Context, req matrix.RegisterRequest) error

	// botCommandsFn replaces the room state's BotCommands in tests.
	botCommandsFn         func(id.RoomID) []roomstate.BotCommand
	changePasswordFn      func(ctx context.Context, newPassword string, logoutDevices bool, auth *uia.Auth) error
	generateLoginTokenFn  func(ctx context.Context, auth *uia.Auth) (matrix.LoginToken, error)
	reloginOverride       reloginService
	loginAuthOverride     loginAuthService
	registerAvailDebounce time.Duration
	// connOverride replaces the active account's connection in tests.
	connOverride        connService
	deactivateAccountFn func(ctx context.Context, erase bool, auth *uia.Auth) error
	// logoutAllFn replaces matrix.Service.LogoutAll in tests.
	logoutAllFn func(ctx context.Context) error
	// accountModerationAPI replaces the server for locking and suspending accounts in tests.
	accountModerationAPI accountModerationBackend
	// threePIDAPI replaces the server for the email and phone groups in tests.
	threePIDAPI threePIDBackend
	// emailNotifyAPI replaces the server for email notification settings in tests.
	emailNotifyAPI emailNotifyBackend
	// identityServerAPI replaces the server for identity server settings in tests.
	identityServerAPI    identityServerBackend
	identityDiscoveryAPI identityDiscoveryBackend
	// resetEncryptionFn replaces matrix.Service.ResetEncryption in tests.
	resetEncryptionFn func(ctx context.Context, r *trust.EncryptionReset, auth *uia.Auth) error
	// changeRecoveryKeyFn and canChangeRecoveryKeyFn replace
	// matrix.Service.ChangeRecoveryKey and CanChangeRecoveryKey in tests.
	changeRecoveryKeyFn    func(ctx context.Context, key *trust.RecoveryKey) error
	canChangeRecoveryKeyFn func() bool

	// Optional hook used in tests to supply MSC2545 custom emoji packs without a live DB.
	customEmojiPacksFn func(id.RoomID) []state.CustomEmojiPack
	stickerPacksFn     func(id.RoomID) []state.CustomEmojiPack

	loginProxyOpen   *core.Signal[bool]
	loginProxyTarget *core.Signal[string]
	downloadsOpen    *core.Signal[bool]
	update           updateState
	imagePackUploads *core.Signal[map[imagePackUploadKey]*imagePackUpload]

	imagePackSubscriptionsPending *keyedValues[imagePackPendingKey, bool]

	modalState
	modalRev *core.Signal[uint64]
	transferState
	diagState
	feedbackState
	callUIState
	translationState
	transcriptionState
	mediaState
}

func (a *App) now() time.Time {
	if a.nowFn != nil {
		return a.nowFn()
	}
	return time.Now()
}

func (a *App) detectSystemTimeZone() string {
	if a.detectSystemTimeZoneFn != nil {
		return a.detectSystemTimeZoneFn()
	}
	return matrix.DetectSystemTimeZone()
}

func (a *App) serverCapabilities() matrix.ServerCapabilities {
	if a.serverCapsFn != nil {
		return a.serverCapsFn()
	}
	if a.matrix == nil {
		return matrix.ServerCapabilities{}
	}
	return a.matrix.ServerCapabilities()
}

func (a *App) getUserTimeZone(ctx context.Context, svc *matrix.Service, userID id.UserID) (string, error) {
	if a.getUserTimeZoneFn != nil {
		return a.getUserTimeZoneFn(ctx, userID)
	}
	if svc == nil {
		return "", mxerr.ErrClientUnavailable
	}
	return svc.GetUserTimeZone(ctx, userID)
}

func (a *App) getOwnTimeZone(ctx context.Context, svc *matrix.Service) (string, error) {
	if a.getOwnTimeZoneFn != nil {
		return a.getOwnTimeZoneFn(ctx)
	}
	if svc == nil {
		return "", mxerr.ErrClientUnavailable
	}
	return svc.GetOwnTimeZone(ctx)
}

func (a *App) setOwnTimeZone(ctx context.Context, svc *matrix.Service, tz string) error {
	if a.setOwnTimeZoneFn != nil {
		return a.setOwnTimeZoneFn(ctx, tz)
	}
	if svc == nil {
		return mxerr.ErrClientUnavailable
	}
	return svc.SetOwnTimeZone(ctx, tz)
}

func (a *App) getUserBio(ctx context.Context, svc *matrix.Service, userID id.UserID) (matrix.UserBio, error) {
	if a.getUserBioFn != nil {
		return a.getUserBioFn(ctx, userID)
	}
	if svc == nil {
		return matrix.UserBio{}, mxerr.ErrClientUnavailable
	}
	return svc.GetUserBio(ctx, userID)
}

func (a *App) getUserPronouns(ctx context.Context, svc *matrix.Service, userID id.UserID, roomID id.RoomID) (string, error) {
	if a.getUserPronounsFn != nil {
		return a.getUserPronounsFn(ctx, userID, roomID)
	}
	if svc == nil {
		return "", mxerr.ErrClientUnavailable
	}
	return svc.GetUserPronouns(ctx, userID, roomID)
}

func (a *App) getOwnPronouns(ctx context.Context, svc *matrix.Service) (string, error) {
	if a.getOwnPronounsFn != nil {
		return a.getOwnPronounsFn(ctx)
	}
	if svc == nil {
		return "", mxerr.ErrClientUnavailable
	}
	return svc.GetOwnPronouns(ctx)
}

func (a *App) setOwnPronouns(ctx context.Context, svc *matrix.Service, summary string) error {
	if a.setOwnPronounsFn != nil {
		return a.setOwnPronounsFn(ctx, summary)
	}
	if svc == nil {
		return mxerr.ErrClientUnavailable
	}
	return svc.SetOwnPronouns(ctx, summary)
}

func (a *App) getUserProperties(ctx context.Context, svc *matrix.Service, userID id.UserID) (string, error) {
	if a.getUserPropertiesFn != nil {
		return a.getUserPropertiesFn(ctx, userID)
	}
	if svc == nil {
		return "", mxerr.ErrClientUnavailable
	}
	return svc.GetUserProperties(ctx, userID)
}

func (a *App) getOwnBio(ctx context.Context, svc *matrix.Service) (matrix.UserBio, error) {
	if a.getOwnBioFn != nil {
		return a.getOwnBioFn(ctx)
	}
	if svc == nil {
		return matrix.UserBio{}, mxerr.ErrClientUnavailable
	}
	return svc.GetOwnBio(ctx)
}

func (a *App) setOwnBio(ctx context.Context, svc *matrix.Service, bio string) error {
	if a.setOwnBioFn != nil {
		return a.setOwnBioFn(ctx, bio)
	}
	if svc == nil {
		return mxerr.ErrClientUnavailable
	}
	return svc.SetOwnBio(ctx, bio)
}

func (a *App) rerequestSession(ctx context.Context, svc *matrix.Service, roomID id.RoomID, sessionID id.SessionID, sender id.UserID) error {
	if a.rerequestSessionFn != nil {
		return a.rerequestSessionFn(ctx, roomID, sessionID, sender)
	}
	if svc == nil {
		return mxerr.ErrClientUnavailable
	}
	return svc.Trust().RerequestSession(ctx, roomID, sessionID, sender)
}

// NewApp constructs the UI controller. prefsStore is the single owner of
// live preferences: the caller creates it once and shares it with matrix.
func NewApp(dirs config.Dirs, prefsStore *config.PrefsStore, store *state.Store) *App {
	var initAccPrefs config.AccountPreferences
	if prefsStore != nil {
		initAccPrefs = config.ExtractAccountPreferences(prefsStore.Get())
	} else {
		initAccPrefs = config.DefaultAccountPreferences()
	}
	a := &App{
		dirs:              dirs,
		prefsStore:        prefsStore,
		accountPrefsStore: config.NewAccountPrefsStore(nil, "", initAccPrefs),
		workspaces:        make(map[string]*accountWorkspace),
		accountWorkspace:  newAccountWorkspace(),
		store:             store,
		startupMode:       "ready",
	}
	a.onSelectSpace = a.selectSpace
	a.onSelectRoom = a.selectRoom
	a.onSelectInvite = a.selectInvite
	a.chatView = newChatView(a)
	return a
}

// SetOverrides gives the App the settings.json reader whose settings it
// shows as set elsewhere.
func (a *App) SetOverrides(w *config.OverridesWatcher) {
	a.overrides = w
}

// SetInitialRoom sets the room shown when Root mounts.
func (a *App) SetInitialRoom(roomID id.RoomID) {
	a.initialRoom = roomID
}

// SetProfiler attaches an optional UI flight recorder (nil disables tracing).
func (a *App) SetProfiler(p *uiprof.Recorder) {
	a.prof = p
	if a.chatView != nil {
		if a.chatView.prof != nil {
			a.chatView.prof.Close()
		}
		if p != nil {
			mon := newChatTraceMonitor(p)
			p.OnClose(mon.Close)
			a.chatView.prof = mon
		} else {
			a.chatView.prof = nil
		}
	}
}

// localMatrix returns the bound Matrix service, or a service sharing this
// App's store for local-only writes when none is bound. The returned service
// has no hicli client, so its mutating methods apply to the local store only.
func (a *App) localMatrix() *matrix.Service {
	if a.matrix != nil {
		return a.matrix
	}
	if a.store == nil {
		return nil
	}
	return matrix.NewLocalService(a.store)
}

// SetStartupRetry sets the action used by the startup error page.
func (a *App) SetStartupRetry(fn func()) {
	if a.startupMode == startupDowngrade {
		return
	}
	a.startupRetry = fn
}

func (a *App) SetStartupMigration(mode custody.DatabaseMode) {
	a.startupMigration = mode
	if a.startupMigrationSig != nil {
		a.startupMigrationSig.Set(mode)
	}
}

// SetStartupLoading shows the startup loading page. It may run before Root.
func (a *App) SetStartupLoading() {
	if a.startupMode == startupDowngrade {
		return
	}
	a.startupMode = "loading"
	if a.startupState != nil {
		a.startupState.Set("loading")
	}
}

// SetStartupError shows the startup error page. It may run before Root.
func (a *App) SetStartupError() {
	if a.startupMode == startupDowngrade {
		return
	}
	a.startupMode = "error"
	if a.startupState != nil {
		a.startupState.Set("error")
	}
}

// SetStartupReady hands the UI to the normal login or workspace view.
func (a *App) SetStartupReady() {
	if a.startupMode == startupDowngrade {
		return
	}
	a.startupMode = "ready"
	if a.startupState != nil {
		a.startupState.Set("ready")
	}
}

// BindMatrix attaches the Matrix service once initialized.
func (a *App) BindMatrix(svc *matrix.Service) {
	if a.matrix != svc && a.imagePackUploads != nil {
		a.imagePackUploads.Set(nil)
	}
	a.matrix = svc
	if a.typingNames != nil {
		a.bindTypingService(svc)
	}
	if svc != nil {
		svc.SetNotificationHandler(a)
		if a.prefsStore != nil {
			p := a.prefsStore.Get()
			svc.SetMediaMemoryLimits(p.MemoryCacheItems, int64(p.EffectiveMemoryCacheMB())<<20)
			svc.SetKeepSentMedia(p.KeepSentMedia)
			svc.SetNameDisambiguation(!p.NoNameDisambiguation)
			svc.SetPreviewFilters(p.HideJoinLeaves, p.HideDeletedMessages)
		}
		if a.selectedSpace != nil {
			a.selectedSpace.Set(svc.ActiveSpace())
		}
	}
}

const appTitle = "Crychic"

// windowTitle names the app, followed by the room the window shows if any.
func (a *App) windowTitle() string {
	_ = a.rev.Get()
	roomID := a.selectedRoom.Get()
	if a.isSinglePane() && a.activePane.Get() != paneChat {
		return appTitle
	}
	title := appTitle
	a.store.WithRLock(func(st *state.Store) {
		if !st.Account.LoggedIn || !st.Account.Verified {
			return
		}
		if inv, ok := st.Invites[a.selectedInvite.Get()]; ok {
			title = appTitle + " - " + inv.Name
			return
		}
		if p := a.previewFor(roomID); p != nil {
			title = appTitle + " - " + p.details.Get().Name
		} else if r := st.TimelineRoomLocked(roomID); r != nil && r.Name != "" {
			title = appTitle + " - " + r.Name
		}
	})
	return title
}

// spaceDisplayName returns the localized label for virtual spaces and the raw
// Matrix room name for real spaces.
func (a *App) spaceDisplayName(cx *core.Scope, sp state.Space) string {
	switch sp.Kind {
	case state.SpaceHome:
		return locales.SpaceHome(cx)
	case state.SpaceDMs:
		return locales.SpaceDMs(cx)
	default:
		return sp.Name
	}
}

// trackWindowFrame keeps the window's last normal frame and maximized state
// in PrefsStore for exit flush. Full screen is not restored, so a full screen
// window keeps the state it had before.
func (a *App) trackWindowFrame(cx *core.Scope) {
	cx.Effect(func() {
		frame, maximized := desktop.Frame(cx), desktop.Maximized(cx)
		if desktop.FullScreen(cx) || desktop.Minimized(cx) {
			return
		}
		a.prefsStore.Update(func(p *config.Preferences) {
			p.WindowMaximized = maximized
			if maximized || frame.Width <= 0 || frame.Height <= 0 {
				return
			}
			p.WindowWidth = int(math.Round(float64(frame.Width)))
			p.WindowHeight = int(math.Round(float64(frame.Height)))
			p.WindowPlaced = frame.Move
			if frame.Move {
				p.WindowX = int(math.Round(float64(frame.X)))
				p.WindowY = int(math.Round(float64(frame.Y)))
			}
		})
	})
}

func (a *App) selectSpace(spaceID id.RoomID) {
	prevSpace := a.selectedSpace.Get()
	a.prof.Record(uiprof.ActorUser, "user.select_space", string(a.selectedRoom.Get()), map[string]any{
		"from_space": string(prevSpace),
		"to_space":   string(spaceID),
	})
	a.selectedInvite.Set("")
	a.selectedSpace.Set(spaceID)
	if a.matrix != nil {
		a.matrix.SetActiveSpace(spaceID)
	}
	a.saveAccountPrefs(func(p *config.AccountPreferences) {
		p.LastSpace = string(spaceID)
	})
	if a.isSinglePane() {
		a.activePane.Set(paneRooms)
	}
}

// spaceReorderTimeout bounds one rail reorder, which may write several
// spaces' orders.
const spaceReorderTimeout = 30 * time.Second

// reorderTopLevelSpace moves a top-level space to toIndex among the rail's
// Matrix spaces.
func (a *App) reorderTopLevelSpace(spaceID id.RoomID, toIndex int) {
	a.reorderTopLevelSpaceThen(spaceID, toIndex, nil)
}

// reorderTopLevelSpaceThen runs done on the UI thread once the move settles,
// so a drag can hold its order until the store has caught up.
func (a *App) reorderTopLevelSpaceThen(spaceID id.RoomID, toIndex int, done func()) {
	failed := func(err error) {
		a.postToRoot(func(rootCx *core.Scope) {
			a.showErrorToast(err, locales.SpaceReorderFailed(rootCx, formatMatrixError(locales.For(rootCx), err)))
		})
	}
	if fn := a.reorderTopLevelSpaceFn; fn != nil {
		err := fn(context.Background(), spaceID, toIndex)
		if done != nil {
			done()
		}
		if err != nil {
			failed(err)
		}
		return
	}
	if a.matrix == nil {
		if done != nil {
			done()
		}
		return
	}
	m := a.matrix
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), spaceReorderTimeout)
		defer cancel()
		err := m.ReorderTopLevelSpace(ctx, spaceID, toIndex)
		a.postToRoot(func(*core.Scope) {
			if done != nil {
				done()
			}
		})
		if err != nil {
			failed(err)
		}
	}()
}

func (a *App) updateSelectedSpaceSection(fn func(*config.SpaceSectionPrefs)) {
	if a.selectedSpace == nil {
		return
	}
	sid := string(a.selectedSpace.GetUntracked())
	if sid == "" {
		return
	}
	if a.accountPrefs().UpdateSpaceSection(sid, fn) {
		a.publishAccountEntry(config.SettingSpaceSections)
	}
}

// setSubSpaceCollapsed collapses or expands a sub-space group in the active
// space's sidebar and remembers the choice across restarts.
func (a *App) setSubSpaceCollapsed(spaceID id.RoomID, collapsed bool) {
	a.updateSelectedSpaceSection(func(sec *config.SpaceSectionPrefs) {
		list := slices.DeleteFunc(slices.Clone(sec.CollapsedSubSpaces), func(s string) bool { return s == string(spaceID) })
		if collapsed {
			list = append(list, string(spaceID))
			slices.Sort(list)
		}
		sec.CollapsedSubSpaces = list
	})
}

// setTagCollapsed collapses or expands a user tag section in the active space's
// sidebar and remembers the choice across restarts.
func (a *App) setTagCollapsed(tag event.RoomTag, collapsed bool) {
	a.updateSelectedSpaceSection(func(sec *config.SpaceSectionPrefs) {
		list := slices.DeleteFunc(slices.Clone(sec.CollapsedTags), func(s string) bool { return s == string(tag) })
		if collapsed {
			list = append(list, string(tag))
			slices.Sort(list)
		}
		sec.CollapsedTags = list
	})
}

func (a *App) setRoomsCollapsed(c bool) {
	a.updateSelectedSpaceSection(func(sec *config.SpaceSectionPrefs) { sec.RoomsCollapsed = c })
}

func (a *App) setLowPriorityCollapsed(c bool) {
	a.updateSelectedSpaceSection(func(sec *config.SpaceSectionPrefs) { sec.LowPriorityCollapsed = c })
}

func (a *App) setNotJoinedCollapsed(c bool) {
	a.updateSelectedSpaceSection(func(sec *config.SpaceSectionPrefs) { sec.NotJoinedExpanded = !c })
}

func (a *App) setLeftRoomsCollapsed(c bool) {
	a.updateSelectedSpaceSection(func(sec *config.SpaceSectionPrefs) { sec.LeftRoomsExpanded = !c })
}

func (a *App) isLeftRoom(roomID id.RoomID) bool {
	if roomID == "" || a.store == nil {
		return false
	}
	return a.store.IsLeftRoom(roomID)
}

func (a *App) isSelectedRoomLeft() bool {
	if a.rev != nil {
		_ = a.rev.Get()
	}
	if a.selectedRoom == nil {
		return false
	}
	return a.isLeftRoom(a.selectedRoom.Get())
}

func (a *App) leftRoomCopy(roomID id.RoomID) (state.LeftRoom, bool) {
	if roomID == "" || a.store == nil {
		return state.LeftRoom{}, false
	}
	var out state.LeftRoom
	var ok bool
	a.store.WithRLock(func(st *state.Store) {
		if lr := st.LeftRooms[roomID]; lr != nil {
			out = *lr
			ok = true
		}
	})
	return out, ok
}

// cleanupForgottenRoomUI clears UI state for a room that was forgotten or purged.
func (a *App) cleanupForgottenRoomUI(rid id.RoomID) {
	if rid == "" {
		return
	}
	if a.selectedSpace != nil && a.selectedSpace.GetUntracked() == rid {
		a.selectSpace(state.SpaceIDHome)
	}
	if a.roomOpen.targetUntracked() == rid {
		a.cancelOpenRoom()
	}
	if a.selectedRoom != nil && a.selectedRoom.GetUntracked() == rid {
		a.deselectRoom()
		if a.activePane != nil && a.isSinglePane() {
			a.activePane.Set(paneRooms)
		}
	}
	key := a.roomOpKey(rid)
	a.dropRoomDrafts(key)
	a.galleryModes.DeleteFunc(func(t accountTarget) bool { return t.accountID == key.accountID && t.Room == rid })
	a.dismissedPins.Set(key, "")
	a.invalidateRoomTranslations(rid)
	a.invalidateRoomTranscriptions(rid)
	if a.detailsRoom != nil && a.detailsRoom.GetUntracked() == rid {
		a.detailsRoom.Set("")
	}
	if a.leaveRoomTarget != nil && a.leaveRoomTarget.GetUntracked() == rid {
		a.leaveRoomTarget.Set("")
	}
	if a.forgetRoomTarget != nil && a.forgetRoomTarget.GetUntracked() == rid {
		a.forgetRoomTarget.Set("")
	}
}

// syncUIOnStateChange reconciles open room/dialogs after store updates,
// handling rooms that were forgotten on another device or became read-only.
func (a *App) syncUIOnStateChange() {
	if a.store == nil {
		return
	}
	if a.selectedSpace != nil {
		if sid := a.selectedSpace.GetUntracked(); a.isLeftRoom(sid) {
			a.selectSpace(state.SpaceIDHome)
		}
	}
	if a.selectedRoom != nil {
		if rid := a.selectedRoom.GetUntracked(); rid != "" {
			preview := a.previewFor(rid)
			if preview != nil && preview.details.GetUntracked().ID != "" {
				rid = preview.details.GetUntracked().ID
			}
			var joined, left bool
			a.store.WithRLock(func(st *state.Store) {
				joined = st.Rooms[rid] != nil
				left = st.LeftRooms[rid] != nil
			})
			switch {
			case preview != nil:
				if (joined || left) && a.selectedInvite.GetUntracked() == "" && a.roomOpen.targetUntracked() == "" {
					a.selectRoom(rid)
				}
			case !joined && !left:
				a.cleanupForgottenRoomUI(rid)
			case left:
				if a.threadRoot != nil && a.threadRoot.GetUntracked() != "" {
					a.closeThread()
				}
				if a.composer != nil {
					if a.composer.text.GetUntracked() != "" {
						a.composer.clearDraftTranslation()
						a.composer.text.Set("")
					}
					if a.composer.replyTo.GetUntracked() != nil {
						a.composer.replyTo.Set(nil)
					}
					if a.composer.editing.GetUntracked() != nil {
						a.composer.editing.Set(nil)
					}
				}
				a.saveComposerDraft(composerTarget{Room: rid}, "")
				if a.rightPane != nil {
					if p := a.rightPane.GetUntracked(); p == emojiRightPane || p == "thread" || p == "threads" {
						a.rightPane.Set("")
					}
				}
			}
		}
	}
	if a.detailsRoom != nil {
		if rid := a.detailsRoom.GetUntracked(); rid != "" {
			d := a.detailsData.GetUntracked()
			if d != nil && !d.Unjoined {
				var exists bool
				a.store.WithRLock(func(st *state.Store) {
					exists = st.Rooms[rid] != nil || st.LeftRooms[rid] != nil
				})
				if !exists {
					a.detailsRoom.Set("")
				}
			}
		}
	}
}

// deselectRoom leaves the open room, keeping its draft, so the main pane is blank.
func (a *App) deselectRoom() {
	a.cancelOpenRoom()
	a.cancelAllPendingLoads()
	prev := a.selectedRoom.Get()
	if prev == "" {
		return
	}
	a.prof.Record(uiprof.ActorUser, "user.deselect_room", string(prev), nil)
	a.closeThread()
	if !a.isReadOnlyRoom(prev) {
		a.saveComposerDraft(composerTarget{Room: prev}, a.composer.text.Get())
	}
	a.chatView.SnapshotAndLeaveRoom(prev, "")
	a.selectedRoom.Set("")
	a.setPreview(nil)
	a.composer.clearDraftTranslation()
	a.composer.text.Set("")
	a.composer.replyTo.Set(nil)
	a.composer.editing.Set(nil)
	if a.rightPopup != nil && a.rightPopup.Get() != "" {
		a.rightPopup.Set("")
	}
	a.rev.Update(func(n uint64) uint64 { return n + 1 })
	if a.matrix != nil {
		a.matrix.SetActiveRoom("")
	}
}

func (a *App) selectRoom(roomID id.RoomID) {
	a.showRoom(roomID, nil)
}

func (a *App) showRoom(roomID id.RoomID, preview *roomPreview) {
	if roomID == "" {
		return
	}
	a.cancelOpenRoom()
	a.selectedInvite.Set("")
	if preview == nil {
		a.closeRoomNotification(roomID)
	}
	prev := a.selectedRoom.Get()
	a.prof.Record(uiprof.ActorUser, "user.select_room", string(roomID), map[string]any{
		"from_room": string(prev),
		"to_room":   string(roomID),
	})
	if prev == roomID && a.previewFor(prev) == preview {
		if a.isSinglePane() {
			a.activePane.Set(paneChat)
		}
		return
	}
	a.closeThread()
	if prev != "" && !a.isReadOnlyRoom(prev) {
		a.saveComposerDraft(composerTarget{Room: prev}, a.composer.text.Get())
	}
	a.chatView.SnapshotAndLeaveRoom(prev, roomID)

	left := a.isLeftRoom(roomID)
	nextDraft := ""
	if !left && preview == nil {
		nextDraft = a.composerDraft(composerTarget{Room: roomID})
		if a.matrix == nil {
			if svc := a.localMatrix(); svc != nil {
				svc.MarkRoomEnteredRead(context.Background(), roomID)
			}
		}
	} else if a.rightPane != nil {
		if p := a.rightPane.GetUntracked(); p == emojiRightPane || p == "thread" || p == "threads" {
			a.rightPane.Set("")
		}
	}

	applySignals := func() {
		a.setPreview(preview)
		a.selectedRoom.Set(roomID)
		a.composer.clearDraftTranslation()
		a.composer.text.Set(nextDraft)
		a.composer.replyTo.Set(nil)
		a.composer.editing.Set(nil)
		if a.rightPopup != nil && a.rightPopup.GetUntracked() != "" {
			a.rightPopup.Set("")
		}
		if a.isSinglePane() {
			a.activePane.Set(paneChat)
		}
		a.rev.Update(func(n uint64) uint64 { return n + 1 })
	}
	if cx := a.chatRootScope(); cx != nil {
		cx.Batch(applySignals)
	} else {
		applySignals()
	}

	if a.matrix != nil {
		if preview != nil {
			a.matrix.SetActiveRoom("")
			return
		}
		a.matrix.SetActiveRoom(roomID)
		if !left {
			a.matrix.MarkRoomEnteredRead(context.Background(), roomID)
		}
		go a.matrix.EnsureRoomLoaded(context.Background(), roomID)
	}
}

// Root builds the root component tree once; signals drive all updates.
func (a *App) Root(cx *core.Scope) core.Node {
	prefs := a.prefsStore.Get()
	a.scopeMu.Lock()
	a.rootCx = cx
	a.scopeMu.Unlock()
	cx.OnMemoryPressure(a.handleMemoryPressure)
	a.startupState = core.NewSignal(cx, a.startupMode)
	a.startupMigrationSig = core.NewSignal(cx, a.startupMigration)
	if a.startupMode == startupPending {
		cx.AfterFunc(startupProgressDelay, func() {
			if a.startupState.Get() == startupPending {
				a.SetStartupLoading()
			}
		})
	}
	a.initPrefs(cx)
	a.initThemeSignals(cx)
	textview.Provide(cx, a.richTextPlugins()...)
	cx.SetAppearance(coreAppearance(prefs.Appearance))
	if prefs.Language != "" {
		cx.SetLocale(prefs.Language)
	}
	cx.SetScrollbars(appScrollbarMaker(cx, 0))

	initialSpace, initialRoom := id.RoomID(state.SpaceIDHome), a.initialRoom
	if a.matrix != nil {
		initialSpace = a.matrix.ActiveSpace()
	}

	a.proxyRouteRev = core.NewSignal(cx, uint64(0))
	a.initAccountPrefs(cx)
	a.initTranslation(cx, a.effectiveTranslationPrefs())
	a.initTranscription(cx, prefs.Transcription)
	a.clearHistoryConfirm = core.NewSignal(cx, false)
	a.historyStatsRev = core.NewSignal(cx, uint64(0))
	applyGoMemoryLimit(prefs.MemoryLimitEnabled, prefs.MemoryLimitMB)
	a.watchIdleReclaim(cx)
	a.watchBackgroundFlush(cx)
	a.notifyPermission = core.NewSignal(cx, core.NotificationsNotAsked)
	a.roomNotifyPending = newKeyedValues[accountRoomKey, pendingRoomNotify](cx)
	a.pendingOps = newKeyedValues[accountRoomKey, int](cx)
	a.messageOps = newKeyedValues[messageOp, int](cx)
	a.dismissedPins = newKeyedValues[accountRoomKey, id.EventID](cx)
	a.dismissedTimelineOrder = newKeyedValues[accountRoomKey, bool](cx)
	a.galleryModes = newKeyedValues[accountTarget, galleryMode](cx)
	a.composerDrafts = newKeyedValues[accountTarget, string](cx)
	a.netFault = core.NewSignal(cx, netfault.Get())
	a.logLevel = core.NewSignal(cx, zerolog.GlobalLevel())
	a.previewURLEnabled = core.NewSignal(cx, a.serverCapabilities().PreviewURLEnabled)
	a.mediaRetryGen = core.NewSignal(cx, uint64(0))
	a.linkPreviewRetryGen = core.NewSignal(cx, uint64(0))
	a.rev = core.NewSignal(cx, uint64(1))
	a.roomListRev = core.NewSignal(cx, uint64(0))
	a.activeRoomTimelineRev = core.NewSignal(cx, uint64(0))
	a.activeAccountID = core.NewSignal(cx, a.activeAccountKey())
	a.addingAccount = core.NewSignal(cx, false)
	a.loginSessionErr = core.NewSignalFunc(cx, error(nil), nil)
	a.accountRev = core.NewSignal(cx, uint64(1))
	lastWidth := float32(prefs.WindowWidth)
	a.rawWidth = core.NewMemo(cx, func() float32 {
		if width := cx.Env().Window().Width; width > 0 {
			return float32(width)
		}
		return lastWidth
	})
	a.verticalBar.init(cx)
	a.effectiveUIScale = core.NewMemo(cx, func() float32 {
		env := cx.Env()
		scale := uiScaleForEnv(env.OS(), env.Idiom(), env.Window(), a.verticalBar.taken(), a.interfaceScalePct())
		setEffectiveUIScale(scale)
		return scale
	})
	setEffectiveUIScale(a.effectiveUIScale.GetUntracked())
	cx.Cleanup(func() { setEffectiveUIScale(0) })
	a.activePane = core.NewSignal(cx, paneRooms)
	initialRightPane := ""
	if prefs.ShowMembers {
		initialRightPane = "members"
	}
	a.selectedSpace = core.NewSignal(cx, initialSpace)
	a.selectedRoom = core.NewSignal(cx, initialRoom)
	a.followRoomRevisions(cx)
	a.typingNames = core.NewSignalFunc(cx, []string(nil), slices.Equal)
	cx.Effect(func() {
		// Account reloads can replace the service without changing the room ID.
		_ = a.activeAccountID.Get()
		_ = a.rev.Get()
		a.bindTypingService(a.matrix)
		a.refreshTyping(a.selectedRoom.Get())
	})
	cx.Cleanup(func() { a.bindTypingService(nil) })
	a.previewRoom = core.NewSignal[*roomPreview](cx, nil)
	a.roomOpen.init(cx)
	a.selectedInvite = core.NewSignal[id.RoomID](cx, "")
	a.rightPane = core.NewSignal(cx, initialRightPane)
	a.rightPopup = core.NewSignal(cx, "")
	a.leftRoomWidth = core.NewSignal(cx, core.Points(prefs.LeftSidebarWidth))
	a.spaceRailCollapsed = core.NewSignal(cx, prefs.SpaceRailCollapsed)
	a.composerMarkdownMode = core.NewSignal(cx, prefs.ComposerMarkdownMode)
	a.rightSidebarWidth = core.NewSignal(cx, core.Points(prefs.RightSidebarWidth))
	a.inviteCollapsed = core.NewSignal(cx, false)
	a.headerActions = core.NewSignalFunc(cx, normalizeHeaderActions(prefs.RoomHeaderActions), slices.Equal[[]headerAction])
	a.memberQuery = core.NewSignal(cx, "")
	a.composer = newComposerState(cx)
	a.composerFocus = core.NewSignal(cx, uint64(0))
	a.threadRoot = core.NewSignal[id.EventID](cx, "")
	a.threadComposer = newComposerState(cx)
	a.threadComposer.thread = a.threadRoot.Get
	a.notifications = newNotificationTracker()
	a.highlightedEvent = core.NewSignal[id.EventID](cx, "")
	a.selection = newMessageSelection(cx)
	a.batchDelete = core.NewSignal(cx, batchDeleteProgress{})
	cx.Effect(func() {
		_ = a.selectedRoom.Get()
		_ = a.previewRoom.Get()
		cx.Untrack(a.clearMessageSelection)
	})
	a.toastLimit = core.NewSignal(cx, matrix.UserLimit{})
	a.toastText = core.NewSignal(cx, "")
	a.initCalls(cx)
	a.initUpdates(cx)
	a.followPrefs(cx)
	a.exitReport = core.NewSignal(cx, a.exitReportAtStart)
	a.diagnosticsExporting = core.NewSignal(cx, false)
	a.loggingOut = core.NewSignal(cx, false)
	initialDiagnostic := diagnosticOff
	if !a.diagnosticSince.IsZero() {
		initialDiagnostic = diagnosticOn
	}
	a.diagnosticState = core.NewSignal(cx, initialDiagnostic)
	// Diagnostic mode is a developer tool; its banner leads to the Development tab.
	if initialDiagnostic == diagnosticOn && !a.developerMode.GetUntracked() {
		a.setDeveloperMode(true)
	}
	a.transferState = newTransferState(cx)

	a.loginProxyOpen = core.NewSignal(cx, false)
	a.loginProxyTarget = core.NewSignal(cx, "")
	a.downloadsOpen = core.NewSignal(cx, false)
	a.schemeImports = core.NewSignalFunc[map[id.ContentURIString]bool](cx, nil, nil)
	a.exportJob = core.NewSignal[*messageExportJob](cx, nil)
	a.fileDragOver = core.NewSignal(cx, false)
	a.modalRev = core.NewSignal[uint64](cx, 0)
	a.imagePackUploads = core.NewSignalFunc[map[imagePackUploadKey]*imagePackUpload](cx, nil, nil)
	a.imagePackSubscriptionsPending = newKeyedValues[imagePackPendingKey, bool](cx)
	a.modalState = newModalState(cx)
	a.initIncomingShare(cx)
	a.initUserDeck(cx)
	a.installApplicationMenu(cx)

	windowTitle := core.NewMemo(cx, a.windowTitle)
	cx.Effect(func() {
		desktop.SetTitle(cx, windowTitle.Get())
	})
	// Decoded pictures share the media memory budget, so a pane of
	// animated stickers keeps the ones scrolled past.
	cx.Effect(func() {
		cx.SetImageCacheLimit(imageCacheBytes(a.memoryCacheMB.Get()))
	})
	a.trackWindowFrame(cx)
	core.Watch(cx, a.rawWidth.Get, func(width float32) {
		if width == lastWidth {
			return
		}
		lastWidth = width
		a.prof.Record(uiprof.ActorUser, "user.window_resize", string(a.selectedRoom.Get()), map[string]any{
			"w": width,
			"h": float32(cx.Env().Window().Height),
		})
		if a.allowsRightPane() && a.rightPopup.Get() != "" {
			a.rightPopup.Set("")
		}
	})
	cx.OnBackPressWith(func() bool { return a.handleBack(cx) }, core.BackOptions{
		Takes: func() bool { return a.canHandleBack(cx) },
	})
	a.trackKeyboardHeight(cx)
	a.dismissKeyboardOnNav(cx)
	a.bindTranslationAccount(cx)
	a.bindTranscriptionAccount(cx)
	a.handleNotificationPresses(cx)
	a.trackNotificationPermission(cx)
	a.askNotificationPermission(cx)
	a.syncDeviceNotifications(cx)
	a.keepNotifyingInBackground(cx)
	a.keepPushRegistered(cx)
	a.showBadge(cx)
	a.trackIdle(cx)
	a.bindRoomOpen(cx)

	a.prof.Record(uiprof.ActorUI, "startup.root_mounted", string(initialRoom), map[string]any{
		"initial_space": string(initialSpace),
		"initial_room":  string(initialRoom),
	})

	return core.View{
		Ref: &a.rootViewRef,
		// Passive observers for the auto-away fallback; they consume nothing
		// but the mouse's back button, which goes back.
		OnMouseMove: func(core.MouseEvent) { a.noteInput() },
		OnMouseDown: func(e core.MouseButtonEvent) {
			if !a.backMouseButton(cx, e) {
				a.noteInput()
			}
		},
		StyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				FlexGrow:   1,
				Width:      core.Pct(100),
				Height:     core.Pct(100),
				Overflow:   core.Hidden,
				Background: p.View,
			}
		},
		Children: []core.Node{
			// Root application surface (1:1 pixel coordinates for crisp Pango
			// rendering and exact text-selection / context-menu hit testing).
			core.View{
				OnFileDragEnter: func() {
					if a.selectedRoom.GetUntracked() != "" && !a.selectedRoomComposerHidden() {
						a.fileDragOver.Set(true)
					}
				},
				OnFileDragLeave: func() {
					a.fileDragOver.Set(false)
				},
				OnFileDrop: func(uris []string) {
					a.fileDragOver.Set(false)
					if rid := a.selectedRoom.GetUntracked(); rid != "" && a.canComposeIn(rid) {
						a.enqueueDroppedURIs(cx, composerTarget{Room: rid}, uris)
					}
				},
				StyleFunc: func() core.Style {
					p := a.roles()
					return core.Style{
						Width:      core.Pct(100),
						Height:     core.Pct(100),
						Background: p.View,
						Color:      p.Text,
						FontFamily: a.effectiveUIFontFamily(),
						FontSize:   core.Points(a.effectiveUIScale.Get()) * 14,
					}
				},
				Children: []core.Node{
					// A new interface scale builds everything again, since
					// sizes are read once where the interface writes them.
					core.Dynamic(func(cx *core.Scope) core.Node {
						setEffectiveUIScale(a.effectiveUIScale.Get())
						return core.Untracked(cx, func() core.Node { return a.rootContent(cx) })
					}),
				},
			},
		},
	}
}

// dismissKeyboardOnNav hides the software keyboard whenever the user navigates
// to a different pane, room, thread, invite, or toggles message selection.
func (a *App) dismissKeyboardOnNav(cx *core.Scope) {
	type navKey struct {
		pane      singlePane
		room      id.RoomID
		thread    id.EventID
		invite    id.RoomID
		selecting bool
	}
	read := func() navKey {
		var k navKey
		if a.activePane != nil {
			k.pane = a.activePane.Get()
		}
		if a.selectedRoom != nil {
			k.room = a.selectedRoom.Get()
		}
		if a.threadRoot != nil {
			k.thread = a.threadRoot.Get()
		}
		if a.selectedInvite != nil {
			k.invite = a.selectedInvite.Get()
		}
		k.selecting = a.hasSelectedMessages()
		return k
	}
	prev := core.Untracked(cx, read)
	cx.Effect(func() {
		cur := read()
		if cur == prev {
			return
		}
		prev = cur
		if core.Untracked(cx, cx.Env().KeyboardHeight) > 0 {
			cx.DismissKeyboard()
		}
	})
}

// workspaceShown reports whether the root shows a signed-in account's
// workspace rather than startup, sign-in or unlock.
func (a *App) workspaceShown() bool {
	_ = a.rev.Get()
	if a.startupState.Get() != "ready" || a.onlyLockedAccounts() {
		return false
	}
	var loggedIn, verified bool
	if a.store != nil {
		a.store.WithRLock(func(st *state.Store) {
			loggedIn = st.Account.LoggedIn
			verified = st.Account.Verified
		})
	}
	return loggedIn && verified
}

func (a *App) rootContent(cx *core.Scope) core.Node {
	cx.SetScrollbars(appScrollbarMaker(cx, 0))
	return core.Show{
		When: func() bool { return a.startupState.Get() == startupDowngrade },
		Then: func(cx *core.Scope) core.Node {
			return renderDowngradeView(cx, a.roles, a.startupDowngrade, cx.Quit)
		},
		Else: func(cx *core.Scope) core.Node {
			return core.Group{
				core.Show{
					When: a.workspaceShown,
					Then: func(cx *core.Scope) core.Node {
						return a.pushPopOverlay(
							cx,
							func() bool { return a.addingAccount != nil && a.addingAccount.Get() },
							core.Dynamic(func(cx *core.Scope) core.Node {
								_ = a.activeAccountID.Get()
								return a.workspaceView(cx)
							}),
							a.loginView,
							pushPopBack{
								onBack:  func() { a.cancelAddAccount(nil) },
								canBack: func() bool { return cx.Env().KeyboardHeight() == 0 },
							},
						)
					},
					Else: func(cx *core.Scope) core.Node {
						return core.Show{
							When: func() bool { return a.startupState.Get() == "ready" },
							Then: func(cx *core.Scope) core.Node {
								return core.Show{
									When: a.onlyLockedAccounts,
									Then: func(cx *core.Scope) core.Node {
										return core.View{
											Style:    core.Style{FlexGrow: 1, MinHeight: core.Pt(0), PaddingEnv: core.EnvAll(core.EnvSafeArea)},
											Children: []core.Node{a.lockedAccountsView(cx)},
										}
									},
									Else: a.loginView,
								}
							},
							Else: func(cx *core.Scope) core.Node {
								return core.Show{
									When: func() bool { return a.startupState.Get() != startupPending },
									Then: a.startupView,
								}
							},
						}
					},
				},
				a.workspaceBarBack(cx),
				core.Dynamic(func(cx *core.Scope) core.Node {
					_ = a.modalRev.Get()
					return core.Untracked(cx, func() core.Node { return a.accountDialogs(cx) })
				}),
				a.loginProxyDialog(cx),
				a.downloadsDialog(cx),
				a.updateDetailsDialog(cx),
				a.updateRestartDialog(cx),
				a.verificationDialog(cx),
				a.messageExportOverlay(cx),
				a.toastOverlay(cx),
				a.incomingCallOverlay(cx),
				a.callSwitchDialog(cx),
				a.diagnosticBanner(cx),
				a.simulationBanner(cx),
			}
		},
	}
}

const (
	spaceRailWidth       core.Points = 60
	defaultLeftRoomWidth core.Points = 256
	minLeftRoomWidth     core.Points = 180
	maxLeftRoomWidth     core.Points = 420
	defaultRightSidebarW core.Points = 318
	minRightSidebarW     core.Points = 240
	maxRightSidebarW     core.Points = 520
	minChatPaneWidth     core.Points = 320
)

// rightSidebarOpen reports whether the inline right sidebar is visible (full
// layout mode). Its pane kind stays stored while no room is open so reopening
// a room restores it.
func (a *App) rightSidebarOpen() bool {
	if a.rightPane == nil || a.rightPane.Get() == "" || !a.allowsRightPane() {
		return false
	}
	if a.selectedRoom == nil || a.selectedRoom.Get() == "" || a.isSelectedRoomPreview() {
		return false
	}
	return a.selectedInvite == nil || a.selectedInvite.Get() == ""
}

// leftPaneRight is what the left pane keeps clear of on its right: the
// window's edge once the pane fills the window, nothing beside the
// conversation.
func (a *App) leftPaneRight() core.EnvInset {
	if a.isSinglePane() {
		return core.EnvSafeArea
	}
	return core.EnvNone
}

func (a *App) isSpaceRailCollapsed() bool {
	return a.spaceRailCollapsed != nil && a.spaceRailCollapsed.Get()
}

func (a *App) toggleSpaceRailCollapsed() {
	if a.spaceRailCollapsed == nil {
		return
	}
	next := !a.spaceRailCollapsed.GetUntracked()
	a.spaceRailCollapsed.Set(next)
	if a.prefsStore != nil {
		a.prefsStore.Save(func(p *config.Preferences) {
			p.SpaceRailCollapsed = next
		})
	}
}

func (a *App) isComposerMarkdownMode() bool {
	return a.composerMarkdownMode != nil && a.composerMarkdownMode.Get()
}

func (a *App) setComposerMarkdownMode(markdown bool) {
	if a.composerMarkdownMode == nil || a.composerMarkdownMode.GetUntracked() == markdown {
		return
	}
	a.composerMarkdownMode.Set(markdown)
	if a.prefsStore != nil {
		a.prefsStore.Save(func(p *config.Preferences) {
			p.ComposerMarkdownMode = markdown
		})
	}
}

func (a *App) clampedLeftRoomWidth() core.Points {
	w := uiPt(defaultLeftRoomWidth)
	if a.leftRoomWidth != nil {
		w = uiPt(a.leftRoomWidth.Get())
	}
	if w < uiPt(minLeftRoomWidth) {
		w = uiPt(minLeftRoomWidth)
	}
	if w > uiPt(maxLeftRoomWidth) {
		w = uiPt(maxLeftRoomWidth)
	}
	if avail := core.Points(a.logicalWidth()); avail > 0 {
		reserve := uiPt(spaceRailWidth + minChatPaneWidth)
		if a.rightSidebarOpen() {
			rw := uiPt(defaultRightSidebarW)
			if a.rightSidebarWidth != nil {
				rw = uiPt(a.rightSidebarWidth.Get())
			}
			reserve += rw
		}
		if maxFit := avail - reserve; maxFit >= uiPt(minLeftRoomWidth) && w > maxFit {
			w = maxFit
		}
	}
	return w
}

func (a *App) clampedRightSidebarWidth() core.Points {
	w := uiPt(defaultRightSidebarW)
	if a.rightSidebarWidth != nil {
		w = uiPt(a.rightSidebarWidth.Get())
	}
	if w < uiPt(minRightSidebarW) {
		w = uiPt(minRightSidebarW)
	}
	if w > uiPt(maxRightSidebarW) {
		w = uiPt(maxRightSidebarW)
	}
	if avail := core.Points(a.logicalWidth()); avail > 0 {
		lw := uiPt(defaultLeftRoomWidth)
		if a.leftRoomWidth != nil {
			lw = uiPt(a.leftRoomWidth.Get())
		}
		reserve := uiPt(spaceRailWidth) + lw + uiPt(minChatPaneWidth)
		if maxFit := avail - reserve; maxFit >= uiPt(minRightSidebarW) && w > maxFit {
			w = maxFit
		}
	}
	return w
}

func (a *App) sidebarResizeHandle(
	cx *core.Scope,
	label string,
	getStart func() core.Points,
	onResize func(start, delta core.Points, commit bool),
	onReset func(),
) core.Node {
	var start core.Points
	hovered := core.NewSignal(cx, base.HandleIdle)
	return base.ResizeHandle{
		Label:         label,
		Thickness:     uiPt(6),
		OnStateChange: hovered.Set,
		OnDragStart:   func() { start = getStart() },
		OnDragMove:    func(d core.Points) { onResize(start, d, false) },
		OnDragEnd:     func(d core.Points) { onResize(start, d, true) },
		OnDoublePress: onReset,
		StyleFunc: func() core.Style {
			p := a.roles()
			w := core.Points(1)
			bg := p.Hairline
			if st := hovered.Get(); st == base.HandleHovered || st == base.HandleDragging {
				w = uiPt(2)
				bg = p.FillStronger
			}
			return core.Style{
				Width:      core.Pt(w),
				Height:     core.Pct(100),
				Background: bg,
			}
		},
	}
}

func (a *App) workspaceView(cx *core.Scope) core.Node {
	// Clear the open room only when leaving the workspace on logout, not when
	// switching between signed-in accounts or opening the add-account view.
	cx.Cleanup(func() {
		if a.addingAccount != nil && a.addingAccount.GetUntracked() {
			return
		}
		var loggedIn bool
		if a.store != nil {
			a.store.WithRLock(func(st *state.Store) { loggedIn = st.Account.LoggedIn && st.Account.Verified })
		}
		if !loggedIn {
			a.deselectRoom()
			a.selectedInvite.Set("")
		}
	})
	// The panes reach the window's edges, so their colors run on under the
	// status bar, a display cutout and the home indicator. Each keeps its own
	// content clear of them.
	leftShell := func(cx *core.Scope, fullWidth bool) core.Node {
		leftShellRef := new(core.Ref)
		animateLayoutOnToggle(cx, leftShellRef, a.isSpaceRailCollapsed, func() struct{} { return struct{}{} }, motionPaneLayoutAnim)
		return core.View{
			Ref: leftShellRef,
			StyleFunc: func() core.Style {
				p := a.roles()
				st := core.Style{
					Direction:  core.Column,
					Background: p.Sidebar,
				}
				if fullWidth {
					st.FlexGrow = 1
					st.Width = core.Pct(100)
				} else {
					st.Width = core.Pt(core.Insets(cx).Left + uiPt(spaceRailWidth) + a.clampedLeftRoomWidth())
					st.FlexShrink = core.NoShrink
				}
				return st
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{
						FlexGrow:  1,
						Direction: core.Row,
						MinHeight: core.Pt(0),
						Position:  core.Relative,
					},
					Children: []core.Node{
						core.View{
							TestID: "space-rail-container",
							StyleFunc: func() core.Style {
								collapsed := a.isSpaceRailCollapsed()
								w := uiPt(spaceRailWidth)
								op := core.Alpha(1)
								pe := core.PointerEventsAuto
								if collapsed {
									w = 0
									op = core.Alpha(0)
									pe = core.PointerEventsNone
								}
								return core.Style{
									Direction: core.Row,
									// Collapsed, it still keeps the room list
									// clear of a display cutout.
									Width:         core.Pt(core.Insets(cx).Left + w),
									FlexShrink:    core.NoShrink,
									Height:        core.Pct(100),
									Overflow:      core.Hidden,
									Opacity:       op,
									PointerEvents: pe,
									Transition: core.Transition{
										Duration:   motionPane,
										Easing:     snappyCurve,
										Properties: core.TransitionLayout | core.TransitionOpacity,
									},
								}
							},
							Children: []core.Node{a.spaceRail(cx)},
						},
						a.roomSidebar(cx),
						a.userDeckScrim(cx),
					},
				},
				core.View{
					StyleFunc: func() core.Style {
						return core.Style{
							FlexShrink: core.NoShrink,
							PaddingEnv: core.EnvEdges{Left: core.EnvSafeArea, Right: a.leftPaneRight()},
						}
					},
					Children: []core.Node{a.audioBar(cx, leftShellRef), a.callBar(cx, leftShellRef)},
				},
				a.userBar(cx),
				a.userDeckPanel(cx, leftShellRef),
			},
		}
	}
	mainPaneHolder := core.NewHolder(cx, func(cx *core.Scope) core.Node {
		return a.catchBoundary("main pane", nil, a.mainPane)
	})
	conversation := func(insets core.EnvEdges) core.Node {
		return core.View{
			Style:    core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Direction: core.Row, PaddingEnv: insets},
			Children: []core.Node{mainPaneHolder.Place()},
		}
	}

	leftHandle := a.sidebarResizeHandle(
		cx,
		locales.AppResizeRoomSidebar(cx),
		func() core.Points { return a.clampedLeftRoomWidth() },
		func(start, delta core.Points, commit bool) {
			next := start + delta
			if next < uiPt(minLeftRoomWidth) {
				next = uiPt(minLeftRoomWidth)
			}
			if next > uiPt(maxLeftRoomWidth) {
				next = uiPt(maxLeftRoomWidth)
			}
			// The width is kept at 100%, so it follows the interface scale.
			next /= core.Points(uiScale())
			a.leftRoomWidth.Set(next)
			if commit {
				a.prefsStore.Save(func(p *config.Preferences) {
					p.LeftSidebarWidth = int(math.Round(float64(next)))
				})
			}
		},
		func() {
			a.leftRoomWidth.Set(defaultLeftRoomWidth)
			a.prefsStore.Save(func(p *config.Preferences) {
				p.LeftSidebarWidth = int(defaultLeftRoomWidth)
			})
		},
	)

	rightResizing := core.NewSignal(cx, false)
	lastRightPane := core.NewSignal(cx, "members")
	cx.Effect(func() {
		if p := a.rightPane.Get(); p != "" {
			lastRightPane.Set(p)
		}
	})

	rightHandle := a.sidebarResizeHandle(
		cx,
		locales.AppResizeRightSidebar(cx),
		func() core.Points { return a.clampedRightSidebarWidth() },
		func(start, delta core.Points, commit bool) {
			rightResizing.Set(!commit)
			next := start - delta
			if next < uiPt(minRightSidebarW) {
				next = uiPt(minRightSidebarW)
			}
			if next > uiPt(maxRightSidebarW) {
				next = uiPt(maxRightSidebarW)
			}
			next /= core.Points(uiScale())
			a.rightSidebarWidth.Set(next)
			if commit {
				a.prefsStore.Save(func(p *config.Preferences) {
					p.RightSidebarWidth = int(math.Round(float64(next)))
				})
			}
		},
		func() {
			rightResizing.Set(false)
			a.rightSidebarWidth.Set(defaultRightSidebarW)
			a.prefsStore.Save(func(p *config.Preferences) {
				p.RightSidebarWidth = int(defaultRightSidebarW)
			})
		},
	)

	return core.Show{
		When: a.isSinglePane,
		// Single-pane (mobile / narrow): animated push/pop navigation (no resize handles)
		Then: func(cx *core.Scope) core.Node {
			return a.pushPopStack(
				cx,
				func() bool { return a.activePane.Get() == paneChat },
				leftShell(cx, true),
				conversation(core.EnvAll(core.EnvSafeArea)),
				pushPopBack{
					onBack: a.leaveChatOrInvite,
					canBack: func() bool {
						return (a.addingAccount == nil || !a.addingAccount.GetUntracked()) && !a.hasHigherPriorityBack(cx)
					},
				},
			)
		},
		// Half & Full: adaptive resizable split panes
		Else: func(cx *core.Scope) core.Node {
			rightOpen := a.rightSidebarOpen
			type rightSidebarGuard struct {
				room    id.RoomID
				invite  id.RoomID
				allowed bool
			}
			rightSplitRef := new(core.Ref)
			animateLayoutOnToggle(cx, rightSplitRef, rightOpen, func() rightSidebarGuard {
				var rid, inv id.RoomID
				if a.selectedRoom != nil {
					rid = a.selectedRoom.Get()
				}
				if a.selectedInvite != nil {
					inv = a.selectedInvite.Get()
				}
				return rightSidebarGuard{room: rid, invite: inv, allowed: a.allowsRightPane()}
			}, func() core.LayoutAnimation {
				if rightResizing.GetUntracked() {
					return core.LayoutAnimation{}
				}
				return motionPaneLayoutAnim()
			})
			return core.View{
				Style: core.Style{
					FlexGrow:  1,
					Direction: core.Row,
					Width:     core.Pct(100),
					Height:    core.Pct(100),
				},
				Children: []core.Node{
					leftShell(cx, false),
					leftHandle,
					// leftShell stays outside, so toggling the right sidebar never
					// animates it.
					core.View{
						Ref:   rightSplitRef,
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Direction: core.Row},
						Children: []core.Node{
							conversation(core.EnvEdges{Top: core.EnvSafeArea, Bottom: core.EnvSafeArea}),
							core.Show{
								When: rightOpen,
								Then: func(cx *core.Scope) core.Node {
									return rightHandle
								},
							},
							core.View{
								StyleFunc: func() core.Style {
									open := rightOpen()
									w := core.Points(0)
									tx := uiPt(core.Points(24))
									op := core.Alpha(0)
									pe := core.PointerEventsNone
									if open {
										w = a.clampedRightSidebarWidth()
										tx = 0
										op = core.Alpha(1)
										pe = core.PointerEventsAuto
									}
									var tr core.Transition
									if !rightResizing.Get() {
										tr = core.Transition{
											Duration:   motionPane,
											Easing:     snappyCurve,
											Properties: core.TransitionLayout | core.TransitionOpacity | core.TransitionTransform,
										}
									}
									return core.Style{
										// Closed, it still keeps the conversation
										// clear of a display cutout.
										Width:         core.Pt(w + core.Insets(cx).Right),
										FlexShrink:    core.NoShrink,
										Height:        core.Pct(100),
										Overflow:      core.Hidden,
										Opacity:       op,
										PointerEvents: pe,
										Transform:     core.Transform{TranslateX: tx},
										Transition:    tr,
									}
								},
								Children: []core.Node{
									retainedPresence(rightOpen, motionPane, func(cx *core.Scope) core.Node {
										return a.rightSidebar(cx, lastRightPane)
									}),
								},
							},
						},
					},
				},
			}
		},
	}
}

// rightSidebar renders Members, Attachments, Threads, or Emoji inline on wide windows.
func (a *App) rightSidebar(cx *core.Scope, activePane *core.Signal[string]) core.Node {
	paneKind := func() string {
		if p := a.rightPane.Get(); p != "" {
			return p
		}
		return activePane.Get()
	}
	return core.View{
		TestID:    "right-sidebar",
		InertFunc: func() bool { return !cx.Present() },
		StyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				Width:      core.Pt(a.clampedRightSidebarWidth() + core.Insets(cx).Right),
				FlexShrink: core.NoShrink,
				Height:     core.Pct(100),
				Direction:  core.Column,
				PaddingEnv: core.EnvEdges{Top: core.EnvSafeArea, Right: core.EnvSafeArea, Bottom: core.EnvSafeArea},
				Background: p.Sidebar,
			}
		},
		Children: []core.Node{
			// Unified 48pt sidebar header aligned with the chat header
			core.View{
				StyleFunc: func() core.Style {
					p := a.roles()
					return core.Style{
						Height:         core.Pt(uiPt(48)),
						FlexShrink:     core.NoShrink,
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						Padding:        core.Edges{Left: uiPt(16), Right: uiPt(8)},
						Borders:        core.Edges{Bottom: 1},
						BorderColor:    p.Hairline,
					}
				},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string {
							switch paneKind() {
							case "attachments":
								return locales.AttachTitle(cx)
							case emojiRightPane:
								return locales.ChatEmojisStickers(cx)
							case "thread":
								return locales.ThreadTitle(cx)
							case "threads":
								return locales.ThreadsTitle(cx)
							default:
								return locales.MembersTitle(cx)
							}
						},
						MaxLines: 1,
						StyleFunc: func() core.Style {
							return core.Style{
								FlexGrow:   1,
								MinWidth:   core.Pt(0),
								FontSize:   uiPt(14.5),
								FontWeight: core.FontWeightBold,
								Color:      a.roles().Text,
							}
						},
					},
					a.adwCloseButton(cx, func() {
						if paneKind() == "thread" {
							a.closeThread()
							return
						}
						a.rightPane.Set("")
						a.prefsStore.Save(func(p *config.Preferences) {
							p.ShowMembers = false
						})
					}),
				},
			},
			// Active pane content
			core.Dynamic(func(cx *core.Scope) core.Node {
				switch paneKind() {
				case emojiRightPane:
					return core.View{
						Style:    core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Direction: core.Column},
						Children: []core.Node{a.emojiPaneBody(cx)},
					}
				case "thread":
					return a.threadPaneBody(cx)
				case "threads":
					return a.threadsPaneBody(cx)
				case "attachments":
					return core.View{
						Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Direction: core.Column},
						Children: a.attachmentsPaneBody(cx, func() core.Points {
							h := (a.clampedRightSidebarWidth() - uiPt(36)) / 3
							if h < uiPt(64) {
								return uiPt(64)
							}
							return h
						}),
					}
				default:
					return core.View{
						Style:    core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Direction: core.Column},
						Children: a.memberListChildren(cx, true),
					}
				}
			}),
		},
	}
}

func (a *App) toastOverlay(root *core.Scope) core.Node {
	active := func() bool { return a.toastText.Get() != "" || a.exitReport.Get() != nil }
	return animatedPresence(root, active, toastMotion(), func(cx *core.Scope, animated *core.AnimatedStyle) core.Node {
		// Latch the last shown content so a dismissing toast fades out
		// with its final text/actions instead of collapsing on frame 0.
		lastTransient := a.toastText.GetUntracked() != ""
		lastText := a.toastText.GetUntracked()
		lastLimit := a.toastLimit.GetUntracked()
		showTransient := func() bool {
			if cx.Present() && active() {
				lastTransient = a.toastText.Get() != ""
			}
			return lastTransient
		}
		shownText := func() string {
			if cx.Present() {
				if t := a.toastText.Get(); t != "" {
					lastText = t
				}
			}
			return lastText
		}
		shownLimit := core.NewMemo(cx, func() matrix.UserLimit {
			if cx.Present() && a.toastText.Get() != "" {
				lastLimit = a.toastLimit.Get()
			}
			return lastLimit
		})
		pill := func(pointer core.PointerEvents, padding core.Edges, children []core.Node) core.Node {
			return core.View{
				InertFunc: func() bool { return !cx.Present() },
				StyleFunc: func() core.Style {
					p := a.roles()
					return core.Style{
						MaxWidth:    core.Pct(100),
						Background:  p.Popover,
						BorderWidth: 1,
						BorderColor: p.Border,
						// Round ends on one line, and corners that clear the text
						// on more.
						CornerRadius:  uiPt(24),
						Padding:       padding,
						Direction:     core.Row,
						AlignItems:    core.AlignCenter,
						Gap:           uiPt(12),
						PointerEvents: pointer,
						Shadows:       []core.BoxShadow{{Offset: core.Point{Y: uiPt(6)}, Blur: uiPt(18), Color: p.Shadow}},
						Animated:      animated,
					}
				},
				Children: children,
			}
		}
		return core.Overlay{
			Topmost:       true,
			PointerEvents: core.PointerEventsBoxNone,
			StyleFunc: func() core.Style {
				// An overlay's place is in the whole window, behind the
				// software keyboard too.
				safe := core.Insets(cx)
				return core.Style{
					Bottom:         core.Pt(safe.Bottom + cx.Env().KeyboardHeight() + uiPt(28)),
					Left:           core.Pt(0),
					Width:          core.Pct(100),
					Padding:        core.Edges{Left: safe.Left + uiPt(12), Right: safe.Right + uiPt(12)},
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				}
			},
			Children: []core.Node{
				core.Show{
					When: showTransient,
					Then: func(cx *core.Scope) core.Node {
						return core.Dynamic(func(cx *core.Scope) core.Node {
							limit := shownLimit.Get()
							children := []core.Node{
								core.Text{
									ContentFunc: shownText,
									StyleFunc: func() core.Style {
										p := a.roles()
										return core.Style{
											FlexShrink: core.Shrink(1),
											Color:      p.Text,
											FontSize:   uiPt(13),
											FontWeight: core.FontWeightMedium,
										}
									},
								},
							}
							if !matrix.IsWebURL(limit.InfoURI) {
								return pill(core.PointerEventsNone, edgesXY(uiPt(18), uiPt(8)), children)
							}
							children = append(children, a.adwCompactButton(cx, func() string {
								if limit.CanUpgrade {
									return locales.UserLimitUpgrade(cx)
								}
								return locales.UserLimitLearnMore(cx)
							}, adwButtonRegular, func() { cx.OpenURL(limit.InfoURI, nil) }))
							return pill(core.PointerEventsOn, edgesXY(uiPt(12), uiPt(6)), children)
						})
					},
					Else: func(cx *core.Scope) core.Node {
						return pill(core.PointerEventsOn, core.Edges{Left: uiPt(18), Right: uiPt(6), Top: uiPt(6), Bottom: uiPt(6)}, a.exitReportToast(root))
					},
				},
			},
		}
	})
}
