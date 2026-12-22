// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"crychic/internal/hicli/database"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// storeLocalAccount shows the stored account as logged in.
func (s *Service) storeLocalAccount(acc *database.Account) {
	s.store.WithLock(func(st *state.Store) {
		st.Account.Initialized = true
		st.Account.LoggedIn = true
		st.Account.UserID = acc.UserID
		st.Account.IsGuest = acc.IsGuest
		st.Account.DeviceID = acc.DeviceID
		st.Account.HomeserverURL = acc.HomeserverURL
		if acc.DisplayName != "" {
			st.Account.DisplayName = acc.DisplayName
		} else {
			st.Account.DisplayName = string(acc.UserID)
		}
		st.Account.AvatarMXC = acc.AvatarURL.CUString()
	})
}

// SetActiveRoom records the room currently shown by the UI so background
// sync, avatar prewarming, presence fetches, and LRU eviction pin it without
// reading UI navigation state back from state.Store.
func (s *Service) SetActiveRoom(roomID id.RoomID) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.activeRoom = roomID
	cli := s.client
	s.mu.Unlock()
	if cli != nil {
		var subscriptions []id.RoomID
		if roomID != "" && (s.store == nil || !s.store.IsLeftRoom(roomID)) {
			subscriptions = []id.RoomID{roomID}
		}
		cli.SetSlidingSubscriptions(subscriptions)
	}
}

// RoomListProgress reports how many rooms sliding sync has loaded while it is
// still loading the room list; loading is false once it is done or unused.
// total is zero until the server reports the room count.
func (s *Service) RoomListProgress() (loaded, total int, loading bool) {
	if s == nil || s.client == nil {
		return 0, 0, false
	}
	p := s.client.SlidingProgress()
	if p == nil || p.Done {
		return 0, 0, false
	}
	return p.Covered, p.Total, true
}

// ActiveRoom returns the room currently pinned as active.
func (s *Service) ActiveRoom() id.RoomID {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	rid := s.activeRoom
	s.mu.Unlock()
	return rid
}

// SetActiveSpace records the rail space currently shown by the UI.
func (s *Service) SetActiveSpace(spaceID id.RoomID) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.activeSpace = spaceID
	s.mu.Unlock()
}

// ActiveSpace returns the rail space currently selected, defaulting to Home.
func (s *Service) ActiveSpace() id.RoomID {
	if s == nil {
		return state.SpaceIDHome
	}
	s.mu.Lock()
	sid := s.activeSpace
	s.mu.Unlock()
	if sid == "" {
		return state.SpaceIDHome
	}
	return sid
}

// SetPreferredSpace sets the space to restore when loading local state.
func (s *Service) SetPreferredSpace(spaceID id.RoomID) {
	s.mu.Lock()
	s.preferredSpace = spaceID
	s.mu.Unlock()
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

func (s *Service) roomMembersSnapshot(roomID id.RoomID) []state.Member {
	if s == nil || roomID == "" {
		return nil
	}
	var out []state.Member
	s.store.WithRLock(func(st *state.Store) {
		if ms := st.Members[roomID]; len(ms) > 0 {
			out = append([]state.Member(nil), ms...)
		}
	})
	return out
}

func (s *Service) notify() {
	if s.onChange != nil {
		s.onChange()
	}
}

func (s *Service) selfUserID() id.UserID {
	var uid id.UserID
	if s == nil {
		return uid
	}
	s.store.WithRLock(func(st *state.Store) {
		uid = st.Account.UserID
	})
	return uid
}
