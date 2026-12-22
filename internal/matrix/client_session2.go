// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"crychic/internal/custody"
	"crychic/internal/state"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"maunium.net/go/mautrix/id"
)

// Login authenticates with a Matrix homeserver using username + password.
func (s *Service) Login(ctx context.Context, homeserver, username, password string) error {
	hs := strings.TrimSpace(homeserver)
	if hs == "" && strings.HasPrefix(username, "@") {
		if _, domain, err := id.UserID(username).Parse(); err == nil && domain != "" {
			hs = domain
		}
	}
	if hs == "" {
		return errors.New("homeserver URL is required")
	}
	hs, err := resolveHomeserver(ctx, hs)
	if err != nil {
		return err
	}

	if err := s.client.LoginPassword(ctx, hs, strings.TrimSpace(username), password); err != nil {
		return err
	}
	go s.reloadSession(context.Background())
	return nil
}

// Verify completes SSSS recovery key verification and starts sync.
func (s *Service) Verify(ctx context.Context, recoveryKey string) error {
	s.DismissVerification()
	s.stopToDevicePoll()
	if err := s.discardUnverifiedSyncToken(ctx); err != nil {
		s.syncToDevicePollState()
		return err
	}
	if err := s.client.Verify(ctx, strings.TrimSpace(recoveryKey)); err != nil {
		s.syncToDevicePollState()
		return err
	}
	go s.reloadSession(context.Background())
	return nil
}

// Logout clears the session, wipes all in-memory and disk databases/caches,
// reinitializes a clean Matrix client, and returns to the login screen.
func (s *Service) Logout(ctx context.Context) error {
	if !s.loggingOut.CompareAndSwap(false, true) {
		return nil
	}
	defer s.loggingOut.Store(false)
	mode, err := s.DatabaseMode()
	if err != nil {
		return err
	}
	keys, err := custody.SystemKeys(s.dirs.Data, s.secrets, mode)
	if err != nil {
		return err
	}
	defer keys.Clear()
	s.shutdownAndRevoke(ctx)
	dbPath := filepath.Join(s.dirs.Data, "matrix.db")
	for _, p := range []string{dbPath, dbPath + "-wal", dbPath + "-shm"} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			s.log.Warn().Err(err).Str("path", p).Msg("Failed to remove matrix database file on logout")
		}
	}

	if err := s.ClearMediaCache(ctx); err != nil {
		s.log.Warn().Err(err).Msg("Failed to clear media cache on logout")
	}
	if s.cache != nil {
		s.cache.ClearTranslations()
	}

	if err := s.openClient(ctx, keys); err != nil {
		s.log.Error().Err(err).Msg("Failed to reinitialize matrix client after logout")
	} else {
		if err := s.client.Start(ctx); err != nil {
			s.log.Error().Err(err).Msg("Failed to start fresh client after logout")
		}
	}

	s.clearSessionState()
	s.notify()
	return nil
}

func (s *Service) shutdownAndRevoke(ctx context.Context) {
	s.discardPendingReadPositions()
	s.flushRecentEmojiOnExit()
	s.discardPendingRecentEmoji()
	s.stopVerification()
	s.stopScheduledCheck()
	s.stopPresenceLoop()
	s.stopPresenceRetry(false)
	// hicli's Stop closes the database the searches use.
	s.resetHistorySearch()
	s.resetHistoryPrune()
	s.resetLinkPreviewPrefetch()
	if cli := s.client; cli != nil {
		cli.PauseSync()
		if !cli.IsGuest() {
			s.publishOffline(ctx)
		}
		cli.Stop()
		if !cli.IsGuest() {
			deleteDeviceNotificationSettings(ctx, cli, s.log)
		}
		revokeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		if !cli.IsGuest() && cli.Account != nil && cli.Account.RefreshToken != "" {
			_ = cli.Client.OAuthRevokeToken(revokeCtx)
		} else if cli.Client != nil && cli.Client.AccessToken != "" {
			_, _ = cli.Client.Logout(revokeCtx)
		}
		cancel()
	}
	s.identity.Logout(ctx)
	s.resetHistorySearch()
	s.resetHistoryPrune()
	if s.sqlDB != nil {
		_ = s.sqlDB.Close()
		s.sqlDB = nil
	}
	s.typingMu.Lock()
	s.typingRoom = ""
	s.typingUntil = time.Time{}
	s.typingMu.Unlock()

	s.mu.Lock()
	s.initialLoaded = false
	s.mu.Unlock()
	s.view.clear()
	s.caps.Reset()
	s.clearMemoryCaches()

	s.conn.Stop()
	if s.media != nil {
		s.media.Clear()
	}
}

func (s *Service) clearMemoryCaches() {
	s.mu.Lock()
	clear(s.loadedRooms)
	clear(s.paginating)
	s.roomLRU.Clear()
	clear(s.roomMediaPreview)
	clear(s.revealedMedia)
	s.eventCache.Clear()
	clear(s.replyFetching)
	clear(s.replyMisses)
	clear(s.presenceFetched)
	clear(s.sentReceipts)
	clear(s.presenceInflight)
	clear(s.senderInsecure)
	if s.userProfiles != nil {
		s.userProfiles.Clear()
	}
	if s.linkPreviews != nil {
		s.linkPreviews.Clear()
	}
	s.mu.Unlock()
	s.roomState.Clear()
	s.imagePacks.clear()
}

func (s *Service) clearSessionState() {
	s.store.Clear()
	s.store.WithLock(func(st *state.Store) {
		st.Account = state.AccountState{Initialized: true}
		st.Verification = state.Verification{}
	})
	s.ignored.users.Store(nil)
}

func (s *Service) LogoutAndClose(ctx context.Context) error {
	if !s.loggingOut.CompareAndSwap(false, true) {
		return nil
	}
	defer s.loggingOut.Store(false)
	s.stopped.Store(true)
	s.unsubscribePrefs()
	s.shutdownAndRevoke(ctx)
	if err := custody.DeletePickleKey(s.dirs.Data, s.secrets); err != nil {
		s.log.Warn().Err(err).Msg("Failed to remove account pickle key")
	}
	s.clearSessionState()
	return nil
}
