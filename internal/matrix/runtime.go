// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"crychic/internal/hicli/database"
	"sync"
	"sync/atomic"

	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// viewState is what the UI shows, which background work reads back.
type viewState struct {
	mu        sync.Mutex
	room      id.RoomID
	space     id.RoomID
	preferred id.RoomID
	onTyping  func(id.RoomID)
}

func (v *viewState) clear() {
	v.mu.Lock()
	v.room, v.space, v.preferred = "", "", ""
	v.mu.Unlock()
}

// restoreSpace selects the first space found among the preferred and the
// current one, or Home, unless the user chose a space meanwhile.
func (v *viewState) restoreSpace(exists func(id.RoomID) bool) {
	v.mu.Lock()
	preferred, first := v.preferred, v.space
	v.mu.Unlock()
	if exists(preferred) {
		first = preferred
	}
	if first == "" {
		first = state.SpaceIDHome
	}
	v.mu.Lock()
	if v.space == "" {
		v.space = first
	}
	v.mu.Unlock()
}

// ignoredSet is read by convertEvent, which runs both under the store lock
// and outside it.
type ignoredSet struct {
	users atomic.Pointer[map[id.UserID]struct{}]
}

func (i *ignoredSet) has(userID id.UserID) bool {
	set := i.users.Load()
	if set == nil {
		return false
	}
	_, ok := (*set)[userID]
	return ok
}

// storeLocalAccount shows the stored account as logged in.
func (s *Service) storeLocalAccount(acc *database.Account) {
	s.store.WithDomainLock(state.DomainAccount|state.DomainRoomList|state.DomainTimeline, func(st *state.Store) {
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

func (s *Service) IsGuest() bool { return s != nil && s.client.IsGuest() }

// SetActiveRoom records the room currently shown by the UI so background
// sync, avatar prewarming, presence fetches, and LRU eviction pin it without
// reading UI navigation state back from state.Store.
func (s *Service) SetActiveRoom(roomID id.RoomID) {
	if s == nil {
		return
	}
	s.view.mu.Lock()
	s.view.room = roomID
	s.view.mu.Unlock()
	if cli := s.client; cli != nil {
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
	s.view.mu.Lock()
	defer s.view.mu.Unlock()
	return s.view.room
}

// SetActiveSpace records the rail space currently shown by the UI.
func (s *Service) SetActiveSpace(spaceID id.RoomID) {
	if s == nil {
		return
	}
	s.view.mu.Lock()
	s.view.space = spaceID
	s.view.mu.Unlock()
}

// ActiveSpace returns the rail space currently selected, defaulting to Home.
func (s *Service) ActiveSpace() id.RoomID {
	if s == nil {
		return state.SpaceIDHome
	}
	s.view.mu.Lock()
	sid := s.view.space
	s.view.mu.Unlock()
	if sid == "" {
		return state.SpaceIDHome
	}
	return sid
}

// SetPreferredSpace sets the space to restore when loading local state.
func (s *Service) SetPreferredSpace(spaceID id.RoomID) {
	s.view.mu.Lock()
	s.view.preferred = spaceID
	s.view.mu.Unlock()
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

// IsRoomEncrypted reports whether the room has encryption enabled according to
// hicli's local database (falling back to in-memory store state).
func (s *Service) IsRoomEncrypted(ctx context.Context, roomID id.RoomID) bool {
	if s.client != nil && s.client.DB != nil {
		if r, err := s.client.DB.Room.Get(ctx, roomID); err == nil && r != nil {
			return r.EncryptionEvent != nil
		}
	}
	var enc bool
	s.store.WithRLock(func(st *state.Store) {
		if r, ok := st.Rooms[roomID]; ok {
			enc = r.IsEncrypted
		}
	})
	return enc
}

// isRoomEncrypted reports whether the store or the local database knows the
// room as encrypted, so either one being behind does not hide it.
func (s *Service) isRoomEncrypted(ctx context.Context, roomID id.RoomID) bool {
	if roomID == "" {
		return false
	}
	if s.store != nil {
		var enc bool
		s.store.WithRLock(func(st *state.Store) {
			if r := st.Rooms[roomID]; r != nil {
				enc = r.IsEncrypted
			}
		})
		if enc {
			return true
		}
	}
	if s.client != nil && s.client.DB != nil {
		if dbRoom, err := s.client.DB.Room.Get(ctx, roomID); err == nil && dbRoom != nil && dbRoom.EncryptionEvent != nil && dbRoom.EncryptionEvent.Algorithm != "" {
			return true
		}
	}
	return false
}

// SetTypingHandler routes ephemeral typing changes separately from timeline updates.
func (s *Service) SetTypingHandler(fn func(id.RoomID)) {
	s.view.mu.Lock()
	s.view.onTyping = fn
	s.view.mu.Unlock()
}

func (s *Service) notifyTyping(roomID id.RoomID) {
	s.view.mu.Lock()
	fn := s.view.onTyping
	s.view.mu.Unlock()
	if fn != nil {
		fn(roomID)
	}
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
