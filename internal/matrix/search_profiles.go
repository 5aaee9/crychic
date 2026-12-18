// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"sync"
	"time"

	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

const (
	searchProfileWorkers = 4
	searchProfileTimeout = 3 * time.Second
	searchUserCacheSize  = 512
	searchUserCacheTTL   = 5 * time.Minute
)

// enrichSearchHits fills sender display names and avatars missing from decoded
// search hits (for example when a room's member state is not loaded) from the
// local account/member data or the homeserver's user profile endpoint.
func (s *Service) enrichSearchHits(ctx context.Context, hits []state.SearchHit) []state.SearchHit {
	if s == nil || len(hits) == 0 {
		return hits
	}
	roomFor := make(map[id.UserID]id.RoomID)
	var order []id.UserID
	for _, h := range hits {
		if h.Sender == "" {
			continue
		}
		if h.SenderAvatarMXC != "" && h.SenderName != "" && h.SenderName != string(h.Sender) {
			continue
		}
		if _, seen := roomFor[h.Sender]; !seen {
			roomFor[h.Sender] = h.RoomID
			order = append(order, h.Sender)
		} else if roomFor[h.Sender] == "" {
			roomFor[h.Sender] = h.RoomID
		}
	}
	if len(order) == 0 {
		return hits
	}

	resolved := make(map[id.UserID]DirectoryUser, len(order))
	if s.store != nil {
		s.store.WithRLock(func(st *state.Store) {
			selfID := st.Account.UserID
			for _, uid := range order {
				if uid == selfID && (st.Account.DisplayName != "" || st.Account.AvatarMXC != "") {
					resolved[uid] = DirectoryUser{UserID: uid, DisplayName: st.Account.DisplayName, AvatarMXC: st.Account.AvatarMXC}
					continue
				}
				rid := roomFor[uid]
				for _, m := range st.Members[rid] {
					if m.UserID == uid && (m.DisplayName != "" || m.AvatarMXC != "") {
						resolved[uid] = DirectoryUser{UserID: uid, DisplayName: m.DisplayName, AvatarMXC: m.AvatarMXC}
						break
					}
				}
			}
		})
	}
	for _, uid := range order {
		if _, ok := resolved[uid]; ok {
			continue
		}
		if u, ok := s.memberFromDB(ctx, roomFor[uid], uid); ok {
			resolved[uid] = u
		}
	}

	var needNetwork []id.UserID
	for _, uid := range order {
		if _, ok := resolved[uid]; ok {
			continue
		}
		if u, ok := s.cachedSearchUser(uid); ok {
			resolved[uid] = u
			continue
		}
		needNetwork = append(needNetwork, uid)
	}
	if len(needNetwork) > 0 && s.client != nil && s.client.API != nil {
		nctx, cancel := context.WithTimeout(ctx, searchProfileTimeout)
		defer cancel()
		type profileResult struct {
			uid id.UserID
			u   DirectoryUser
			ok  bool
		}
		results := make(chan profileResult, len(needNetwork))
		sem := make(chan struct{}, searchProfileWorkers)
		var wg sync.WaitGroup
		for _, uid := range needNetwork {
			wg.Add(1)
			go func(uid id.UserID) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				u, err := s.lookupSearchUser(nctx, uid)
				if err == nil {
					results <- profileResult{uid: uid, u: u, ok: true}
				} else {
					results <- profileResult{uid: uid}
				}
			}(uid)
		}
		wg.Wait()
		close(results)
		for r := range results {
			if r.ok {
				resolved[r.uid] = r.u
			}
		}
	}

	for i := range hits {
		h := &hits[i]
		u, ok := resolved[h.Sender]
		if !ok {
			continue
		}
		if u.DisplayName != "" {
			h.SenderName = u.DisplayName
			h.SenderAbbr = state.AbbrFor(u.DisplayName)
		}
		if u.AvatarMXC != "" {
			h.SenderAvatarMXC = u.AvatarMXC
		}
	}
	return hits
}

func (s *Service) memberFromDB(ctx context.Context, roomID id.RoomID, uid id.UserID) (DirectoryUser, bool) {
	if roomID == "" || uid == "" || s.client == nil || s.client.DB == nil {
		return DirectoryUser{}, false
	}
	ev, err := s.client.DB.CurrentState.Get(ctx, roomID, event.StateMember, uid.String())
	if err != nil || ev == nil {
		return DirectoryUser{}, false
	}
	name := gjson.GetBytes(ev.Content, "displayname").Str
	avatar := id.ContentURIString(gjson.GetBytes(ev.Content, "avatar_url").Str)
	if name == "" && avatar == "" {
		return DirectoryUser{UserID: uid}, true
	}
	s.mu.Lock()
	s.cacheStateEventLocked(roomID, ev)
	s.mu.Unlock()
	return DirectoryUser{UserID: uid, DisplayName: name, AvatarMXC: avatar}, true
}

func (s *Service) cachedSearchUser(uid id.UserID) (DirectoryUser, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.searchUsers == nil {
		return DirectoryUser{}, false
	}
	u, ok := s.searchUsers.get(uid)
	return u, ok
}

func (s *Service) lookupSearchUser(ctx context.Context, uid id.UserID) (DirectoryUser, error) {
	if u, ok := s.cachedSearchUser(uid); ok {
		return u, nil
	}
	v, err, _ := s.searchUserGroup.Do(string(uid), func() (any, error) {
		if u, ok := s.cachedSearchUser(uid); ok {
			return u, nil
		}
		u, err := s.LookupUser(ctx, uid)
		if err != nil {
			return DirectoryUser{}, err
		}
		s.mu.Lock()
		if s.searchUsers == nil {
			s.searchUsers = newTTLCache[id.UserID, DirectoryUser](searchUserCacheSize, searchUserCacheTTL)
		}
		s.searchUsers.put(uid, u, 0)
		s.mu.Unlock()
		return u, nil
	})
	if err != nil {
		return DirectoryUser{}, err
	}
	u, _ := v.(DirectoryUser)
	return u, nil
}
