// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"sync"
	"time"

	"crychic/internal/matrix/media"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
	"maunium.net/go/mautrix/pushrules"

	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"

	"crychic/internal/state"
)

// notificationDecryptWait is how long a notification for a message that is
// still encrypted waits for its keys before it shows without its text.
const notificationDecryptWait = 5 * time.Second

// Notification is the newest message in a room or thread that the account's push rules
// ask this device to announce. Text is empty when the message has nothing to
// preview; Encrypted tells that it could not be decrypted in time.
type Notification struct {
	AccountID          string
	AccountUserID      id.UserID
	AccountDisplayName string
	RoomID             id.RoomID
	// ThreadRoot is the thread the message is in, "" for the main timeline.
	ThreadRoot id.EventID
	RoomName   string
	IsDM       bool
	IsSpace    bool
	IsInvite   bool
	// IsCall announces an invite to the room's call.
	IsCall bool
	Sender string
	// AvatarMXC is the sender's avatar, or the inviter's for an invite.
	AvatarMXC id.ContentURIString
	// Picture is the picture the message shares, zero when it has none to show.
	Picture   media.Ref
	Text      string
	Preview   state.MessagePreview
	Encrypted bool
	Sound     bool
}

// NotificationHandler receives one-way notification events from sync on
// background goroutines.
type NotificationHandler interface {
	OnNotification(Notification)
	OnNotificationsDismissed(roomID id.RoomID)
}

// SetNotificationHandler sets where notifications go. Call it before Start.
func (s *Service) SetNotificationHandler(h NotificationHandler) {
	s.notifications.mu.Lock()
	s.notifications.handler = h
	s.notifications.mu.Unlock()
}

func (q *notificationQueue) recipient() NotificationHandler {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.handler
}

// dispatchNotifications announces the newest notification this device
// accepts in each room and thread of evt, playing a sound if any accepted one
// in it asks for it, and dismisses those of rooms that were read. Threads
// notify only when the user follows them.
func (s *Service) dispatchNotifications(evt *jsoncmd.SyncComplete, addedInvites []state.Invite, removedInvites []id.RoomID) {
	handler := s.notifications.recipient()
	if handler == nil {
		return
	}
	for _, roomID := range removedInvites {
		s.notifications.dismiss(roomID)
	}
	if len(addedInvites) > 0 && !evt.ClearState && !evt.Catchup && evt.Since != nil && *evt.Since != "" {
		var rs *pushrules.PushRuleset
		if s.client != nil {
			rs = s.client.PushRules.Load()
		}
		if notify, sound := inviteNotifyAction(rs); notify {
			for _, inv := range addedInvites {
				s.notifications.show(Notification{
					RoomID:    inv.RoomID,
					RoomName:  inv.Name,
					IsDM:      inv.IsDirect,
					IsSpace:   inv.IsSpace,
					IsInvite:  true,
					Sender:    inv.InviterName,
					AvatarMXC: inv.InviterAvatarMXC,
					Sound:     sound,
				})
			}
		}
	}
	for roomID, sr := range evt.Rooms {
		if sr == nil {
			continue
		}
		if sr.DismissNotifications {
			s.notifications.dismiss(roomID)
			continue
		}
		type pick struct {
			newest *jsoncmd.SyncNotification
			sound  bool
		}
		var order []id.EventID
		picks := make(map[id.EventID]*pick)
		for _, sn := range sr.Notifications {
			if sn == nil || sn.Event == nil || s.ignored.has(sn.Event.Sender) || !s.prefs.AcceptsNotification(string(roomID), sn.Highlight) {
				continue
			}
			// Sticky events carry call state, announced by publishIncomingCall.
			if sn.Event.StickyDuration.Duration > 0 {
				continue
			}
			root := threadRootOf(sn.Event)
			if root != "" && !sn.Highlight && !s.followsThread(roomID, root) {
				continue
			}
			p := picks[root]
			if p == nil {
				p = &pick{}
				picks[root] = p
				order = append(order, root)
			}
			p.newest = sn
			p.sound = p.sound || sn.Sound
		}
		for _, root := range order {
			p := picks[root]
			if p == nil || p.newest == nil {
				continue
			}
			n := s.buildNotification(roomID, p.newest.Event)
			n.ThreadRoot = root
			n.Sound = p.sound
			if n.Encrypted {
				s.notifications.hold(p.newest.RowID, n)
			} else {
				s.notifications.show(n)
			}
		}
	}
}

// followsThread reports whether the user follows roomID's thread at root.
// Sync refreshes the followed threads before notifications go out.
func (s *Service) followsThread(roomID id.RoomID, root id.EventID) bool {
	var followed bool
	s.store.WithRLock(func(st *state.Store) {
		followed = st.FollowedThreads[roomID][root]
	})
	return followed
}

// releaseDecryptedNotifications shows held notifications whose messages were
// decrypted. One that turns out to have nothing to preview, such as an edit,
// is dropped.
func (s *Service) releaseDecryptedNotifications(roomID id.RoomID, evts []*database.Event) {
	for _, ev := range evts {
		if ev == nil {
			continue
		}
		s.notifications.release(roomID, ev.RowID, func(n *Notification) bool {
			if s.ignored.has(ev.Sender) {
				return false
			}
			built := s.buildNotification(roomID, ev)
			if built.Encrypted || (!built.Preview.HasContent() && built.Text == "") {
				return false
			}
			built.Sound = n.Sound
			built.ThreadRoot = n.ThreadRoot
			*n = built
			return true
		})
	}
}

// inviteNotifyAction checks the account's push rules for .m.rule.master and
// .m.rule.invite_for_me. When push rules are absent it follows Matrix's default
// invite rule (notify with sound).
func inviteNotifyAction(rs *pushrules.PushRuleset) (notify, sound bool) {
	if rs == nil {
		return true, true
	}
	for _, rule := range rs.Override {
		if rule != nil && rule.RuleID == ".m.rule.master" && rule.Enabled {
			return false, false
		}
	}
	for _, rule := range rs.Underride {
		if rule != nil && rule.RuleID == ".m.rule.invite_for_me" {
			if !rule.Enabled {
				return false, false
			}
			should := rule.Actions.Should()
			return should.Notify, should.PlaySound
		}
	}
	return true, true
}

// ensureRoomForNotification loads minimal room and sender state from local
// SQLite when unattended mode skipped full initial DB hydration.
func (s *Service) ensureRoomForNotification(roomID id.RoomID, sender id.UserID) {
	if !s.unattended || s.client == nil || s.client.DB == nil {
		return
	}
	var haveRoom, encrypted bool
	s.store.WithRLock(func(st *state.Store) {
		if r := st.Rooms[roomID]; r != nil {
			haveRoom = true
			encrypted = r.IsEncrypted
		}
	})
	ctx := context.Background()
	if !haveRoom {
		if dbRoom, err := s.client.DB.Room.Get(ctx, roomID); err == nil && dbRoom != nil {
			converted := s.convertRoom(dbRoom, nil)
			encrypted = converted.IsEncrypted
			s.store.WithLock(func(st *state.Store) {
				if st.Rooms[roomID] == nil {
					st.Rooms[roomID] = converted
				}
			})
		}
	}
	if sender != "" && s.roomState.MemberName(roomID, sender) == string(sender) {
		if memEvt, err := s.client.DB.CurrentState.Get(ctx, roomID, event.StateMember, string(sender)); err == nil && memEvt != nil {
			s.roomState.Apply(roomID, []*database.Event{memEvt}, encrypted)
		}
	}
}

func (s *Service) buildNotification(roomID id.RoomID, ev *database.Event) Notification {
	s.ensureRoomForNotification(roomID, ev.Sender)
	n := Notification{RoomID: roomID}
	var self id.UserID
	var encrypted bool
	s.store.WithRLock(func(st *state.Store) {
		if r := st.Rooms[roomID]; r != nil {
			n.RoomName = r.Name
			n.IsDM = r.DMUserID != ""
			encrypted = r.IsEncrypted
		}
		self = st.Account.UserID
	})
	msg := s.convertEvent(ev)
	if msg == nil || msg.IsIgnored {
		return n
	}
	n.AvatarMXC = msg.SenderAvatarMXC
	if (ev.Type == event.EventEncrypted.Type && ev.DecryptedType == "") || msg.DecryptionError != "" {
		n.Encrypted = true
		if !n.IsDM {
			n.Sender = msg.SenderName
		}
		return n
	}
	n.Preview = BuildMessagePreview(msg, self, n.IsDM)
	if !encrypted {
		n.Picture = s.notificationPicture(roomID, msg)
	}
	return n
}

// notificationPicture names the picture msg shares: an image's, a sticker's,
// a video's thumbnail or a gallery's first, unless media previews keep it
// hidden. Callers skip encrypted rooms, as the platforms stage a
// notification's picture in files outside the app's cache.
func (s *Service) notificationPicture(roomID id.RoomID, msg *state.Message) media.Ref {
	if len(msg.Gallery) > 0 {
		first := *msg
		first.SetMedia(msg.Gallery[0])
		first.MsgType = string(msg.Gallery[0].Type)
		msg = &first
	}
	if msg.IsRedacted || msg.MediaMXC == "" ||
		msg.MsgType != string(event.MsgImage) && !msg.IsSticker && !msg.IsVideo() ||
		!s.ShouldShowMedia(roomID, msg.EventID) {
		return media.Ref{}
	}
	return media.MessageMediaRef(msg, media.InlineImageMaxEdge)
}

type pendingNotification struct {
	rowID database.EventRowID
	n     Notification
	timer *time.Timer
	// settled closes once the notification was shown or dropped.
	settled chan struct{}
}

// notificationTarget is where a notification leads: a room's main timeline,
// or one of its threads.
type notificationTarget struct {
	room   id.RoomID
	thread id.EventID
}

func (n Notification) target() notificationTarget {
	return notificationTarget{n.RoomID, n.ThreadRoot}
}

// notificationQueue holds back notifications for messages that are still
// encrypted. It keeps at most one per room or thread, and any newer
// notification there or a dismissal of the room drops it, so a late
// decryption never brings back an older message.
type notificationQueue struct {
	handler NotificationHandler
	wait    time.Duration

	mu      sync.Mutex
	pending map[notificationTarget]*pendingNotification
}

func newNotificationQueue() *notificationQueue {
	return &notificationQueue{wait: notificationDecryptWait, pending: make(map[notificationTarget]*pendingNotification)}
}

func (q *notificationQueue) show(n Notification) {
	q.mu.Lock()
	q.dropLocked(n.target())
	q.mu.Unlock()
	if h := q.recipient(); h != nil {
		h.OnNotification(n)
	}
}

func (q *notificationQueue) hold(rowID database.EventRowID, n Notification) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.dropLocked(n.target())
	p := &pendingNotification{rowID: rowID, n: n, settled: make(chan struct{})}
	p.timer = time.AfterFunc(q.wait, func() { q.release(n.RoomID, rowID, nil) })
	q.pending[n.target()] = p
}

// release shows the notification held for rowID in roomID, if it is still
// held, after update edits it; update returning false drops it instead.
func (q *notificationQueue) release(roomID id.RoomID, rowID database.EventRowID, update func(*Notification) bool) {
	q.mu.Lock()
	var p *pendingNotification
	for t, held := range q.pending {
		if t.room == roomID && held.rowID == rowID {
			p = held
			delete(q.pending, t)
			break
		}
	}
	q.mu.Unlock()
	if p == nil {
		return
	}
	defer close(p.settled)
	p.timer.Stop()
	n := p.n
	if update != nil && !update(&n) {
		return
	}
	if h := q.recipient(); h != nil {
		h.OnNotification(n)
	}
}

// dismiss drops the notifications of roomID and its threads.
func (q *notificationQueue) dismiss(roomID id.RoomID) {
	q.mu.Lock()
	for t := range q.pending {
		if t.room == roomID {
			q.dropLocked(t)
		}
	}
	q.mu.Unlock()
	if h := q.recipient(); h != nil {
		h.OnNotificationsDismissed(roomID)
	}
}

func (q *notificationQueue) dropLocked(t notificationTarget) {
	if p := q.pending[t]; p != nil {
		p.timer.Stop()
		delete(q.pending, t)
		close(p.settled)
	}
}

// settle waits until no notification is held back, each of which shows
// within wait.
func (q *notificationQueue) settle(ctx context.Context) {
	for {
		q.mu.Lock()
		var held *pendingNotification
		for _, held = range q.pending {
			break
		}
		q.mu.Unlock()
		if held == nil {
			return
		}
		select {
		case <-held.settled:
		case <-ctx.Done():
			return
		}
	}
}
