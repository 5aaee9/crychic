// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix"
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
				store.WithTrackedLock(func(st *state.Store) { st.UpsertMessageLocked(other, openTestMessages(other, 1)[0]) })
				a.NotifyStateChanged()
			},
			want: revisions{1, 0, 0},
		},
		{
			name: "room metadata",
			change: func(a *App, store *state.Store) {
				store.WithDomainLock(state.DomainRoomList, func(st *state.Store) { st.Rooms[active].Name = "Renamed lobby" })
				a.NotifyStateChanged()
			},
			want: revisions{1, 1, 0},
			text: "id:room-sidebar-list >> text:Renamed lobby",
		},
		{
			name: "active timeline edit with unchanged summary",
			change: func(a *App, store *state.Store) {
				store.WithTrackedLock(func(st *state.Store) {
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
				store.WithTrackedLock(func(st *state.Store) {
					st.ApplyReceiptsLocked(active, []state.Receipt{{UserID: "@alice:example.org", EventID: st.Timelines[active][0].EventID}})
				})
				a.NotifyStateChanged()
			},
			want: revisions{1, 0, 1},
		},
		{
			name: "active pin",
			change: func(a *App, store *state.Store) {
				store.WithRoomLock(active, state.DomainTimeline, func(st *state.Store) {
					st.PinnedMessages[active] = []state.PinnedMessage{{EventID: st.Timelines[active][0].EventID}}
				})
				a.NotifyStateChanged()
			},
			want: revisions{1, 0, 1},
		},
		{
			name: "direct legacy update",
			change: func(a *App, store *state.Store) {
				store.WithRoomLock(active, state.DomainThreads, func(st *state.Store) { st.ThreadsRev[active]++ })
				a.rev.Update(func(n uint64) uint64 { return n + 1 })
			},
			want: revisions{1, 0, 1},
		},
		{
			name: "both domains",
			change: func(a *App, store *state.Store) {
				store.WithRoomLock(active, state.DomainRoomList|state.DomainTimeline, func(st *state.Store) {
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

type domainCounts struct {
	list, timeline, account, members, presence, calls, threads, invites, scheduled, service uint64
}

func readDomainCounts(a *App) domainCounts {
	return domainCounts{
		list: a.roomListRev.GetUntracked(), timeline: a.activeRoomTimelineRev.GetUntracked(),
		account: a.accountStateRev.GetUntracked(), members: a.membersRev.GetUntracked(),
		presence: a.presenceRev.GetUntracked(), calls: a.callsRev.GetUntracked(),
		threads: a.threadsRev.GetUntracked(), invites: a.invitesRev.GetUntracked(),
		scheduled: a.scheduledRev.GetUntracked(), service: a.serviceRev.GetUntracked(),
	}
}

func (c domainCounts) since(before domainCounts) domainCounts {
	return domainCounts{
		c.list - before.list, c.timeline - before.timeline, c.account - before.account, c.members - before.members,
		c.presence - before.presence, c.calls - before.calls, c.threads - before.threads, c.invites - before.invites,
		c.scheduled - before.scheduled, c.service - before.service,
	}
}

func TestDomainRevisionIsolation(t *testing.T) {
	const (
		active = id.RoomID("!active:example.org")
		other  = id.RoomID("!other:example.org")
		alice  = id.UserID("@alice:example.org")
	)
	// The account manager publishes syncs through rev alone.
	publish := func(a *App) { a.notifyStoreChange() }
	writeDomain := func(domains state.ChangeDomain, change func(*state.Store)) func(*App, *state.Store) {
		return func(a *App, store *state.Store) {
			store.WithDomainLock(domains, change)
			publish(a)
		}
	}
	writeTracked := func(change func(*state.Store)) func(*App, *state.Store) {
		return func(a *App, store *state.Store) {
			store.WithTrackedLock(change)
			publish(a)
		}
	}
	presence := func(st *state.Store) { st.Presence[alice] = state.PresenceOnline }
	for _, test := range []struct {
		name   string
		change func(*App, *state.Store)
		want   domainCounts
	}{
		{"account", writeDomain(state.DomainAccount, func(st *state.Store) { st.Account.DisplayName = "Me" }), domainCounts{account: 1}},
		{"background members", func(a *App, store *state.Store) {
			store.WithRoomLock(other, state.DomainMembers, func(st *state.Store) { st.Members[other] = []state.Member{{UserID: alice}} })
			publish(a)
		}, domainCounts{members: 1}},
		{"presence", writeDomain(state.DomainPresence, presence), domainCounts{presence: 1}},
		{"calls", writeDomain(state.DomainCalls, func(st *state.Store) { st.Calls[other] = state.RoomCall{Slot: state.CallSlotOpen} }), domainCounts{calls: 1}},
		{"threads", writeTracked(func(st *state.Store) {
			st.SetThreadUnreadLocked(other, map[id.EventID]state.UnreadCounts{"$root": {Messages: 1}}, nil)
		}), domainCounts{threads: 1}},
		{"invite", writeDomain(state.DomainInvites|state.DomainRoomList, func(st *state.Store) { st.Invites["!invite:example.org"] = state.Invite{RoomID: "!invite:example.org"} }), domainCounts{invites: 1, list: 1}},
		{"scheduled", writeTracked(func(st *state.Store) {
			st.PutScheduledLocked(state.ScheduledMessage{DelayID: "delay", RoomID: other})
		}), domainCounts{scheduled: 1}},
		{"synced edit", writeTracked(func(st *state.Store) {
			edited := *st.Timelines[active][0]
			edited.Body = "Updated message"
			st.UpsertMessageLocked(active, &edited)
		}), domainCounts{timeline: 1}},

		{"service notice without store change", func(a *App, _ *state.Store) { publish(a) }, domainCounts{service: 1}},
		{"explicit refresh with store change", func(a *App, store *state.Store) {
			store.WithDomainLock(state.DomainPresence, presence)
			a.NotifyStateChanged()
		}, domainCounts{presence: 1, service: 1}},
		{"explicit refresh without store change", func(a *App, _ *state.Store) { a.NotifyStateChanged() },
			domainCounts{1, 1, 1, 1, 1, 1, 1, 1, 1, 1}},
		{"service bound with store change", func(a *App, store *state.Store) {
			a.matrix = matrix.NewLocalService(store)
			writeDomain(state.DomainPresence, presence)(a, store)
		}, domainCounts{presence: 1, service: 1}},
		{"capabilities loaded with store change", func(a *App, store *state.Store) {
			a.serverCapsFn = func() matrix.ServerCapabilities { return matrix.ServerCapabilities{Loaded: true} }
			writeDomain(state.DomainPresence, presence)(a, store)
		}, domainCounts{presence: 1, service: 1}},
		{"service notice batched with a sync", func(a *App, store *state.Store) {
			store.WithDomainLock(state.DomainPresence, presence)
			a.rootCx.Batch(func() {
				publish(a)
				publish(a)
			})
		}, domainCounts{presence: 1, service: 1}},
	} {
		t.Run(test.name, func(t *testing.T) {
			a, store, app := newMobileBackTestApp(t, mobileTestEnv(), func(st *state.Store) {
				st.Rooms[active] = &state.Room{ID: active, Name: "Lobby"}
				st.Rooms[other] = &state.Room{ID: other, Name: "Other"}
				st.Timelines[active] = openTestMessages(active, 1)
			})
			t.Cleanup(func() { a.matrix = nil })
			a.selectRoom(active)
			app.Settle()
			before := readDomainCounts(a)
			test.change(a, store)
			app.Advance(0)
			if got := readDomainCounts(a).since(before); got != test.want {
				t.Fatalf("domain changes %+v, want %+v", got, test.want)
			}
		})
	}
}

func TestAccountRevisionFollowsPendingAccount(t *testing.T) {
	a, mgr, _, _, drv := newMultiAccountTestApp(t)
	a.startAddAccount(a.rootCx)
	waitUntil(t, drv, "pending session ready", func() bool {
		return a.addingAccount.GetUntracked() && mgr.PendingSession() != nil
	})
	drv.Settle()
	pending := mgr.PendingSession()
	before := readDomainCounts(a)
	pending.Store.WithLock(func(st *state.Store) { st.Account.HasCrossSigning = true })
	a.onAccountChanged(pending.ID)
	drv.Settle()
	got := readDomainCounts(a).since(before)
	if got.account == 0 {
		t.Fatal("pending account change did not reach account observers")
	}
	if got.list != 0 || got.timeline != 0 {
		t.Fatalf("pending account change woke the active account's rooms: %+v", got)
	}
}

func TestDomainObservers(t *testing.T) {
	for _, test := range []struct {
		name    string
		observe func(*App)
		signal  func(*App) **core.Signal[uint64]
	}{
		{"room list", (*App).observeRoomList, func(a *App) **core.Signal[uint64] { return &a.roomListRev }},
		{"timeline", (*App).observeActiveTimeline, func(a *App) **core.Signal[uint64] { return &a.activeRoomTimelineRev }},
		{"account", (*App).observeAccountState, func(a *App) **core.Signal[uint64] { return &a.accountStateRev }},
		{"members", (*App).observeMembers, func(a *App) **core.Signal[uint64] { return &a.membersRev }},
		{"presence", (*App).observePresence, func(a *App) **core.Signal[uint64] { return &a.presenceRev }},
		{"calls", (*App).observeCalls, func(a *App) **core.Signal[uint64] { return &a.callsRev }},
		{"threads", (*App).observeThreads, func(a *App) **core.Signal[uint64] { return &a.threadsRev }},
		{"invites", (*App).observeInvites, func(a *App) **core.Signal[uint64] { return &a.invitesRev }},
		{"scheduled", (*App).observeScheduled, func(a *App) **core.Signal[uint64] { return &a.scheduledRev }},
		{"service", (*App).observeService, func(a *App) **core.Signal[uint64] { return &a.serviceRev }},
	} {
		t.Run(test.name, func(t *testing.T) {
			test.observe(&App{})

			fallback, bound := &App{}, &App{}
			var fallbackRuns, boundRuns int
			ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				fallback.rev = core.NewSignal(cx, uint64(0))
				bound.rev = core.NewSignal(cx, uint64(0))
				*test.signal(bound) = core.NewSignal(cx, uint64(0))
				cx.Effect(func() { test.observe(fallback); fallbackRuns++ })
				cx.Effect(func() { test.observe(bound); boundRuns++ })
				return core.View{}
			})
			ui.Settle()
			fallback.rev.Set(1)
			bound.rev.Set(1)
			ui.Settle()
			if fallbackRuns != 2 || boundRuns != 1 {
				t.Fatalf("after rev: fallback runs = %d, bound runs = %d", fallbackRuns, boundRuns)
			}
			(*test.signal(bound)).Set(1)
			ui.Settle()
			if boundRuns != 2 {
				t.Fatalf("after domain change: bound runs = %d", boundRuns)
			}
		})
	}
}
