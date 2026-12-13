// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"crychic/internal/state"
	"errors"
	"net/http"
	"slices"
	"sync"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

const (
	presenceTTL          = 5 * time.Minute
	presencePollInterval = 25 * time.Second
)

// isPresenceUnsupportedError reports whether err means the homeserver does not
// expose the presence endpoint at all, as opposed to a per-user 404 M_NOT_FOUND
// or 403 M_FORBIDDEN.
func isPresenceUnsupportedError(err error) bool {
	if errors.Is(err, mautrix.MUnrecognized) {
		return true
	}
	var httpErr mautrix.HTTPError
	if !errors.As(err, &httpErr) || httpErr.Response == nil {
		return false
	}
	switch httpErr.Response.StatusCode {
	case http.StatusMethodNotAllowed, http.StatusNotImplemented:
		return true
	case http.StatusNotFound:
		return httpErr.RespError == nil
	default:
		return false
	}
}

func (s *Service) isPresenceUnsupported() bool {
	s.mu.Lock()
	unsupported := s.presenceUnsupported
	s.mu.Unlock()
	return unsupported
}

func (s *Service) markPresenceUnsupported() {
	s.mu.Lock()
	s.presenceUnsupported = true
	s.mu.Unlock()
}

// presenceSyncer also carries the idle state into the sync loop: mautrix reads
// Client.SyncPresence on the sync goroutine before every request, so it is only
// written from the callbacks that run on that goroutine.
type presenceSyncer struct {
	inner            mautrix.Syncer
	client           *mautrix.Client
	desired          func() event.Presence
	onPresence       func([]*event.Event)
	onDevicesChanged func([]id.UserID)
}

func (p *presenceSyncer) ProcessResponse(ctx context.Context, resp *mautrix.RespSync, since string) error {
	if p.client != nil && p.desired != nil {
		p.client.SyncPresence = p.desired()
	}
	if err := p.inner.ProcessResponse(ctx, resp, since); err != nil {
		return err
	}
	if resp != nil && len(resp.Presence.Events) > 0 && p.onPresence != nil {
		p.onPresence(resp.Presence.Events)
	}
	if resp != nil && len(resp.DeviceLists.Changed) > 0 && p.onDevicesChanged != nil {
		p.onDevicesChanged(slices.Clone(resp.DeviceLists.Changed))
	}
	return nil
}

func (p *presenceSyncer) OnFailedSync(res *mautrix.RespSync, err error) (time.Duration, error) {
	if p.client != nil && p.desired != nil {
		p.client.SyncPresence = p.desired()
	}
	return p.inner.OnFailedSync(res, err)
}

func (p *presenceSyncer) GetFilterJSON(userID id.UserID) *mautrix.Filter {
	f := p.inner.GetFilterJSON(userID)
	if f != nil && f.Room != nil && len(f.Room.NotRooms) == 0 {
		// Allow m.presence events on homeservers that support Matrix presence.
		f.Presence = nil
	}
	return f
}

func (s *Service) ingestPresence(evts []*event.Event) {
	if len(evts) == 0 {
		return
	}
	changed := false
	s.store.WithLock(func(st *state.Store) {
		for _, evt := range evts {
			if evt == nil || evt.Sender == "" {
				continue
			}
			if evt.Content.Parsed == nil {
				_ = evt.Content.ParseRaw(event.EphemeralEventPresence)
			}
			pc := evt.Content.AsPresence()
			if pc == nil {
				continue
			}
			if applyPresenceLocked(st, evt.Sender, pc.Presence, pc.StatusMessage) {
				changed = true
			}
		}
	})
	if changed {
		s.notify()
	}
}

func mapMatrixPresence(p event.Presence) (state.PresenceState, bool) {
	switch p {
	case event.PresenceOnline:
		return state.PresenceOnline, true
	case event.PresenceUnavailable:
		return state.PresenceUnavailable, true
	case event.PresenceOffline:
		return state.PresenceOffline, true
	default:
		return state.PresenceUnknown, false
	}
}

func (s *Service) fetchInitialPresence(ctx context.Context) {
	if !s.client.IsLoggedIn() {
		return
	}
	var users []id.UserID
	selected := s.ActiveRoom()
	s.store.WithRLock(func(st *state.Store) {
		if st.Account.UserID != "" {
			users = append(users, st.Account.UserID)
		}
		dmCount := 0
		for _, r := range st.Rooms {
			if r.DMUserID != "" && dmCount < 20 {
				users = append(users, r.DMUserID)
				dmCount++
			}
		}
	})
	s.fetchPresenceForUsers(ctx, users)
	if selected != "" {
		s.fetchRoomPresence(ctx, selected)
	}
}

func (s *Service) fetchRoomPresence(ctx context.Context, roomID id.RoomID) {
	if roomID == "" || !s.client.IsLoggedIn() {
		return
	}
	const maxPerRoom = 24
	var dmUser id.UserID
	seen := make(map[id.UserID]struct{}, maxPerRoom)
	users := make([]id.UserID, 0, maxPerRoom)
	add := func(uid id.UserID) {
		if uid == "" || len(users) >= maxPerRoom {
			return
		}
		if _, ok := seen[uid]; ok {
			return
		}
		seen[uid] = struct{}{}
		users = append(users, uid)
	}
	s.store.WithRLock(func(st *state.Store) {
		if r, ok := st.Rooms[roomID]; ok && r.DMUserID != "" {
			dmUser = r.DMUserID
			add(dmUser)
		}
		tl := st.Timelines[roomID]
		for i := len(tl) - 1; i >= 0 && len(users) < maxPerRoom; i-- {
			add(tl[i].Sender)
		}
		for _, m := range st.Members[roomID] {
			if len(users) >= maxPerRoom {
				break
			}
			add(m.UserID)
		}
	})
	if dmUser != "" && s.usesSlidingSync() {
		s.fetchPresenceForUsersWithTTL(ctx, []id.UserID{dmUser}, s.presenceInterval())
	}
	s.fetchPresenceForUsers(ctx, users)
}

// FetchUserPresence refreshes presence for a single user, such as when opening
// their profile details.
func (s *Service) FetchUserPresence(ctx context.Context, userID id.UserID) {
	if userID == "" {
		return
	}
	s.fetchPresenceForUsersWithTTL(ctx, []id.UserID{userID}, s.presenceInterval())
}

func (s *Service) fetchPresenceForUsers(ctx context.Context, users []id.UserID) {
	s.fetchPresenceForUsersWithTTL(ctx, users, presenceTTL)
}

func (s *Service) fetchPresenceForUsersWithTTL(ctx context.Context, users []id.UserID, ttl time.Duration) {
	if len(users) == 0 || s.client == nil || s.client.Client == nil || !s.client.IsLoggedIn() {
		return
	}
	now := time.Now()
	var todo []id.UserID

	s.mu.Lock()
	if s.presenceUnsupported {
		s.mu.Unlock()
		return
	}
	for _, uid := range users {
		if uid == "" || s.presenceInflight[uid] {
			continue
		}
		if ts, ok := s.presenceFetched[uid]; ok && now.Sub(ts) < ttl {
			continue
		}
		s.presenceInflight[uid] = true
		todo = append(todo, uid)
	}
	s.mu.Unlock()

	if len(todo) == 0 {
		return
	}

	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	var resMu sync.Mutex
	updates := make(map[id.UserID]*mautrix.RespPresence, len(todo))

	for _, uid := range todo {
		wg.Add(1)
		go func(u id.UserID) {
			defer wg.Done()
			stamp := false
			defer func() {
				s.mu.Lock()
				delete(s.presenceInflight, u)
				if stamp {
					s.presenceFetched[u] = time.Now()
				}
				s.mu.Unlock()
			}()

			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}

			if s.isPresenceUnsupported() {
				return
			}

			cli := s.client
			if cli == nil || !cli.IsLoggedIn() || cli.Client == nil || cli.Client.HomeserverURL == nil {
				return
			}

			reqCtx, cancel := context.WithTimeout(mautrix.WithMaxRetries(ctx, 0), 8*time.Second)
			resp, err := cli.Client.GetPresence(reqCtx, u)
			cancel()
			if err != nil {
				switch {
				case isPresenceUnsupportedError(err):
					s.markPresenceUnsupported()
				case errors.Is(err, mautrix.MNotFound), errors.Is(err, mautrix.MForbidden):
					stamp = true
				}
				return
			}
			if resp == nil {
				return
			}
			stamp = true
			resMu.Lock()
			updates[u] = resp
			resMu.Unlock()
		}(uid)
	}
	wg.Wait()

	if len(updates) == 0 {
		return
	}
	changed := false
	s.store.WithLock(func(st *state.Store) {
		for u, p := range updates {
			if applyPresenceLocked(st, u, p.Presence, p.StatusMsg) {
				changed = true
			}
		}
	})
	if changed {
		s.notify()
	}
}
