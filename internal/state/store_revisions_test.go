// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state_test

import (
	"testing"
	"time"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

const (
	revActive = id.RoomID("!active:example.org")
	revOther  = id.RoomID("!other:example.org")
	revLeft   = id.RoomID("!left:example.org")
	revInvite = id.RoomID("!invite:example.org")
	revSpace  = id.RoomID("!space:example.org")
	revAlice  = id.UserID("@alice:example.org")
	revBob    = id.UserID("@bob:example.org")
)

func newRevisionsStore() *state.Store {
	store := state.NewStore()
	store.WithLock(func(st *state.Store) {
		st.Account = state.AccountState{LoggedIn: true, UserID: revAlice, IgnoredUsers: []id.UserID{"@carol:example.org"}}
		st.Rooms[revActive] = &state.Room{ID: revActive, Name: "Lobby"}
		st.Rooms[revOther] = &state.Room{ID: revOther, Name: "Other"}
		st.Rooms[revSpace] = &state.Room{ID: revSpace, Name: "Space", IsSpace: true}
		st.SpaceEdges[revSpace] = []id.RoomID{revActive, revOther}
		st.SpaceChildOrders[revSpace] = map[id.RoomID]string{revActive: "a"}
		st.LeftRooms[revLeft] = &state.LeftRoom{Room: state.Room{ID: revLeft, Name: "Left"}}
		st.Invites[revInvite] = state.Invite{RoomID: revInvite, Name: "Invite"}
		st.Members[revActive] = []state.Member{{UserID: revAlice}}
		st.Members[revOther] = []state.Member{{UserID: revBob}}
		st.Presence[revBob] = state.PresenceOffline
		st.Calls[revOther] = state.RoomCall{Slot: state.CallSlotOpen, Participants: []state.CallParticipant{{UserID: revBob}}}
		st.PutScheduledLocked(state.ScheduledMessage{DelayID: "delay", RoomID: revOther, Text: "Later"})
		st.RebuildSpacesLocked()
	})
	return store
}

func advanceRevisions(cursor *state.RoomRevisions, store *state.Store, rid id.RoomID) (changes state.RoomChanges) {
	store.WithRLock(func(st *state.Store) { changes = cursor.AdvanceLocked(st, rid) })
	return changes
}

func TestRoomRevisionsIsolateDomains(t *testing.T) {
	for _, test := range []struct {
		name  string
		write func(*state.Store)
		want  state.RoomChanges
	}{
		{"presence", func(st *state.Store) { st.Presence[revBob] = state.PresenceOnline }, state.RoomChanges{Presence: true}},
		{"status message", func(st *state.Store) { st.StatusMessages[revBob] = "Away" }, state.RoomChanges{Presence: true}},
		{"presence revision", func(st *state.Store) { st.PresenceRev++ }, state.RoomChanges{Presence: true}},

		{"display name", func(st *state.Store) { st.Account.DisplayName = "Alice" }, state.RoomChanges{Account: true}},
		{"sync status", func(st *state.Store) { st.Account.SyncStatus = state.SyncErroring }, state.RoomChanges{Account: true}},
		{"ignored user in place", func(st *state.Store) { st.Account.IgnoredUsers[0] = revBob }, state.RoomChanges{Account: true}},
		{"identity server", func(st *state.Store) { st.IdentityServer.Mode = state.IdentityServerDisabled }, state.RoomChanges{Account: true}},
		{"verification", func(st *state.Store) { st.Verification.Phase = state.VerificationWaiting }, state.RoomChanges{Account: true}},
		{"own user ID", func(st *state.Store) { st.Account.UserID = revBob }, state.RoomChanges{Account: true, RoomList: true, ActiveTimeline: true}},

		{"background members", func(st *state.Store) { st.Members[revOther] = []state.Member{{UserID: revAlice}} }, state.RoomChanges{Members: true}},
		{"background member revision", func(st *state.Store) { st.MembersRev[revOther]++ }, state.RoomChanges{Members: true}},
		{"selected members", func(st *state.Store) { st.Members[revActive] = nil }, state.RoomChanges{Members: true, ActiveTimeline: true}},
		{"selected member revision", func(st *state.Store) { st.MembersRev[revActive]++ }, state.RoomChanges{Members: true, ActiveTimeline: true}},

		{"call participant in place", func(st *state.Store) { st.Calls[revOther].Participants[0].AudioMuted = true }, state.RoomChanges{Calls: true}},
		{"incoming call", func(st *state.Store) { st.IncomingCalls[revOther] = state.IncomingCall{RoomID: revOther} }, state.RoomChanges{Calls: true}},
		{"calls revision", func(st *state.Store) { st.CallsRev++ }, state.RoomChanges{Calls: true}},

		{"background thread unread", func(st *state.Store) {
			st.ThreadUnread[revOther] = map[id.EventID]state.UnreadCounts{"$root": {Messages: 1}}
		}, state.RoomChanges{Threads: true}},
		{"followed thread", func(st *state.Store) { st.FollowedThreads[revOther] = map[id.EventID]bool{"$root": true} }, state.RoomChanges{Threads: true}},
		{"selected thread revision", func(st *state.Store) { st.ThreadsRev[revActive]++ }, state.RoomChanges{Threads: true, ActiveTimeline: true}},
		{"open thread", func(st *state.Store) { st.OpenThreadLocked(revActive, "$root") }, state.RoomChanges{Threads: true, ActiveTimeline: true}},

		{"invite details", func(st *state.Store) {
			st.Invites[revInvite] = state.Invite{RoomID: revInvite, Name: "Renamed"}
		}, state.RoomChanges{Invites: true}},
		// Declining an invite can put the room back in its space's listing.
		{"invite removed", func(st *state.Store) { delete(st.Invites, revInvite) }, state.RoomChanges{Invites: true, RoomList: true}},
		{"left room renamed", func(st *state.Store) { st.LeftRooms[revLeft].Name = "Renamed" }, state.RoomChanges{Invites: true, RoomList: true}},

		// PutScheduledLocked rewrites the stored list's array.
		{"scheduled message replaced", func(st *state.Store) {
			st.PutScheduledLocked(state.ScheduledMessage{DelayID: "delay", RoomID: revOther, Text: "Edited"})
		}, state.RoomChanges{Scheduled: true}},
		{"scheduled message removed", func(st *state.Store) { st.RemoveScheduledLocked(revOther, "delay") }, state.RoomChanges{Scheduled: true}},

		{"background room renamed", func(st *state.Store) { st.Rooms[revOther].Name = "Renamed" }, state.RoomChanges{RoomList: true}},
		{"background room tagged", func(st *state.Store) {
			st.Rooms[revOther].SetTag(event.RoomTagFavourite, event.TagMetadata{}, true)
		}, state.RoomChanges{RoomList: true}},
		{"space children", func(st *state.Store) { st.SpaceEdges[revSpace] = []id.RoomID{revActive} }, state.RoomChanges{RoomList: true}},
		{"space child order in place", func(st *state.Store) { st.SpaceChildOrders[revSpace][revActive] = "b" }, state.RoomChanges{RoomList: true}},
		{"empty space hierarchy", func(st *state.Store) { st.SpaceHierarchy[revSpace] = nil }, state.RoomChanges{RoomList: true}},
		{"selected message", func(st *state.Store) {
			st.UpsertMessageLocked(revActive, &state.Message{EventID: "$message", RoomID: revActive, Timestamp: time.Unix(1, 0)})
		}, state.RoomChanges{ActiveTimeline: true}},
		{"background message", func(st *state.Store) {
			st.UpsertMessageLocked(revOther, &state.Message{EventID: "$message", RoomID: revOther, Timestamp: time.Unix(1, 0)})
		}, state.RoomChanges{RoomList: true, Unattributed: true}},

		{"room and presence together", func(st *state.Store) {
			st.Rooms[revOther].Name = "Renamed"
			st.Presence[revBob] = state.PresenceOnline
		}, state.RoomChanges{RoomList: true, Presence: true}},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := newRevisionsStore()
			var cursor state.RoomRevisions
			if got := advanceRevisions(&cursor, store, revActive); got != state.AllRoomChanges() {
				t.Fatalf("first read = %+v, want every domain", got)
			}
			store.WithLock(test.write)
			if got := advanceRevisions(&cursor, store, revActive); got != test.want {
				t.Fatalf("changes = %+v, want %+v", got, test.want)
			}
			if got := advanceRevisions(&cursor, store, revActive); got != (state.RoomChanges{}) {
				t.Fatalf("change reported twice: %+v", got)
			}
		})
	}
}

func TestRoomRevisionsIgnoreTyping(t *testing.T) {
	store := newRevisionsStore()
	var cursor state.RoomRevisions
	advanceRevisions(&cursor, store, revActive)
	store.SetTyping(revActive, []string{"Bob"})
	if got := advanceRevisions(&cursor, store, revActive); got != (state.RoomChanges{}) {
		t.Fatalf("typing changed %+v", got)
	}
}

func TestRoomRevisionsFollowStoreReplacement(t *testing.T) {
	var cursor state.RoomRevisions
	advanceRevisions(&cursor, newRevisionsStore(), revActive)
	next := newRevisionsStore()
	if got := advanceRevisions(&cursor, next, revActive); got != state.AllRoomChanges() {
		t.Fatalf("replaced store = %+v, want every domain", got)
	}
	next.Clear()
	got := advanceRevisions(&cursor, next, revActive)
	if !got.RoomList || !got.Members || !got.Presence || !got.Calls || !got.Invites || !got.Scheduled {
		t.Fatalf("cleared store = %+v", got)
	}
	if got.Account {
		t.Fatal("clearing rooms changed the account")
	}
}
