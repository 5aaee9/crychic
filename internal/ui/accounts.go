// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

type accountWorkspace struct {
	drafts              map[id.RoomID]string
	threadDrafts        map[composerTarget]string
	galleryModes        map[composerTarget]galleryMode
	dismissedPin        map[id.RoomID]id.EventID
	space, room, invite id.RoomID
	pane                string
	translatedRooms     map[id.RoomID]bool
}

func newAccountWorkspace() *accountWorkspace {
	return &accountWorkspace{
		drafts:          make(map[id.RoomID]string),
		threadDrafts:    make(map[composerTarget]string),
		galleryModes:    make(map[composerTarget]galleryMode),
		dismissedPin:    make(map[id.RoomID]id.EventID),
		translatedRooms: make(map[id.RoomID]bool),
	}
}

func (a *App) accountPrefs() *config.AccountPrefsStore {
	if a.accountPrefsStore != nil {
		return a.accountPrefsStore
	}
	if a.prefsStore != nil {
		return config.NewAccountPrefsStore("", config.ExtractAccountPreferences(a.prefsStore.Get()))
	}
	return config.NewAccountPrefsStore("", config.DefaultAccountPreferences())
}

func (a *App) activeAccountKey() string {
	if a.activeAccountID != nil {
		return a.activeAccountID.GetUntracked()
	}
	if a.accounts != nil {
		return a.accounts.ActiveAccountID()
	}
	return ""
}

func (a *App) accountCount() int {
	if a.accounts == nil {
		if a.store == nil {
			return 0
		}
		var ok bool
		a.store.WithRLock(func(st *state.Store) { ok = st.Account.LoggedIn })
		if ok {
			return 1
		}
		return 0
	}
	return a.accounts.AccountCount()
}

func (a *App) accountSummaries() []matrix.AccountSummary {
	if a.accountRev != nil {
		_ = a.accountRev.Get()
	}
	if a.accounts == nil {
		return nil
	}
	return a.accounts.Summaries()
}

func (a *App) authSession() *matrix.AccountSession {
	if a.accounts == nil {
		return nil
	}
	if a.addingAccount != nil && a.addingAccount.GetUntracked() {
		return a.accounts.PendingSession()
	}
	if s := a.accounts.ActiveSession(); s != nil {
		return s
	}
	return a.accounts.PendingSession()
}

func (a *App) authService() *matrix.Service {
	if s := a.authSession(); s != nil {
		return s.Service
	}
	return a.matrix
}

func (a *App) authStore() *state.Store {
	if s := a.authSession(); s != nil {
		return s.Store
	}
	return a.store
}

func (a *App) bumpAccountRev() {
	if a.accountRev == nil {
		return
	}
	a.postToRoot(func(*core.Scope) {
		a.accountRev.Update(func(n uint64) uint64 { return n + 1 })
	})
}

// BindAccountManager attaches the multi-account backend once startup finishes.
func (a *App) BindAccountManager(mgr *matrix.AccountManager) {
	a.accounts = mgr
	if mgr == nil {
		return
	}
	mgr.SetNotificationHandler(a)
	mgr.SetOnChange(func(accountID string) {
		a.postToRoot(func(cx *core.Scope) {
			if a.accountRev != nil {
				a.accountRev.Update(func(n uint64) uint64 { return n + 1 })
			}
			if pending := mgr.PendingSession(); pending != nil && pending.ID == accountID {
				a.handlePendingStateChange(cx, pending)
				a.rev.Update(func(n uint64) uint64 { return n + 1 })
				return
			}
			if accountID == "" || accountID == a.activeAccountKey() {
				a.syncUIOnStateChange()
				a.rev.Update(func(n uint64) uint64 { return n + 1 })
			}
		})
	})
	mgr.SetOnActiveChanged(func(_, next string) {
		if next == "" {
			return
		}
		a.postToRoot(func(*core.Scope) {
			if mgr.ActiveAccountID() == next && a.activeAccountKey() != next {
				a.reconcileActiveSession()
			}
		})
	})
	mgr.SetOnSessionExpired(func(accountID string, userID id.UserID) {
		a.postToRoot(func(cx *core.Scope) {
			delete(a.workspaces, accountID)
			a.reconcileActiveSession()
			label := string(userID)
			if label == "" {
				label = locales.CommonUser(cx)
			}
			a.showToast(locales.AccountSessionExpiredToast(cx, label))
		})
	})

	if sess := mgr.ActiveSession(); sess != nil {
		a.bindSession(sess, false)
	} else if pending := mgr.PendingSession(); pending != nil {
		a.bindSession(pending, false)
	}
}

func (a *App) bindSession(sess *matrix.AccountSession, restoreWorkspace bool) {
	if sess == nil {
		return
	}
	a.store = sess.Store
	a.matrix = sess.Service
	a.accountPrefsStore = sess.Prefs
	a.translationCache = sess.Cache
	if a.translator != nil {
		a.cancelTranslations()
		a.translator.Close()
		a.translator = nil
	}
	if a.translationPrefs != nil {
		a.configureTranslator(a.effectiveTranslationPrefs())
	}
	for k := range a.translations {
		delete(a.translations, k)
	}

	if a.imagePackUploads != nil {
		a.imagePackUploads.Set(nil)
	}
	if a.activeAccountID != nil {
		a.activeAccountID.Set(sess.ID)
	}
	if a.rootCx != nil {
		a.resubscribeAccountPrefs(a.rootCx)
	}
	if sess.Prefs != nil {
		a.applyAccountPrefsSignals(sess.Prefs.Get())
	}
	if restoreWorkspace {
		a.enterWorkspace(sess)
	} else if a.selectedSpace != nil && sess.Service != nil {
		a.selectedSpace.Set(sess.Service.ActiveSpace())
	}
	if a.previewURLEnabled != nil {
		a.previewURLEnabled.Set(a.serverCapabilities().PreviewURLEnabled)
	}
}

func (a *App) applyAccountPrefsSignals(p config.AccountPreferences) {
	if a.notifyPrefs != nil {
		a.notifyPrefs.Set(p.Notifications)
	}
	if a.recentReactions != nil {
		a.recentReactions.Set(slices.Clone(p.RecentReactions))
	}
	if a.presenceMode != nil {
		a.presenceMode.Set(p.PresenceMode)
	}
	if a.autoAwayMinutes != nil {
		a.autoAwayMinutes.Set(p.AutoAwayMinutes)
	}
	if a.privateReadReceipts != nil {
		a.privateReadReceipts.Set(p.PrivateReadReceipts)
	}
	if a.disableTypingNotifications != nil {
		a.disableTypingNotifications.Set(p.DisableTypingNotifications)
	}
	if a.disableURLPreviews != nil {
		a.disableURLPreviews.Set(p.DisableURLPreviews)
	}
	if a.urlPreviewsInEncrypted != nil {
		a.urlPreviewsInEncrypted.Set(p.URLPreviewsInEncrypted)
	}
	if a.neverSendUnverified != nil {
		a.neverSendUnverified.Set(p.NeverSendToUnverifiedDevices)
	}
	if a.roomFilter != nil {
		a.roomFilter.Set(p.RoomFilter)
	}
	if a.roomSort != nil {
		a.roomSort.Set(p.RoomSort)
	}
	if a.roomCollapsed != nil {
		a.roomCollapsed.Set(p.RoomsCollapsed)
	}
	if a.unjoinedCollapsed != nil {
		a.unjoinedCollapsed.Set(!p.NotJoinedExpanded)
	}
	if a.lowPrioCollapsed != nil {
		a.lowPrioCollapsed.Set(p.LowPriorityCollapsed)
	}
	if a.leftRoomsCollapsed != nil {
		a.leftRoomsCollapsed.Set(!p.LeftRoomsExpanded)
	}
	if a.collapsedSubSpaces != nil {
		a.collapsedSubSpaces.Set(slices.Clone(p.CollapsedSubSpaces))
	}
	if a.collapsedTags != nil {
		a.collapsedTags.Set(slices.Clone(p.CollapsedTags))
	}
	if a.translationPrefs != nil {
		a.translationPrefs.Set(a.effectiveTranslationPrefs())
	}
}

func (a *App) resubscribeAccountPrefs(cx *core.Scope) {
	if a.accountPrefsUnsub != nil {
		a.accountPrefsUnsub()
		a.accountPrefsUnsub = nil
	}
	ps := a.accountPrefs()
	if ps == nil {
		return
	}
	unsub := ps.Subscribe(func(p config.AccountPreferences) {
		next := p.Notifications
		a.postToRoot(func(*core.Scope) {
			if a.notifyPrefs == nil || notificationPrefsEqual(a.notifyPrefs.GetUntracked(), next) {
				return
			}
			a.notifyPrefs.Set(next)
		})
	})
	a.accountPrefsUnsub = unsub
}

// Root subscriptions keep their signal identities across account switches.
func (a *App) leaveWorkspace(accountID string) {
	a.closeThread()
	w := a.accountWorkspace
	w.space = a.selectedSpace.GetUntracked()
	w.room = a.selectedRoom.GetUntracked()
	w.invite = a.selectedInvite.GetUntracked()
	w.pane = a.rightPane.GetUntracked()
	w.translatedRooms = a.roomTranslateSession.GetUntracked()
	if w.room != "" {
		if !a.isLeftRoom(w.room) {
			w.drafts[w.room] = a.composer.text.GetUntracked()
		}
		a.chatView.SnapshotAndLeaveRoom(w.room, "")
	}
	a.workspaces[accountID] = w
}

func (a *App) enterWorkspace(sess *matrix.AccountSession) {
	w := a.workspaces[sess.ID]
	delete(a.workspaces, sess.ID)
	if w == nil {
		w = newAccountWorkspace()
		w.space = sess.Service.ActiveSpace()
		if a.prefsStore != nil && a.prefsStore.Get().ShowMembers {
			w.pane = "members"
		}
	}
	a.dismissedPinMu.Lock()
	a.accountWorkspace = w
	a.dismissedPinMu.Unlock()
	a.cancelOpenRoom()
	a.roomTranslateSession.Set(w.translatedRooms)
	a.selectedSpace.Set(w.space)
	a.selectedInvite.Set(w.invite)
	a.rightPane.Set(w.pane)
	a.selectedRoom.Set(w.room)
	a.composer.clearDraftTranslation()
	draft := ""
	if w.room != "" && !a.isLeftRoom(w.room) {
		draft = w.drafts[w.room]
	}
	a.composer.text.Set(draft)
	a.composer.replyTo.Set(nil)
	a.composer.editing.Set(nil)
	a.threadComposer.clearDraftTranslation()
	a.threadComposer.text.Set("")
	a.threadComposer.replyTo.Set(nil)
	a.threadComposer.editing.Set(nil)
	sess.Service.SetActiveSpace(w.space)
	sess.Service.SetActiveRoom(w.room)
	if w.room != "" {
		go sess.Service.EnsureRoomLoaded(context.Background(), w.room)
	}
}

func (a *App) resetAccountView() {
	a.clearMessageSelection()
	if a.threadRoot != nil {
		a.threadRoot.Set("")
	}
	if a.rightPopup != nil {
		a.rightPopup.Set("")
	}
	a.modalState = newModalState(a.rootCx)
	a.modalRev.Update(func(n uint64) uint64 { return n + 1 })
	clear(a.roomNotifyPending)
	clear(a.roomOpsPending)
	clear(a.messageOps)
	if a.roomPendingRev != nil {
		a.roomPendingRev.Update(func(n uint64) uint64 { return n + 1 })
	}
	if a.messageOpsRev != nil {
		a.messageOpsRev.Update(func(n uint64) uint64 { return n + 1 })
	}
}

// switchAccount changes the active account, preserving the leaving account's
// drafts and navigation state and resetting account-scoped dialogs and caches.
func (a *App) switchAccount(accountID string) bool {
	if a.accounts == nil || accountID == "" {
		return false
	}
	if a.addingAccount != nil && a.addingAccount.GetUntracked() {
		a.cancelAddAccount(nil)
	}
	prevID := a.activeAccountKey()
	if prevID == accountID && a.accounts.ActiveAccountID() == accountID {
		return true
	}
	sess, err := a.accounts.SwitchAccount(accountID)
	if err != nil || sess == nil {
		return false
	}
	a.activateSession(sess)
	return true
}

// startAddAccount opens a standalone full-view sign-in flow for an additional
// account while keeping existing accounts syncing in the background.
func (a *App) startAddAccount(cx *core.Scope) {
	if a.accounts == nil {
		return
	}
	if a.addingAccount != nil && a.addingAccount.GetUntracked() {
		return
	}
	go func() {
		_, err := a.accounts.BeginAddAccount(context.Background())
		a.postToRoot(func(rootCx *core.Scope) {
			if err != nil {
				a.showToast(formatMatrixError(locales.For(rootCx), err))
				return
			}
			a.closeThread()
			if room := a.selectedRoom.GetUntracked(); room != "" {
				a.chatView.SnapshotAndLeaveRoom(room, "")
			}
			a.resetAccountView()
			a.addingAccount.Set(true)
			a.accountRev.Update(func(n uint64) uint64 { return n + 1 })
			a.rev.Update(func(n uint64) uint64 { return n + 1 })
		})
	}()
}

// cancelAddAccount leaves the add-account flow and discards the uncommitted
// temporary session, returning to the previously active account.
func (a *App) cancelAddAccount(done func()) {
	if a.addingAccount != nil {
		a.addingAccount.Set(false)
	}
	if a.accounts == nil {
		if done != nil {
			done()
		}
		return
	}
	go func() {
		_ = a.accounts.CancelPendingAccount(context.Background())
		a.postToRoot(func(*core.Scope) {
			if a.accountRev != nil {
				a.accountRev.Update(func(n uint64) uint64 { return n + 1 })
			}
			if a.rev != nil {
				a.rev.Update(func(n uint64) uint64 { return n + 1 })
			}
			if done != nil {
				done()
			}
		})
	}()
}

// handlePendingStateChange reacts to login and verification progress on a
// pending session (both initial sign-in and add-account). It rejects duplicate
// accounts immediately on sign-in and commits verified accounts automatically.
func (a *App) handlePendingStateChange(cx *core.Scope, pending *matrix.AccountSession) {
	if a.accounts == nil || pending == nil || a.pendingCommitBusy {
		return
	}
	var acc state.AccountState
	pending.Store.WithRLock(func(st *state.Store) { acc = st.Account })
	if !acc.LoggedIn || acc.UserID == "" {
		return
	}
	if a.accounts.HasUserID(acc.UserID) {
		a.pendingCommitBusy = true
		adding := a.addingAccount != nil && a.addingAccount.GetUntracked()
		a.showToast(locales.AccountDuplicateToast(cx, string(acc.UserID)))
		go func() {
			_ = a.accounts.CancelPendingAccount(context.Background())
			if !adding && a.accounts.AccountCount() == 0 {
				_, _ = a.accounts.EnsureLoginSession(context.Background())
			} else if adding {
				_, _ = a.accounts.BeginAddAccount(context.Background())
			}
			a.postToRoot(func(*core.Scope) {
				a.pendingCommitBusy = false
				if a.accountRev != nil {
					a.accountRev.Update(func(n uint64) uint64 { return n + 1 })
				}
				if a.rev != nil {
					a.rev.Update(func(n uint64) uint64 { return n + 1 })
				}
			})
		}()
		return
	}
	if !acc.Verified {
		return
	}
	a.pendingCommitBusy = true
	sess, err := a.accounts.CommitPendingAccount()
	a.pendingCommitBusy = false
	if err != nil {
		if errors.Is(err, matrix.ErrDuplicateAccount) {
			a.showToast(locales.AccountDuplicateToast(cx, string(acc.UserID)))
			a.cancelAddAccount(nil)
		} else if !errors.Is(err, matrix.ErrPendingAccountNotReady) {
			a.showToast(formatMatrixError(locales.For(cx), err))
		}
		return
	}
	if a.addingAccount != nil {
		a.addingAccount.Set(false)
	}
	a.activateSession(sess)
}

func (a *App) activateSession(sess *matrix.AccountSession) {
	if prev := a.activeAccountKey(); prev != sess.ID && a.accounts.Session(prev) != nil {
		a.leaveWorkspace(prev)
	}
	a.resetAccountView()
	a.chatView.ResetForAccountSwitch()
	a.bindSession(sess, true)
	if a.accountRev != nil {
		a.accountRev.Update(func(n uint64) uint64 { return n + 1 })
	}
	if a.rev != nil {
		a.rev.Update(func(n uint64) uint64 { return n + 1 })
	}
}

func (a *App) reconcileActiveSession() {
	if next := a.accounts.ActiveSession(); next != nil {
		if prev := a.activeAccountKey(); prev != next.ID {
			a.activateSession(next)
		}
		return
	}
	// No signed-in accounts remain: prepare a fresh login session.
	if a.addingAccount != nil {
		a.addingAccount.Set(false)
	}
	go func() {
		pending, _ := a.accounts.EnsureLoginSession(context.Background())
		a.postToRoot(func(*core.Scope) {
			if pending != nil && a.accounts.ActiveSession() == nil && a.accounts.PendingSession() == pending {
				a.activateSession(pending)
			}
		})
	}()
}

// logOutAccount signs out accountID (or the active account when empty). When
// other accounts remain, App switches to the next available account cleanly.
func (a *App) logOutAccount(cx *core.Scope, accountID string, done func()) {
	if a.accounts == nil {
		a.logOutSingle(cx, done)
		return
	}
	if a.loggingOut != nil && a.loggingOut.GetUntracked() {
		return
	}
	// Logging out during unverified add-account simply discards the pending session.
	if a.addingAccount != nil && a.addingAccount.GetUntracked() {
		a.loggingOut.Set(true)
		a.cancelAddAccount(func() {
			a.loggingOut.Set(false)
			if done != nil {
				done()
			}
		})
		return
	}
	if accountID == "" {
		accountID = a.accounts.ActiveAccountID()
	}
	if accountID == "" {
		// Unverified initial login session (not yet committed).
		a.loggingOut.Set(true)
		go func() {
			_ = a.accounts.CancelPendingAccount(context.Background())
			pending, _ := a.accounts.EnsureLoginSession(context.Background())
			a.postToRoot(func(rootCx *core.Scope) {
				a.loggingOut.Set(false)
				if pending != nil {
					a.bindSession(pending, false)
				}
				if done != nil {
					done()
				}
				a.rev.Update(func(n uint64) uint64 { return n + 1 })
				a.showToast(locales.CommonLoggedOut(rootCx))
			})
		}()
		return
	}
	a.loggingOut.Set(true)
	delete(a.workspaces, accountID)
	go func() {
		_, _ = a.accounts.LogoutAccount(context.Background(), accountID)
		var pending *matrix.AccountSession
		if a.accounts.AccountCount() == 0 {
			pending, _ = a.accounts.EnsureLoginSession(context.Background())
		}
		a.postToRoot(func(rootCx *core.Scope) {
			a.loggingOut.Set(false)
			if pending != nil && a.accounts.ActiveSession() == nil && a.accounts.PendingSession() == pending {
				a.activateSession(pending)
			} else if a.accounts.ActiveSession() != nil {
				a.reconcileActiveSession()
			}
			if done != nil {
				done()
			}
			a.showToast(locales.CommonLoggedOut(rootCx))
		})
	}()
}

// effectiveTranslationPrefs merges global translation engine settings with the
// active account's per-room translation overrides.
func (a *App) effectiveTranslationPrefs() config.TranslationPrefs {
	var global config.TranslationPrefs
	if a.prefsStore != nil {
		global = a.prefsStore.Get().Translation
	}
	if ap := a.accountPrefs(); ap != nil {
		global.Rooms = maps.Clone(ap.Get().TranslationRooms)
	}
	return global
}
