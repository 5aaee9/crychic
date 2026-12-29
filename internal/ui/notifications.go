// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"context"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"crychic/internal/matrix/media"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

type accountRoomKey struct {
	accountID string
	roomID    id.RoomID
}

const accountNotificationPrefix = "acct:"
const inboxNotificationPrefix = "inbox:"

// roomNotificationPrefix starts the ID of a room's notification. Each room
// has one, which its newest message replaces, and a press opens the room,
// also when it starts the app.
const roomNotificationPrefix = "room:"

func roomNotificationID(roomID id.RoomID) string {
	return roomNotificationIDFor("", roomID)
}

func roomNotificationIDFor(accountID string, roomID id.RoomID) string {
	if accountID != "" {
		return accountNotificationPrefix + accountID + ":" + roomNotificationPrefix + string(roomID)
	}
	return roomNotificationPrefix + string(roomID)
}

// threadNotificationPrefix starts the ID of a thread's notification, which
// is separate from its room's so that each opens where its message is.
const threadNotificationPrefix = "thread:"

func threadNotificationID(roomID id.RoomID, root id.EventID) string {
	return threadNotificationIDFor("", roomID, root)
}

func threadNotificationIDFor(accountID string, roomID id.RoomID, root id.EventID) string {
	if accountID != "" {
		return accountNotificationPrefix + accountID + ":" + threadNotificationPrefix + string(roomID) + " " + string(root)
	}
	return threadNotificationPrefix + string(roomID) + " " + string(root)
}

func notificationIDOf(n matrix.Notification) string {
	if n.ThreadRoot != "" {
		return threadNotificationIDFor(n.AccountID, n.RoomID, n.ThreadRoot)
	}
	return roomNotificationIDFor(n.AccountID, n.RoomID)
}

// parseNotificationID decodes the optional account ID, room ID, and thread root.
func parseNotificationID(notificationID string) (string, id.RoomID, id.EventID, bool) {
	var accountID string
	rest := notificationID
	if after, ok := strings.CutPrefix(rest, accountNotificationPrefix); ok {
		idPart, tail, hasColon := strings.Cut(after, ":")
		if !hasColon || idPart == "" {
			return "", "", "", false
		}
		accountID = idPart
		rest = tail
	}
	if tail, ok := strings.CutPrefix(rest, threadNotificationPrefix); ok {
		rid, root, ok := strings.Cut(tail, " ")
		return accountID, id.RoomID(rid), id.EventID(root), ok && rid != "" && root != ""
	}
	rid, ok := strings.CutPrefix(rest, roomNotificationPrefix)
	return accountID, id.RoomID(rid), "", ok && rid != ""
}

// roomOfNotification returns the room and, for a thread's notification, the
// thread root that notificationID leads to.
func roomOfNotification(notificationID string) (id.RoomID, id.EventID, bool) {
	_, rid, root, ok := parseNotificationID(notificationID)
	return rid, root, ok
}

const notificationActionMarkRead = "mark-read"

const (
	notificationChannelDM      = "dm"
	notificationChannelMention = "mention"
)

// notificationImageWait bounds how long a notification waits for its
// sender's avatar and its picture before it shows without them.
const notificationImageWait = 2 * time.Second

// OnAccountNotification implements matrix.AccountNotificationHandler.
func (a *App) OnAccountNotification(n matrix.Notification) {
	a.OnNotification(n)
}

// OnAccountNotificationsDismissed implements matrix.AccountNotificationHandler.
func (a *App) OnAccountNotificationsDismissed(accountID string, roomID id.RoomID) {
	a.postToRoot(func(cx *core.Scope) {
		a.closeNotification(cx, roomNotificationIDFor(accountID, roomID))
		key := accountRoomKey{accountID: accountID, roomID: roomID}
		for root := range a.notifications.takeThreads(key) {
			a.closeNotification(cx, threadNotificationIDFor(accountID, roomID, root))
		}
	})
}

func (a *App) notificationPrefsFor(accountID string) config.NotificationPrefs {
	if accountID != "" && a.accounts != nil {
		if sess := a.accounts.Session(accountID); sess != nil && sess.Prefs != nil {
			return sess.Prefs.Get().Notifications
		}
	}
	return a.accountPrefs().Get().Notifications
}

// OnNotification implements matrix.NotificationHandler.
func (a *App) OnNotification(n matrix.Notification) {
	a.postToRoot(func(cx *core.Scope) {
		prefs := a.notificationPrefsFor(n.AccountID)
		if !prefs.Enabled {
			return
		}
		sameAccount := n.AccountID == "" || n.AccountID == a.activeAccountKey()
		if sameAccount && (a.addingAccount == nil || !a.addingAccount.Get()) {
			if n.IsInvite {
				if a.isInviteFocused(cx, n.RoomID) {
					return
				}
			} else if n.ThreadRoot != "" {
				if a.isThreadFocused(cx, n.RoomID, n.ThreadRoot) {
					return
				}
			} else if (a.selectedInvite == nil || a.selectedInvite.Get() == "") && a.chatView.isChatFocused(cx, n.RoomID) {
				return
			}
		}
		if n.ThreadRoot != "" {
			a.notifications.addThread(accountRoomKey{accountID: n.AccountID, roomID: n.RoomID}, n.ThreadRoot)
		}
		notif := systemNotification(locales.For(cx), n, prefs, a.accountCount() > 1)
		svc := a.accountService(n.AccountID)
		icon, picture := notificationImages(n, prefs, notif.Conversation != nil)
		if svc == nil || !cx.Env().CanNotificationIcon() {
			icon = media.Ref{}
		}
		if svc == nil || !cx.Env().CanNotificationImage() {
			picture = media.Ref{}
		}
		a.notifications.awaitImages(&notif)
		if icon.MXC == "" && picture.MXC == "" {
			a.notifications.dropPending(notif.ID)
			_ = cx.ShowNotification(notif, nil)
			return
		}
		go func() {
			addNotificationImages(&notif, svc, icon, picture)
			cx.Post(func() {
				if a.notifications.finishImages(&notif) {
					_ = cx.ShowNotification(notif, nil)
				}
			})
		}()
	})
}

// systemNotification is n as the system shows it under prefs, without its
// pictures. With several accounts signed in its title names n's.
func systemNotification(msgs locales.Messages, n matrix.Notification, prefs config.NotificationPrefs, severalAccounts bool) core.Notification {
	title, body := notificationText(msgs, n, prefs.ShowContent)
	if label := cmp.Or(n.AccountDisplayName, string(n.AccountUserID)); severalAccounts && n.AccountID != "" && label != "" {
		title += " (" + label + ")"
	}
	silent := !n.Sound || !prefs.Sound
	var conversation *core.NotificationConversation
	var channel core.NotificationChannel
	if runtime.GOOS == "android" && len(n.Messages) != 0 {
		conversation = notificationConversation(msgs, n, prefs.ShowContent, title)
		channel = notificationChannel(msgs, n, silent)
	}
	return core.Notification{
		Conversation: conversation,
		Channel:      channel,
		ID:           notificationIDOf(n),
		Title:        title,
		Body:         body,
		Silent:       silent,
		Actions: []core.NotificationAction{
			{ID: notificationActionMarkRead, Title: msgs.NotifActionMarkRead()},
		},
	}
}

func notificationChannel(msgs locales.Messages, n matrix.Notification, silent bool) core.NotificationChannel {
	if silent || len(n.Messages) == 0 {
		return core.NotificationChannel{}
	}
	if n.IsDM {
		return core.NotificationChannel{
			ID:   notificationChannelDM,
			Name: msgs.SettingsNotifDirectMessages(),
			High: true,
		}
	}
	if slices.ContainsFunc(n.Messages, func(m matrix.NotificationMessage) bool { return m.Highlight }) {
		return core.NotificationChannel{
			ID:   notificationChannelMention,
			Name: msgs.SettingsNotifMentions(),
			High: true,
		}
	}
	return core.NotificationChannel{}
}

func notificationConversation(msgs locales.Messages, n matrix.Notification, showContent bool, title string) *core.NotificationConversation {
	account := cmp.Or(n.AccountDisplayName, string(n.AccountUserID), "Crychic")
	chat := &core.NotificationConversation{GroupID: inboxNotificationPrefix + n.AccountID, GroupTitle: account}
	if !showContent {
		return chat
	}
	chat.User = account
	if n.ThreadRoot != "" {
		chat.Title = title + " · " + msgs.ThreadTitle()
	} else if !n.IsDM {
		chat.Title = title
	}
	for _, m := range n.Messages {
		_, body := notificationMessageText(msgs, m, n.IsDM)
		chat.Messages = append(chat.Messages, core.NotificationMessage{
			ID: string(m.EventID), SenderID: string(m.SenderID), Sender: cmp.Or(m.SenderName, string(m.SenderID), title),
			Text: body, UnixMilli: m.Timestamp.UnixMilli(),
		})
	}
	return chat
}

func notificationImages(n matrix.Notification, prefs config.NotificationPrefs, conversation bool) (icon, picture media.Ref) {
	if !prefs.ShowContent {
		return media.Ref{}, media.Ref{}
	}
	msg := n.Latest()
	if conversation {
		if avatar := cmp.Or(n.RoomAvatarMXC, msg.AvatarMXC); avatar != "" {
			icon = avatarMediaRef(avatar)
		}
		return icon, media.Ref{}
	}
	if avatar := cmp.Or(msg.AvatarMXC, n.AvatarMXC); avatar != "" {
		icon = avatarMediaRef(avatar)
	}
	return icon, msg.Picture
}

// addNotificationImages fetches the sender's avatar and the shared picture
// into notif, each unless its ref is zero. One that does not arrive within
// notificationImageWait is left out.
func addNotificationImages(notif *core.Notification, svc *matrix.Service, icon, picture media.Ref) {
	ctx, cancel := context.WithTimeout(context.Background(), notificationImageWait)
	defer cancel()
	var wg sync.WaitGroup
	fetch := func(ref media.Ref, dst *core.ImageSource) {
		if ref.MXC != "" {
			wg.Go(func() {
				mi, _ := svc.Media().Fetch(ctx, ref)
				*dst = mediaImageSource(mi)
			})
		}
	}
	fetch(icon, &notif.Icon)
	fetch(picture, &notif.Image)
	wg.Wait()
}

// closeNotification closes the notification with notificationID, also one
// still waiting for its image.
func (a *App) closeNotification(cx *core.Scope, notificationID string) {
	a.notifications.dropPending(notificationID)
	cx.CloseNotification(notificationID)
}

// accountService is the service of accountID's session, the bound one for
// "", and nil for an account that is gone.
func (a *App) accountService(accountID string) *matrix.Service {
	if accountID == "" || a.accounts == nil {
		return a.matrix
	}
	if sess := a.accounts.Session(accountID); sess != nil {
		return sess.Service
	}
	return nil
}

func (a *App) isInviteFocused(cx *core.Scope, roomID id.RoomID) bool {
	if roomID == "" || a.selectedInvite == nil || a.selectedInvite.Get() != roomID {
		return false
	}
	if a.isSinglePane() && a.activePane != nil && a.activePane.Get() != paneChat {
		return false
	}
	if cx != nil {
		env := cx.Env()
		if env.Lifecycle() != core.LifecycleActive || env.Minimized() {
			return false
		}
	}
	return true
}

// isThreadFocused reports whether the thread at root in roomID is on screen
// in the active window.
func (a *App) isThreadFocused(cx *core.Scope, roomID id.RoomID, root id.EventID) bool {
	if a.threadRoot.Get() != root || (a.allowsRightPane() && a.rightPane.Get() != "thread") {
		return false
	}
	return (a.selectedInvite == nil || a.selectedInvite.Get() == "") && a.chatView.isChatFocused(cx, roomID)
}

// OnNotificationsDismissed implements matrix.NotificationHandler.
func (a *App) OnNotificationsDismissed(roomID id.RoomID) {
	a.OnAccountNotificationsDismissed("", roomID)
}

// closeThreadNotification closes the notification of roomID's thread at
// root. It runs on the UI thread.
func (a *App) closeThreadNotification(roomID id.RoomID, root id.EventID) {
	acct := a.activeAccountKey()
	if !a.notifications.removeThread(accountRoomKey{accountID: acct, roomID: roomID}, root) {
		return
	}
	a.scopeMu.RLock()
	cx := a.rootCx
	a.scopeMu.RUnlock()
	if cx != nil {
		a.closeNotification(cx, threadNotificationIDFor(acct, roomID, root))
	}
}

func (a *App) closeRoomNotification(roomID id.RoomID) {
	acct := a.activeAccountKey()
	a.scopeMu.RLock()
	cx := a.rootCx
	a.scopeMu.RUnlock()
	if cx != nil {
		a.closeNotification(cx, roomNotificationIDFor(acct, roomID))
	}
}

// trackNotificationPermission checks the system permission at startup and
// again whenever the window comes back, as the user may have changed it in
// the system's settings meanwhile.
func (a *App) trackNotificationPermission(cx *core.Scope) {
	firstCheck := true
	cx.Effect(func() {
		active := cx.Env().Lifecycle() == core.LifecycleActive
		if !firstCheck && !active {
			return
		}
		firstCheck = false
		a.refreshNotificationPermission(cx)
	})
}

func (a *App) refreshNotificationPermission(cx *core.Scope) {
	cx.NotificationPermission(func(p core.NotificationPermission) {
		cx.Post(func() { a.notifyPermission.Set(p) })
	})
}

// notificationsBlocked reports whether the system keeps this app from
// showing notifications, so turning them on here would do nothing.
func (a *App) notificationsBlocked() bool {
	p := a.notifyPermission.Get()
	return p == core.NotificationsDenied || p == core.NotificationsUnavailable
}

// switchNotifications turns this device's notifications on or off, asking
// for the system permission first when turning them on.
func (a *App) switchNotifications(cx *core.Scope, on bool) {
	if !on {
		a.setNotificationsEnabled(cx, false)
		return
	}
	cx.RequestNotificationPermission(func(p core.NotificationPermission) {
		cx.Post(func() {
			a.notifyPermission.Set(p)
			if p == core.NotificationsGranted {
				a.setNotificationsEnabled(cx, true)
			}
		})
	})
}

// askNotificationPermission asks for the system permission once this run is
// logged in and synced, so the prompt comes with the chat behind it, unless
// the user turned notifications off here or the system already answered.
func (a *App) askNotificationPermission(cx *core.Scope) {
	asked := false
	cx.Effect(func() {
		a.observeAccountState()
		if asked || !a.notifyPrefs.Get().Enabled {
			return
		}
		var ready bool
		a.store.WithRLock(func(st *state.Store) {
			ready = st.Account.LoggedIn && st.Account.SyncStatus == state.SyncOK
		})
		if !ready {
			return
		}
		asked = true
		cx.NotificationPermission(func(p core.NotificationPermission) {
			if p == core.NotificationsNotAsked {
				cx.RequestNotificationPermission(func(p core.NotificationPermission) {
					cx.Post(func() { a.notifyPermission.Set(p) })
				})
			}
		})
	})
}

// syncDeviceNotifications reconciles this device's notification switch with
// the account data other clients see, once per signed-in device: the account
// data wins where it exists, and is created from the switch where it does
// not, which tells other clients that they can switch it.
func (a *App) syncDeviceNotifications(cx *core.Scope) {
	synced := make(map[string]id.DeviceID)
	syncOne := func(key string, st *state.Store, svc *matrix.Service, ps *config.AccountPrefsStore) {
		if st == nil || svc == nil || ps == nil {
			return
		}
		var ready bool
		var deviceID id.DeviceID
		st.WithRLock(func(s *state.Store) {
			ready = s.Account.LoggedIn && !s.Account.IsGuest && s.Account.SyncStatus == state.SyncOK
			deviceID = s.Account.DeviceID
		})
		if !ready || deviceID == "" || synced[key] == deviceID {
			return
		}
		synced[key] = deviceID
		silenced, known := svc.DeviceNotificationsSilenced(context.Background())
		if known {
			ps.SetNotificationsEnabled(!silenced)
			return
		}
		enabled := ps.Get().Notifications.Enabled
		go func() { _ = svc.SetDeviceNotificationsSilenced(context.Background(), !enabled) }()
	}
	cx.Effect(func() {
		a.observeAccountState()
		a.observeService()
		if a.accountRev != nil {
			_ = a.accountRev.Get()
		}
		if a.accounts != nil {
			for _, sess := range a.accounts.Sessions() {
				syncOne(sess.ID, sess.Store, sess.Service, sess.Prefs)
			}
			return
		}
		syncOne("", a.store, a.matrix, a.accountPrefs())
	})
}

func notificationPrefsEqual(a, b config.NotificationPrefs) bool {
	return a.Enabled == b.Enabled &&
		a.ShowContent == b.ShowContent &&
		a.Sound == b.Sound
}

// setNotificationsEnabled turns this device's notifications on or off and
// tells other clients.
func (a *App) setNotificationsEnabled(cx *core.Scope, enabled bool) {
	next := a.accountPrefs().Get().Notifications
	next.Enabled = enabled
	a.setNotificationPrefs(next)
	if a.matrix == nil || a.isGuestAccount() {
		return
	}
	svc := a.matrix
	go func() {
		if err := svc.SetDeviceNotificationsSilenced(context.Background(), !enabled); err != nil {
			cx.Post(func() {
				a.showErrorToast(err, locales.SettingsNotifSyncFailed(cx, formatMatrixError(locales.For(cx), err)))
			})
		}
	}()
}

func (a *App) handleNotificationPresses(cx *core.Scope) {
	cx.OnNotificationPress(func(notificationID string) {
		if w := desktop.MainWindow(cx); w != nil {
			w.Focus()
		}
		if accountID, summary := strings.CutPrefix(notificationID, inboxNotificationPrefix); summary {
			if accountID == "" || accountID == a.activeAccountKey() || a.switchAccount(accountID) {
				a.navigateSpace(state.SpaceIDHome)
			}
			return
		}
		if accountID, roomID, root, ok := parseNotificationID(notificationID); ok {
			if accountID != "" && accountID != a.activeAccountKey() {
				if !a.switchAccount(accountID) {
					return
				}
			}
			if root != "" {
				a.openThread(roomID, root)
				return
			}
			var inv state.Invite
			var isInvite bool
			if a.store != nil {
				a.store.WithRLock(func(st *state.Store) {
					inv, isInvite = st.Invites[roomID]
				})
			}
			if isInvite {
				if !inv.IsSpace {
					cur := a.selectedSpace.Get()
					if cur != state.SpaceIDHome && (cur != state.SpaceIDDMs || !inv.IsDirect) {
						a.navigateSpace(state.SpaceIDHome)
					}
				}
				a.navigateInvite(roomID)
				return
			}
			a.openRoom(roomID)
		}
	})
	cx.OnNotificationAction(func(r core.NotificationResponse) {
		accountID, rid, root, ok := parseNotificationID(r.NotificationID)
		if !ok || r.ActionID != notificationActionMarkRead {
			return
		}
		svc := a.accountService(accountID)
		if svc == nil {
			return
		}
		if root != "" {
			go svc.MarkThreadFullyRead(context.Background(), rid, root)
			return
		}
		go func() {
			if err := svc.SetRoomMarkedUnread(context.Background(), rid, false); err != nil {
				cx.Post(func() {
					a.showErrorToast(err, locales.NotifMarkReadFailed(cx, formatMatrixError(locales.For(cx), err)))
				})
			}
		}()
	})
}

// notificationText is a notification's title and body: the room, then the
// message with its sender outside DMs, unless content is hidden.
func notificationText(msgs locales.Messages, n matrix.Notification, showContent bool) (title, body string) {
	title = n.RoomName
	if title == "" {
		title = string(n.RoomID)
	}
	if n.IsCall {
		if showContent && n.Sender != "" && !n.IsDM {
			return title, msgs.NotifCallFrom(n.Sender)
		}
		return title, msgs.NotifIncomingCall()
	}
	if n.IsInvite {
		switch {
		case !showContent:
			return title, msgs.NotifNewInvitation()
		case n.IsDM:
			return title, msgs.NotifInviteDirect()
		case n.IsSpace:
			if n.Sender != "" {
				return title, msgs.NotifInviteSpaceFrom(n.Sender)
			}
			return title, msgs.NotifInviteSpace()
		case n.Sender != "":
			return title, msgs.NotifInviteRoomFrom(n.Sender)
		default:
			return title, msgs.NotifInviteRoom()
		}
	}
	if !showContent {
		return title, msgs.NotifNewMessage()
	}
	sender, body := notificationMessageText(msgs, n.Latest(), n.IsDM)
	if sender != "" {
		body = msgs.NotifSenderMessage(sender, body)
	}
	return title, body
}

func notificationMessageText(msgs locales.Messages, msg matrix.NotificationMessage, dm bool) (sender, body string) {
	sender, text := formatMessagePreview(msgs, msg.Preview)
	switch {
	case msg.Encrypted:
		if !dm {
			sender = msg.SenderName
		}
		body = msgs.NotifEncryptedMessage()
	case text == "":
		body = msgs.NotifNewMessage()
	default:
		body = text
	}
	return sender, body
}

// setNotificationPrefs replaces this device's notification settings.
func (a *App) setNotificationPrefs(next config.NotificationPrefs) {
	a.saveAccountPrefs(func(p *config.AccountPreferences) {
		p.Notifications = next
	})
}

func (a *App) roomNotifyOverride(roomID id.RoomID) config.RoomNotifyOverride {
	if a.roomNotifyRev != nil {
		_ = a.roomNotifyRev.Get()
	}
	return a.accountPrefs().RoomNotifyOverride(string(roomID))
}

func (a *App) setRoomNotifyOverride(roomID id.RoomID, override config.RoomNotifyOverride) {
	if a.accountPrefs().SetRoomNotifyOverride(string(roomID), override) {
		a.publishAccountEntry(config.SettingNotificationRooms)
	}
	if override == config.RoomNotifyOff {
		a.closeRoomNotification(roomID)
	}
}

// displayNotifyLevel is the level the room list shows for a room: its
// shared level, narrowed by this device's override.
func (a *App) displayNotifyLevel(roomID id.RoomID, shared state.RoomNotifyLevel) state.RoomNotifyLevel {
	if pending, ok := a.pendingRoomNotifyLevel(roomID); ok {
		shared = pending
	}
	switch a.roomNotifyOverride(roomID) {
	case config.RoomNotifyOff:
		return state.RoomNotifyMute
	case config.RoomNotifyMentions:
		if shared != state.RoomNotifyMute {
			return state.RoomNotifyMentions
		}
	}
	return shared
}

// unreadBadge is how loudly the room list shows a room's unread count.
type unreadBadge uint8

const (
	unreadBadgeQuiet unreadBadge = iota
	unreadBadgeNotify
	unreadBadgeHighlight
)

// unreadBadge ranks r's unread count. The counts come from the push rules,
// so a room left at the default level shows what the account's rules
// announce. An explicit mute or mentions level still narrows them, since
// counts keep the rules they arrived under.
func (a *App) unreadBadge(r state.Room) unreadBadge {
	level := a.displayNotifyLevel(r.ID, r.NotifyLevel)
	switch {
	case level == state.RoomNotifyMute:
		return unreadBadgeQuiet
	case r.UnreadHighlights > 0:
		return unreadBadgeHighlight
	case r.UnreadNotifs > 0 && level != state.RoomNotifyMentions:
		return unreadBadgeNotify
	}
	return unreadBadgeQuiet
}

// showBadge keeps the app's icon showing how many unread messages mention
// the user, while this device announces notifications, leaving out rooms
// it keeps off.
func (a *App) showBadge(cx *core.Scope) {
	shown := -1
	cx.Effect(func() {
		a.observeRoomList()
		a.observeService()
		if a.accountRev != nil {
			_ = a.accountRev.Get()
		}
		prefs := a.notifyPrefs.Get()
		count := 0
		if a.accounts != nil {
			count = a.accounts.TotalBadgeCount()
		} else if prefs.Enabled && a.store != nil {
			if a.roomNotifyRev != nil {
				_ = a.roomNotifyRev.Get()
			}
			rooms := a.accountPrefs().RoomNotifyOverrides()
			a.store.WithRLock(func(st *state.Store) {
				for roomID, r := range st.Rooms {
					if !r.IsSpace && !st.HiddenByUpgradeLocked(r) && rooms[string(roomID)] != config.RoomNotifyOff {
						count += r.UnreadHighlights
					}
				}
			})
		}
		if count != shown {
			shown = count
			cx.SetBadge(count)
		}
	})
}
