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
	"time"
)

// Logout clears the session, wipes all in-memory and disk databases/caches,
// reinitializes a clean Matrix client, and returns to the login screen.
func (s *Service) Logout(ctx context.Context) error {
	if !s.loggingOut.CompareAndSwap(false, true) {
		return nil
	}
	defer s.loggingOut.Store(false)
	keys, err := s.databaseKeys(ctx)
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

func (s *Service) systemKeys(context.Context) (custody.Keys, error) {
	mode, err := s.DatabaseMode()
	if err != nil {
		return custody.Keys{}, err
	}
	return custody.SystemKeys(s.dirs.Data, s.secrets, mode)
}

// checkDatabaseKeys proves that Logout can replace the database, for callers
// that first send a request the server cannot take back.
func (s *Service) checkDatabaseKeys(ctx context.Context) error {
	keys, err := s.databaseKeys(ctx)
	keys.Clear()
	return err
}

func (s *Service) shutdownAndRevoke(ctx context.Context) {
	s.calls.LeaveOnLogout()
	s.calls.Clear()
	s.timeline.saves.discard()
	s.flushRecentEmojiOnExit()
	s.recentEmoji.discard()
	s.trust.Stop()
	s.scheduled.stop()
	s.presence.Stop(false)
	// hicli's Stop closes the database the searches use.
	s.resetHistorySearch()
	s.resetHistoryPrune()
	s.linkPreviews.prefetch.reset()
	if cli := s.client; cli != nil {
		cli.PauseSync()
		if !cli.IsGuest() {
			s.presence.PublishOffline(ctx)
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
	s.presence.ResetTyping()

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
	s.timeline.clear()
	s.roomState.Clear()
	s.trust.ClearSenders()
	s.presence.Clear()
	s.mediaPreviews.clear()
	s.linkPreviews.clear()
	s.profiles.clear()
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
