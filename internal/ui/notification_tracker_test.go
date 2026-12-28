// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix"
)

func TestNotificationImagesFinishingOutOfOrderShowNewest(t *testing.T) {
	tr := newNotificationTracker()
	first := tr.awaitImages("room:!a:example.org")
	second := tr.awaitImages("room:!a:example.org")
	if tr.finishImages("room:!a:example.org", first) {
		t.Error("the replaced notification shows")
	}
	if !tr.finishImages("room:!a:example.org", second) {
		t.Error("the late images of the replaced notification dropped the newest one")
	}
}

func TestNotificationImagesAfterDismissalStayDropped(t *testing.T) {
	tr := newNotificationTracker()
	dismissed := tr.awaitImages("room:!a:example.org")
	other := tr.awaitImages("room:!b:example.org")
	tr.dropPending("room:!a:example.org")
	if tr.finishImages("room:!a:example.org", dismissed) {
		t.Error("the dismissed notification shows")
	}
	if !tr.finishImages("room:!b:example.org", other) {
		t.Error("dismissing one notification dropped another")
	}
	// A new wait must not take the tag of the dismissed one.
	next := tr.awaitImages("room:!a:example.org")
	if tr.finishImages("room:!a:example.org", dismissed) || !tr.finishImages("room:!a:example.org", next) {
		t.Error("the images of the dismissed notification count for the next one")
	}
}

func TestNotificationsOfOneRoomStayPerAccount(t *testing.T) {
	const room = id.RoomID("!shared:example.org")
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.NotificationPermission = core.NotificationsGranted
	shown := func() []string {
		app.Settle()
		var ids []string
		for _, n := range app.Notifications {
			ids = append(ids, n.ID)
		}
		slices.Sort(ids)
		return ids
	}
	for _, account := range []string{"alice", "bob"} {
		a.OnAccountNotification(matrix.Notification{AccountID: account, RoomID: room, Messages: notificationTextMessages("", "hi")})
		a.OnAccountNotification(matrix.Notification{AccountID: account, RoomID: room, ThreadRoot: "$root", Messages: notificationTextMessages("", "hi")})
	}
	bob := []string{roomNotificationIDFor("bob", room), threadNotificationIDFor("bob", room, "$root")}
	if got := shown(); len(got) != 4 {
		t.Fatalf("shown = %q, want a room and a thread notification per account", got)
	}
	a.OnAccountNotificationsDismissed("alice", room)
	if got := shown(); !slices.Equal(got, bob) {
		t.Fatalf("shown after alice's dismissal = %q, want %q", got, bob)
	}
	a.OnAccountNotificationsDismissed("bob", room)
	if got := shown(); len(got) != 0 {
		t.Fatalf("shown after both dismissals = %q", got)
	}
}

func TestClosingThreadKeepsOtherNotifications(t *testing.T) {
	const room = id.RoomID("!a:example.org")
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.NotificationPermission = core.NotificationsGranted
	for _, root := range []id.EventID{"$one", "$two"} {
		a.OnNotification(matrix.Notification{RoomID: room, ThreadRoot: root, Messages: notificationTextMessages("", "hi")})
	}
	app.Settle()
	app.Post(func() { a.closeThreadNotification(room, "$one") })
	app.Settle()
	if len(app.Notifications) != 1 || app.Notifications[0].ID != threadNotificationID(room, "$two") {
		t.Fatalf("shown after closing one thread = %+v, want the other thread's", app.Notifications)
	}
	// The other thread is still tracked, so dismissing the room closes it.
	a.OnNotificationsDismissed(room)
	app.Settle()
	if len(app.Notifications) != 0 {
		t.Fatalf("shown after dismissing the room = %+v", app.Notifications)
	}
}
