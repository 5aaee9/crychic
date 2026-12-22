// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"crychic/internal/matrix/media"
	"crychic/internal/matrix/roomstate"

	"go.mau.fi/util/ptr"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
	"maunium.net/go/mautrix/pushrules"

	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"

	"crychic/internal/config"
	"crychic/internal/state"
)

type recordedNotifications struct {
	shown     chan Notification
	dismissed chan id.RoomID
}

func newRecordedNotifications() *recordedNotifications {
	return &recordedNotifications{shown: make(chan Notification, 8), dismissed: make(chan id.RoomID, 8)}
}

func (r *recordedNotifications) OnNotification(n Notification)          { r.shown <- n }
func (r *recordedNotifications) OnNotificationsDismissed(rid id.RoomID) { r.dismissed <- rid }

func (r *recordedNotifications) next(t *testing.T) Notification {
	t.Helper()
	select {
	case n := <-r.shown:
		return n
	case <-time.After(10 * time.Second):
		t.Fatal("no notification shown")
		return Notification{}
	}
}

func (r *recordedNotifications) none(t *testing.T, within time.Duration) {
	t.Helper()
	select {
	case n := <-r.shown:
		t.Fatalf("unexpected notification %+v", n)
	case <-time.After(within):
	}
}

func testQueue(wait time.Duration) (*notificationQueue, *recordedNotifications) {
	rec := newRecordedNotifications()
	q := newNotificationQueue()
	q.wait = wait
	q.handler = rec
	return q, rec
}

const testRoom = id.RoomID("!a:example.org")

func TestNotificationQueueShowsHeldNotificationOnDecryption(t *testing.T) {
	t.Parallel()
	q, rec := testQueue(time.Hour)
	q.hold(7, Notification{RoomID: testRoom, Encrypted: true, Sound: true})
	q.release(testRoom, 7, func(n *Notification) bool {
		n.Encrypted, n.Text = false, "hello"
		return true
	})
	if n := rec.next(t); n.Text != "hello" || n.Encrypted || !n.Sound {
		t.Fatalf("shown %+v, want decrypted text with sound kept", n)
	}
}

func TestNotificationQueueShowsHeldNotificationAfterWait(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		q, rec := testQueue(10 * time.Millisecond)
		q.hold(7, Notification{RoomID: testRoom, Encrypted: true})
		if n := rec.next(t); !n.Encrypted {
			t.Fatalf("shown %+v, want the encrypted placeholder", n)
		}
		q.release(testRoom, 7, func(*Notification) bool { return true })
		rec.none(t, 20*time.Millisecond)
	})
}

func TestNotificationQueueDropsHeldNotificationForNewerOne(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		q, rec := testQueue(10 * time.Millisecond)
		q.hold(7, Notification{RoomID: testRoom, Encrypted: true})
		q.show(Notification{RoomID: testRoom, Text: "newer"})
		if n := rec.next(t); n.Text != "newer" {
			t.Fatalf("shown %+v, want the newer notification", n)
		}
		q.release(testRoom, 7, func(*Notification) bool { return true })
		rec.none(t, 30*time.Millisecond)
	})
}

func TestNotificationQueueDismissDropsHeldNotification(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		q, rec := testQueue(10 * time.Millisecond)
		q.hold(7, Notification{RoomID: testRoom, Encrypted: true})
		q.dismiss(testRoom)
		if rid := <-rec.dismissed; rid != testRoom {
			t.Fatalf("dismissed %s, want %s", rid, testRoom)
		}
		rec.none(t, 30*time.Millisecond)
	})
}

func TestNotificationQueueDropsHeldNotificationWithoutPreview(t *testing.T) {
	t.Parallel()
	q, rec := testQueue(time.Hour)
	q.hold(7, Notification{RoomID: testRoom, Encrypted: true})
	q.release(testRoom, 7, func(*Notification) bool { return false })
	rec.none(t, 20*time.Millisecond)
}

func TestSyncDispatchesInviteNotifications(t *testing.T) {
	t.Parallel()
	q, rec := testQueue(time.Hour)
	svc := &Service{
		store:         state.NewStore(),
		notifications: q,
		roomLRU:       newRoomLRU(4),
		eventCache:    newEventLRU(4),
	}
	svc.initFeatures()
	svc.store.WithLock(func(st *state.Store) { st.Account.UserID = inviteSelf })

	dmInvite := invitedRoom(t, "!dm:example.org", `[
		{"type":"m.room.member","state_key":"@bob:example.org","sender":"@bob:example.org","content":{"membership":"join","displayname":"Bob"}},
		{"type":"m.room.member","state_key":"@me:example.org","sender":"@bob:example.org","content":{"membership":"invite","is_direct":true}}
	]`)
	groupInvite := invitedRoom(t, "!grp:example.org", `[
		{"type":"m.room.name","state_key":"","sender":"@alice:example.org","content":{"name":"Book Club"}},
		{"type":"m.room.member","state_key":"@alice:example.org","sender":"@alice:example.org","content":{"membership":"join","displayname":"Alice"}},
		{"type":"m.room.member","state_key":"@me:example.org","sender":"@alice:example.org","content":{"membership":"invite"}}
	]`)

	// Initial/clear/catchup syncs do not notify for existing invites.
	svc.handleEvent(&jsoncmd.SyncComplete{
		ClearState:   true,
		InvitedRooms: []*database.InvitedRoom{dmInvite},
	})
	rec.none(t, 20*time.Millisecond)

	svc.handleEvent(&jsoncmd.SyncComplete{
		Since:        ptr.Ptr(""),
		InvitedRooms: []*database.InvitedRoom{groupInvite},
	})
	rec.none(t, 20*time.Millisecond)

	catchupInvite := invitedRoom(t, "!catchup:example.org", `[
		{"type":"m.room.member","state_key":"@me:example.org","sender":"@bob:example.org","content":{"membership":"invite"}}
	]`)
	svc.handleEvent(&jsoncmd.SyncComplete{
		Since:        ptr.Ptr("s0"),
		Catchup:      true,
		InvitedRooms: []*database.InvitedRoom{catchupInvite},
	})
	rec.none(t, 20*time.Millisecond)

	// Re-sending an already known invite in an incremental sync does not re-notify.
	svc.handleEvent(&jsoncmd.SyncComplete{
		Since:        ptr.Ptr("s1"),
		InvitedRooms: []*database.InvitedRoom{groupInvite},
	})
	rec.none(t, 20*time.Millisecond)

	// A brand-new invite in an incremental sync dispatches a notification.
	newInvite := invitedRoom(t, "!new:example.org", `[
		{"type":"m.room.name","state_key":"","sender":"@carol:example.org","content":{"name":"Jazz"}},
		{"type":"m.room.member","state_key":"@carol:example.org","sender":"@carol:example.org","content":{"membership":"join","displayname":"Carol","avatar_url":"mxc://example.org/carol"}},
		{"type":"m.room.member","state_key":"@me:example.org","sender":"@carol:example.org","content":{"membership":"invite"}}
	]`)
	svc.handleEvent(&jsoncmd.SyncComplete{
		Since:        ptr.Ptr("s2"),
		InvitedRooms: []*database.InvitedRoom{newInvite},
	})
	got := rec.next(t)
	if !got.IsInvite || got.RoomID != "!new:example.org" || got.RoomName != "Jazz" || got.Sender != "Carol" || got.AvatarMXC != "mxc://example.org/carol" || !got.Sound {
		t.Fatalf("unexpected invite notification: %+v", got)
	}

	// Joining or leaving dismisses the invite notification.
	svc.handleEvent(&jsoncmd.SyncComplete{
		Since:     ptr.Ptr("s3"),
		Rooms:     map[id.RoomID]*jsoncmd.SyncRoom{"!new:example.org": {}},
		LeftRooms: []id.RoomID{"!dm:example.org"},
	})
	dismissed := map[id.RoomID]bool{}
	for range 2 {
		select {
		case rid := <-rec.dismissed:
			dismissed[rid] = true
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for invite dismissals, got %v", dismissed)
		}
	}
	if !dismissed["!new:example.org"] || !dismissed["!dm:example.org"] {
		t.Fatalf("dismissed = %v, want !new and !dm", dismissed)
	}
}

func TestInviteNotifyActionPushRules(t *testing.T) {
	t.Parallel()
	if notify, sound := inviteNotifyAction(nil); !notify || !sound {
		t.Fatalf("nil ruleset = (%v, %v), want (true, true)", notify, sound)
	}
	masterOff := &pushrules.PushRuleset{
		Override: pushrules.PushRuleArray{{RuleID: ".m.rule.master", Enabled: true}},
	}
	if notify, _ := inviteNotifyAction(masterOff); notify {
		t.Fatal("master rule should suppress invite notifications")
	}
	disabled := &pushrules.PushRuleset{
		Underride: pushrules.PushRuleArray{{RuleID: ".m.rule.invite_for_me", Enabled: false}},
	}
	if notify, _ := inviteNotifyAction(disabled); notify {
		t.Fatal("disabled invite rule should suppress invite notifications")
	}
	silent := &pushrules.PushRuleset{
		Underride: pushrules.PushRuleArray{{
			RuleID:  ".m.rule.invite_for_me",
			Enabled: true,
			Actions: pushrules.PushActionArray{{Action: pushrules.ActionNotify}},
		}},
	}
	if notify, sound := inviteNotifyAction(silent); !notify || sound {
		t.Fatalf("silent rule = (%v, %v), want (true, false)", notify, sound)
	}
}

func TestRejectInviteDismissesNotification(t *testing.T) {
	t.Parallel()
	hs := &fakeHomeserver{}
	svc := newInviteService(t, hs)
	rec := newRecordedNotifications()
	svc.SetNotificationHandler(rec)

	if err := svc.RejectInvite(context.Background(), "!r:example.org"); err != nil {
		t.Fatalf("reject: %v", err)
	}
	select {
	case rid := <-rec.dismissed:
		if rid != "!r:example.org" {
			t.Fatalf("dismissed = %q, want !r:example.org", rid)
		}
	case <-time.After(time.Second):
		t.Fatal("expected RejectInvite to dismiss notification")
	}
}

func TestDispatchNotificationsRespectsPrefsStoreOverrides(t *testing.T) {
	t.Parallel()
	q, rec := testQueue(time.Hour)
	prefs := config.DefaultAccountPreferences()
	prefs.Notifications.Rooms = map[string]config.RoomNotifyOverride{
		"!muted:example.org":    config.RoomNotifyOff,
		"!mentions:example.org": config.RoomNotifyMentions,
	}
	ps := config.NewAccountPrefsStore(nil, "", prefs)
	svc := &Service{
		prefs:         ps,
		store:         state.NewStore(),
		notifications: q,
		roomLRU:       newRoomLRU(4),
		eventCache:    newEventLRU(4),
		roomState: testRoomState(map[id.RoomID]map[id.UserID]roomstate.Member{
			"!mentions:example.org": {"@alice:example.org": {AvatarMXC: "mxc://example.org/alice"}},
		}),
	}
	msgEvt := &database.Event{
		ID:      "$e1",
		Type:    "m.room.message",
		Sender:  "@alice:example.org",
		Content: []byte(`{"msgtype":"m.text","body":"hi"}`),
	}
	svc.dispatchNotifications(&jsoncmd.SyncComplete{
		Rooms: map[id.RoomID]*jsoncmd.SyncRoom{
			"!muted:example.org": {
				Notifications: []*jsoncmd.SyncNotification{{Event: msgEvt, Highlight: true}},
			},
			"!mentions:example.org": {
				Notifications: []*jsoncmd.SyncNotification{{Event: msgEvt, Highlight: false}},
			},
		},
	}, nil, nil)
	rec.none(t, 20*time.Millisecond)

	mention := *msgEvt
	mention.RoomID = "!mentions:example.org"
	svc.dispatchNotifications(&jsoncmd.SyncComplete{
		Rooms: map[id.RoomID]*jsoncmd.SyncRoom{
			"!mentions:example.org": {
				Notifications: []*jsoncmd.SyncNotification{{Event: &mention, Highlight: true, Sound: true}},
			},
		},
	}, nil, nil)
	got := rec.next(t)
	if got.RoomID != "!mentions:example.org" || !got.Sound || got.AvatarMXC != "mxc://example.org/alice" {
		t.Fatalf("got notification %+v, want !mentions:example.org with sound and Alice's avatar", got)
	}
}

func TestNotificationPictureFollowsEncryptionAndMediaPreviews(t *testing.T) {
	t.Parallel()
	const plain, secret = id.RoomID("!plain:example.org"), id.RoomID("!secret:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Rooms[plain] = &state.Room{ID: plain}
		s.Rooms[secret] = &state.Room{ID: secret, IsEncrypted: true}
	})
	svc := &Service{roomState: testRoomState(nil), store: st, roomLRU: newRoomLRU(4), eventCache: newEventLRU(4)}
	photo := func(roomID id.RoomID) *database.Event {
		return &database.Event{
			ID: "$p", RoomID: roomID, Type: "m.room.message", Sender: "@alice:example.org",
			Content: []byte(`{"msgtype":"m.image","body":"cat.png","url":"mxc://example.org/cat"}`),
		}
	}

	if got := svc.buildNotification(plain, photo(plain)).Picture; got.MXC != "mxc://example.org/cat" || got.Size != media.InlineImageMaxEdge {
		t.Fatalf("plain room picture = %+v, want the image at the timeline's size", got)
	}
	if got := svc.buildNotification(secret, photo(secret)).Picture; got.MXC != "" {
		t.Fatalf("encrypted room picture = %+v, want none", got)
	}
	st.WithLock(func(s *state.Store) { s.Account.MediaPreview.MediaPreviews = state.MediaPreviewOff })
	if got := svc.buildNotification(plain, photo(plain)).Picture; got.MXC != "" {
		t.Fatalf("picture with media previews off = %+v, want none", got)
	}
	st.WithLock(func(s *state.Store) { s.Account.MediaPreview.MediaPreviews = state.MediaPreviewUnset })

	video := &state.Message{MsgType: string(event.MsgVideo), MediaMXC: "mxc://example.org/clip"}
	if got := svc.notificationPicture(plain, video); got.MXC != "" {
		t.Fatalf("video without thumbnail = %+v, want none", got)
	}
	gallery := &state.Message{MsgType: "m.gallery", Gallery: []state.MediaItem{
		{Type: event.MsgImage, MXC: "mxc://example.org/first"},
		{Type: event.MsgImage, MXC: "mxc://example.org/second"},
	}}
	if got := svc.notificationPicture(plain, gallery); got.MXC != "mxc://example.org/first" {
		t.Fatalf("gallery picture = %+v, want its first image", got)
	}
}

func TestDispatchNotificationsNotifiesFollowedThreadsOnly(t *testing.T) {
	t.Parallel()
	q, rec := testQueue(time.Hour)
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.SetThreadUnreadLocked(testRoom,
			map[id.EventID]state.UnreadCounts{"$mine": {Messages: 1}, "$other": {Messages: 1}},
			map[id.EventID]bool{"$mine": true})
	})
	svc := &Service{
		roomState:     testRoomState(nil),
		prefs:         config.NewAccountPrefsStore(nil, "", config.DefaultAccountPreferences()),
		store:         st,
		notifications: q,
		roomLRU:       newRoomLRU(4),
		eventCache:    newEventLRU(4),
	}
	reply := func(evtID, root id.EventID) *database.Event {
		return &database.Event{
			ID: evtID, Type: "m.room.message", Sender: "@alice:example.org",
			RelationType: event.RelThread, RelatesTo: root,
			Content: []byte(`{"msgtype":"m.text","body":"hi"}`),
		}
	}
	dispatch := func(sns ...*jsoncmd.SyncNotification) {
		svc.dispatchNotifications(&jsoncmd.SyncComplete{
			Rooms: map[id.RoomID]*jsoncmd.SyncRoom{testRoom: {Notifications: sns}},
		}, nil, nil)
	}

	dispatch(&jsoncmd.SyncNotification{Event: reply("$r1", "$other")})
	rec.none(t, 20*time.Millisecond)

	dispatch(&jsoncmd.SyncNotification{Event: reply("$r2", "$mine")})
	if got := rec.next(t); got.ThreadRoot != "$mine" {
		t.Fatalf("got %+v, want a notification for thread $mine", got)
	}

	dispatch(&jsoncmd.SyncNotification{Event: reply("$r3", "$other"), Highlight: true})
	if got := rec.next(t); got.ThreadRoot != "$other" {
		t.Fatalf("got %+v, want a mention in thread $other", got)
	}
}
