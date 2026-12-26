// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/custody"
	"crychic/internal/dbguard"
	"crychic/internal/state"
)

// ErrNeedsWindow reports that the accounts can only open with the user there:
// their databases wait for an upgrade, an import or a change of their
// encryption, or their keys for the passphrase.
var ErrNeedsWindow = errors.New("local data waits for the app to be opened")

// LoadUnattended opens, in place of LoadLocal, the accounts that show
// notifications, of those named in only if any are, to sync them for a while
// without a window. It leaves migrations, clean-up and the account list to
// LoadLocal, and returns ErrNeedsWindow where one of those has to come first.
func (m *AccountManager) LoadUnattended(ctx context.Context, only ...string) error {
	db := m.globalPrefs.DB()
	if db == nil {
		return errors.New("no settings database")
	}
	reg, found, err := db.AccountRegistry(ctx)
	if err != nil {
		return err
	}
	if !found || len(reg.Accounts) == 0 {
		return nil
	}
	vaultLocked, err := m.custody.LoadVaultState(ctx, len(reg.Accounts))
	if err != nil {
		return err
	}
	if vaultLocked {
		return fmt.Errorf("%w: passphrase needed", ErrNeedsWindow)
	}
	// Check every account before opening any, as LoadLocal does.
	var open []string
	for _, e := range reg.Accounts {
		if len(only) > 0 && !slices.Contains(only, e.ID) {
			continue
		}
		wanted, err := m.wantsUnattended(ctx, db, e)
		if errors.Is(err, dbguard.ErrUpgradePending) {
			return fmt.Errorf("%w: %w", ErrNeedsWindow, err)
		}
		if errors.Is(err, ErrNeedsWindow) || errors.Is(err, dbguard.ErrDatabaseDowngrade) || ctx.Err() != nil {
			return err
		}
		if err != nil {
			m.warn(fmt.Errorf("check account %s: %w", e.ID, err))
			continue
		}
		if wanted {
			open = append(open, e.ID)
		}
	}
	m.unattended = true
	var sessions []*AccountSession
	for _, accountID := range open {
		s, err := m.openSession(ctx, accountID, false, false)
		if err != nil {
			if ctx.Err() != nil {
				for _, s := range sessions {
					m.stop(s)
				}
				return ctx.Err()
			}
			m.warn(fmt.Errorf("load account %s: %w", accountID, err))
			continue
		}
		if !s.account().LoggedIn {
			m.stop(s)
			continue
		}
		sessions = append(sessions, s)
	}
	m.mu.Lock()
	m.sessions, m.registry = sessions, reg
	m.budgetsLocked()
	m.mu.Unlock()
	for _, s := range sessions {
		m.applyOverrides(s)
	}
	return nil
}

// wantsUnattended reports whether the account e shows notifications, and
// fails when opening it would do more than read and sync it.
func (m *AccountManager) wantsUnattended(ctx context.Context, db *config.SettingsDB, e config.AccountEntry) (bool, error) {
	imported, err := db.Imported(ctx, e.ID)
	if err != nil {
		return false, err
	}
	if !imported || e.MigratePrefs {
		return false, fmt.Errorf("%w: settings of account %s not imported", ErrNeedsWindow, e.ID)
	}
	prefs, err := config.OpenAccountPrefsStore(ctx, db, e.ID, nil, m.warn)
	if err != nil || !prefs.Get().Notifications.Enabled {
		return false, err
	}
	dirs, err := config.AccountDirs(m.baseDirs, e.ID)
	if err != nil {
		return false, err
	}
	if _, err := os.Stat(filepath.Join(dirs.Data, "matrix.db")); err != nil {
		return false, err
	}
	return true, m.custody.CheckDatabasesCurrent(ctx, custody.Account{ID: e.ID, Dirs: dirs})
}

// catchUpFailing is how long an account may fail to sync before CatchUp gives
// up on it.
const catchUpFailing = 30 * time.Second

// CatchUp waits until every account, of those named in only if any are,
// applied a sync later than since and showed what it notifies of. It has a
// sync that went quiet, as when the system froze the app, start over.
func (m *AccountManager) CatchUp(ctx context.Context, since time.Time, only ...string) error {
	m.Resumed()
	var sessions []*AccountSession
	for _, s := range m.Sessions() {
		if len(only) == 0 || slices.Contains(only, s.ID) {
			sessions = append(sessions, s)
		}
	}
	errs := make([]error, len(sessions))
	var wg sync.WaitGroup
	for i, s := range sessions {
		wg.Go(func() {
			if err := s.Service.catchUp(ctx, since, nil); err != nil {
				errs[i] = fmt.Errorf("account %s: %w", s.ID, err)
			}
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

// CatchUpForPush catches up the accounts in targetsByAccount, subscribing
// sliding sync to the pushed rooms and stopping once every pushed event is in
// local storage (or after the first sync pass finishes).
func (m *AccountManager) CatchUpForPush(ctx context.Context, since time.Time, targetsByAccount map[string][]PushTarget) error {
	if len(targetsByAccount) == 0 {
		return nil
	}
	m.Resumed()
	var sessions []*AccountSession
	for _, s := range m.Sessions() {
		if _, ok := targetsByAccount[s.ID]; ok {
			sessions = append(sessions, s)
		}
	}
	errs := make([]error, len(sessions))
	var wg sync.WaitGroup
	for i, s := range sessions {
		targets := targetsByAccount[s.ID]
		wg.Go(func() {
			if err := s.Service.catchUp(ctx, since, targets); err != nil {
				errs[i] = fmt.Errorf("account %s: %w", s.ID, err)
			}
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

// setUnattended readies the service to sync without a window: it does not
// count as the user being online, leaves upkeep to the window, and notifies
// of the messages its first sync brings. Call it before SetAccountPrefsStore.
func (s *Service) setUnattended() {
	s.unattended = true
	s.presence.SetUnattended()
	s.client.NotifyFirstSync = true
	s.client.Unattended = true
}

func (s *Service) hasAllPushTargets(ctx context.Context, targets []PushTarget) bool {
	if len(targets) == 0 || s.client == nil || s.client.DB == nil {
		return false
	}
	var checked int
	for _, t := range targets {
		if t.RoomID == "" || t.EventID == "" {
			return false
		}
		ev, err := s.client.DB.Event.GetByID(ctx, t.RoomID, t.EventID)
		if err != nil || ev == nil {
			return false
		}
		checked++
	}
	return checked > 0
}

func (s *Service) catchUp(ctx context.Context, since time.Time, targets []PushTarget) error {
	if s.unattended && len(targets) > 0 && s.client != nil {
		var rooms []id.RoomID
		for _, t := range targets {
			if t.RoomID != "" && !slices.Contains(rooms, t.RoomID) {
				rooms = append(rooms, t.RoomID)
			}
		}
		if len(rooms) > 0 {
			s.client.SetSlidingSubscriptions(rooms)
		}
	}
	// Nothing announces that an account will not sync after all.
	recheck := time.NewTicker(time.Second)
	defer recheck.Stop()
	var failingSince time.Time
	for {
		at, next := s.synced.last()
		_, _, loading := s.RoomListProgress()
		if at.After(since) && (!loading || s.hasAllPushTargets(ctx, targets)) || !s.willSync(ctx) {
			break
		}
		if !s.conn.Failing() {
			failingSince = time.Time{}
		} else if failingSince.IsZero() {
			failingSince = time.Now()
		} else if time.Since(failingSince) > catchUpFailing {
			return errors.New("no connection to the server")
		}
		select {
		case <-next:
		case <-recheck.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	s.notifications.settle(ctx)
	s.client.WaitToDeviceReplies(ctx)
	return ctx.Err()
}

// willSync reports whether the account syncs or will once the server answers.
// One signed out by the server or still to be verified does not.
func (s *Service) willSync(ctx context.Context) bool {
	if s.stopped.Load() || s.sessionEnded.Load() {
		return false
	}
	var unverified bool
	s.store.WithRLock(func(st *state.Store) {
		unverified = !st.Account.LoggedIn || st.Account.VerificationChecked && !st.Account.Verified
	})
	return !unverified && (s.IsGuest() || !s.client.IsAwaitingVerificationSecrets(ctx))
}

// syncMark records when an account last applied a sync, for those that wait
// for the next. It keeps the time of day, as the monotonic clock stands still
// while the device sleeps.
type syncMark struct {
	mu   sync.Mutex
	at   time.Time
	next chan struct{}
}

func (m *syncMark) set(at time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.at = at.Round(0)
	if m.next != nil {
		close(m.next)
		m.next = nil
	}
}

// last returns the time of the last sync and a channel that closes with the
// next one.
func (m *syncMark) last() (time.Time, <-chan struct{}) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.next == nil {
		m.next = make(chan struct{})
	}
	return m.at, m.next
}
