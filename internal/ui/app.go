// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/rs/zerolog"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/custody"
	"crychic/internal/matrix"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/netfault"
	"crychic/internal/secretstore"
	"crychic/internal/state"
	"crychic/internal/theme"
	"crychic/internal/uiprof"
)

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
	workspaces map[string]*accountWorkspace
	store      *state.Store
	matrix     *matrix.Service
	prof       *uiprof.Recorder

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
	proxyPrefs                       *core.Memo[config.ProxyPrefs]
	proxyRouteRev                    *core.Signal[uint64]
	proxySecrets                     secretstore.Store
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
	accountStateRev                  *core.Signal[uint64]
	membersRev                       *core.Signal[uint64]
	presenceRev                      *core.Signal[uint64]
	callsRev                         *core.Signal[uint64]
	threadsRev                       *core.Signal[uint64]
	invitesRev                       *core.Signal[uint64]
	scheduledRev                     *core.Signal[uint64]
	serviceRev                       *core.Signal[uint64] // state kept by the Matrix service rather than the store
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
	// messageOps counts in-flight pins, reaction toggles and resends.
	messageOps *keyedValues[messageOp, int]
	// reactionPillTouchActive is set while a touch started on a reaction pill so
	// the enclosing message row does not also arm its long-touch selection timer.
	reactionPillTouchActive bool

	// pendingLoads tracks active cancellable loading overlays (UI thread only)
	// so system Back, Escape, and room exits cancel them cleanly from frame 0.
	pendingLoadsSeq uint64
	pendingLoads    []pendingLoadCancel

	// voicePlay plays voice messages; made on first use.
	voicePlay *voicePlayer
	// videoVolume and videoMuted preserve video audio settings across clips in one session.
	videoVolume    float64
	videoVolumeSet bool
	videoMuted     bool

	chatView  *chatView
	backStack *backStack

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

	// Optional hooks used in UI tests when a.matrix is nil.
	roomTestHooks
	peopleTestHooks
	messageTestHooks
	runtimeTestHooks
	accountTestHooks
	trustTestHooks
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
