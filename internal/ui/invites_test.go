// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func newInviteTestApp(t *testing.T, w, h int, seed func(s *state.Store)) (*App, *state.Store, *nsgotest.App) {
	t.Helper()
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		if seed != nil {
			seed(s)
		}
		s.RebuildSpacesLocked()
	})
	prefs := config.DefaultPreferences()
	prefs.WindowWidth = w
	prefs.WindowHeight = h
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, prefs), st)
	st.WithRLock(func(s *state.Store) {
		for rid, r := range s.Rooms {
			if !r.IsSpace {
				a.SetInitialRoom(rid)
				break
			}
		}
	})
	app := nsgotest.Start(t, a.Root, nsgotest.Size(core.Points(w), core.Points(h)))
	return a, st, app
}

// uiWaitLimit bounds waits for background goroutines. Only a failing test
// reaches it, so it leaves room for a loaded machine.
const uiWaitLimit = 10 * time.Second

// messageTestTime is for tests that count timeline rows. Messages that run past
// midnight get a day divider, which a time near the current one does once a day.
var messageTestTime = time.Date(2026, time.December, 14, 12, 0, 0, 0, time.UTC)

func waitUntil(t *testing.T, app *nsgotest.App, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(uiWaitLimit)
	for time.Now().Before(deadline) {
		app.Advance(0)
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func TestInviteSidebarSectionsAndCollapse(t *testing.T) {
	now := time.Now()
	a, _, app := newInviteTestApp(t, 1100, 700, func(s *state.Store) {
		s.Rooms["!joined:example.org"] = &state.Room{ID: "!joined:example.org", Name: "General", SortingTimestamp: now}
		s.Rooms["!sp:example.org"] = &state.Room{ID: "!sp:example.org", Name: "Work Space", IsSpace: true}
		s.Invites["!old:example.org"] = state.Invite{
			RoomID:      "!old:example.org",
			Name:        "Older Club",
			Abbr:        "O",
			Inviter:     "@alice:example.org",
			InviterName: "Alice",
			ReceivedAt:  now.Add(-time.Hour),
		}
		s.Invites["!dm:example.org"] = state.Invite{
			RoomID:      "!dm:example.org",
			Name:        "Carol",
			Abbr:        "C",
			IsDirect:    true,
			Inviter:     "@carol:example.org",
			InviterName: "Carol",
			ReceivedAt:  now,
		}
		s.Invites["!spinv:example.org"] = state.Invite{
			RoomID:      "!spinv:example.org",
			Name:        "Secret Space",
			Abbr:        "S",
			IsSpace:     true,
			Inviter:     "@bob:example.org",
			InviterName: "Bob",
			ReceivedAt:  now,
		}
	})

	// Home shows room invites newest-first, including DM invites, and hides space invites.
	if len(app.Query("text:Invites")) != 1 {
		t.Fatalf("expected Invites section header in Home")
	}
	dmRow := app.Find("label:Invite to Carol").WindowFrame()
	oldRow := app.Find("label:Invite to Older Club").WindowFrame()
	if dmRow.Origin.Y >= oldRow.Origin.Y {
		t.Fatalf("expected newest invite first: dm.Y=%v old.Y=%v", dmRow.Origin.Y, oldRow.Origin.Y)
	}
	if len(app.Query("label:Invite to Secret Space")) != 0 {
		t.Fatalf("space invite should not appear in room list")
	}

	// Collapsing and expanding toggles the invite rows.
	app.Press("text:Invites")
	app.Advance(0)
	if len(app.Query("label:Invite to Carol")) != 0 {
		t.Fatalf("expected invite rows hidden when collapsed")
	}
	app.Press("text:Invites")
	app.Advance(0)
	if len(app.Query("label:Invite to Carol")) != 1 {
		t.Fatalf("expected invite rows visible when expanded")
	}

	// Switching to DMs shows only the DM invite.
	a.selectSpace(state.SpaceIDDMs)
	app.Advance(0)
	if len(app.Query("label:Invite to Carol")) != 1 {
		t.Fatalf("expected DM invite in Direct Messages")
	}
	if len(app.Query("text:Invited you to chat")) != 1 {
		t.Fatalf("expected DM invite subtitle")
	}
	if len(app.Query("label:Invite to Older Club")) != 0 {
		t.Fatalf("group invite should not appear in Direct Messages")
	}

	// Switching to a Matrix space shows no invites section.
	a.selectSpace("!sp:example.org")
	app.Advance(0)
	if len(app.Query("text:Invites")) != 0 {
		t.Fatalf("Matrix space should not show Invites section")
	}
}

func TestInviteSummaryAndDialog(t *testing.T) {
	now := time.Now()
	ids := []id.RoomID{
		"!a:example.org", "!b:example.org", "!c:example.org", "!d:example.org", "!e:example.org",
	}
	names := []string{"Room A", "Room B", "Room C", "Room D", "Room E"}
	a, _, app := newInviteTestApp(t, 1100, 700, func(s *state.Store) {
		s.Rooms["!joined:example.org"] = &state.Room{ID: "!joined:example.org", Name: "General", SortingTimestamp: now}
		for i, rid := range ids {
			s.Invites[rid] = state.Invite{
				RoomID:      rid,
				Name:        names[i],
				Abbr:        string(rune('A' + i)),
				Inviter:     "@bob:example.org",
				InviterName: "Bob",
				ReceivedAt:  now.Add(time.Duration(i-4) * time.Hour),
			}
		}
	})

	if app.Exists("label:Invite to Room E") {
		t.Fatal("more than two invites should collapse into the summary line")
	}
	app.Find("id:invites-summary")
	app.Find("text:5 room invitations")
	app.Find("text:+2")
	for _, abbr := range []string{"A", "B", "C"} {
		app.Find(`text:"` + abbr + `"`)
	}
	for _, abbr := range []string{"D", "E"} {
		if app.Exists(`text:"` + abbr + `"`) {
			t.Fatalf("earliest three avatars should not include %q", abbr)
		}
	}

	accepted := make(chan id.RoomID, 1)
	declined := make(chan id.RoomID, 1)
	a.acceptInviteFn = func(_ context.Context, rid id.RoomID) error {
		accepted <- rid
		return nil
	}
	a.rejectInviteFn = func(_ context.Context, rid id.RoomID) error {
		declined <- rid
		return nil
	}

	app.Press("id:invites-summary")
	app.Advance(0)
	app.Find("text:Room Invitations")
	for _, name := range names {
		app.Find("text:" + name)
	}

	app.Press("label:Accept >> nth=0")
	select {
	case rid := <-accepted:
		if rid != ids[4] {
			t.Fatalf("accepted %q, want newest invite %q", rid, ids[4])
		}
	case <-time.After(uiWaitLimit):
		t.Fatal("dialog Accept did not call the accept hook")
	}
	waitUntil(t, app, "accept action done", func() bool { return !app.Exists("state:busy") })

	app.Press("label:Decline >> nth=0")
	select {
	case rid := <-declined:
		if rid != ids[4] {
			t.Fatalf("declined %q, want newest invite %q", rid, ids[4])
		}
	case <-time.After(uiWaitLimit):
		t.Fatal("dialog Decline did not call the reject hook")
	}
	waitUntil(t, app, "decline action done", func() bool { return !app.Exists("state:busy") })

	app.Press("label:Decline and Ignore >> nth=0")
	app.Advance(0)
	if got, ok := modalPayload[id.RoomID](a, "block-inviter"); !ok || got != ids[4] {
		t.Fatalf("block-inviter = %q, want %q", got, ids[4])
	}
	if app.Exists("text:Room Invitations") {
		t.Fatal("invite list dialog should close before the block confirmation")
	}
	app.Find("id:block-inviter-pill")
}

func TestInvitePageOverlaysRoomWithoutLosingIt(t *testing.T) {
	now := time.Now()
	const (
		roomID = id.RoomID("!joined:example.org")
		invID  = id.RoomID("!invited:example.org")
	)
	a, _, app := newInviteTestApp(t, 1100, 700, func(s *state.Store) {
		s.Rooms[roomID] = &state.Room{ID: roomID, Name: "General", SortingTimestamp: now}
		s.Timelines[roomID] = []*state.Message{{
			EventID: "$stay", RoomID: roomID,
			Sender: "@alice:example.org", SenderName: "Alice",
			Body: "Stay put", Timestamp: now,
		}}
		s.Invites[invID] = state.Invite{
			RoomID:      invID,
			Name:        "Book Club",
			Abbr:        "B",
			Inviter:     "@bob:example.org",
			InviterName: "Bob",
			ReceivedAt:  now,
		}
	})
	app.Find("text:Stay put")

	app.Press("label:Invite to Book Club")
	app.Advance(0)
	if got := a.listSelectedRoom(); got != "" {
		t.Fatalf("room list selected %q while invite page is open, want none", got)
	}

	app.Press("id:room-sidebar-list >> text:General")
	app.Advance(0)
	if got := a.selectedInvite.Get(); got != "" {
		t.Fatalf("selectedInvite = %q after returning to room, want none", got)
	}
	if got := a.selectedRoom.Get(); got != roomID {
		t.Fatalf("selectedRoom = %q, want %q", got, roomID)
	}
	app.Find("text:Stay put")
}

func TestInviteOpenPillMatchesUnreadBadge(t *testing.T) {
	now := time.Now()
	longName := strings.Repeat("Long Book Club Name ", 8)
	longInviter := strings.Repeat("Very Long Inviter Name ", 8)
	_, _, app := newInviteTestApp(t, 1100, 700, func(s *state.Store) {
		s.Rooms["!joined:example.org"] = &state.Room{
			ID:               "!joined:example.org",
			Name:             "General",
			SortingTimestamp: now,
			UnreadMessages:   3,
			Preview:          state.MessagePreview{Kind: state.PreviewText, SenderName: "Alice", Text: "Hello"},
		}
		s.Invites["!invited:example.org"] = state.Invite{
			RoomID:      "!invited:example.org",
			Name:        longName,
			Abbr:        "L",
			Inviter:     "@bob:example.org",
			InviterName: longInviter,
			ReceivedAt:  now,
		}
	})

	pill := app.Find("id:invite-open-pill").WindowFrame()
	badge := app.Find("id:room-unread-badge").WindowFrame()
	if pill.Size != badge.Size {
		t.Fatalf("invite pill size = %+v, unread badge size = %+v", pill.Size, badge.Size)
	}
	pillRight := pill.Origin.X + pill.Size.Width
	badgeRight := badge.Origin.X + badge.Size.Width
	if pillRight != badgeRight {
		t.Fatalf("invite pill right edge = %v, unread badge right edge = %v", pillRight, badgeRight)
	}

	row := app.Find("label:Invite to " + inviteTitle(longName)).WindowFrame()
	rowRight := row.Origin.X + row.Size.Width
	if pill.Origin.X < row.Origin.X || pillRight > rowRight {
		t.Fatalf("invite pill %+v outside invite row %+v", pill, row)
	}
}

func TestInviteTitleBoundedAndWrapped(t *testing.T) {
	now := time.Now()
	longName := "!q8Q3gAfBI_x6SbjLpOMwWbt_jL_9l0zTc6Tnt6LKuAQ"
	_, _, app := newInviteTestApp(t, 1100, 700, func(s *state.Store) {
		s.Rooms["!joined:example.org"] = &state.Room{ID: "!joined:example.org", Name: "General", SortingTimestamp: now}
		s.Invites["!long:example.org"] = state.Invite{
			RoomID:      "!long:example.org",
			Name:        longName,
			Abbr:        "L",
			Inviter:     "@bob:example.org",
			InviterName: "Bob",
			ReceivedAt:  now,
		}
	})
	cropped := inviteTitle(longName)
	if len([]rune(cropped)) != inviteTitleMaxRunes {
		t.Fatalf("cropped title length = %d, want %d", len([]rune(cropped)), inviteTitleMaxRunes)
	}
	if !strings.HasSuffix(cropped, "…") {
		t.Fatalf("cropped title = %q, want ellipsis", cropped)
	}
	if !strings.Contains(inviteTitleWrapped(longName), "\u200b") {
		t.Fatal("long unbroken invite title should contain forced break opportunities")
	}

	app.Find("id:room-sidebar-list >> text:" + cropped)
	if app.Exists("id:room-sidebar-list >> text:" + longName) {
		t.Fatal("sidebar should not render the full untrusted invite title")
	}

	app.Press("id:room-sidebar-list >> label:Invite to " + cropped)
	app.Advance(0)
	title := app.Find("id:invite-title")
	if got := title.Text; got != inviteTitleWrapped(longName) {
		t.Fatalf("invite page title = %q, want %q", got, inviteTitleWrapped(longName))
	}
	if title.Frame.Size.Width > 420.5 {
		t.Fatalf("invite title width = %v, want <= 420", title.Frame.Size.Width)
	}
}

func TestInviteContextMenuActions(t *testing.T) {
	now := time.Now()
	const invID = id.RoomID("!book:example.org")
	a, _, app := newInviteTestApp(t, 1100, 700, func(s *state.Store) {
		s.Rooms["!joined:example.org"] = &state.Room{ID: "!joined:example.org", Name: "General", SortingTimestamp: now}
		s.Invites[invID] = state.Invite{
			RoomID:      invID,
			Name:        "Book Club",
			Abbr:        "B",
			Inviter:     "@bob:example.org",
			InviterName: "Bob",
			ReceivedAt:  now,
		}
	})
	accepted := make(chan id.RoomID, 1)
	declined := make(chan id.RoomID, 1)
	a.acceptInviteFn = func(_ context.Context, rid id.RoomID) error {
		accepted <- rid
		return nil
	}
	a.rejectInviteFn = func(_ context.Context, rid id.RoomID) error {
		declined <- rid
		return nil
	}

	app.RightClick("label:Invite to Book Club")
	app.Advance(0)
	app.Press("label:Accept")
	select {
	case rid := <-accepted:
		if rid != invID {
			t.Fatalf("accepted %q, want %q", rid, invID)
		}
	case <-time.After(uiWaitLimit):
		t.Fatal("Accept did not call the accept hook")
	}

	app.RightClick("label:Invite to Book Club")
	app.Advance(0)
	app.Press("label:Decline")
	select {
	case rid := <-declined:
		if rid != invID {
			t.Fatalf("declined %q, want %q", rid, invID)
		}
	case <-time.After(uiWaitLimit):
		t.Fatal("Decline did not call the reject hook")
	}

	app.RightClick("label:Invite to Book Club")
	app.Advance(0)
	app.Press("label:Decline and Ignore")
	app.Advance(0)
	if got, ok := modalPayload[id.RoomID](a, "block-inviter"); !ok || got != invID {
		t.Fatalf("block-inviter = %q, want %q", got, invID)
	}
	app.Find("id:block-inviter-pill")
}

func TestInvitePreviewAndAcceptFlow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now()
		const invID = id.RoomID("!book:example.org")
		a, st, app := newInviteTestApp(t, 1200, 720, func(s *state.Store) {
			s.Rooms["!joined:example.org"] = &state.Room{ID: "!joined:example.org", Name: "General", SortingTimestamp: now}
			s.Invites[invID] = state.Invite{
				RoomID:         invID,
				Name:           "Book Club",
				Abbr:           "B",
				CanonicalAlias: "#books:example.org",
				Topic:          "Weekly reading notes",
				IsEncrypted:    true,
				Inviter:        "@bob:example.org",
				InviterName:    "Bob",
				Reason:         "Come discuss chapter 3",
				ReceivedAt:     now,
			}
		})

		// Open the invite preview from the sidebar.
		app.Press("label:Invite to Book Club")
		app.Advance(0)

		if got := a.selectedInvite.Get(); got != invID {
			t.Fatalf("selectedInvite = %q, want %q", got, invID)
		}
		requireTexts(t, app, "#books:example.org", "Weekly reading notes", "@bob:example.org", "“Come discuss chapter 3”")

		// First accept fails: inline error is displayed and button returns to Accept.
		a.acceptInviteFn = func(_ context.Context, rid id.RoomID) error {
			if rid != invID {
				t.Errorf("accept rid = %q, want %q", rid, invID)
			}
			return errors.New("M_LIMIT_EXCEEDED: slow down")
		}
		app.Press("text:Accept")
		waitUntil(t, app, "accept error", func() bool {
			return len(app.Query("text:M_LIMIT_EXCEEDED: slow down")) == 1
		})
		app.Find("text:Accept")

		// Second accept stays busy until sync delivers the joined room.
		unblock := make(chan struct{})
		a.acceptInviteFn = func(_ context.Context, rid id.RoomID) error {
			<-unblock
			return nil
		}
		app.Press("text:Accept")
		app.Advance(0)
		app.Find("state:busy")
		close(unblock)
		// Even after JoinRoom returns, stays on invite page until sync replaces the invite.
		synctest.Wait()
		app.Settle()
		app.Find("state:busy")

		// Simulate sync: invite removed, joined room added.
		st.WithLock(func(s *state.Store) {
			delete(s.Invites, invID)
			s.Rooms[invID] = &state.Room{ID: invID, Name: "Book Club", SortingTimestamp: now}
			s.RebuildSpacesLocked()
		})
		a.NotifyStateChanged()
		waitUntil(t, app, "transition to joined room", func() bool {
			return a.selectedInvite.Get() == "" && a.selectedRoom.Get() == invID
		})
		app.Find("text:Message Book Club")
	})
}

func TestInviteDeclineAndIgnoreConfirmationFlow(t *testing.T) {
	now := time.Now()
	const invID = id.RoomID("!spam:example.org")
	a, st, app := newInviteTestApp(t, 1100, 700, func(s *state.Store) {
		s.Rooms["!joined:example.org"] = &state.Room{ID: "!joined:example.org", Name: "General", SortingTimestamp: now}
		s.Invites[invID] = state.Invite{
			RoomID:      invID,
			Name:        "Promo Room",
			Abbr:        "P",
			Inviter:     "@spammer:example.org",
			InviterName: "Spammer",
			ReceivedAt:  now,
		}
	})

	app.Press("label:Invite to Promo Room")
	app.Advance(0)

	// Decline failure shows inline error without leaving the invite page.
	a.rejectInviteFn = func(_ context.Context, _ id.RoomID) error {
		return errors.New("network error")
	}
	app.Press("text:Decline >> nth=0")
	waitUntil(t, app, "decline error", func() bool {
		return len(app.Query("text:network error")) == 1
	})

	// Clicking Decline and Ignore opens the confirmation dialog first.
	blockCalls := 0
	a.rejectInviteAndBlockFn = func(_ context.Context, rid id.RoomID) error {
		blockCalls++
		if blockCalls == 1 {
			return errors.New("ignore failed")
		}
		st.WithLock(func(s *state.Store) {
			delete(s.Invites, rid)
			s.RebuildSpacesLocked()
		})
		a.NotifyStateChanged()
		return nil
	}

	app.Press("text:Decline and Ignore")
	app.Advance(0)
	app.Find("id:block-inviter-pill")

	// Cancel closes the confirmation dialog without blocking.
	app.Press("text:Cancel")
	app.Advance(0)
	if len(app.Query("text:Decline and Ignore?")) != 0 {
		t.Fatalf("expected confirmation dialog closed after Cancel")
	}
	if blockCalls != 0 {
		t.Fatalf("block called %d times after Cancel, want 0", blockCalls)
	}

	// Reopen and confirm: first call fails and displays error in dialog.
	app.Press("text:Decline and Ignore")
	app.Advance(0)
	app.Press("text:Decline and Ignore >> nth=1")
	waitUntil(t, app, "block error in dialog", func() bool {
		return len(app.Query("text:ignore failed")) == 1
	})
	if a.selectedInvite.Get() != invID {
		t.Fatalf("invite should stay open on block failure")
	}

	// Retry confirm: succeeds, closes dialog and invite preview, returns to General.
	app.Press("text:Decline and Ignore >> nth=1")
	waitUntil(t, app, "invite closed after block", func() bool {
		return !a.hasModal("block-inviter") && a.selectedInvite.Get() == ""
	})
	if got := a.selectedRoom.Get(); got != "!joined:example.org" {
		t.Fatalf("selectedRoom = %q, want !joined:example.org", got)
	}
	if blockCalls != 2 {
		t.Fatalf("blockCalls = %d, want 2", blockCalls)
	}
}

func TestInviteWithoutInviterHidesBlockButton(t *testing.T) {
	now := time.Now()
	const invID = id.RoomID("!anon:example.org")
	a, _, app := newInviteTestApp(t, 1100, 700, func(s *state.Store) {
		s.Invites[invID] = state.Invite{
			RoomID:     invID,
			Name:       "Mystery Room",
			Abbr:       "M",
			ReceivedAt: now,
		}
	})

	app.Press("label:Invite to Mystery Room")
	app.Advance(0)
	if got := a.selectedInvite.Get(); got != invID {
		t.Fatalf("selectedInvite = %q, want %q", got, invID)
	}
	if len(app.Query("text:Decline and Ignore")) != 0 {
		t.Fatalf("Decline and Ignore should be hidden when inviter is unknown")
	}
}

func TestInviteReopensDuringPaneExit(t *testing.T) {
	const rid = id.RoomID("!invite:example.org")
	st := loggedInStoreForI18nTest()
	st.WithLock(func(s *state.Store) {
		s.Rooms["!room:example.org"] = &state.Room{ID: "!room:example.org", Name: "General"}
		s.Invites[rid] = state.Invite{RoomID: rid, Name: "Book Club", Abbr: "B"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(390, 844), nsgotest.ManualFrames())
	app.Advance(time.Second)
	a.selectInvite(rid)
	app.Advance(time.Second)
	const title = "id:invite-title"
	page := app.Find(title).ID
	app.Press("label:Back to rooms")
	app.Advance(navSlideDuration / 2)
	if a.invitePreviewOpen() || a.canHandleBack(a.rootCx) || app.Find(title).ID != page {
		t.Fatal("the closing invite should stay visible and release Back")
	}
	a.selectInvite(rid)
	app.Advance(0)
	if views := app.QueryMounted(title); len(views) != 1 || views[0].ID != page {
		t.Fatal("reopening during exit should reuse the same invite page")
	}
	app.Advance(time.Second)
	app.Back()
	app.Advance(time.Second)
	if len(app.QueryMounted(title)) != 0 {
		t.Fatal("invite stayed mounted after the pane finished closing")
	}

	a.selectInvite(rid)
	app.Advance(time.Second)
	app.Back()
	app.Advance(navSlideDuration / 2)
	a.selectRoom("!room:example.org")
	app.Advance(0)
	if len(app.QueryMounted(title)) != 0 {
		t.Fatal("outgoing invite covered the newly opened room")
	}
}

func TestInviteCompactNavigation(t *testing.T) {
	now := time.Now()
	const invID = id.RoomID("!mobile:example.org")
	a, _, app := newInviteTestApp(t, 480, 700, func(s *state.Store) {
		s.Invites[invID] = state.Invite{
			RoomID:      invID,
			Name:        "Mobile Invite",
			Abbr:        "M",
			Inviter:     "@bob:example.org",
			InviterName: "Bob",
			ReceivedAt:  now,
		}
	})

	app.Press("label:Invite to Mobile Invite")
	app.Advance(0)
	if got := a.activePane.Get(); got != paneChat {
		t.Fatalf("activePane = %q, want chat", got)
	}
	app.Press("label:Back to rooms")
	app.Advance(0)
	if got := a.activePane.Get(); got != paneRooms {
		t.Fatalf("activePane = %q, want rooms", got)
	}
	app.Settle()
	if a.invitePreviewOpen() || a.canHandleBack(a.rootCx) {
		t.Fatal("the dismissed invite still takes back on the room list")
	}
}
