// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestStoreReaderDomains(t *testing.T) {
	a := &App{}
	domains := []struct {
		name string
		rev  **core.Signal[uint64]
		with func(*App, func(*state.Store))
		read func(*App, func(*state.Store) bool) bool
	}{
		{"RoomList", &a.roomListRev, withRoomListStore, readRoomList[bool]},
		{"ActiveTimeline", &a.activeRoomTimelineRev, withActiveTimelineStore, readActiveTimeline[bool]},
		{"Account", &a.accountStateRev, withAccountStore, readAccount[bool]},
		{"Members", &a.membersRev, withMembersStore, readMembers[bool]},
		{"Presence", &a.presenceRev, withPresenceStore, readPresence[bool]},
		{"Calls", &a.callsRev, withCallsStore, readCalls[bool]},
		{"Threads", &a.threadsRev, withThreadsStore, readThreads[bool]},
		{"Invites", &a.invitesRev, withInvitesStore, readInvites[bool]},
		{"Scheduled", &a.scheduledRev, withScheduledStore, readScheduled[bool]},
	}
	var withHits, readHits []string
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.rev = core.NewSignal(cx, uint64(0))
		a.serviceRev = core.NewSignal(cx, uint64(0))
		for _, domain := range domains {
			*domain.rev = core.NewSignal(cx, uint64(0))
		}
		for _, domain := range domains {
			cx.Effect(func() {
				domain.with(a, func(st *state.Store) {
					if st != a.store {
						t.Errorf("%s read a different store", domain.name)
					}
					withHits = append(withHits, domain.name)
				})
			})
			cx.Effect(func() {
				got := domain.read(a, func(st *state.Store) bool {
					readHits = append(readHits, domain.name)
					return st == a.store
				})
				if got != (a.store != nil) {
					t.Errorf("%s read = %t, store present = %t", domain.name, got, a.store != nil)
				}
			})
		}
		return core.View{}
	})
	ui.Settle()
	if len(withHits)+len(readHits) != 0 {
		t.Fatalf("nil store invoked callbacks: with=%v read=%v", withHits, readHits)
	}

	a.store = state.NewStore()
	a.rev.Set(1)
	a.serviceRev.Set(1)
	ui.Settle()
	if len(withHits)+len(readHits) != 0 {
		t.Fatalf("global or service change woke store readers: with=%v read=%v", withHits, readHits)
	}
	for _, domain := range domains {
		(*domain.rev).Set(1)
		ui.Settle()
		want := []string{domain.name}
		if !slices.Equal(withHits, want) || !slices.Equal(readHits, want) {
			t.Fatalf("%s change: with=%v read=%v", domain.name, withHits, readHits)
		}
		withHits, readHits = nil, nil
	}
}

func TestStoreRoomReaders(t *testing.T) {
	const roomID = id.RoomID("!lobby:example.org")
	a := &App{}
	name := func(room *state.Room) string { return room.Name }
	var joined, timeline string
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.roomListRev = core.NewSignal(cx, uint64(0))
		a.activeRoomTimelineRev = core.NewSignal(cx, uint64(0))
		cx.Effect(func() { joined = readRoom(a, roomID, name) })
		cx.Effect(func() { timeline = readTimelineRoom(a, roomID, name) })
		return core.View{}
	})
	ui.Settle()
	a.store = state.NewStore()
	a.store.Rooms[roomID] = &state.Room{ID: roomID, Name: "Lobby"}
	a.activeRoomTimelineRev.Set(1)
	ui.Settle()
	if joined != "" || timeline != "" {
		t.Fatalf("timeline change woke room metadata readers: %q, %q", joined, timeline)
	}
	a.roomListRev.Set(1)
	ui.Settle()
	if joined != "Lobby" || timeline != "Lobby" {
		t.Fatalf("joined room: %q, %q", joined, timeline)
	}
	a.store.WithDomainLock(state.DomainRoomList, func(st *state.Store) {
		delete(st.Rooms, roomID)
		st.LeftRooms[roomID] = &state.LeftRoom{Room: state.Room{ID: roomID, Name: "Archive"}}
	})
	a.roomListRev.Set(2)
	ui.Settle()
	if joined != "" || timeline != "Archive" {
		t.Fatalf("left room: %q, %q", joined, timeline)
	}
	if got := readTimelineRoom(a, "!missing:example.org", name); got != "" {
		t.Fatalf("missing room = %q", got)
	}
}

func TestLazyRootModal(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), state.NewStore())
	var open *core.Signal[bool]
	var mounts, disposals int
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		root := a.Root(cx).(core.View)
		open = core.NewSignal(cx, false)
		bindLazyRootModal(a, cx, "root-test", open.Get, func(cx *core.Scope, onClosed func()) core.Node {
			mounts++
			cx.Cleanup(func() { disposals++ })
			if modalHostKey.Use(cx) != a.rootModalHost {
				t.Error("root dialog inherited the account host")
			}
			return a.adwPopup(cx, adwPopupSpec{
				Open:     open.Get,
				OnClosed: onClosed,
				Width:    uiPt(320),
				Body:     []core.Node{core.Text{TestID: "root-body", Content: "Root"}},
			})
		})
		root.Children = []core.Node{a.rootModalHost.Node(cx)}
		return root
	}, nsgotest.ManualFrames())
	ui.Advance(time.Second)
	if mounts != 0 || a.hasModal("root-test") {
		t.Fatal("closed root dialog mounted at startup")
	}
	open.Set(true)
	ui.Advance(time.Second)
	body := ui.Find("id:root-body").ID
	if !a.hasModal("root-test") || a.modalHost.hasOpen("root-test") {
		t.Fatal("open dialog should belong only to the root host")
	}
	open.Set(false)
	ui.Advance(0)
	if a.hasModal("root-test") || !ui.Exists("id:root-body") || disposals != 0 {
		t.Fatal("exiting root dialog should be inactive but still mounted")
	}
	open.Set(true)
	ui.Advance(time.Second)
	if !a.hasModal("root-test") || ui.Find("id:root-body").ID != body || mounts != 1 || disposals != 0 {
		t.Fatal("reopening during exit should reuse the mounted dialog")
	}
	open.Set(false)
	ui.Advance(time.Second)
	if disposals != 1 || ui.Exists("id:root-body") || a.rootModalHost.findByKey("root-test") != nil {
		t.Fatal("finished exit left a root dialog scope, view or entry")
	}
}

func TestRootDialogsMountOnDemand(t *testing.T) {
	st := loggedInStoreForI18nTest()
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	ui := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 900), nsgotest.ManualFrames())
	ui.Advance(time.Second)
	host := a.rootModalHost
	if host.nextID != 0 || len(host.entries.Get()) != 0 || ui.Exists("role:dialog") {
		t.Fatal("root dialogs mounted at startup")
	}

	setVerification := func(v state.Verification) {
		st.WithDomainLock(state.DomainAccount, func(st *state.Store) { st.Verification = v })
		a.NotifyStateChanged()
	}
	for _, tc := range []struct {
		key   string
		open  func()
		close func()
	}{
		{"login-proxy", func() { a.loginProxyOpen.Set(true) }, func() { a.loginProxyOpen.Set(false) }},
		{"downloads", func() { a.downloadsOpen.Set(true) }, func() { a.downloadsOpen.Set(false) }},
		{"update-details", func() { offerUpdate(a); a.openUpdateDetails(a.rootCx) }, func() { a.update.detailOpen.Set(false) }},
		{"update-restart", func() { a.update.restartAsk.Set(true) }, func() { a.update.restartAsk.Set(false) }},
		{"verification", func() {
			setVerification(state.Verification{Phase: state.VerificationIncoming, Incoming: true, TxnID: "txn"})
		}, func() { setVerification(state.Verification{}) }},
		{"call-switch", func() { a.callSwitch.Set("!other:example.org") }, func() { a.callSwitch.Set("") }},
	} {
		tc.open()
		ui.Advance(time.Second)
		if len(host.entries.Get()) != 1 || !host.hasOpen(tc.key) || len(a.activeModals.Get()) != 1 || !ui.Exists("role:dialog") {
			t.Fatalf("%s did not mount as the only root dialog", tc.key)
		}
		tc.close()
		ui.Advance(time.Second)
		if len(host.entries.Get()) != 0 || a.hasActiveModal() || ui.Exists("role:dialog") {
			t.Fatalf("%s left a host entry, active modal or view after exit", tc.key)
		}
	}
}

func TestRootModalHostAccountReset(t *testing.T) {
	a, _, ui := newMobileBackTestApp(t, mobileTestEnv(), nil)
	root, account := a.rootModalHost, a.modalHost
	build := func(cx *core.Scope, open func() bool, value func() string, dismiss func(), onClosed func()) core.Node {
		if value() == "account" && modalHostKey.Use(cx) != account {
			t.Error("account dialog did not inherit the account host")
		}
		return core.Text{TestID: value()}
	}
	presentModalOn(root, "root", "root", build)
	presentModal(a, "account", "account", build)
	ui.Settle()
	if !a.hasModal("root") || !a.hasModal("account") || !ui.Exists("id:account") {
		t.Fatal("expected both hosts to have an open dialog")
	}
	ui.Post(a.resetAccountView)
	ui.Settle()
	if a.rootModalHost != root || modalHostKey.Use(a.rootCx) != root || a.modalHost == account {
		t.Fatal("account reset must replace only the account host")
	}
	if !a.hasModal("root") || a.hasModal("account") || ui.Exists("id:account") {
		t.Fatal("account reset should keep only the root dialog")
	}
	a.dismissModal("root")
	if a.hasModal("root") {
		t.Fatal("dismissModal missed the root host")
	}
}
