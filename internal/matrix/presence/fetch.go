// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package presence

import (
	"context"
	"errors"
	"sync"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli"
	"crychic/internal/state"
)

const (
	presenceTTL  = 5 * time.Minute
	pollInterval = 25 * time.Second
)

func isUnsupportedError(err error) bool {
	return hicli.IsPresenceUnsupportedError(err)
}

func (s *Presence) unsupported() bool {
	return s.client() != nil && s.client().PresenceUnsupported()
}

func (s *Presence) markUnsupported() {
	if s.client() != nil {
		s.client().MarkPresenceUnsupported()
	}
}

// Ingest takes presence events from sync.
func (s *Presence) Ingest(evts []*event.Event) {
	if len(evts) == 0 {
		return
	}
	changed := false
	var stamped []id.UserID
	s.store.WithTrackedLock(func(st *state.Store) {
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
			if _, ok := mapPresence(pc.Presence); ok {
				stamped = append(stamped, evt.Sender)
			}
			if applyLocked(st, evt.Sender, pc.Presence, pc.StatusMessage) {
				changed = true
			}
		}
	})
	if len(stamped) > 0 {
		now := time.Now()
		s.fetchMu.Lock()
		for _, uid := range stamped {
			s.fetched[uid] = now
		}
		s.fetchMu.Unlock()
	}
	if changed {
		s.host.Notify()
	}
}

func mapPresence(p event.Presence) (state.PresenceState, bool) {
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

// slidingKeepaliveOwnsSelfPresence reports whether hicli's sliding-sync
// keepalive loop reports the user's own presence. A fetch can run before its
// first report, so only the status message is taken from the homeserver then.
func (s *Presence) slidingKeepaliveOwnsSelfPresence() bool {
	return s.usesSlidingSync() && s.Desired() != event.PresenceOffline
}

func (s *Presence) fetchInitial(ctx context.Context) {
	if !s.client().IsLoggedIn() {
		return
	}
	var users []id.UserID
	selected := s.host.ActiveRoom()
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
	s.fetchUsers(ctx, users)
	if selected != "" {
		s.FetchRoom(ctx, selected)
	}
}

// FetchRoom refreshes the presence of the people active in roomID.
func (s *Presence) FetchRoom(ctx context.Context, roomID id.RoomID) {
	if roomID == "" || !s.client().IsLoggedIn() {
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
		s.fetchUsersWithTTL(ctx, []id.UserID{dmUser}, s.interval())
	}
	s.fetchUsers(ctx, users)
}

// FetchUser refreshes presence for a single user, such as when opening
// their profile details.
func (s *Presence) FetchUser(ctx context.Context, userID id.UserID) {
	if userID == "" {
		return
	}
	s.fetchUsersWithTTL(ctx, []id.UserID{userID}, s.interval())
}

func (s *Presence) fetchUsers(ctx context.Context, users []id.UserID) {
	s.fetchUsersWithTTL(ctx, users, presenceTTL)
}

func (s *Presence) fetchUsersWithTTL(ctx context.Context, users []id.UserID, ttl time.Duration) {
	if len(users) == 0 || s.client() == nil || s.client().Client == nil || !s.client().IsLoggedIn() {
		return
	}
	now := time.Now()
	var todo []id.UserID

	s.fetchMu.Lock()
	if s.unsupported() {
		s.fetchMu.Unlock()
		return
	}
	for _, uid := range users {
		if uid == "" || s.inflight[uid] {
			continue
		}
		if ts, ok := s.fetched[uid]; ok && now.Sub(ts) < ttl {
			continue
		}
		s.inflight[uid] = true
		todo = append(todo, uid)
	}
	s.fetchMu.Unlock()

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
				s.fetchMu.Lock()
				delete(s.inflight, u)
				if stamp {
					s.fetched[u] = time.Now()
				}
				s.fetchMu.Unlock()
			}()

			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}

			if s.unsupported() {
				return
			}

			cli := s.client()
			if cli == nil || !cli.IsLoggedIn() || cli.Client == nil || cli.Client.HomeserverURL == nil {
				return
			}

			reqCtx, cancel := context.WithTimeout(mautrix.WithMaxRetries(ctx, 0), 8*time.Second)
			resp, err := cli.Client.GetPresence(reqCtx, u)
			cancel()
			if err != nil {
				switch {
				case isUnsupportedError(err):
					s.markUnsupported()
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
	ownSelf, desired := s.slidingKeepaliveOwnsSelfPresence(), s.Desired()
	s.store.WithTrackedLock(func(st *state.Store) {
		for u, p := range updates {
			presence := p.Presence
			if ownSelf && u == st.Account.UserID {
				presence = desired
			}
			if applyLocked(st, u, presence, p.StatusMsg) {
				changed = true
			}
		}
	})
	if changed {
		s.host.Notify()
	}
}
