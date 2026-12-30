// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"crychic/internal/matrix/media"

	"github.com/rs/zerolog"
	"maunium.net/go/mautrix/id"

	"crychic/internal/cache"
	"crychic/internal/config"
	"crychic/internal/connstate"
	"crychic/internal/custody"
	"crychic/internal/dbguard"
	"crychic/internal/hicli"
	"crychic/internal/netproxy"
	"crychic/internal/secretstore"
	"crychic/internal/state"
)

const (
	backgroundMediaMemoryMaxBytes int64 = 16 << 20
	backgroundMediaMemoryMaxItems       = 256
)

var (
	ErrLockedAccountsPresent = errors.New("cannot change local encryption while accounts locked")
	ErrEncryptionBusy        = errors.New("local encryption change already in progress")
)

type AccountNotificationHandler interface {
	OnAccountNotification(Notification)
	OnAccountNotificationsDismissed(accountID string, roomID id.RoomID)
}

type AccountSummary struct {
	Locked, Unlocking bool
	IsGuest           bool
	ID                string
	UserID            id.UserID
	HomeserverURL     string
	DisplayName       string
	AvatarMXC         id.ContentURIString
	LoggedIn          bool
	Verified          bool
	SyncStatus        state.SyncStatus
	ConnState         connstate.State
	Presence          state.PresenceState
	UnreadHighlights  int
	UnreadNotifs      int
	UnreadMessages    int
	InviteCount       int
	Active            bool
}

type AccountSession struct {
	ID      string
	Dirs    config.Dirs
	Store   *state.Store
	Prefs   *config.AccountPrefsStore
	Cache   *cache.Store
	Service *Service

	restored    bool
	cancelStart context.CancelFunc
	started     sync.WaitGroup
}

func (s *AccountSession) account() (a state.AccountState) {
	s.Store.WithRLock(func(st *state.Store) { a = st.Account })
	return
}

func (s *AccountSession) entry() config.AccountEntry {
	a := s.account()
	return config.AccountEntry{
		ID:            s.ID,
		IsGuest:       a.IsGuest,
		UserID:        string(a.UserID),
		HomeserverURL: a.HomeserverURL,
		DisplayName:   a.DisplayName,
		AvatarMXC:     string(a.AvatarMXC),
	}
}

type AccountManager struct {
	baseDirs    config.Dirs
	globalPrefs *config.PrefsStore
	log         zerolog.Logger
	secrets     secretstore.Store
	custody     *custody.Custodian

	// Lock order: pendingMu, mu, then the custodian's own lock.
	mu sync.RWMutex
	// pendingMu is held by whatever starts or ends a pending account, changes
	// the passphrase vault or begins an encryption change, which then runs on
	// under migrating.
	pendingMu            sync.Mutex
	sessions             []*AccountSession
	registry             config.AccountRegistry
	unlocking            map[string]bool
	pending              *AccountSession
	stopped              bool
	migrating            bool
	onSessionsReloaded   func()
	run                  context.Context
	cancel               context.CancelFunc
	unsub                func()
	unsubscribeOverrides func()
	wg                   sync.WaitGroup
	notifications        AccountNotificationHandler
	onChange             func(string)
	onActiveChanged      func(string, string)
	onSessionExpired     func(string, id.UserID)
	overrides            atomic.Pointer[config.OverridesWatcher]
	scansQRCodes         atomic.Bool
	// unattended is set by LoadUnattended for the accounts it opens.
	unattended bool
}

func NewAccountManager(baseDirs config.Dirs, globalPrefs *config.PrefsStore, log zerolog.Logger, secrets secretstore.Store) *AccountManager {
	m := &AccountManager{baseDirs: baseDirs, globalPrefs: globalPrefs, log: log, secrets: secrets}
	m.custody = custody.New(globalPrefs.DB(), secrets, m.warn)
	return m
}

// SetScansQRCodes says whether this device has a camera that reads QR codes, so
// accounts opened after it offer to scan another device's verification code.
func (m *AccountManager) SetScansQRCodes(on bool) {
	m.scansQRCodes.Store(on)
}

func (m *AccountManager) SetOnChange(v func(string)) {
	m.mu.Lock()
	m.onChange = v
	m.mu.Unlock()
}

func (m *AccountManager) SetOnActiveChanged(v func(string, string)) {
	m.mu.Lock()
	m.onActiveChanged = v
	m.mu.Unlock()
}

func (m *AccountManager) SetOnSessionExpired(v func(string, id.UserID)) {
	m.mu.Lock()
	m.onSessionExpired = v
	m.mu.Unlock()
}

func (m *AccountManager) SetNotificationHandler(v AccountNotificationHandler) {
	m.mu.Lock()
	m.notifications = v
	m.mu.Unlock()
}

func (m *AccountManager) changed(accountID string) {
	m.mu.RLock()
	fn := m.onChange
	registered := m.sessionLocked(accountID) != nil
	pending := m.pending
	m.mu.RUnlock()
	if pending != nil && pending.ID == accountID {
		m.applyOverrides(pending)
	}
	if registered {
		m.SyncRegistryMetadata()
	}
	if fn != nil {
		fn(accountID)
	}
}

func (m *AccountManager) activeChanged(prev, next string) {
	m.mu.RLock()
	fn := m.onActiveChanged
	m.mu.RUnlock()
	if prev != next && fn != nil {
		fn(prev, next)
	}
	m.changed(next)
}

func (m *AccountManager) warn(err error) {
	if err != nil {
		m.log.Warn().Err(err).Msg("Account storage error")
	}
}

func (m *AccountManager) closedAccount(accountID string) (custody.Account, error) {
	dirs, err := config.AccountDirs(m.baseDirs, accountID)
	return custody.Account{ID: accountID, Dirs: dirs}, err
}

func (m *AccountManager) checkAccountDatabases(ctx context.Context, accountID string) error {
	a, err := m.closedAccount(accountID)
	if err != nil {
		return err
	}
	return m.custody.CheckDatabases(ctx, a)
}

func (m *AccountManager) LoadLocal(ctx context.Context) (err error) {
	db := m.globalPrefs.DB()
	// Check any unmigrated single-account files before touching directories.
	if err := hicli.CheckDatabaseFile(ctx, filepath.Join(m.baseDirs.Data, "matrix.db")); err != nil {
		return err
	}
	if err := cache.CheckFile(ctx, filepath.Join(m.baseDirs.Cache, "cache.db")); err != nil {
		return err
	}
	_, migrated, err := config.MigrateSingleAccount(ctx, db, m.baseDirs, m.warn)
	if err != nil {
		return err
	}
	reg, found, err := config.LoadAccountRegistry(ctx, db, m.baseDirs.Config, m.warn)
	if err != nil {
		return err
	}
	if len(reg.Accounts) == 0 {
		if err := m.dropVaultWithoutAccounts(ctx); err != nil {
			return err
		}
	}
	vaultLocked, err := m.custody.LoadVaultState(ctx, len(reg.Accounts))
	if err != nil {
		return err
	}
	locked := make(map[string]bool)
	for _, e := range reg.Accounts {
		if vaultLocked {
			locked[e.ID] = true
			continue
		}
		if err := m.checkAccountDatabases(ctx, e.ID); err != nil {
			if errors.Is(err, dbguard.ErrDatabaseDowngrade) || ctx.Err() != nil {
				return err
			}
			m.warn(err)
			locked[e.ID] = true
		}
	}
	if found {
		config.CleanupOrphanAccountDirs(m.baseDirs, reg, m.warn)
		keep := make([]string, 0, len(reg.Accounts))
		for _, a := range reg.Accounts {
			keep = append(keep, a.ID)
		}
		m.warn(db.DeleteOtherAccounts(ctx, keep))
	}
	var sessions []*AccountSession
	defer func() {
		if err != nil {
			for _, s := range sessions {
				m.stop(s)
			}
		}
	}()
	next := config.AccountRegistry{ActiveAccountID: reg.ActiveAccountID}
	for _, e := range reg.Accounts {
		if locked[e.ID] {
			next.Accounts = append(next.Accounts, e)
			continue
		}
		s, openErr := m.openSession(ctx, e.ID, migrated || e.MigratePrefs, false)
		if openErr != nil {
			if errors.Is(openErr, dbguard.ErrDatabaseDowngrade) {
				return openErr
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			m.warn(fmt.Errorf("load account %s: %w", e.ID, openErr))
			next.Accounts = append(next.Accounts, e)
			continue
		}
		if !s.account().LoggedIn {
			if !migrated {
				m.stop(s)
				next.Accounts = append(next.Accounts, e)
				continue
			}
			m.warn(m.destroy(ctx, s))
			continue
		}
		sessions = append(sessions, s)
		next.Accounts = append(next.Accounts, s.entry())
	}
	next.Normalize()
	selectAvailableAccount(&next, sessions)
	if migrated || len(reg.Accounts) > 0 {
		if err = config.SaveAccountRegistry(ctx, db, next); err != nil {
			return err
		}
	}
	// All accounts have imported their preferences (including any MigratePrefs
	// single-account migration), so the legacy device preferences.json is safe
	// to remove.
	config.RemoveLegacyPreferences(m.baseDirs.Config, m.warn)
	m.mu.Lock()
	m.sessions = sessions
	m.registry = next
	previous := m.globalPrefs.Get()
	m.unsub = m.globalPrefs.Subscribe(func(config.Preferences) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.stopped {
			return
		}
		p := m.globalPrefs.Get()
		if p.MediaCacheMB != previous.MediaCacheMB {
			for _, s := range m.allLocked() {
				s.Service.SetMediaCacheMaxBytes(config.MediaCacheBytes(p.MediaCacheMB))
			}
		}
		if p.MediaCacheMaxAgeDays != previous.MediaCacheMaxAgeDays {
			for _, s := range m.allLocked() {
				s.Service.SetMediaCacheMaxAge(config.MediaCacheMaxAge(p.MediaCacheMaxAgeDays))
			}
		}
		if p.HistoryMaxAgeDays != previous.HistoryMaxAgeDays {
			for _, s := range m.allLocked() {
				s.Service.SetHistoryMaxAge(config.HistoryMaxAge(p.HistoryMaxAgeDays))
			}
		}
		if p.NoNameDisambiguation != previous.NoNameDisambiguation {
			for _, s := range m.allLocked() {
				go s.Service.SetNameDisambiguation(!p.NoNameDisambiguation)
			}
		}
		if p.HideJoinLeaves != previous.HideJoinLeaves || p.HideDeletedMessages != previous.HideDeletedMessages {
			for _, s := range m.allLocked() {
				go s.Service.SetPreviewFilters(p.HideJoinLeaves, p.HideDeletedMessages)
			}
		}
		if p.KeepSentMedia != previous.KeepSentMedia {
			for _, s := range m.allLocked() {
				s.Service.SetKeepSentMedia(p.KeepSentMedia)
			}
		}
		if p.MemoryCacheItems != previous.MemoryCacheItems || p.EffectiveMemoryCacheMB() != previous.EffectiveMemoryCacheMB() {
			m.budgetsLocked()
		}
		previous = p
	})
	m.budgetsLocked()
	m.mu.Unlock()
	for _, s := range sessions {
		m.applyOverrides(s)
	}
	return nil
}

// dropVaultWithoutAccounts clears the vault that older builds left behind when
// the last account logged out. A database still on disk means the account list
// was lost instead, and only the vault holds its key.
func (m *AccountManager) dropVaultWithoutAccounts(ctx context.Context) error {
	configured, err := m.custody.VaultConfigured(ctx)
	if err != nil || !configured {
		return err
	}
	left, err := config.HasAccountDatabase(m.baseDirs)
	if err != nil || left {
		m.warn(err)
		return nil
	}
	return m.custody.DropVaultWith(func(context.Context) error { return nil })
}

func (m *AccountManager) openSession(ctx context.Context, accountID string, migrate, pending bool) (_ *AccountSession, err error) {
	dirs, err := config.AccountDirs(m.baseDirs, accountID)
	if err != nil {
		return nil, err
	}
	if err = config.EnsureDirs(dirs); err != nil {
		return nil, err
	}
	if pending {
		defer func() {
			if err != nil {
				m.warn(custody.DeletePickleKey(dirs.Data, m.secrets))
			}
		}()
	}
	global := m.globalPrefs.Get()
	log := m.log.With().Str("account", accountID).Logger()
	var legacy func() (config.AccountPreferences, error)
	if !pending {
		legacy = config.LegacyAccountSource(dirs.Config, m.baseDirs.Config, migrate)
	}
	prefs, err := config.OpenAccountPrefsStore(ctx, m.globalPrefs.DB(), accountID, legacy, func(err error) {
		log.Warn().Err(err).Msg("Ignoring saved account setting")
	})
	if err != nil {
		return nil, err
	}
	if !pending {
		config.RemoveLegacyPreferences(dirs.Config, m.warn)
	}
	p := prefs.Get()
	account := custody.Account{ID: accountID, Dirs: dirs}
	var keys custody.Keys
	if pending {
		keys, err = m.custody.CreateKeys(ctx, account)
	} else {
		keys, err = m.custody.PrepareDatabases(ctx, account)
	}
	if err != nil {
		return nil, err
	}
	defer keys.Clear()
	c, err := cache.OpenWithKey(filepath.Join(dirs.Cache, "cache.db"), config.MediaCacheBytes(global.MediaCacheMB), keys.Cache)
	if err != nil {
		return nil, err
	}
	c.SetMaxAge(config.MediaCacheMaxAge(global.MediaCacheMaxAgeDays))
	s := &AccountSession{
		ID: accountID, Dirs: dirs, Cache: c, Store: state.NewStore(),
		Prefs: prefs, restored: !pending,
	}
	s.Prefs.SetErrorHandler(func(err error) { log.Error().Err(err).Msg("Failed to save account preferences") })
	svc, err := newService(keys, dirs, log, s.Store, c, func() { m.changed(accountID) }, m.secrets, m.scansQRCodes.Load())
	if err != nil {
		c.Close()
		return nil, err
	}
	s.Service = svc
	svc.databaseKeys = func(ctx context.Context) (custody.Keys, error) { return m.custody.DatabaseKeys(ctx, account) }
	if m.unattended {
		svc.setUnattended()
	}
	svc.SetAccountPrefsStore(s.Prefs)
	svc.SetKeepSentMedia(global.KeepSentMedia)
	svc.SetNameDisambiguation(!global.NoNameDisambiguation)
	svc.SetPreviewFilters(global.HideJoinLeaves, global.HideDeletedMessages)
	svc.SetHistoryMaxAge(config.HistoryMaxAge(global.HistoryMaxAgeDays))
	svc.SetPreferredSpace(id.RoomID(p.LastSpace))
	if !pending {
		m.attach(s)
	}
	if err := svc.LoadLocal(ctx); err != nil {
		m.stop(s)
		return nil, err
	}
	if s.account().LoggedIn {
		m.warn(m.custody.DeleteSpareKeys(account, keys))
	}
	return s, nil
}

// SetOverrides applies the account settings w's settings.json sets to every
// account, now and whenever the file changes.
func (m *AccountManager) SetOverrides(w *config.OverridesWatcher) {
	m.pendingMu.Lock()
	defer m.pendingMu.Unlock()
	if m.stopped {
		return
	}
	if m.unsubscribeOverrides != nil {
		m.unsubscribeOverrides()
	}
	m.overrides.Store(w)
	m.unsubscribeOverrides = w.Subscribe(func(config.Overrides) {
		m.mu.RLock()
		sessions := slices.Clone(m.allLocked())
		m.mu.RUnlock()
		for _, s := range sessions {
			m.applyOverrides(s)
		}
	})
}

// applyOverrides gives s the account settings settings.json sets for its
// user.
func (m *AccountManager) applyOverrides(s *AccountSession) {
	if w := m.overrides.Load(); w != nil {
		s.Prefs.SetOverrides(w.Current().Account(string(s.account().UserID)))
	}
}

func (m *AccountManager) attach(s *AccountSession) {
	s.Service.SetNotificationHandler(accountNotifications{m, s})
	s.Service.SetRestartHandler(func() { m.restart(s) })
	s.Service.SetSessionExpiredHandler(func(_ context.Context, user id.UserID) error {
		// The account and its data stay; the user is asked to sign in again.
		// hicli may be calling from sync itself, so notify on another goroutine.
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.stopped || m.onSessionExpired == nil {
			return nil
		}
		fn := m.onSessionExpired
		m.wg.Go(func() { fn(s.ID, user) })
		return nil
	})
}

type accountNotifications struct {
	m *AccountManager
	s *AccountSession
}

func (n accountNotifications) handler() AccountNotificationHandler {
	n.m.mu.RLock()
	defer n.m.mu.RUnlock()
	if n.m.stopped || !slices.Contains(n.m.sessions, n.s) {
		return nil
	}
	return n.m.notifications
}

func (n accountNotifications) OnNotification(v Notification) {
	if h := n.handler(); h != nil {
		a := n.s.account()
		v.AccountID = n.s.ID
		v.AccountUserID = a.UserID
		v.AccountDisplayName = a.DisplayName
		h.OnAccountNotification(v)
	}
}

func (n accountNotifications) OnNotificationsDismissed(room id.RoomID) {
	if h := n.handler(); h != nil {
		h.OnAccountNotificationsDismissed(n.s.ID, room)
	}
}

func (m *AccountManager) Start(ctx context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cancel != nil || m.stopped {
		return
	}
	m.run, m.cancel = context.WithCancel(ctx)
	for _, s := range m.sessions {
		// Login already starts sync for accounts committed before manager startup.
		if s.restored {
			m.startLocked(s)
		}
	}
}

// startLocked starts s under the manager's run context and s.started, so
// destroy and FlushAndStop cancel and wait for it.
func (m *AccountManager) startLocked(s *AccountSession) {
	start, cancelStart := context.WithCancel(m.run)
	if prev := s.cancelStart; prev != nil {
		s.cancelStart = func() { prev(); cancelStart() }
	} else {
		s.cancelStart = cancelStart
	}
	s.started.Go(func() {
		if err := s.Service.Start(start); err != nil {
			m.log.Error().Err(err).Str("account", s.ID).Msg("Failed to start account")
		}
	})
}

// restart starts s again after it signed in again. Accounts already removed
// or a manager that is stopping or not yet started are left alone.
func (m *AccountManager) restart(s *AccountSession) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopped || m.run == nil || !slices.Contains(m.sessions, s) {
		return
	}
	m.startLocked(s)
}

func (m *AccountManager) Sessions() []*AccountSession {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return slices.Clone(m.sessions)
}

// AccountCount includes locked accounts. Sessions contains only open accounts.
func (m *AccountManager) AccountCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.registry.Accounts)
}

func (m *AccountManager) ActiveAccountID() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.registry.ActiveAccountID
}

func (m *AccountManager) sessionLocked(accountID string) *AccountSession {
	for _, s := range m.sessions {
		if s.ID == accountID {
			return s
		}
	}
	return nil
}

func (m *AccountManager) ActiveSession() *AccountSession {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.sessionLocked(m.registry.ActiveAccountID)
}

func (m *AccountManager) Session(accountID string) *AccountSession {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.sessionLocked(accountID)
}

func (m *AccountManager) HasAccount(accountID string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.registry.Find(accountID)
	return ok
}

func (m *AccountManager) HasUserID(userID id.UserID) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.hasUserLocked(userID)
}

func (m *AccountManager) hasUserLocked(userID id.UserID) bool {
	return slices.ContainsFunc(m.registry.Accounts, func(e config.AccountEntry) bool { return e.UserID == string(userID) })
}

func (m *AccountManager) Summaries() []AccountSummary {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]AccountSummary, 0, len(m.registry.Accounts))
	for _, e := range m.registry.Accounts {
		s := m.sessionLocked(e.ID)
		if s == nil {
			out = append(out, AccountSummary{ID: e.ID, UserID: id.UserID(e.UserID), DisplayName: e.DisplayName, HomeserverURL: e.HomeserverURL, Locked: true, Unlocking: m.unlocking[e.ID]})
			continue
		}
		var v AccountSummary
		s.Store.WithRLock(func(st *state.Store) {
			a := st.Account
			v = AccountSummary{
				ID:            s.ID,
				IsGuest:       a.IsGuest,
				UserID:        a.UserID,
				HomeserverURL: a.HomeserverURL,
				DisplayName:   a.DisplayName,
				AvatarMXC:     a.AvatarMXC,
				LoggedIn:      a.LoggedIn,
				Verified:      a.Verified,
				SyncStatus:    a.SyncStatus,
				Presence:      st.Presence[a.UserID],
				InviteCount:   len(st.Invites),
				Active:        s.ID == m.registry.ActiveAccountID,
			}
			for _, r := range st.Rooms {
				if r.IsSpace || st.HiddenByUpgradeLocked(r) {
					continue
				}
				v.UnreadHighlights += r.UnreadHighlights
				v.UnreadNotifs += r.UnreadNotifs
				v.UnreadMessages += r.UnreadMessages
			}
		})
		v.ConnState, _ = s.Service.Conn().ConnState()
		out = append(out, v)
	}
	return out
}

func (m *AccountManager) TotalBadgeCount() int {
	total := 0
	for _, s := range m.Sessions() {
		if !s.Prefs.Get().Notifications.Enabled {
			continue
		}
		rooms := s.Prefs.RoomNotifyOverrides()
		s.Store.WithRLock(func(st *state.Store) {
			for room, r := range st.Rooms {
				if !r.IsSpace && !st.HiddenByUpgradeLocked(r) && rooms[string(room)] != config.RoomNotifyOff {
					total += r.UnreadHighlights
				}
			}
		})
	}
	return total
}

func (m *AccountManager) allLocked() []*AccountSession {
	if m.pending == nil {
		return m.sessions
	}
	return append(slices.Clip(m.sessions), m.pending)
}

func (m *AccountManager) budgetsLocked() {
	p := m.globalPrefs.Get()
	for _, s := range m.allLocked() {
		items, b := p.MemoryCacheItems, int64(p.EffectiveMemoryCacheMB())<<20
		if s.ID != m.registry.ActiveAccountID && s != m.pending {
			items = min(items, backgroundMediaMemoryMaxItems)
			b = min(b, backgroundMediaMemoryMaxBytes)
		}
		s.Service.SetMediaMemoryLimits(items, b)
	}
}

func (m *AccountManager) saveLocked(reg config.AccountRegistry) error {
	if err := config.SaveAccountRegistry(context.Background(), m.globalPrefs.DB(), reg); err != nil {
		return err
	}
	m.registry = reg
	return nil
}

// saveRemovalLocked saves reg after an account left it. The vault goes with the
// last account.
func (m *AccountManager) saveRemovalLocked(reg config.AccountRegistry) error {
	if len(reg.Accounts) > 0 || !m.custody.VaultActive() {
		return m.saveLocked(reg)
	}
	err := m.custody.DropVaultWith(func(ctx context.Context) error {
		return config.SaveAccountRegistry(ctx, m.globalPrefs.DB(), reg)
	})
	if err != nil {
		return err
	}
	m.registry = reg
	return nil
}

// cancelPendingBeforeRemoval discards the sign-in in progress when removing
// accountID drops the vault, which holds the pending account's key too. The
// caller holds pendingMu.
func (m *AccountManager) cancelPendingBeforeRemoval(ctx context.Context, accountID string) {
	m.mu.RLock()
	last := len(m.registry.Accounts) == 1 && m.registry.Accounts[0].ID == accountID
	busy := m.stopped || m.migrating || m.unlocking[accountID]
	m.mu.RUnlock()
	if last && !busy && m.custody.VaultActive() {
		m.warn(m.cancelPending(ctx))
	}
}

func (m *AccountManager) SwitchAccount(accountID string) (*AccountSession, error) {
	m.mu.Lock()
	s := m.sessionLocked(accountID)
	if s == nil {
		m.mu.Unlock()
		return nil, ErrAccountNotFound
	}
	reg := m.registry.Clone()
	prev := reg.ActiveAccountID
	if prev == accountID {
		m.mu.Unlock()
		return s, nil
	}
	reg.ActiveAccountID = accountID
	if err := m.saveLocked(reg); err != nil {
		m.mu.Unlock()
		return nil, err
	}
	m.budgetsLocked()
	m.mu.Unlock()
	m.activeChanged(prev, accountID)
	return s, nil
}

func (m *AccountManager) PendingSession() *AccountSession {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.pending
}

func (m *AccountManager) EnsureLoginSession(ctx context.Context) (*AccountSession, error) {
	m.pendingMu.Lock()
	defer m.pendingMu.Unlock()
	if s := m.PendingSession(); s != nil {
		return s, nil
	}
	return m.beginAddAccount(ctx)
}

func (m *AccountManager) BeginAddAccount(ctx context.Context) (*AccountSession, error) {
	m.pendingMu.Lock()
	defer m.pendingMu.Unlock()
	return m.beginAddAccount(ctx)
}

func (m *AccountManager) beginAddAccount(ctx context.Context) (*AccountSession, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.RLock()
	stopped, migrating := m.stopped, m.migrating
	m.mu.RUnlock()
	if migrating {
		return nil, ErrEncryptionBusy
	}
	if stopped {
		return nil, context.Canceled
	}
	if err := m.cancelPending(ctx); err != nil {
		return nil, err
	}
	accountID, err := config.NewAccountID()
	if err != nil {
		return nil, err
	}
	s, err := m.openSession(ctx, accountID, false, true)
	if err != nil {
		return nil, errors.Join(err, m.cleanupAccount(accountID))
	}
	m.mu.Lock()
	m.pending = s
	global := m.globalPrefs.Get()
	s.Service.SetMediaCacheMaxBytes(config.MediaCacheBytes(global.MediaCacheMB))
	s.Service.SetMediaCacheMaxAge(config.MediaCacheMaxAge(global.MediaCacheMaxAgeDays))
	s.Service.SetHistoryMaxAge(config.HistoryMaxAge(global.HistoryMaxAgeDays))
	m.budgetsLocked()
	m.mu.Unlock()
	m.applyOverrides(s)
	return s, nil
}

func (m *AccountManager) CancelPendingAccount(ctx context.Context) error {
	return m.CancelPendingSession(ctx, m.PendingSession())
}

func (m *AccountManager) CancelPendingSession(ctx context.Context, pending *AccountSession) error {
	m.pendingMu.Lock()
	defer m.pendingMu.Unlock()
	if m.PendingSession() != pending {
		return nil
	}
	return m.cancelPending(ctx)
}

func (m *AccountManager) cancelPending(ctx context.Context) error {
	m.mu.Lock()
	s := m.pending
	m.pending = nil
	m.mu.Unlock()
	if s == nil {
		return nil
	}
	return m.destroy(ctx, s)
}

func (m *AccountManager) CommitPendingAccount() (*AccountSession, error) {
	return m.CommitPendingSession(m.PendingSession())
}

func (m *AccountManager) CommitPendingSession(s *AccountSession) (*AccountSession, error) {
	m.mu.Lock()
	if s == nil || s != m.pending {
		m.mu.Unlock()
		return nil, ErrPendingAccountNotReady
	}
	a := s.account()
	if !a.LoggedIn || !a.Verified || a.UserID == "" {
		m.mu.Unlock()
		return nil, ErrPendingAccountNotReady
	}
	if m.hasUserLocked(a.UserID) {
		m.mu.Unlock()
		return nil, ErrDuplicateAccount
	}
	reg := m.registry.Clone()
	prev := reg.ActiveAccountID
	reg.Accounts = append(reg.Accounts, s.entry())
	reg.ActiveAccountID = s.ID
	if err := m.saveLocked(reg); err != nil {
		m.mu.Unlock()
		return nil, err
	}
	m.pending = nil
	m.sessions = append(m.sessions, s)
	m.attach(s)
	m.budgetsLocked()
	m.mu.Unlock()
	m.applyOverrides(s)
	m.activeChanged(prev, s.ID)
	return s, nil
}

func (m *AccountManager) LogoutAccount(ctx context.Context, accountID string) (string, error) {
	return m.removeAccount(ctx, accountID)
}

func (m *AccountManager) removeAccount(ctx context.Context, accountID string) (string, error) {
	s, prev, next, err := m.unregister(ctx, accountID)
	if err != nil {
		return prev, err
	}
	m.activeChanged(prev, next)
	return next, m.destroy(ctx, s)
}

// unregister takes the open account accountID out of the registry and hands
// its session to the caller.
func (m *AccountManager) unregister(ctx context.Context, accountID string) (s *AccountSession, prev, next string, err error) {
	m.pendingMu.Lock()
	defer m.pendingMu.Unlock()
	m.cancelPendingBeforeRemoval(ctx, accountID)
	m.mu.Lock()
	defer m.mu.Unlock()
	s = m.sessionLocked(accountID)
	prev = m.registry.ActiveAccountID
	if m.migrating {
		return nil, prev, "", ErrEncryptionBusy
	}
	if s == nil || m.stopped {
		return nil, prev, "", ErrAccountNotFound
	}
	reg := m.registry.Clone()
	i := slices.Index(m.sessions, s)
	reg.Accounts = slices.DeleteFunc(reg.Accounts, func(e config.AccountEntry) bool { return e.ID == accountID })
	reg.Normalize()
	remaining := slices.Delete(slices.Clone(m.sessions), i, i+1)
	selectAvailableAccount(&reg, remaining)
	if err := m.saveRemovalLocked(reg); err != nil {
		return nil, prev, "", err
	}
	m.sessions = remaining
	m.budgetsLocked()
	return s, prev, reg.ActiveAccountID, nil
}

func (m *AccountManager) destroy(ctx context.Context, s *AccountSession) error {
	if s.cancelStart != nil {
		s.cancelStart()
	}
	s.started.Wait()
	s.Prefs.Flush()
	return errors.Join(s.Service.LogoutAndClose(ctx), s.Cache.Close(), m.cleanupAccount(s.ID))
}

// cleanupAccount removes the files and settings of the account accountID.
func (m *AccountManager) cleanupAccount(accountID string) error {
	return errors.Join(config.CleanupAccountDirs(m.baseDirs, accountID), m.globalPrefs.DB().DeleteScope(context.Background(), accountID))
}

func (m *AccountManager) ApplyNetworkProxy() {
	if t, ok := http.DefaultTransport.(*http.Transport); ok {
		t.CloseIdleConnections()
	}
	m.mu.RLock()
	sessions := slices.Clone(m.allLocked())
	m.mu.RUnlock()
	for _, s := range sessions {
		if s != nil && s.Service != nil {
			s.Service.ApplyNetworkProxy()
		}
	}
}

// SetNetworkOnline refreshes the system proxy snapshot once and notifies every
// managed session so multi-account setups do not race on RefreshSystem.
func (m *AccountManager) SetNetworkOnline(online bool) {
	changed := online && netproxy.Default().RefreshSystem(context.Background())
	m.mu.RLock()
	sessions := slices.Clone(m.allLocked())
	m.mu.RUnlock()
	if changed && len(sessions) == 0 {
		if t, ok := http.DefaultTransport.(*http.Transport); ok {
			t.CloseIdleConnections()
		}
	}
	for _, s := range sessions {
		if s != nil && s.Service != nil {
			go s.Service.Conn().NetworkChanged(online, changed)
		}
	}
}

// FlushPending persists debounced local state across every session so a
// backgrounded process killed by the OS keeps read positions, recent emoji,
// and account preferences.
func (m *AccountManager) FlushPending() {
	m.mu.RLock()
	sessions := slices.Clone(m.allLocked())
	m.mu.RUnlock()
	for _, s := range sessions {
		if s == nil {
			continue
		}
		if s.Service != nil {
			s.Service.FlushReadPositions()
			go func(svc *Service) {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_ = svc.FlushRecentEmoji(ctx)
			}(s.Service)
		}
		if s.Prefs != nil {
			s.Prefs.Flush()
		}
	}
}

// Resumed refreshes the system proxy snapshot once after returning from sleep
// or background and notifies every managed session.
func (m *AccountManager) Resumed() {
	changed := netproxy.Default().RefreshSystem(context.Background())
	m.mu.RLock()
	sessions := slices.Clone(m.allLocked())
	m.mu.RUnlock()
	if changed && len(sessions) == 0 {
		if t, ok := http.DefaultTransport.(*http.Transport); ok {
			t.CloseIdleConnections()
		}
	}
	for _, s := range sessions {
		if s != nil && s.Service != nil {
			go s.Service.resumed(changed)
		}
	}
}

func (m *AccountManager) TotalMediaCacheStats(ctx context.Context) (MediaCacheStats, error) {
	var total MediaCacheStats
	for _, s := range m.Sessions() {
		v, err := s.Service.MediaCacheStats(ctx)
		if err != nil {
			return total, err
		}
		total.MediaCount += v.MediaCount
		total.MediaBytes += v.MediaBytes
	}
	return total, nil
}

func (m *AccountManager) TotalHistoryStats(ctx context.Context) (HistoryUsage, error) {
	var total HistoryUsage
	for _, s := range m.Sessions() {
		v, err := s.Service.HistoryStats(ctx)
		if err != nil {
			return total, err
		}
		total.Count += v.Count
		total.Bytes += v.Bytes
	}
	return total, nil
}

// MediaMemoryStats returns the combined L1 in-memory media cache usage and
// limits across all signed-in accounts.
func (m *AccountManager) MediaMemoryStats() media.MemoryStats {
	var total media.MemoryStats
	for _, s := range m.Sessions() {
		st := s.Service.MediaMemoryStats()
		total.Bytes += st.Bytes
		total.MaxBytes += st.MaxBytes
		total.Items += st.Items
		total.MaxItems += st.MaxItems
	}
	return total
}

// ClearMediaMemoryCaches clears the L1 in-memory media cache of every
// signed-in account without touching their disk caches.
func (m *AccountManager) ClearMediaMemoryCaches() {
	for _, s := range m.Sessions() {
		s.Service.ClearMediaMemoryCache()
	}
}

// DatabasePoolStats returns the connection pool statistics of each open
// account database, keyed by file path.
func (m *AccountManager) DatabasePoolStats() map[string]sql.DBStats {
	pools := map[string]sql.DBStats{}
	for _, s := range m.Sessions() {
		if s.Service.sqlDB != nil {
			pools[filepath.Join(s.Dirs.Data, "matrix.db")] = s.Service.sqlDB.Stats()
		}
		if s.Cache != nil {
			pools[filepath.Join(s.Dirs.Cache, "cache.db")] = s.Cache.PoolStats()
		}
	}
	return pools
}

func (m *AccountManager) SyncRegistryMetadata() {
	m.mu.Lock()
	defer m.mu.Unlock()
	reg := m.registry.Clone()
	for i, e := range reg.Accounts {
		if s := m.sessionLocked(e.ID); s != nil {
			reg.Accounts[i] = s.entry()
		}
	}
	if !slices.Equal(reg.Accounts, m.registry.Accounts) {
		m.warn(m.saveLocked(reg))
	}
}

func (m *AccountManager) stop(s *AccountSession) {
	s.started.Wait()
	s.Service.Stop()
	s.Prefs.Flush()
	m.warn(s.Cache.Close())
}

func (m *AccountManager) FlushAndStop() {
	m.pendingMu.Lock()
	m.mu.Lock()
	if m.stopped {
		m.mu.Unlock()
		m.pendingMu.Unlock()
		return
	}
	m.stopped = true
	m.custody.Close()
	m.overrides.Store(nil)
	if m.unsubscribeOverrides != nil {
		m.unsubscribeOverrides()
	}
	if m.cancel != nil {
		m.cancel()
	}
	if m.unsub != nil {
		m.unsub()
	}
	pending := m.pending
	m.pending = nil
	sessions := slices.Clone(m.sessions)
	m.mu.Unlock()
	m.pendingMu.Unlock()
	if pending != nil {
		m.stop(pending)
		m.warn(custody.DeletePickleKey(pending.Dirs.Data, m.secrets))
		m.warn(m.cleanupAccount(pending.ID))
	}
	for _, s := range sessions {
		m.stop(s)
	}
	m.wg.Wait()
}

func (m *AccountManager) SetOnSessionsReloaded(v func()) {
	m.mu.Lock()
	m.onSessionsReloaded = v
	m.mu.Unlock()
}

func (m *AccountManager) DatabaseEncryptionEnabled() bool {
	enabled, err := m.globalPrefs.DB().DatabaseEncryptionEnabled(context.Background())
	m.warn(err)
	return enabled
}

func (m *AccountManager) IsMigrating() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.migrating
}

func (m *AccountManager) HasLockedAccounts() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return !m.migrating && len(m.sessions) < len(m.registry.Accounts)
}

func (m *AccountManager) LocalCredentialProtection() custody.LocalCredentialProtection {
	if m.custody.VaultActive() {
		return custody.LocalCredentialProtectionPassphrase
	}
	if m.secrets == nil {
		return custody.LocalCredentialProtectionDisabled
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if len(m.sessions) == 0 {
		return custody.LocalCredentialProtectionSystemStorage
	}
	result := custody.LocalCredentialProtectionDisabled
	for _, s := range m.sessions {
		switch s.Service.LocalCredentialProtection() {
		case custody.LocalCredentialProtectionSystemStorage:
			return custody.LocalCredentialProtectionSystemStorage
		case custody.LocalCredentialProtectionUnknown:
			result = custody.LocalCredentialProtectionUnknown
		}
	}
	return result
}

func (m *AccountManager) beginEncryptionChange(ctx context.Context) ([]*AccountSession, error) {
	m.pendingMu.Lock()
	defer m.pendingMu.Unlock()
	m.mu.RLock()
	stopped := m.stopped
	m.mu.RUnlock()
	if stopped {
		return nil, context.Canceled
	}
	if err := m.cancelPending(ctx); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.migrating || len(m.unlocking) > 0 {
		return nil, ErrEncryptionBusy
	}
	if len(m.sessions) < len(m.registry.Accounts) {
		return nil, ErrLockedAccountsPresent
	}
	m.migrating = true
	m.wg.Add(1)
	return slices.Clone(m.sessions), nil
}

func (m *AccountManager) endEncryptionChange() {
	m.mu.Lock()
	m.migrating = false
	m.mu.Unlock()
	m.wg.Done()
}

// closedAccounts names the accounts of sessions for a change that touches
// their databases only after detachSessions.
func closedAccounts(sessions []*AccountSession) []custody.Account {
	accounts := make([]custody.Account, 0, len(sessions))
	for _, s := range sessions {
		accounts = append(accounts, custody.Account{ID: s.ID, Dirs: s.Dirs})
	}
	return accounts
}

// detachSessions stops sessions and reports false, leaving them open, when the
// manager has stopped or ctx is done.
func (m *AccountManager) detachSessions(ctx context.Context, sessions []*AccountSession) bool {
	// Transfer ownership before closing so FlushAndStop cannot stop the same sessions.
	m.mu.Lock()
	if m.stopped || ctx.Err() != nil {
		m.mu.Unlock()
		return false
	}
	m.sessions = nil
	m.mu.Unlock()
	for _, s := range sessions {
		if s.cancelStart != nil {
			s.cancelStart()
		}
		m.stop(s)
	}
	return true
}

func (m *AccountManager) SetDatabaseEncryption(ctx context.Context, enabled bool) (err error) {
	defer func() {
		if err != nil {
			m.log.Warn().Err(err).Bool("enabled", enabled).Msg("Failed to update database encryption")
		}
	}()
	sessions, err := m.beginEncryptionChange(ctx)
	if err != nil {
		return err
	}
	defer m.endEncryptionChange()
	if enabled && !m.custody.CanEncrypt() {
		return custody.ErrDatabaseEncryptionUnavailable
	}
	if len(sessions) == 0 {
		err = m.custody.SetEncryptionDefault(ctx, enabled)
		m.changed("")
		return err
	}
	change, err := m.custody.PrepareEncryption(ctx, closedAccounts(sessions), enabled)
	if err != nil {
		return err
	}
	if !m.detachSessions(ctx, sessions) {
		change.Rollback()
		return context.Canceled
	}
	return errors.Join(change.Commit(ctx), m.reopenSessions(sessions))
}

func (m *AccountManager) reopenSessions(sessions []*AccountSession) error {
	m.mu.RLock()
	stopped := m.stopped
	m.mu.RUnlock()
	if stopped {
		return context.Canceled
	}
	reopened := make([]*AccountSession, 0, len(sessions))
	for _, old := range sessions {
		s, err := m.openSession(context.Background(), old.ID, false, false)
		if err != nil {
			m.warn(fmt.Errorf("reopen account %s: %w", old.ID, err))
			continue
		}
		reopened = append(reopened, s)
	}
	m.mu.Lock()
	if m.stopped {
		m.mu.Unlock()
		for _, s := range reopened {
			m.stop(s)
		}
		return context.Canceled
	}
	reg := m.registry.Clone()
	prev := reg.ActiveAccountID
	selectAvailableAccount(&reg, reopened)
	var err error
	if reg.ActiveAccountID != prev {
		err = m.saveLocked(reg)
	}
	m.sessions = reopened
	m.migrating = false
	m.budgetsLocked()
	if m.run != nil {
		for _, s := range reopened {
			m.startLocked(s)
		}
	}
	reloaded := m.onSessionsReloaded
	m.mu.Unlock()
	for _, s := range reopened {
		m.applyOverrides(s)
	}
	if reg.ActiveAccountID != prev {
		m.activeChanged(prev, reg.ActiveAccountID)
	} else if reloaded != nil {
		reloaded()
	}
	m.changed("")
	return err
}
