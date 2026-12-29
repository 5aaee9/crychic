// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestRoomDomainRevisions(t *testing.T) {
	const (
		active = id.RoomID("!active:example.org")
		other  = id.RoomID("!other:example.org")
	)
	type revisions struct{ legacy, list, timeline uint64 }
	for _, test := range []struct {
		name   string
		change func(*App, *state.Store)
		want   revisions
		text   string
	}{
		{
			name: "background timeline",
			change: func(a *App, store *state.Store) {
				store.WithLock(func(st *state.Store) { st.UpsertMessageLocked(other, openTestMessages(other, 1)[0]) })
				a.NotifyStateChanged()
			},
			want: revisions{1, 1, 0},
		},
		{
			name: "room metadata",
			change: func(a *App, store *state.Store) {
				store.WithLock(func(st *state.Store) { st.Rooms[active].Name = "Renamed lobby" })
				a.NotifyStateChanged()
			},
			want: revisions{1, 1, 0},
			text: "id:room-sidebar-list >> text:Renamed lobby",
		},
		{
			name: "active timeline edit with unchanged summary",
			change: func(a *App, store *state.Store) {
				store.WithLock(func(st *state.Store) {
					edited := *st.Timelines[active][0]
					edited.Body = "Updated message"
					st.UpsertMessageLocked(active, &edited)
				})
				a.NotifyStateChanged()
			},
			want: revisions{1, 0, 1},
			text: "text:Updated message",
		},
		{
			name: "active receipt",
			change: func(a *App, store *state.Store) {
				store.WithLock(func(st *state.Store) {
					st.ApplyReceiptsLocked(active, []state.Receipt{{UserID: "@alice:example.org", EventID: st.Timelines[active][0].EventID}})
				})
				a.NotifyStateChanged()
			},
			want: revisions{1, 0, 1},
		},
		{
			name: "active pin",
			change: func(a *App, store *state.Store) {
				store.WithLock(func(st *state.Store) {
					st.PinnedMessages[active] = []state.PinnedMessage{{EventID: st.Timelines[active][0].EventID}}
				})
				a.NotifyStateChanged()
			},
			want: revisions{1, 0, 1},
		},
		{
			name: "direct legacy update",
			change: func(a *App, store *state.Store) {
				store.WithLock(func(st *state.Store) { st.ThreadsRev[active]++ })
				a.rev.Update(func(n uint64) uint64 { return n + 1 })
			},
			want: revisions{1, 0, 1},
		},
		{
			name: "both domains",
			change: func(a *App, store *state.Store) {
				store.WithLock(func(st *state.Store) {
					st.Rooms[active].UnreadNotifs++
					st.TimelineRev[active]++
				})
				a.NotifyStateChanged()
			},
			want: revisions{1, 1, 1},
		},
		{
			name:   "explicit refresh",
			change: func(a *App, _ *state.Store) { a.NotifyStateChanged() },
			want:   revisions{1, 1, 1},
		},
		{
			name: "typing",
			change: func(a *App, store *state.Store) {
				store.SetTyping(active, []string{"Alice"})
				a.notifyTyping(active)
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			a, store, app := newMobileBackTestApp(t, mobileTestEnv(), func(st *state.Store) {
				st.Rooms[active] = &state.Room{ID: active, Name: "Lobby"}
				st.Rooms[other] = &state.Room{ID: other, Name: "Other"}
				st.Timelines[active] = openTestMessages(active, 1)
			})
			a.selectRoom(active)
			app.Settle()
			probe := &typingSyncProbe{chatHost: a.chatView.host}
			a.chatView.host = probe
			read := func() revisions {
				return revisions{a.rev.GetUntracked(), a.roomListRev.GetUntracked(), a.activeRoomTimelineRev.GetUntracked()}
			}
			before := read()
			test.change(a, store)
			app.Advance(0)
			after := read()
			got := revisions{after.legacy - before.legacy, after.list - before.list, after.timeline - before.timeline}
			if got != test.want {
				t.Fatalf("revision changes %+v, want %+v", got, test.want)
			}
			if (probe.reads > 0) != (test.want.timeline > 0) {
				t.Fatalf("SyncFromStore reads = %d, timeline change = %d", probe.reads, test.want.timeline)
			}
			if test.text != "" {
				app.Find(test.text)
			}
		})
	}
}
