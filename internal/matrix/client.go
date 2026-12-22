// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"database/sql"
	"encoding/json/jsontext"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"crychic/internal/matrix/conn"
	"crychic/internal/matrix/identity"
	"crychic/internal/matrix/media"
	"github.com/rs/zerolog"
	"go.mau.fi/util/dbutil"
	"golang.org/x/sync/singleflight"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli"

	"crychic/internal/cache"
	"crychic/internal/config"
	"crychic/internal/custody"
	"crychic/internal/dbguard"
	"crychic/internal/matrix/calls"
	"crychic/internal/matrix/delayed"
	"crychic/internal/matrix/lru"
	"crychic/internal/matrix/sticky"
	"crychic/internal/netfault"
	"crychic/internal/netproxy"
	"crychic/internal/secretstore"
	"crychic/internal/state"
)

// Service manages Matrix synchronization, encryption, and actions for the UI state.
type Service struct {
	dirs             config.Dirs
	prefs            *config.AccountPrefsStore
	prefsUnsub       func()
	onSessionExpired func(context.Context, id.UserID) error
	log              zerolog.Logger
	store            *state.Store
	cache            *cache.Store
	sqlDB            *sql.DB
	client           *hicli.HiClient
	secrets          secretstore.Store

	identity *identity.Client
	// policyDiscovery replaces the policy server key lookup in tests.
	policyDiscovery *policyServerDiscovery

	localCredentialProtection atomic.Uint32
	conn                      *conn.Connection
	// sessionEnded is set when the server stops accepting this account's
	// token; the account keeps its data until the user signs in again.
	sessionEnded atomic.Bool
	// stopped is set by Stop and LogoutAndClose; Start refuses afterwards.
	stopped atomic.Bool
	// onRestart starts the service again after signing in again, under the
	// lifecycle of whoever owns it. Guarded by mu.
	onRestart func()

	media    *media.Manager
	verifier *verifier

	historySearch       historySearch
	historyPrune        historyPruner
	linkPreviewPrefetch linkPreviewPrefetch

	onChange        func()
	onSessionState  func(raw any)
	onSessionReload func(ctx context.Context)
	notifications   *notificationQueue

	// pushRulesMu serializes multi-request push rule writes so that two quick
	// changes to one room cannot interleave into a mixed rule set.
	pushRulesMu  sync.Mutex
	invitePermMu sync.Mutex
	ignoreMu     sync.Mutex
	// ignoredUsers is read by convertEvent, which also runs under the store lock.
	ignoredUsers        atomic.Pointer[map[id.UserID]struct{}]
	mediaPreviewMu      sync.Mutex
	imagePackWatchMu    sync.Mutex
	personalImagePackMu sync.Mutex
	// keyBackupPrefMu serializes key backup choice writes; keyBackupPrefs is
	// guarded by the store lock.
	keyBackupPrefMu sync.Mutex
	keyBackupPrefs  keyBackupPrefs
	// spaceOrderMu serializes rail reorders; spaceOrders holds each space's
	// MSC3230 orders by event type and is guarded by the store lock.
	spaceOrderMu sync.Mutex
	spaceOrders  map[id.RoomID]spaceOrderPrefs

	// lastNeverSendUnverified tracks the applied key-sharing preference so
	// outbound session rotation runs only on change, not on every Save.
	lastNeverSendUnverified atomic.Bool
	// noNameDisambiguation drops the user ID that a shared display name
	// would otherwise get.
	noNameDisambiguation atomic.Bool

	readSaveMu        sync.Mutex
	pendingReadPos    map[id.RoomID]state.ReadPosition
	readSaveDebouncer *debouncer
	readSaveDone      <-chan struct{}
	readSaveDebounce  time.Duration

	// scheduledTimer wakes checkScheduled when the next scheduled message
	// is due; scheduledMu guards it.
	scheduledMu       sync.Mutex
	scheduledTimer    *time.Timer
	scheduledChecking atomic.Bool

	// recentEmojiWriteMu serializes m.recent_emoji writes; recentEmojiMu guards
	// the fields below and is taken inside the store lock when both are held.
	recentEmojiWriteMu   sync.Mutex
	recentEmojiMu        sync.Mutex
	recentEmojiSynced    recentEmojiContent
	recentEmojiPending   []string
	recentEmojiInflight  []string
	recentEmojiDebouncer *debouncer
	recentEmojiDebounce  time.Duration

	idle                 atomic.Bool
	presencePollMu       sync.Mutex
	presencePollCancel   context.CancelFunc
	presencePollDone     chan struct{}
	presencePollInterval time.Duration
	presenceRetryMu      sync.Mutex
	presenceRetryTimer   *time.Timer
	presenceStopped      bool
	// loggingOut makes Logout single-flight. A second caller returns at once
	// instead of waiting, because hicli calls Logout via LogoutFunc from inside
	// the sync that the running Logout is stopping.
	loggingOut atomic.Bool
	// lastPresence holds the event.Presence last published for the idle and preference state.
	lastPresence atomic.Value

	typingMu    sync.Mutex
	typingRoom  id.RoomID
	typingUntil time.Time

	// sticky holds the rooms' MSC4354 sticky events.
	sticky *sticky.Tracker
	calls  *calls.Calls

	mu                sync.Mutex
	initialLoaded     bool
	preferredSpace    id.RoomID
	activeSpace       id.RoomID
	activeRoom        id.RoomID
	loadedRooms       map[id.RoomID]bool
	paginationQueue   map[id.RoomID][]paginationWaiter
	paginating        map[id.RoomID]bool
	focusedPaginating map[focusedPaginateKey]bool
	roomLRU           *roomLRU
	memberNames       map[id.RoomID]map[id.UserID]memberMeta
	// memberNameKeys counts joined and invited members by folded display
	// name, for the clash check in member_names.go.
	memberNameKeys            map[id.RoomID]map[string]int
	thirdPartyInvites         map[id.RoomID]map[string]PendingThirdPartyInvite
	exchangedThirdPartyTokens map[id.RoomID]map[string]struct{}
	powerLevels               map[id.RoomID]*event.PowerLevelsEventContent
	createEvents              map[id.RoomID]*event.Event
	plMutMu                   sync.Mutex
	botCommands               botCommandCache
	joinRules                 map[id.RoomID]event.JoinRule
	roomJoinRules             map[id.RoomID]event.JoinRule
	historyVisibility         map[id.RoomID]historyVisibility
	roomMediaPreview          map[id.RoomID]state.MediaPreviewConfig
	revealedMedia             map[id.EventID]struct{}
	canonicalAliases          map[id.RoomID]event.CanonicalAliasEventContent
	eventCache                *eventLRU
	replyFetching             map[id.EventID]bool
	replyMisses               map[id.EventID]bool
	presenceFetched           map[id.UserID]time.Time
	// sentReceipts holds the last receipt sent per room, thread and type.
	sentReceipts           map[receiptKey]id.EventID
	presenceInflight       map[id.UserID]bool
	spaceHierarchyFetched  map[id.RoomID]time.Time
	spaceHierarchyInflight map[id.RoomID]bool
	caps                   capabilities
	senderInsecure         senderTrustCache
	userProfiles           *lru.Cache[id.UserID, userProfile]
	// knownBanners keeps each user's last fetched banner past the profile
	// TTL, so a profile shows it at once while it is fetched again.
	knownBanners     *lru.Cache[id.UserID, id.ContentURIString]
	userProfileGroup singleflight.Group
	ownProfileMu     sync.Mutex
	// linkPreviews holds nil for URLs known to have no preview.
	linkPreviews     *lru.Cache[string, *state.LinkPreview]
	linkPreviewGroup singleflight.Group
	// rehostedPreviewImages maps server preview images to our uploads.
	rehostedPreviewImages *lru.Cache[rehostKey, rehostedImage]
	imagePacks            imagePackCache
}

// NewService opens the local database and initializes the Matrix client.
func NewService(dirs config.Dirs, log zerolog.Logger, store *state.Store, cacheStore *cache.Store, onChange func(), secrets ...secretstore.Store) (*Service, error) {
	var vault secretstore.Store
	if len(secrets) > 0 {
		vault = secrets[0]
	}
	return newService(custody.Keys{}, dirs, log, store, cacheStore, onChange, vault)
}

func newService(keys custody.Keys, dirs config.Dirs, log zerolog.Logger, store *state.Store, cacheStore *cache.Store, onChange func(), secrets secretstore.Store) (*Service, error) {
	svc := &Service{
		dirs:                   dirs,
		log:                    log,
		store:                  store,
		cache:                  cacheStore,
		onChange:               onChange,
		notifications:          newNotificationQueue(),
		loadedRooms:            make(map[id.RoomID]bool),
		paginationQueue:        make(map[id.RoomID][]paginationWaiter),
		paginating:             make(map[id.RoomID]bool),
		focusedPaginating:      make(map[focusedPaginateKey]bool),
		roomLRU:                newRoomLRU(maxLoadedRoomsInMemory),
		memberNames:            make(map[id.RoomID]map[id.UserID]memberMeta),
		powerLevels:            make(map[id.RoomID]*event.PowerLevelsEventContent),
		createEvents:           make(map[id.RoomID]*event.Event),
		botCommands:            make(botCommandCache),
		joinRules:              make(map[id.RoomID]event.JoinRule),
		canonicalAliases:       make(map[id.RoomID]event.CanonicalAliasEventContent),
		eventCache:             newEventLRU(maxCachedEvents),
		replyFetching:          make(map[id.EventID]bool),
		replyMisses:            make(map[id.EventID]bool),
		presenceFetched:        make(map[id.UserID]time.Time),
		sentReceipts:           make(map[receiptKey]id.EventID),
		presenceInflight:       make(map[id.UserID]bool),
		spaceHierarchyFetched:  make(map[id.RoomID]time.Time),
		spaceHierarchyInflight: make(map[id.RoomID]bool),
		caps:                   capabilities{value: defaultServerCapabilities()},
		senderInsecure:         make(senderTrustCache),
		userProfiles:           lru.NewTTL[id.UserID, userProfile](userProfileCacheMax, userProfileCacheTTL),
		linkPreviews:           lru.NewTTL[string, *state.LinkPreview](linkPreviewCacheMax, linkPreviewCacheTTL),
	}
	svc.initFeatures()
	svc.readSaveDebouncer = newDebouncer(&svc.readSaveMu)
	svc.recentEmojiDebouncer = newDebouncer(&svc.recentEmojiMu)
	svc.onSessionState = svc.handleEvent
	svc.onSessionReload = svc.reloadSession
	svc.secrets = secrets
	if err := svc.openClient(context.Background(), keys); err != nil {
		return nil, err
	}
	return svc, nil
}

// NewLocalService returns a client-less Service sharing store, for local
// view-state writes (read position, scroll anchor, focused timeline, failed
// send dismissal) when no homeserver service is bound.
func NewLocalService(store *state.Store) *Service {
	svc := &Service{store: store}
	svc.initFeatures()
	return svc
}

// initFeatures builds the features that outlive a session. They look the client
// up on each use, because Logout replaces it.
func (s *Service) initFeatures() {
	client := func() *hicli.HiClient { return s.client }
	s.caps.client = client
	s.caps.log = s.log
	s.caps.onForcedForget = s.purgeArchivedRooms
	s.caps.onChanged = func(c ServerCapabilities) {
		s.media.SetUploadSizeLimit(c.UploadSizeLimit)
		if c.Loaded {
			s.notify()
		}
	}
	s.conn = conn.New(connHost{s}, client, s.store, s.log)
	s.identity = identity.New(identityHost{s}, client, s.store, s.log)
	s.sticky = sticky.New(client, s.isIgnoredSender)
	s.calls = calls.New(callHost{s}, client, s.store, func() *config.AccountPrefsStore { return s.prefs }, s.log, s.sticky)
}

func (s *Service) Conn() *conn.Connection {
	if s == nil {
		return nil
	}
	return s.conn
}

type connHost struct{ *Service }

func (h connHost) Notify()    { h.notify() }
func (h connHost) Recovered() { h.media.ClearTransientFailures() }
func (h connHost) Started(ctx context.Context) {
	go h.startPresence(ctx)
	go h.caps.Fetch(ctx)
}
func (h connHost) SessionExpired(ctx context.Context)       { _ = h.handleSessionExpired(ctx) }
func (h connHost) AwaitingSecrets(ctx context.Context) bool { return h.awaitingSecrets(ctx) }

func (s *Service) Identity() *identity.Client { return s.identity }

type identityHost struct{ s *Service }

func (h identityHost) SelfUserID() id.UserID    { return h.s.selfUserID() }
func (h identityHost) Notify()                  { h.s.notify() }
func (h identityHost) IsWebURL(raw string) bool { return IsWebURL(raw) }
func (h identityHost) UpdateAccountData(ctx context.Context, typ string, build func(jsontext.Value) (any, bool, error)) error {
	return h.s.updateAccountData(ctx, typ, build)
}

// Calls returns the account's calls.
func (s *Service) Calls() *calls.Calls { return s.calls }

// callHost gives calls the parts of the service they need.
type callHost struct{ s *Service }

func (h callHost) MemberName(roomID id.RoomID, userID id.UserID) string {
	return h.s.resolveMemberName(roomID, userID)
}

func (h callHost) MemberAvatar(roomID id.RoomID, userID id.UserID) id.ContentURIString {
	return h.s.resolveMemberAvatar(roomID, userID)
}

func (h callHost) PowerLevels(ctx context.Context, roomID id.RoomID) *event.PowerLevelsEventContent {
	return h.s.roomPowerLevels(ctx, roomID)
}

func (h callHost) IsIgnored(userID id.UserID) bool { return h.s.isIgnoredSender(userID) }

func (h callHost) DelayedEvents() delayed.Support { return h.s.ServerCapabilities().DelayedEvents }

func (h callHost) Notify() { h.s.notify() }

func (h callHost) IncomingCall(in state.IncomingCall) {
	h.s.notifications.show(Notification{
		RoomID:    in.RoomID,
		RoomName:  in.RoomName,
		IsDM:      in.IsDM,
		IsCall:    true,
		Sender:    in.Name,
		AvatarMXC: in.AvatarMXC,
		Sound:     in.Ring,
	})
}

func (h callHost) IncomingCallEnded(roomID id.RoomID) { h.s.notifications.dismiss(roomID) }

func (s *Service) openClient(ctx context.Context, keys custody.Keys) error {
	s.localCredentialProtection.Store(uint32(custody.LocalCredentialProtectionUnknown))
	s.conn.ResetTLS()
	pickleKey, secure := keys.Root, keys.Root != nil
	var err error
	if !secure {
		pickleKey, secure, err = custody.LoadOrCreatePickleKey(filepath.Join(s.dirs.Data, "pickle.key"), s.secrets, s.log)
	} else {
		pickleKey = append([]byte(nil), pickleKey...)
	}
	if err != nil {
		return fmt.Errorf("pickle key: %w", err)
	}
	dbPath := filepath.Join(s.dirs.Data, "matrix.db")
	if err := dbguard.CheckFileWithKey(ctx, dbPath, keys.Matrix, hicli.DatabaseVersionChecks()...); err != nil {
		return err
	}
	dsn := dbguard.FileURI(dbPath, "_pragma=foreign_keys(ON)&_pragma=synchronous(NORMAL)&_pragma=journal_size_limit(67108864)")
	sqlDB, err := custody.OpenMatrixDB(dsn, keys.Matrix)
	if err != nil {
		return fmt.Errorf("open matrix sqlite db: %w", err)
	}

	rawDB, err := dbutil.NewWithDB(sqlDB, "sqlite3")
	if err != nil {
		_ = sqlDB.Close()
		return fmt.Errorf("wrap dbutil db: %w", err)
	}
	rawDB.Log = dbutil.ZeroLogger(s.log.With().Str("component", "db").Logger())

	s.sqlDB = sqlDB
	s.historySearch.open()
	s.historyPrune.open()
	s.linkPreviewPrefetch.open()

	s.client = hicli.New(
		rawDB,
		nil,
		s.log.With().Str("component", "matrix").Logger(),
		pickleKey,
		s.handleEvent,
	)
	netproxy.BindClientProxy(s.client.Client.Client, netproxy.Default().Proxy)
	s.client.InitialDeviceDisplayName = "Crychic Desktop"
	s.applySendKeysTrust(s.prefs.Get().NeverSendToUnverifiedDevices)
	s.client.LogoutFunc = s.handleSessionExpired
	s.client.Client.UserAgent = media.UserAgent()
	s.conn.ObserveHomeserverTLS(s.client.Client)
	s.conn.StartMeter()
	// Wrap after the meter, so the fault dial stays outermost and survives
	// the transport clone that ResetNetworkConnections makes.
	netfault.WrapClient(s.client.Client.Client)
	s.seedInitialPresence()
	s.client.SetKeyBackupUploadEnabled(false)
	s.client.SyncHooks = hicli.SyncHooks{
		DesiredPresence:   s.desiredPresence,
		BeginBatch:        s.conn.BeginBatch,
		EndBatch:          s.conn.EndBatch,
		Failed:            s.conn.SyncFailed,
		Committed:         resumeKeyBackupUploads(s.client),
		Presence:          s.ingestPresence,
		PresencePublished: func(p event.Presence) { s.lastPresence.Store(p) },
		DevicesChanged: func(users []id.UserID) {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				s.refreshSenderTrust(ctx, users)
			}()
		},
	}
	if err := s.initVerification(ctx); err != nil {
		_ = sqlDB.Close()
		s.sqlDB = nil
		return err
	}
	s.media = media.NewWithRouter(&hicliSession{svc: s}, s.cache, netproxy.Default())
	for _, c := range s.media.Clients() {
		s.conn.MeterClient(c)
	}
	if err := s.client.UpgradeDatabases(ctx); err != nil {
		_ = sqlDB.Close()
		s.sqlDB = nil
		return err
	}
	protection := custody.LocalCredentialProtectionDisabled
	if secure {
		if err := s.client.EncryptAccountTokens(ctx, pickleKey); err != nil {
			_ = sqlDB.Close()
			s.sqlDB = nil
			return fmt.Errorf("protect account tokens: %w", err)
		}
		protection = keys.Protection
		if protection == custody.LocalCredentialProtectionUnknown {
			protection = custody.LocalCredentialProtectionSystemStorage
		}
	}
	s.localCredentialProtection.Store(uint32(protection))
	return nil
}

func (s *Service) AccountPrefs() *config.AccountPrefsStore { return s.prefs }
func (s *Service) Cache() *cache.Store                     { return s.cache }
func (s *Service) Store() *state.Store                     { return s.store }
func (s *Service) Dirs() config.Dirs                       { return s.dirs }
func (s *Service) SetSessionExpiredHandler(fn func(context.Context, id.UserID) error) {
	s.mu.Lock()
	s.onSessionExpired = fn
	s.mu.Unlock()
}

// SetRestartHandler sets how the service starts again after signing in
// again, so the start runs under its owner's lifecycle.
func (s *Service) SetRestartHandler(fn func()) {
	s.mu.Lock()
	s.onRestart = fn
	s.mu.Unlock()
}

func (s *Service) handleSessionExpired(ctx context.Context) error {
	var userID id.UserID
	if s.client != nil && s.client.Account != nil {
		userID = s.client.Account.UserID
	} else {
		userID = s.selfUserID()
	}
	s.mu.Lock()
	fn := s.onSessionExpired
	s.mu.Unlock()
	if fn == nil {
		// A sign-in still in progress has nothing worth keeping.
		return s.Logout(ctx)
	}
	if !s.sessionEnded.CompareAndSwap(false, true) {
		return nil
	}
	s.log.Warn().Msg("Server ended the session, keeping local data until the user signs in again")
	s.pausePresence()
	s.notify()
	return fn(ctx, userID)
}
