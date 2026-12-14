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

// accountUIState snapshots one account's workspace navigation and unsent drafts
// while another account is active.
type accountUIState struct {
	selectedSpace        id.RoomID
	selectedRoom         id.RoomID
	selectedInvite       id.RoomID
	drafts               map[id.RoomID]string
	threadDrafts         map[composerTarget]string
	galleryModes         map[composerTarget]galleryMode
	dismissedPin         map[id.RoomID]id.EventID
	roomTranslateSession map[id.RoomID]bool
	rightPane            string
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
	mgr.SetOnSessionExpired(func(accountID string, userID id.UserID) {
		a.postToRoot(func(cx *core.Scope) {
			a.reconcileActiveSession(cx)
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
		a.restoreAccountWorkspace(sess.ID, sess.Service)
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

func (a *App) snapshotAccountWorkspace(accountID string) {
	if accountID == "" {
		return
	}
	if a.accountUI == nil {
		a.accountUI = make(map[string]*accountUIState)
	}
	var curRoom, curSpace, curInvite id.RoomID
	if a.selectedRoom != nil {
		curRoom = a.selectedRoom.GetUntracked()
	}
	if a.selectedSpace != nil {
		curSpace = a.selectedSpace.GetUntracked()
	}
	if a.selectedInvite != nil {
		curInvite = a.selectedInvite.GetUntracked()
	}
	if curRoom != "" && a.composer != nil && !a.isLeftRoom(curRoom) {
		a.drafts[curRoom] = a.composer.text.GetUntracked()
	}
	if a.chatView != nil && curRoom != "" {
		a.chatView.SnapshotAndLeaveRoom(curRoom, "")
	}
	a.dismissedPinMu.Lock()
	dismissed := maps.Clone(a.dismissedPin)
	a.dismissedPinMu.Unlock()

	var roomTrans map[id.RoomID]bool
	if a.roomTranslateSession != nil {
		roomTrans = maps.Clone(a.roomTranslateSession.GetUntracked())
	}
	rightPane := ""
	if a.rightPane != nil {
		rightPane = a.rightPane.GetUntracked()
	}
	a.accountUI[accountID] = &accountUIState{
		selectedSpace:        curSpace,
		selectedRoom:         curRoom,
		selectedInvite:       curInvite,
		drafts:               maps.Clone(a.drafts),
		threadDrafts:         maps.Clone(a.threadDrafts),
		galleryModes:         maps.Clone(a.galleryModes),
		dismissedPin:         dismissed,
		roomTranslateSession: roomTrans,
		rightPane:            rightPane,
	}
}

func (a *App) restoreAccountWorkspace(accountID string, svc *matrix.Service) {
	snap := a.accountUI[accountID]
	a.drafts = make(map[id.RoomID]string)
	a.threadDrafts = make(map[composerTarget]string)
	a.galleryModes = make(map[composerTarget]galleryMode)
	a.dismissedPinMu.Lock()
	a.dismissedPin = make(map[id.RoomID]id.EventID)
	a.dismissedPinMu.Unlock()

	space := state.SpaceIDHome
	if svc != nil && svc.ActiveSpace() != "" {
		space = svc.ActiveSpace()
	}
	var room, invite id.RoomID
	var roomTrans map[id.RoomID]bool
	if snap != nil {
		if snap.selectedSpace != "" {
			space = snap.selectedSpace
		}
		room = snap.selectedRoom
		invite = snap.selectedInvite
		if snap.drafts != nil {
			a.drafts = maps.Clone(snap.drafts)
		}
		if snap.threadDrafts != nil {
			a.threadDrafts = maps.Clone(snap.threadDrafts)
		}
		if snap.galleryModes != nil {
			a.galleryModes = maps.Clone(snap.galleryModes)
		}
		if snap.dismissedPin != nil {
			a.dismissedPinMu.Lock()
			a.dismissedPin = maps.Clone(snap.dismissedPin)
			a.dismissedPinMu.Unlock()
		}
		roomTrans = maps.Clone(snap.roomTranslateSession)
		if a.rightPane != nil {
			rp := snap.rightPane
			if rp == "thread" {
				rp = ""
			}
			a.rightPane.Set(rp)
		}
	}
	if roomTrans == nil {
		roomTrans = map[id.RoomID]bool{}
	}
	if a.roomTranslateSession != nil {
		a.roomTranslateSession.Set(roomTrans)
	}
	if a.selectedSpace != nil {
		a.selectedSpace.Set(space)
	}
	if a.selectedInvite != nil {
		a.selectedInvite.Set(invite)
	}
	if a.selectedRoom != nil {
		a.selectedRoom.Set(room)
	}
	if a.composer != nil {
		a.composer.clearDraftTranslation()
		draft := ""
		if room != "" && !a.isLeftRoom(room) {
			draft = a.drafts[room]
		}
		a.composer.text.Set(draft)
		a.composer.replyTo.Set(nil)
		a.composer.editing.Set(nil)
	}
	if a.threadRoot != nil {
		a.threadRoot.Set("")
	}
	if svc != nil {
		svc.SetActiveSpace(space)
		svc.SetActiveRoom(room)
		if room != "" {
			go svc.EnsureRoomLoaded(context.Background(), room)
		}
	}
}

func (a *App) closeAccountModals() {
	a.clearMessageSelection()
	if a.threadRoot != nil {
		a.threadRoot.Set("")
	}
	if a.rightPopup != nil {
		a.rightPopup.Set("")
	}
	if a.createRoomOpen != nil {
		a.createRoomOpen.Set(false)
	}
	if a.spaceLinkTarget != nil {
		a.spaceLinkTarget.Set(spaceLinkTarget{})
	}
	if a.globalSearchOpen != nil {
		a.globalSearchOpen.Set(false)
	}
	if a.deleteTarget != nil {
		a.deleteTarget.Set(nil)
	}
	if a.endPollTarget != nil {
		a.endPollTarget.Set(nil)
	}
	if a.forwardTarget != nil {
		a.forwardTarget.Set(nil)
	}
	if a.leaveRoomTarget != nil {
		a.leaveRoomTarget.Set("")
	}
	if a.forgetRoomTarget != nil {
		a.forgetRoomTarget.Set("")
	}
	if a.removeSpaceChildTarget != nil {
		a.removeSpaceChildTarget.Set(spaceChildRemoval{})
	}
	if a.sendLaterTarget != nil {
		a.sendLaterTarget.Set(nil)
	}
	if a.createPollTarget != nil {
		a.createPollTarget.Set(nil)
	}
	if a.scheduledListTarget != nil {
		a.scheduledListTarget.Set(nil)
	}
	if a.blockInviteRoom != nil {
		a.blockInviteRoom.Set("")
	}
	if a.msgPropsData != nil {
		a.msgPropsData.Set(nil)
	}
	if a.stateChangeTarget != nil {
		a.stateChangeTarget.Set(nil)
	}
	if a.roomSourceTarget != nil {
		a.roomSourceTarget.Set(nil)
	}
	if a.lightbox != nil {
		a.lightbox.Set(nil)
	}
	if a.detailsRoom != nil {
		a.detailsRoom.Set("")
		a.detailsData.Set(nil)
	}
	if a.userDetailsID != nil {
		a.userDetailsID.Set("")
		a.userDetailsData.Set(nil)
	}
	if a.saveEmojiTarget != nil {
		a.saveEmojiTarget.Set(nil)
	}
	if a.pinnedOpen != nil {
		a.pinnedOpen.Set(false)
	}
	if a.inviteRoomTarget != nil {
		a.inviteRoomTarget.Set("")
	}
	if a.modActionTarget != nil {
		a.modActionTarget.Set(nil)
	}
	if a.powerLevelTarget != nil {
		a.powerLevelTarget.Set(nil)
	}
	if a.bannedRoomTarget != nil {
		a.bannedRoomTarget.Set("")
	}
	if a.knockRoomTarget != nil {
		a.knockRoomTarget.Set("")
	}
	if a.reportTarget != nil {
		a.reportTarget.Set(nil)
	}
	if a.roomKeysAction != nil {
		a.roomKeysAction.Set(nil)
	}
	if a.recoveryAction != nil {
		a.recoveryAction.Set(recoveryActionNone)
	}
	if a.ignoreTarget != nil {
		a.ignoreTarget.Set("")
	}
	if a.changePasswordOpen != nil {
		a.changePasswordOpen.Set(false)
	}
	if a.deactivateOpen != nil {
		a.deactivateOpen.Set(false)
	}
	if a.imagePackImport != nil {
		a.imagePackImport.Set(nil)
	}
	if a.imagePackAction != nil {
		a.imagePackAction.Set(nil)
	}
	if a.imagePackPreview != nil {
		a.imagePackPreview.Set(nil)
	}
	if a.settingsOpen != nil {
		a.settingsOpen.Set(false)
	}
	clear(a.roomNotifyPending)
	clear(a.roomOpsPending)
	clear(a.messageOps)
	if a.roomPendingRev != nil {
		a.roomPendingRev.Update(func(n uint64) uint64 { return n + 1 })
	}
	if a.messageOpsRev != nil {
		a.messageOpsRev.Update(func(n uint64) uint64 { return n + 1 })
	}
	if a.ownDevices.list != nil {
		a.ownDevices.list.Set(nil)
		a.ownDevices.err.Set("")
	}
	if a.account.via != nil {
		a.account.via.Set(nil)
		a.account.err.Set("")
	}
	if a.threePID.list != nil {
		a.threePID.list.Set(nil)
		a.threePID.err.Set("")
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
	if prevID != "" {
		a.snapshotAccountWorkspace(prevID)
	}
	sess, err := a.accounts.SwitchAccount(accountID)
	if err != nil || sess == nil {
		return false
	}
	a.accountSwitchGen++
	a.closeAccountModals()
	if a.chatView != nil {
		a.chatView.ResetForAccountSwitch()
	}
	a.bindSession(sess, true)
	if a.accountRev != nil {
		a.accountRev.Update(func(n uint64) uint64 { return n + 1 })
	}
	if a.rev != nil {
		a.rev.Update(func(n uint64) uint64 { return n + 1 })
	}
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
	a.closeAccountModals()
	if prevID := a.activeAccountKey(); prevID != "" {
		a.snapshotAccountWorkspace(prevID)
	}
	go func() {
		_, err := a.accounts.BeginAddAccount(context.Background())
		a.postToRoot(func(rootCx *core.Scope) {
			if err != nil {
				a.showToast(formatMatrixError(locales.For(rootCx), err))
				return
			}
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
	prevID := a.activeAccountKey()
	if prevID != "" {
		a.snapshotAccountWorkspace(prevID)
	}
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
	a.accountSwitchGen++
	a.closeAccountModals()
	if a.chatView != nil {
		a.chatView.ResetForAccountSwitch()
	}
	a.bindSession(sess, true)
	if a.accountRev != nil {
		a.accountRev.Update(func(n uint64) uint64 { return n + 1 })
	}
	if a.rev != nil {
		a.rev.Update(func(n uint64) uint64 { return n + 1 })
	}
}

// reconcileActiveSession aligns App's bound session after a background logout
// or session expiration removed an account.
func (a *App) reconcileActiveSession(cx *core.Scope) {
	if a.accounts == nil {
		return
	}
	next := a.accounts.ActiveSession()
	if next != nil {
		if a.activeAccountKey() != next.ID {
			a.accountSwitchGen++
			a.closeAccountModals()
			if a.chatView != nil {
				a.chatView.ResetForAccountSwitch()
			}
			a.bindSession(next, true)
		}
		if a.accountRev != nil {
			a.accountRev.Update(func(n uint64) uint64 { return n + 1 })
		}
		if a.rev != nil {
			a.rev.Update(func(n uint64) uint64 { return n + 1 })
		}
		return
	}
	// No signed-in accounts remain: prepare a fresh login session.
	a.accountSwitchGen++
	a.closeAccountModals()
	if a.addingAccount != nil {
		a.addingAccount.Set(false)
	}
	if a.chatView != nil {
		a.chatView.ResetForAccountSwitch()
	}
	go func() {
		pending, _ := a.accounts.EnsureLoginSession(context.Background())
		a.postToRoot(func(*core.Scope) {
			if pending != nil {
				a.bindSession(pending, false)
			}
			if a.accountRev != nil {
				a.accountRev.Update(func(n uint64) uint64 { return n + 1 })
			}
			if a.rev != nil {
				a.rev.Update(func(n uint64) uint64 { return n + 1 })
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
	delete(a.accountUI, accountID)
	go func() {
		_, _ = a.accounts.LogoutAccount(context.Background(), accountID)
		var pending *matrix.AccountSession
		if a.accounts.AccountCount() == 0 {
			pending, _ = a.accounts.EnsureLoginSession(context.Background())
		}
		a.postToRoot(func(rootCx *core.Scope) {
			a.loggingOut.Set(false)
			if next := a.accounts.ActiveSession(); next != nil {
				a.accountSwitchGen++
				a.closeAccountModals()
				if a.chatView != nil {
					a.chatView.ResetForAccountSwitch()
				}
				a.bindSession(next, true)
			} else if pending != nil {
				a.accountSwitchGen++
				a.closeAccountModals()
				if a.chatView != nil {
					a.chatView.ResetForAccountSwitch()
				}
				a.bindSession(pending, false)
			}
			if done != nil {
				done()
			}
			if a.accountRev != nil {
				a.accountRev.Update(func(n uint64) uint64 { return n + 1 })
			}
			if a.rev != nil {
				a.rev.Update(func(n uint64) uint64 { return n + 1 })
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

// trackAccountAvatar fetches an avatar using a specific session's MediaManager
// so background accounts in the switcher never query the active account's server.
func (a *App) trackSessionAvatar(cx *core.Scope, sess *matrix.AccountSession, mxc func() id.ContentURIString, size int) *core.Resource[fetchedMedia] {
	return core.NewResource(
		cx,
		func() (matrix.MediaRef, bool) {
			u := mxc()
			if u == "" || sess == nil || sess.Service == nil {
				return matrix.MediaRef{}, false
			}
			ref := matrix.MediaRef{MXC: u, Use: matrix.MediaAvatar, Size: size}
			if mi := sess.Service.Media().Peek(ref); a.vectors.ready(mi) {
				return matrix.MediaRef{}, false
			}
			return ref, true
		},
		func(ctx context.Context, r matrix.MediaRef, _ core.ResourceInfo) (fetchedMedia, error) {
			mi, err := sess.Service.Media().Fetch(ctx, r)
			if err == nil && mi != nil && mi.SVG != nil {
				a.vectors.parse(mi)
			}
			return fetchedMedia{ref: r, media: mi}, err
		},
	)
}
