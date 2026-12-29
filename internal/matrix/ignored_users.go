// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"slices"

	"crychic/internal/hicli/database"
	"crychic/internal/matrix/mxerr"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

const ignoredUsersKey = "ignored_users"

// parseIgnoredUsers returns the sorted user IDs in m.ignored_user_list.
// Missing or malformed content ignores nobody.
func parseIgnoredUsers(raw []byte) []id.UserID {
	if len(raw) == 0 {
		return nil
	}
	var content struct {
		IgnoredUsers map[id.UserID]jsontext.Value `json:"ignored_users"`
	}
	if err := json.Unmarshal(raw, &content); err != nil {
		return nil
	}
	users := make([]id.UserID, 0, len(content.IgnoredUsers))
	for uid := range content.IgnoredUsers {
		if uid != "" {
			users = append(users, uid)
		}
	}
	slices.Sort(users)
	return users
}

// buildIgnoredUserList adds or removes userID in m.ignored_user_list content,
// keeping other users' per-user objects and unknown top-level keys untouched.
// changed is false when the list already has the requested state.
func buildIgnoredUserList(existing []byte, userID id.UserID, ignore bool) (content map[string]jsontext.Value, users []id.UserID, changed bool, err error) {
	content = make(map[string]jsontext.Value)
	if len(existing) > 0 {
		if err := json.Unmarshal(existing, &content); err != nil {
			return nil, nil, false, err
		}
		if content == nil {
			content = make(map[string]jsontext.Value)
		}
	}
	list := make(map[id.UserID]jsontext.Value)
	if raw, ok := content[ignoredUsersKey]; ok && string(raw) != "null" {
		if err := json.Unmarshal(raw, &list); err != nil {
			return nil, nil, false, err
		}
		if list == nil {
			list = make(map[id.UserID]jsontext.Value)
		}
	}
	_, present := list[userID]
	if present != ignore {
		changed = true
		if ignore {
			list[userID] = jsontext.Value(`{}`)
		} else {
			delete(list, userID)
		}
		encoded, err := json.Marshal(list)
		if err != nil {
			return nil, nil, false, err
		}
		content[ignoredUsersKey] = encoded
	}
	for uid := range list {
		users = append(users, uid)
	}
	slices.Sort(users)
	return content, users, changed, nil
}

// setIgnoredUsersLocked makes users the ignored list and hides non-state
// events from newly ignored users in the loaded timelines, as the server only
// stops sending their future events. It returns the users no longer ignored,
// whose hidden messages the caller restores with revealUsers.
func (s *Service) setIgnoredUsersLocked(st *state.Store, users []id.UserID) (unignored []id.UserID) {
	next := make(map[id.UserID]struct{}, len(users))
	for _, uid := range users {
		next[uid] = struct{}{}
	}
	added := make(map[id.UserID]struct{})
	if prev := s.ignored.users.Load(); prev != nil {
		for uid := range *prev {
			if _, ok := next[uid]; !ok {
				unignored = append(unignored, uid)
			}
		}
		for uid := range next {
			if _, ok := (*prev)[uid]; !ok {
				added[uid] = struct{}{}
			}
		}
	} else {
		added = next
	}
	s.ignored.users.Store(&next)
	st.Account.IgnoredUsers = users
	st.MarkDirtyLocked(state.DomainAccount)
	if len(added) > 0 {
		hideIgnoredMessagesLocked(st, added)
	}
	return unignored
}

func loadedTimelineRoomsLocked(st *state.Store) map[id.RoomID]bool {
	rooms := make(map[id.RoomID]bool)
	for rid := range st.Timelines {
		rooms[rid] = true
	}
	for rid := range st.FocusedTimelines {
		rooms[rid] = true
	}
	for rid := range st.ThreadTimelines {
		rooms[rid] = true
	}
	for rid := range st.Threads {
		rooms[rid] = true
	}
	for rid := range st.PinnedMessages {
		rooms[rid] = true
	}
	return rooms
}

func hideIgnoredMessagesLocked(st *state.Store, users map[id.UserID]struct{}) {
	for rid := range loadedTimelineRoomsLocked(st) {
		if st.ForEachRoomTimelineLocked(rid, func(msgs []*state.Message) bool {
			changed := false
			for i, m := range msgs {
				if m == nil {
					continue
				}
				if _, ok := users[m.Sender]; ok && (!m.IsStatus || m.StatusKind.IsUserEvent()) {
					msgs[i] = &state.Message{
						EventID:         m.EventID,
						RoomID:          m.RoomID,
						RowID:           m.RowID,
						TimelinePos:     m.TimelinePos,
						Sender:          m.Sender,
						SenderName:      m.SenderName,
						SenderAbbr:      m.SenderAbbr,
						SenderAvatarMXC: m.SenderAvatarMXC,
						SenderColorIdx:  m.SenderColorIdx,
						Timestamp:       m.Timestamp,
						ThreadRoot:      m.ThreadRoot,
						IsIgnored:       true,
					}
					changed = true
				} else if ref := m.ReplyTo; ref != nil {
					if _, ok := users[ref.Sender]; ok {
						cp := *m
						cp.ReplyTo = state.IgnoredReply(ref.EventID, ref.Sender)
						msgs[i] = &cp
						changed = true
					}
				}
			}
			return changed
		}) {
			updateRoomPreviewFromTimelineLocked(st, rid)
		}
		for root, sum := range st.Threads[rid] {
			if _, ok := users[sum.Latest.Sender]; ok {
				sum.Latest = *state.IgnoredReply(sum.Latest.EventID, sum.Latest.Sender)
				st.Threads[rid][root] = sum
				st.ThreadsRev[rid]++
			}
		}
		for i, p := range st.PinnedMessages[rid] {
			if _, ok := users[p.Sender]; ok {
				st.PinnedMessages[rid][i] = pinnedFromMessage(&state.Message{EventID: p.EventID, Sender: p.Sender, SenderName: p.SenderName, Timestamp: p.Timestamp, IsIgnored: true})
			}
		}
	}
}

// Detached contexts and threads need not be in the live timeline. Read only
// the events still represented by placeholders, outside the store lock.
func (s *Service) revealUsers(ctx context.Context, users []id.UserID) {
	if len(users) == 0 || s.client == nil || s.client.DB == nil {
		return
	}
	ids := make(map[id.RoomID]map[id.EventID]bool)
	s.store.WithRLock(func(st *state.Store) {
		for rid := range loadedTimelineRoomsLocked(st) {
			want := func(eid id.EventID, sender id.UserID) {
				if slices.Contains(users, sender) {
					if ids[rid] == nil {
						ids[rid] = make(map[id.EventID]bool)
					}
					ids[rid][eid] = true
				}
			}
			st.ForEachRoomTimelineLocked(rid, func(msgs []*state.Message) bool {
				for _, m := range msgs {
					if m == nil {
						continue
					}
					if m.IsIgnored {
						want(m.EventID, m.Sender)
					}
					if ref := m.ReplyTo; ref != nil && ref.IsIgnored {
						want(ref.EventID, ref.Sender)
					}
				}
				return false
			})
			for _, sum := range st.Threads[rid] {
				if sum.Latest.IsIgnored {
					want(sum.Latest.EventID, sum.Latest.Sender)
				}
			}
			for _, p := range st.PinnedMessages[rid] {
				if p.Preview.Kind == state.PreviewIgnored {
					want(p.EventID, p.Sender)
				}
			}
		}
	})
	for rid, events := range ids {
		restored := make(map[id.EventID]*state.Message)
		for eid := range events {
			ev, err := s.client.DB.Event.GetByID(ctx, rid, eid)
			if err != nil {
				s.log.Debug().Err(err).Msg("Failed to restore ignored event")
				continue
			}
			if m := s.convertEvent(ev); m != nil {
				restored[eid] = m
			}
		}
		s.store.WithTrackedLock(func(st *state.Store) {
			for eid, m := range restored {
				if s.ignored.has(m.Sender) {
					delete(restored, eid)
				}
			}
			st.ForEachRoomTimelineLocked(rid, func(msgs []*state.Message) bool {
				changed := false
				for i, m := range msgs {
					if m == nil {
						continue
					}
					if full := restored[m.EventID]; m.IsIgnored && full != nil {
						cp := *full
						cp.TimelinePos = m.TimelinePos
						msgs[i] = &cp
						changed = true
					}
					if ref := m.ReplyTo; ref != nil && ref.IsIgnored && restored[ref.EventID] != nil {
						cp := *m
						cp.ReplyTo = state.ReplyRefFromMessage(restored[ref.EventID])
						msgs[i] = &cp
						changed = true
					}
				}
				return changed
			})
			for root, sum := range st.Threads[rid] {
				if m := restored[sum.Latest.EventID]; sum.Latest.IsIgnored && m != nil {
					sum.Latest = *state.ReplyRefFromMessage(m)
					st.Threads[rid][root] = sum
					st.ThreadsRev[rid]++
					st.MarkRoomDirtyLocked(rid, state.DomainThreads)
				}
			}
			for i, p := range st.PinnedMessages[rid] {
				if m := restored[p.EventID]; p.Preview.Kind == state.PreviewIgnored && m != nil {
					st.PinnedMessages[rid][i] = pinnedFromMessage(m)
					st.MarkRoomDirtyLocked(rid, state.DomainTimeline)
				}
			}
			s.backfillTimelineProfilesLocked(st, rid)
			updateRoomPreviewFromTimelineLocked(st, rid)
		})
	}
	if len(ids) > 0 {
		s.notify()
	}
}

func applyIgnoredUserListLocked(s *Service, st *state.Store, accountData map[event.Type]*database.AccountData) (unignored []id.UserID) {
	ad, ok := accountData[event.AccountDataIgnoredUserList]
	if !ok {
		return nil
	}
	var users []id.UserID
	if ad != nil {
		users = parseIgnoredUsers(ad.Content)
	}
	if slices.Equal(users, st.Account.IgnoredUsers) {
		return nil
	}
	return s.setIgnoredUsersLocked(st, users)
}

func (s *Service) loadIgnoredUserList(ctx context.Context) {
	if s.client == nil || s.client.DB == nil || s.client.Account == nil || s.client.Account.UserID == "" {
		return
	}
	ad, err := s.client.DB.AccountData.GetGlobal(ctx, s.client.Account.UserID, event.AccountDataIgnoredUserList)
	if err != nil {
		s.log.Debug().Err(err).Msg("Failed to read ignored user list from local DB")
		return
	}
	var users []id.UserID
	if ad != nil {
		users = parseIgnoredUsers(ad.Content)
	}
	s.store.WithTrackedLock(func(st *state.Store) {
		s.setIgnoredUsersLocked(st, users)
	})
}

// IgnoreUser adds userID to the account's ignored user list and hides their
// messages.
func (s *Service) IgnoreUser(ctx context.Context, userID id.UserID) error {
	return s.setUserIgnored(ctx, userID, true)
}

// UnignoreUser removes userID from the account's ignored user list and shows
// their already loaded messages again.
func (s *Service) UnignoreUser(ctx context.Context, userID id.UserID) error {
	return s.setUserIgnored(ctx, userID, false)
}

// setUserIgnored reads the list from the server rather than the synced copy so
// a change made on another device in the meantime is not overwritten.
func (s *Service) setUserIgnored(ctx context.Context, userID id.UserID, ignore bool) error {
	if s.client == nil || s.client.Client == nil || userID == "" {
		return mxerr.ErrClientUnavailable
	}
	if userID == s.client.Client.UserID {
		return ErrIgnoreSelf
	}
	s.ignoreMu.Lock()
	defer s.ignoreMu.Unlock()

	var users []id.UserID
	err := s.updateAccountData(ctx, event.AccountDataIgnoredUserList.Type, func(existing jsontext.Value) (any, bool, error) {
		content, list, changed, err := buildIgnoredUserList(existing, userID, ignore)
		users = list
		return content, changed, err
	})
	if err != nil {
		return err
	}
	var unignored []id.UserID
	s.store.WithTrackedLock(func(st *state.Store) {
		unignored = s.setIgnoredUsersLocked(st, users)
	})
	s.notify()
	s.revealUsers(ctx, unignored)
	return nil
}
