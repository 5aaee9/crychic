// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"crychic/internal/matrix/media"
	"crychic/internal/netproxy"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/custody"
	"crychic/internal/hicli"
	"crychic/internal/hicli/slidingsync"
	"crychic/internal/state"
)

func (s *Service) DatabaseMode() (custody.DatabaseMode, error) {
	if s.prefs == nil {
		return custody.DatabasePlain, nil
	}
	mode, err := s.prefs.DatabaseMode(context.Background())
	return custody.DatabaseMode(mode), err
}

func (s *Service) LocalCredentialProtection() custody.LocalCredentialProtection {
	return custody.LocalCredentialProtection(s.localCredentialProtection.Load())
}

// Media returns the async MXC media & avatar manager.
func (s *Service) Media() *media.Manager {
	return s.media
}

func (s *Service) migrateSlidingCursors(ctx context.Context) error {
	path := filepath.Join(s.dirs.Data, "sliding_sync.json")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if s.client.Account != nil {
		var cursors slidingsync.Cursors
		if err := json.Unmarshal(data, &cursors); err != nil {
			return err
		}
		if err := s.client.RestoreSlidingCursors(ctx, cursors.Pos, cursors.ToDeviceSince); err != nil {
			return err
		}
	}
	return os.Remove(path)
}

// LoadLocal restores the local session before the startup page opens the workspace.
func (s *Service) LoadLocal(ctx context.Context) error {
	if err := s.client.UpgradeDatabases(ctx); err != nil {
		return err
	}

	userID, err := s.client.DB.Account.GetFirstUserID(ctx)
	if err != nil {
		return fmt.Errorf("query stored account: %w", err)
	}
	if userID == "" {
		s.store.WithDomainLock(state.DomainAccount, func(st *state.Store) {
			st.Account.Initialized = true
			st.Account.LoggedIn = false
		})
		return s.migrateSlidingCursors(ctx)
	}

	if err := s.client.Load(ctx, userID); err != nil {
		// hicli.Load fails inside loadPrivateKeys when the device was verified
		// by a client (e.g. Element X) that never shares m.cross_signing.master,
		// even though h.Account and h.Crypto are already loaded. Preload the
		// three stored secrets so Frame 1 opens straight into the workspace.
		// compat(element-x)
		if s.client.Account == nil || !s.client.HasLocalVerificationSecrets(ctx) {
			return fmt.Errorf("load account: %w", err)
		}
		s.client.PreloadStoredCrossSigningSecrets(ctx)
		if !s.client.HasLoadedPrivateKeys() {
			return fmt.Errorf("load account: %w", err)
		}
	}

	if err := s.migrateSlidingCursors(ctx); err != nil {
		return fmt.Errorf("migrate sliding sync cursors: %w", err)
	}
	// Populate account state immediately from local DB so frame 1 renders the workspace.
	if acc := s.client.Account; acc != nil {
		s.storeLocalAccount(acc)
		chain := s.trust.OwnTrustChain(ctx, acc.UserID)
		s.store.WithDomainLock(state.DomainAccount, func(st *state.Store) {
			st.Account.TrustChain = chain
			// If we already have a sync token or local verification secrets, open straight into the workspace.
			st.Account.Verified = s.client.VerificationState.IsVerified || acc.NextBatch != "" || s.client.HasLocalVerificationSecrets(ctx)
		})
		s.loadInitialFromDB(ctx)
		if !s.unattended {
			s.prewarmVisibleAvatars(ctx)
		}
	}
	return nil
}

// prewarmVisibleAvatars decodes already-cached account, space, visible room,
// and active room sender avatars from local cache.db into L1 RAM before frame 0 (zero network I/O).
func (s *Service) prewarmVisibleAvatars(ctx context.Context) {
	var mxcs []id.ContentURIString
	firstRoom := s.ActiveRoom()
	s.store.WithRLock(func(st *state.Store) {
		if st.Account.AvatarMXC != "" {
			mxcs = append(mxcs, st.Account.AvatarMXC)
		}
		for _, sp := range st.Spaces {
			if sp.AvatarMXC != "" {
				mxcs = append(mxcs, sp.AvatarMXC)
			}
		}
	})
	if firstRoom != "" {
		if evts, err := s.client.GetRoomState(ctx, firstRoom, true, false, false); err == nil && len(evts) > 0 {
			s.ingestRoomState(firstRoom, evts)
		}
		s.store.WithRLock(func(st *state.Store) {
			for _, m := range st.Timelines[firstRoom] {
				if m.SenderAvatarMXC != "" {
					mxcs = append(mxcs, m.SenderAvatarMXC)
				}
			}
		})
	}
	favs, rooms := s.store.RoomsForSpace(s.ActiveSpace())
	for _, r := range favs {
		if r.AvatarMXC != "" {
			mxcs = append(mxcs, r.AvatarMXC)
		}
	}
	for _, r := range rooms {
		if r.AvatarMXC != "" {
			mxcs = append(mxcs, r.AvatarMXC)
		}
	}
	prewarmCtx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	s.media.PrewarmFromDisk(prewarmCtx, mxcs, 96)
}

// Start begins network operations (server version check, verification check, live sync).
func (s *Service) Start(ctx context.Context) error {
	if s.stopped.Load() {
		return ErrServiceStopped
	}
	if !s.IsGuest() {
		s.presence.Seed()
		s.client.PreloadStoredCrossSigningSecrets(ctx)
	}
	if err := s.conn.Start(ctx); err != nil {
		if errors.Is(err, mautrix.MUnknownToken) || errors.Is(err, mautrix.ErrOAuthInvalidGrant) {
			s.log.Warn().Err(err).Msg("Stored session token is no longer valid")
			return s.handleSessionExpired(ctx)
		}
		if s.client.Account != nil && s.client.IsAwaitingVerificationSecrets(ctx) {
			s.log.Info().Msg("Device is verified but its keys are missing, requesting them")
			go s.trust.RecoverMissingSecrets(context.WithoutCancel(ctx))
			return nil
		}
	}
	s.mu.Lock()
	loaded := s.initialLoaded
	s.mu.Unlock()
	if s.client.IsLoggedIn() {
		go func() {
			if !loaded {
				s.loadInitialFromDB(ctx)
			}
			if !s.IsGuest() && !s.unattended {
				s.presence.Start(ctx)
			}
		}()
		if !s.unattended {
			go s.caps.Fetch(ctx)
		}
	}
	return nil
}

func (s *Service) unsubscribePrefs() {
	if s.prefsUnsub != nil {
		s.prefsUnsub()
		s.prefsUnsub = nil
	}
}

// SetAccountPrefsStore attaches the account preferences used for
// device-level notification policy, presence, and privacy settings. Call it before Start.
func (s *Service) SetAccountPrefsStore(ps *config.AccountPrefsStore) {
	s.unsubscribePrefs()
	s.prefs = ps
	s.lastNeverSendUnverified.Store(ps.Get().NeverSendToUnverifiedDevices)
	s.presence.Seed()
	if s.store != nil {
		s.store.SetHomeHidesSpaceRooms(ps.Get().HomeHideSpaceRooms)
	}
	s.prefsUnsub = ps.Subscribe(func(p config.AccountPreferences) {
		s.applyHomeHidesSpaceRooms(p.HomeHideSpaceRooms)
		s.presence.Refresh()
		if p.DisableTypingNotifications {
			s.presence.ClearTyping()
		}
		prev := s.lastNeverSendUnverified.Swap(p.NeverSendToUnverifiedDevices)
		s.trust.ApplySendKeysTrust(p.NeverSendToUnverifiedDevices)
		if prev != p.NeverSendToUnverifiedDevices {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				s.trust.RotateOutboundSessions(ctx)
			}()
		}
	})
}

func (s *Service) applyHomeHidesSpaceRooms(hide bool) {
	if s.store == nil {
		return
	}
	var changed bool
	s.store.WithRLock(func(st *state.Store) { changed = st.HomeHidesSpaceRooms != hide })
	if changed {
		s.store.SetHomeHidesSpaceRooms(hide)
		s.notify()
	}
}

// MediaCacheStats summarizes disk media cache usage.
type MediaCacheStats struct {
	MediaCount int64
	MediaBytes int64
}

// MediaCacheStats returns the current disk media cache entry count and size.
func (s *Service) MediaCacheStats(ctx context.Context) (MediaCacheStats, error) {
	if s == nil || s.cache == nil {
		return MediaCacheStats{}, nil
	}
	st, err := s.cache.Stats(ctx)
	if err != nil {
		return MediaCacheStats{}, err
	}
	return MediaCacheStats{MediaCount: st.MediaCount, MediaBytes: st.MediaBytes}, nil
}

// MediaMemoryStats returns current L1 in-memory media cache usage and limits.
func (s *Service) MediaMemoryStats() media.MemoryStats {
	if s == nil {
		return media.MemoryStats{}
	}
	return s.Media().MemoryStats()
}

// ClearMediaMemoryCache drops the L1 in-memory media cache without touching
// the disk cache.
func (s *Service) ClearMediaMemoryCache() {
	if s == nil {
		return
	}
	s.Media().ClearMemoryCache()
}

// SetMediaMemoryLimits bounds the in-memory media cache to maxItems
// entries and maxBytes bytes.
func (s *Service) SetMediaMemoryLimits(maxItems int, maxBytes int64) {
	if s == nil {
		return
	}
	s.Media().SetMemoryLimits(maxItems, maxBytes)
}

// SetKeepSentMedia sets whether uploads keep their files in the media cache.
func (s *Service) SetKeepSentMedia(keep bool) {
	if s != nil {
		s.Media().SetKeepSentMedia(keep)
	}
}

// SetMediaCacheMaxBytes updates the disk media cache byte budget.
func (s *Service) SetMediaCacheMaxBytes(maxBytes int64) {
	if s == nil || s.cache == nil {
		return
	}
	s.cache.SetMaxBytes(maxBytes)
}

// SetMediaCacheMaxAge updates the disk media cache retention duration.
func (s *Service) SetMediaCacheMaxAge(maxAge time.Duration) {
	if s == nil || s.cache == nil {
		return
	}
	s.cache.SetMaxAge(maxAge)
}

// ClearMediaCache clears both the in-memory media cache and disk media cache.
func (s *Service) ClearMediaCache(ctx context.Context) error {
	if s == nil {
		return nil
	}
	if s.media != nil {
		s.media.Clear()
	}
	if s.cache == nil {
		return nil
	}
	return s.cache.ClearMedia(ctx)
}

func (s *Service) reloadSession(ctx context.Context) {
	s.loadInitialFromDB(ctx)
	if !s.IsGuest() {
		s.presence.Start(ctx)
	}
}

func (s *Service) loadInitialFromDB(ctx context.Context) {
	if s.unattended {
		// Unattended runs only show notifications; rooms and senders hydrate on demand from SQLite.
		if !s.IsGuest() {
			s.loadIgnoredUserList(ctx)
		}
		s.mu.Lock()
		s.initialLoaded = true
		s.mu.Unlock()
		return
	}
	if s.client != nil && s.client.DB != nil {
		if err := s.client.DB.Event.MarkInterruptedUnsent(ctx, hicli.SendErrorInterrupted); err != nil {
			s.log.Warn().Err(err).Msg("Failed to mark interrupted unsent messages")
		}
	}
	if !s.IsGuest() {
		s.loadIgnoredUserList(ctx)
	}
	// Local positions load first so synced read markers merge into them.
	s.loadReadPositions(ctx)
	s.loadURLPreviews(ctx)
	s.loadScheduledMessages(ctx)
	for batch := range s.client.GetInitialSync(ctx, 64, 0) {
		s.sticky.ApplySync(batch)
		s.applySyncComplete(batch)
		s.calls.AfterSync(ctx, batch)
	}
	if !s.IsGuest() {
		s.loadInvitePermissionConfig(ctx)
		s.identity.Load(ctx)
		s.loadRecentEmoji(ctx)
		s.loadMediaPreviewConfig(ctx)
		s.trust.LoadKeyBackup(ctx)
	}
	s.loadRevealedMedia(ctx)
	if !s.unattended {
		go s.caps.Fetch(ctx)
	}
	s.mu.Lock()
	s.initialLoaded = true
	s.mu.Unlock()

	// Restore the last selected space if it still exists. No room is opened.
	s.view.restoreSpace(func(spaceID id.RoomID) bool {
		found := false
		s.store.WithRLock(func(st *state.Store) {
			found = slices.ContainsFunc(st.Spaces, func(sp state.Space) bool { return sp.ID == spaceID })
		})
		return found
	})
	s.notify()
	if !s.unattended {
		s.scheduleHistoryPrune()
	}
}

// Stop gracefully flushes pending read positions, stops sync loops, and closes the database.
func (s *Service) Stop() {
	s.stopped.Store(true)
	s.unsubscribePrefs()
	s.FlushReadPositions()
	s.scheduled.stop()
	s.flushRecentEmojiOnExit()
	s.caps.Stop()
	s.trust.Stop()
	s.presence.Stop(true)
	// hicli's Stop closes the database the searches and saves use.
	s.resetHistorySearch()
	s.resetHistoryPrune()
	s.mediaPreviews.finishSaves()
	s.linkPreviews.prefetch.reset()
	s.calls.LeaveOnExit()
	s.calls.Clear()
	if s.client != nil {
		s.client.Stop()
	}
	s.conn.Stop()
	s.resetHistorySearch()
	s.resetHistoryPrune()
	if s.sqlDB != nil {
		_ = s.sqlDB.Close()
	}
}

// Resumed checks the connection as the app becomes active: if the system proxy
// changed or the server has not answered a sync for a minute, it resets stale
// connections and retries at once.
func (s *Service) Resumed() {
	if s == nil || !s.conn.Active() {
		return
	}
	changed := netproxy.Default().RefreshSystem(context.Background())
	s.resumed(changed)
}

func (s *Service) resumed(proxyChanged bool) {
	if s == nil {
		return
	}
	if !s.unattended {
		s.maybePruneHistoryOnResume()
	}
	s.conn.Resume(proxyChanged)
}
