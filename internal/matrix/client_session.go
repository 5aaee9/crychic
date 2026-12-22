// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/rs/zerolog"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/hicli"
	"crychic/internal/hicli/slidingsync"
	"crychic/internal/secretstore"
	"crychic/internal/state"
)

func readPickleKey(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(raw) == 32 {
		return raw, nil
	}
	decoded, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(decoded) != 32 {
		return nil, errors.New("invalid pickle key: expected 32 raw bytes or 64 hexadecimal digits")
	}
	return decoded, nil
}

const pickleKeySecret = "matrix-pickle-key"

func decodeSecurePickleKey(value string) ([]byte, error) {
	key, err := hex.DecodeString(strings.TrimSpace(value))
	if err != nil || len(key) != 32 {
		clear(key)
		return nil, errors.New("invalid secure pickle key: expected 64 hexadecimal digits")
	}
	return key, nil
}

// loadOrCreatePickleKey returns the local data key and whether secure storage
// holds it. Without secure storage, or when the system has none, the key stays
// in the file at path. A key file that secure storage refuses stays in use and
// moves on a later launch.
func loadOrCreatePickleKey(path string, secrets secretstore.Store, log zerolog.Logger) ([]byte, bool, error) {
	if secrets != nil {
		var err error
		secrets, err = secretsForProfile(filepath.Dir(path), secrets)
		if err != nil {
			return nil, false, err
		}
		value, ok, err := secrets.Get(pickleKeySecret)
		switch {
		case errors.Is(err, core.ErrSecretsUnavailable):
			log.Warn().Err(err).Msg("Secure storage is unavailable; keeping the local data key in a file")
			secrets = nil
		case err != nil:
			return nil, false, fmt.Errorf("read pickle key from secure storage: %w", err)
		case ok:
			key, err := decodeSecurePickleKey(value)
			if err != nil {
				return nil, false, err
			}
			if legacy, err := readPickleKey(path); err == nil {
				if !slices.Equal(legacy, key) {
					return nil, false, errors.New("legacy and secure pickle keys differ")
				}
				if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
					return nil, false, err
				}
			} else if !errors.Is(err, os.ErrNotExist) {
				return nil, false, err
			}
			return key, true, nil
		}
	}

	key, err := readPickleKey(path)
	if err == nil {
		if secrets == nil {
			return key, false, nil
		}
		if err := secrets.Set(pickleKeySecret, hex.EncodeToString(key)); err != nil {
			log.Warn().Err(err).Msg("Could not move the local data key to secure storage; keeping it in a file")
			return key, false, nil
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, false, fmt.Errorf("remove migrated pickle key: %w", err)
		}
		return key, true, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, false, err
	}

	// A new key cannot open existing data: a key that secure storage lost or
	// cannot reach must not be replaced.
	info, err := os.Stat(filepath.Join(filepath.Dir(path), "matrix.db"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, false, err
	}
	if err == nil && info.Size() > 0 {
		return nil, false, errors.New("pickle key is missing for existing local data")
	}
	key = make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, false, err
	}
	if secrets != nil {
		err := secrets.Set(pickleKeySecret, hex.EncodeToString(key))
		if err == nil {
			return key, true, nil
		}
		if !errors.Is(err, core.ErrSecretsUnavailable) {
			return nil, false, fmt.Errorf("create pickle key in secure storage: %w", err)
		}
		log.Warn().Err(err).Msg("Secure storage is unavailable; keeping the local data key in a file")
	}
	created, err := publishNewFile(path, []byte(hex.EncodeToString(key)))
	if err != nil {
		return nil, false, err
	}
	if !created {
		key, err = readPickleKey(path)
	}
	return key, false, err
}

// Media returns the async MXC media & avatar manager.
func (s *Service) Media() *MediaManager {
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
		s.store.WithLock(func(st *state.Store) {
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
		if s.client.Account == nil || !s.hasLocalVerificationSecrets(ctx) {
			return fmt.Errorf("load account: %w", err)
		}
		s.preloadStoredCrossSigningSecrets(ctx)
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
		chain := s.ownTrustChain(ctx, s.client, acc.UserID)
		s.store.WithLock(func(st *state.Store) {
			st.Account.TrustChain = chain
			// If we already have a sync token or local verification secrets, open straight into the workspace.
			st.Account.Verified = s.client.VerificationState.IsVerified || acc.NextBatch != "" || s.hasLocalVerificationSecrets(ctx)
		})
		s.loadInitialFromDB(ctx)
		s.prewarmVisibleAvatars(ctx)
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
		s.seedInitialPresence()
		s.preloadStoredCrossSigningSecrets(ctx)
	}
	if err := s.startClient(ctx); err != nil {
		if errors.Is(err, mautrix.MUnknownToken) || errors.Is(err, mautrix.ErrOAuthInvalidGrant) {
			s.log.Warn().Err(err).Msg("Stored session token is no longer valid")
			return s.handleSessionExpired(ctx)
		}
		if s.client.Account != nil && s.awaitingSecrets(ctx) {
			s.log.Info().Msg("Device is verified but its keys are missing, requesting them")
			go s.recoverMissingSecrets(context.WithoutCancel(ctx))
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
			if !s.IsGuest() {
				s.startPresence(ctx)
			}
		}()
		go s.fetchServerCapabilities(ctx)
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
	s.seedInitialPresence()
	if s.store != nil {
		s.store.SetHomeHidesSpaceRooms(ps.Get().HomeHideSpaceRooms)
	}
	s.prefsUnsub = ps.Subscribe(func(p config.AccountPreferences) {
		s.applyHomeHidesSpaceRooms(p.HomeHideSpaceRooms)
		s.refreshPresence()
		if p.DisableTypingNotifications {
			s.clearActiveTyping()
		}
		prev := s.lastNeverSendUnverified.Swap(p.NeverSendToUnverifiedDevices)
		s.applySendKeysTrust(p.NeverSendToUnverifiedDevices)
		if prev != p.NeverSendToUnverifiedDevices {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				s.rotateOutboundSessionsForTrustChange(ctx)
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
func (s *Service) MediaMemoryStats() MediaMemoryStats {
	if s == nil {
		return MediaMemoryStats{}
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
		s.startPresence(ctx)
	}
}

func (s *Service) loadInitialFromDB(ctx context.Context) {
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
		s.refreshCallsAfterSync(ctx, batch)
	}
	if !s.IsGuest() {
		s.loadInvitePermissionConfig(ctx)
		s.loadIdentityServerConfig(ctx)
		s.loadRecentEmoji(ctx)
		s.loadMediaPreviewConfig(ctx)
		s.loadKeyBackupPref(ctx)
	}
	s.loadRevealedMedia(ctx)
	go s.fetchServerCapabilities(ctx)
	s.mu.Lock()
	s.initialLoaded = true
	prefSpace := s.preferredSpace
	curSpace := s.activeSpace
	s.mu.Unlock()

	// Restore the last selected space if it still exists. No room is opened.
	firstSpace := curSpace
	s.store.WithRLock(func(st *state.Store) {
		if slices.ContainsFunc(st.Spaces, func(sp state.Space) bool { return sp.ID == prefSpace }) {
			firstSpace = prefSpace
		}
	})
	if firstSpace == "" {
		firstSpace = state.SpaceIDHome
	}
	s.mu.Lock()
	if s.activeSpace == "" {
		s.activeSpace = firstSpace
	}
	s.mu.Unlock()
	s.notify()
	s.scheduleHistoryPrune()
}

// Stop gracefully flushes pending read positions, stops sync loops, and closes the database.
func (s *Service) Stop() {
	s.stopped.Store(true)
	s.unsubscribePrefs()
	s.FlushReadPositions()
	s.stopScheduledCheck()
	s.flushRecentEmojiOnExit()
	s.stopVerification()
	s.stopPresenceLoop()
	s.stopPresenceRetry(true)
	// hicli's Stop closes the database the searches use.
	s.resetHistorySearch()
	s.resetHistoryPrune()
	s.resetLinkPreviewPrefetch()
	s.leaveCallOnExit()
	s.rtc.clear()
	s.callKeys.clear()
	if s.client != nil {
		s.client.PauseSync()
		if !s.IsGuest() {
			s.publishOffline(context.Background())
		}
		s.client.Stop()
	}
	if s.net != nil {
		s.net.stop()
	}
	s.resetHistorySearch()
	s.resetHistoryPrune()
	if s.sqlDB != nil {
		_ = s.sqlDB.Close()
	}
}
