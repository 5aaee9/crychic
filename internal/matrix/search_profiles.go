// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"cmp"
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
)

type roomSenderKey struct {
	roomID id.RoomID
	userID id.UserID
}

type profileNeeds struct{ needName, needAvatar bool }

func (n profileNeeds) missing(u DirectoryUser) profileNeeds {
	return profileNeeds{needName: n.needName && u.DisplayName == "", needAvatar: n.needAvatar && u.AvatarMXC == ""}
}

func hitNeedsName(h state.SearchHit) bool {
	return h.SenderName == "" || h.SenderName == string(h.Sender)
}
func hitNeedsAvatar(h state.SearchHit) bool { return h.SenderAvatarMXC == "" }

func fillProfile(u, fallback DirectoryUser) DirectoryUser {
	u.UserID = cmp.Or(u.UserID, fallback.UserID)
	u.DisplayName = cmp.Or(u.DisplayName, fallback.DisplayName)
	u.AvatarMXC = cmp.Or(u.AvatarMXC, fallback.AvatarMXC)
	return u
}

func (s *Service) enrichSearchHits(ctx context.Context, hits []state.SearchHit) []state.SearchHit {
	if s == nil {
		return hits
	}
	roomNeeds := make(map[roomSenderKey]profileNeeds)
	var order []roomSenderKey
	for _, h := range hits {
		if h.Sender == "" || !hitNeedsName(h) && !hitNeedsAvatar(h) {
			continue
		}
		k := roomSenderKey{h.RoomID, h.Sender}
		n, seen := roomNeeds[k]
		if !seen {
			order = append(order, k)
		}
		n.needName = n.needName || hitNeedsName(h)
		n.needAvatar = n.needAvatar || hitNeedsAvatar(h)
		roomNeeds[k] = n
	}
	if len(order) == 0 {
		return hits
	}

	var self DirectoryUser
	roomResolved := make(map[roomSenderKey]DirectoryUser, len(order))
	if s.store != nil {
		s.store.WithRLock(func(st *state.Store) {
			self = DirectoryUser{UserID: st.Account.UserID, DisplayName: st.Account.DisplayName, AvatarMXC: st.Account.AvatarMXC}
			if self.DisplayName == string(self.UserID) {
				self.DisplayName = ""
			}
			for _, k := range order {
				for _, m := range st.Members[k.roomID] {
					if m.UserID == k.userID {
						roomResolved[k] = DirectoryUser{UserID: m.UserID, DisplayName: m.DisplayName, AvatarMXC: m.AvatarMXC}
						break
					}
				}
			}
		})
	}

	globalNeeds := make(map[id.UserID]profileNeeds)
	var users []id.UserID
	for _, k := range order {
		missing := roomNeeds[k].missing(roomResolved[k])
		if missing != (profileNeeds{}) && k.roomID != "" {
			if u, ok := s.memberFromDB(ctx, k.roomID, k.userID); ok {
				roomResolved[k] = fillProfile(roomResolved[k], u)
				missing = missing.missing(u)
			}
		}
		if missing == (profileNeeds{}) {
			continue
		}
		n, seen := globalNeeds[k.userID]
		if !seen {
			users = append(users, k.userID)
		}
		n.needName = n.needName || missing.needName
		n.needAvatar = n.needAvatar || missing.needAvatar
		globalNeeds[k.userID] = n
	}

	globalResolved := make(map[id.UserID]DirectoryUser, len(users))
	var needNetwork []id.UserID
	for _, uid := range users {
		if uid == self.UserID {
			globalResolved[uid] = self
			if globalNeeds[uid].missing(self) == (profileNeeds{}) {
				continue
			}
		}
		if u, ok := s.cachedDirectoryUser(uid); ok {
			globalResolved[uid] = fillProfile(globalResolved[uid], u)
			continue
		}
		needNetwork = append(needNetwork, uid)
	}
	s.resolveSearchProfiles(ctx, needNetwork, globalResolved)

	for i := range hits {
		h := &hits[i]
		u := fillProfile(roomResolved[roomSenderKey{h.RoomID, h.Sender}], globalResolved[h.Sender])
		if hitNeedsName(*h) && u.DisplayName != "" {
			h.SenderName = u.DisplayName
			h.SenderAbbr = state.AbbrFor(u.DisplayName)
		}
		if hitNeedsAvatar(*h) && u.AvatarMXC != "" {
			h.SenderAvatarMXC = u.AvatarMXC
		}
	}
	return hits
}

func (s *Service) resolveSearchProfiles(ctx context.Context, users []id.UserID, resolved map[id.UserID]DirectoryUser) {
	if len(users) == 0 || s.client == nil || s.client.API == nil || s.client.Client == nil || s.client.Account == nil {
		return
	}
	nctx, cancel := context.WithTimeout(ctx, searchProfileTimeout)
	defer cancel()
	jobs := make(chan id.UserID, len(users))
	for _, uid := range users {
		jobs <- uid
	}
	close(jobs)
	var wg sync.WaitGroup
	var mu sync.Mutex
	for range min(len(users), searchProfileWorkers) {
		wg.Go(func() {
			for uid := range jobs {
				if nctx.Err() != nil {
					return
				}
				if u, err := s.lookupCachedUser(nctx, uid); err == nil {
					mu.Lock()
					resolved[uid] = fillProfile(resolved[uid], u)
					mu.Unlock()
				}
			}
		})
	}
	wg.Wait()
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
		return DirectoryUser{}, false
	}
	s.mu.Lock()
	s.cacheStateEventLocked(roomID, ev)
	s.mu.Unlock()
	return DirectoryUser{UserID: uid, DisplayName: name, AvatarMXC: avatar}, true
}
