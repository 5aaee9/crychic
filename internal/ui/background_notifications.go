// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
)

// keepNotifyingInBackground has Android start the app now and then while an
// account shows notifications, as none arrive once the system has ended it,
// and saves the language to show them in.
func (a *App) keepNotifyingInBackground(cx *core.Scope) {
	if cx.Env().OS() != core.OSAndroid || !cx.Env().CanBackgroundRefresh() {
		return
	}
	cx.Effect(func() {
		lang := i18n.Language(cx)
		if a.prefsStore.Get().ShownLanguage != lang {
			a.savePrefs(func(p *config.Preferences) { p.ShownLanguage = lang })
		}
	})
	var (
		known  bool
		wanted atomic.Bool
		asking sync.Mutex
	)
	cx.Effect(func() {
		_ = a.rev.Get()
		if a.accountRev != nil {
			_ = a.accountRev.Get()
		}
		_ = a.notifyPrefs.Get()
		if a.accounts == nil {
			return
		}
		notifies := slices.ContainsFunc(a.accounts.Sessions(), func(s *matrix.AccountSession) bool {
			return s.Prefs.Get().Notifications.Enabled
		})
		if known && notifies == wanted.Load() {
			return
		}
		known = true
		wanted.Store(notifies)
		// The call waits for the system's answer.
		go func() {
			asking.Lock()
			defer asking.Unlock()
			if err := setBackgroundRefresh(wanted.Load()); err != nil {
				log.Warn().Err(err).Msg("Failed to change the background refresh schedule")
			}
		}()
	})
}

func setBackgroundRefresh(on bool) error {
	if !on {
		return core.CancelBackgroundRefresh()
	}
	return core.ScheduleBackgroundRefresh(core.MinBackgroundRefreshInterval)
}

// BackgroundNotifier shows what the accounts notify of while there is no
// window, in the language the last one showed.
type BackgroundNotifier struct {
	accounts *matrix.AccountManager
	msgs     locales.Messages
	show     func(core.Notification) (bool, error)
	close    func(notificationID string) error
	log      zerolog.Logger

	showing sync.WaitGroup
	// mu guards tracker, and keeps the notifications in order as they show.
	mu      sync.Mutex
	tracker notificationTracker
}

var _ matrix.AccountNotificationHandler = (*BackgroundNotifier)(nil)

// NewBackgroundNotifier returns a notifier for accounts that shows
// notifications with show and closes them by their ID with closeShown, such as
// core.BackgroundRefresh's Notify and CloseNotification.
func NewBackgroundNotifier(accounts *matrix.AccountManager, prefs config.Preferences, show func(core.Notification) (bool, error), closeShown func(string) error, log zerolog.Logger) *BackgroundNotifier {
	return &BackgroundNotifier{
		accounts: accounts,
		msgs:     locales.In(cmp.Or(prefs.Language, prefs.ShownLanguage)),
		show:     show,
		close:    closeShown,
		log:      log,
		tracker:  newNotificationTracker(),
	}
}

// OnAccountNotification implements matrix.AccountNotificationHandler.
func (b *BackgroundNotifier) OnAccountNotification(n matrix.Notification) {
	s := b.accounts.Session(n.AccountID)
	if s == nil {
		return
	}
	prefs := s.Prefs.Get().Notifications
	if !prefs.Enabled {
		return
	}
	notif := systemNotification(b.msgs, n, prefs, b.accounts.AccountCount() > 1)
	icon, picture := notificationImages(n, prefs)
	b.mu.Lock()
	if n.ThreadRoot != "" {
		b.tracker.addThread(accountRoomKey{accountID: n.AccountID, roomID: n.RoomID}, n.ThreadRoot)
	}
	seq := b.tracker.awaitImages(notif.ID)
	b.mu.Unlock()
	b.showing.Go(func() {
		addNotificationImages(&notif, s.Service, icon, picture)
		b.mu.Lock()
		defer b.mu.Unlock()
		if !b.tracker.finishImages(notif.ID, seq) {
			return
		}
		if _, err := b.show(notif); err != nil {
			b.log.Warn().Err(err).Msg("Failed to show a notification in the background")
		}
	})
}

// OnAccountNotificationsDismissed implements
// matrix.AccountNotificationHandler. Of the room's threads it closes those this
// run notified of.
func (b *BackgroundNotifier) OnAccountNotificationsDismissed(accountID string, roomID id.RoomID) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closeLocked(roomNotificationIDFor(accountID, roomID))
	for root := range b.tracker.takeThreads(accountRoomKey{accountID: accountID, roomID: roomID}) {
		b.closeLocked(threadNotificationIDFor(accountID, roomID, root))
	}
}

// closeLocked closes the notification with notificationID, also one still
// waiting for its image or left by an earlier run. b.mu must be held.
func (b *BackgroundNotifier) closeLocked(notificationID string) {
	b.tracker.dropPending(notificationID)
	if err := b.close(notificationID); err != nil {
		b.log.Warn().Err(err).Msg("Failed to close a notification in the background")
	}
}

// Wait returns once every notification so far is shown or dropped.
func (b *BackgroundNotifier) Wait() { b.showing.Wait() }
