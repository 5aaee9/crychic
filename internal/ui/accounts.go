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
	"crychic/internal/mxrich"
	"crychic/internal/state"
)

type accountWorkspace struct {
	space, room, invite id.RoomID
	pane                string
	translatedRooms     map[id.RoomID]bool
	cancelLoginStart    context.CancelFunc
}

func newAccountWorkspace() *accountWorkspace {
	return &accountWorkspace{
		translatedRooms: make(map[id.RoomID]bool),
	}
}

func (a *App) accountPrefs() *config.AccountPrefsStore {
	if a.accountPrefsStore != nil {
		return a.accountPrefsStore
	}
	if a.prefsStore != nil {
		return config.NewAccountPrefsStore(nil, "", config.ExtractAccountPreferences(a.prefsStore.Get()))
	}
	return config.NewAccountPrefsStore(nil, "", config.DefaultAccountPreferences())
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
	if a.accounts != nil {
		return a.accounts.AccountCount()
	}
	if readAccount(a, func(st *state.Store) bool { return st.Account.LoggedIn }) {
		return 1
	}
	return 0
}

func (a *App) onlyLockedAccounts() bool {
	_ = a.accountRev.Get()
	return a.accounts != nil && !a.accounts.IsMigrating() && a.accounts.AccountCount() > 0 && a.accounts.ActiveSession() == nil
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

func (a *App) onAccountChanged(accountID string) {
	a.postToRoot(func(cx *core.Scope) {
		if a.accountRev != nil {
			a.accountRev.Update(func(n uint64) uint64 { return n + 1 })
		}
		if pending := a.accounts.PendingSession(); pending != nil && pending.ID == accountID {
			a.handlePendingStateChange(cx, pending)
			a.notifyStoreChange()
			return
		}
		if accountID == "" || accountID == a.activeAccountKey() {
			a.syncUIOnStateChange()
			a.notifyStoreChange()
		}
	})
}

// BindAccountManager attaches the multi-account backend once startup finishes.
func (a *App) BindAccountManager(mgr *matrix.AccountManager) {
	a.accounts = mgr
	if mgr == nil {
		return
	}
	mgr.SetNotificationHandler(a)
	mgr.SetOnSessionsReloaded(func() {
		a.postToRoot(func(*core.Scope) {
			if sess := mgr.ActiveSession(); sess != nil {
				a.rebindSessionInPlace(sess)
			}
			if a.accountRev != nil {
				a.accountRev.Update(func(n uint64) uint64 { return n + 1 })
			}
			a.notifyStoreChange()
		})
	})
	mgr.SetOnChange(a.onAccountChanged)
	mgr.SetOnActiveChanged(func(_, next string) {
		if next == "" {
			a.postToRoot(func(*core.Scope) {
				if mgr.ActiveSession() == nil && mgr.AccountCount() > 0 {
					a.resetAccountView()
					a.activeAccountID.Set("")
					a.notifyStoreChange()
				}
			})
			return
		}
		a.postToRoot(func(*core.Scope) {
			if mgr.ActiveAccountID() == next && a.activeAccountKey() != next {
				a.reconcileActiveSession()
			}
		})
	})
	mgr.SetOnSessionExpired(func(_ string, userID id.UserID) {
		// The account stays with its data; the status pane offers to sign in again.
		a.postToRoot(func(cx *core.Scope) {
			a.notifyStoreChange()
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
	if a.imagePackUploads != nil {
		a.imagePackUploads.Set(nil)
	}
	if a.activeAccountID != nil {
		a.activeAccountID.Set(sess.ID)
	}
	a.rebindSessionInPlace(sess)
	if restoreWorkspace {
		a.enterWorkspace(sess)
	} else if a.selectedSpace != nil && sess.Service != nil {
		a.selectedSpace.Set(sess.Service.ActiveSpace())
	}
}

func (a *App) rebindSessionInPlace(sess *matrix.AccountSession) {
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
	a.transcriptionCache = sess.Cache
	a.cancelTranscriptions()
	if a.transcriptionPrefs != nil {
		a.configureTranscriptionManager(a.transcriptionPrefs.GetUntracked())
	}
	for k := range a.transcriptions {
		delete(a.transcriptions, k)
	}

	if a.accountSnapshot != nil {
		a.subscribeAccountPrefs()
	}
	if a.previewURLEnabled != nil {
		a.previewURLEnabled.Set(a.serverCapabilities().PreviewURLEnabled)
	}
}

type accountPreferenceState struct {
	homeHideSpaceRooms         *core.Memo[bool]
	accountPrefsUnsub          func()
	accountEntryUnsub          func()
	accountSnapshot            *core.Signal[config.AccountPreferences]
	roomNotifyRev              *core.Signal[uint64]
	spaceSectionRev            *core.Signal[uint64]
	publicRoomSearchRev        *core.Signal[uint64]
	notifyPrefs                *core.Memo[config.NotificationPrefs]
	push                       pushRegistrations
	recentReactions            *core.Memo[[]string]
	presenceMode               *core.Memo[config.PresenceMode]
	autoAwayMinutes            *core.Memo[int]
	privateReadReceipts        *core.Memo[bool]
	ignoredMessagesMode        *core.Memo[config.IgnoredMessageMode]
	disableTypingNotifications *core.Memo[bool]
	disableURLPreviews         *core.Memo[bool]
	urlPreviewsInEncrypted     *core.Memo[bool]
	neverSendUnverified        *core.Memo[bool]
	directCalls                *core.Memo[config.DirectCallPrefs]
	roomFilter                 *core.Memo[config.RoomFilter]
	roomFilterOrder            *core.Memo[[]string]
	roomSort                   *core.Memo[config.RoomSort]
	roomCollapsed              *core.Memo[bool]
	unjoinedCollapsed          *core.Memo[bool]
	lowPrioCollapsed           *core.Memo[bool]
	leftRoomsCollapsed         *core.Memo[bool]
	collapsedSubSpaces         *core.Memo[[]string]
	collapsedTags              *core.Memo[[]string]
}

func (a *App) initAccountPrefs(cx *core.Scope) {
	a.accountSnapshot = core.NewSignalFunc(cx, config.AccountPreferences{}, nil)
	a.roomNotifyRev = core.NewSignal(cx, uint64(0))
	a.spaceSectionRev = core.NewSignal(cx, uint64(0))
	a.publicRoomSearchRev = core.NewSignal(cx, uint64(0))
	a.subscribeAccountPrefs()
	cx.Cleanup(func() {
		a.accountPrefsUnsub()
		if a.accountEntryUnsub != nil {
			a.accountEntryUnsub()
		}
	})
	a.notifyPrefs = core.NewMemoFunc(cx, func() config.NotificationPrefs { return a.accountSnapshot.Get().Notifications }, notificationPrefsEqual)
	a.recentReactions = core.NewMemoFunc(cx, func() []string { return a.accountSnapshot.Get().RecentReactions }, slices.Equal[[]string])
	a.presenceMode = core.NewMemo(cx, func() config.PresenceMode { return a.accountSnapshot.Get().PresenceMode })
	a.autoAwayMinutes = core.NewMemo(cx, func() int { return a.accountSnapshot.Get().AutoAwayMinutes })
	a.privateReadReceipts = core.NewMemo(cx, func() bool { return a.accountSnapshot.Get().PrivateReadReceipts })
	a.ignoredMessagesMode = core.NewMemo(cx, func() config.IgnoredMessageMode { return a.accountSnapshot.Get().IgnoredMessages })
	a.disableTypingNotifications = core.NewMemo(cx, func() bool { return a.accountSnapshot.Get().DisableTypingNotifications })
	a.disableURLPreviews = core.NewMemo(cx, func() bool { return a.accountSnapshot.Get().DisableURLPreviews })
	a.urlPreviewsInEncrypted = core.NewMemo(cx, func() bool { return a.accountSnapshot.Get().URLPreviewsInEncrypted })
	a.neverSendUnverified = core.NewMemo(cx, func() bool { return a.accountSnapshot.Get().NeverSendToUnverifiedDevices })
	a.directCalls = core.NewMemo(cx, func() config.DirectCallPrefs { return a.accountSnapshot.Get().DirectCalls })
	a.homeHideSpaceRooms = core.NewMemo(cx, func() bool { return a.accountSnapshot.Get().HomeHideSpaceRooms })
	a.roomFilter = core.NewMemo(cx, func() config.RoomFilter { return a.accountSnapshot.Get().RoomFilter })
	a.roomFilterOrder = core.NewMemoFunc(cx, func() []string { return a.accountSnapshot.Get().RoomFilterOrder }, slices.Equal)
	a.roomSort = core.NewMemo(cx, func() config.RoomSort { return a.accountSnapshot.Get().RoomSort })
	spaceSection := func() config.SpaceSectionPrefs {
		if a.spaceSectionRev != nil {
			_ = a.spaceSectionRev.Get()
		}
		var sid id.RoomID
		if a.selectedSpace != nil {
			sid = a.selectedSpace.Get()
		}
		return a.accountPrefs().SpaceSection(string(sid))
	}
	a.roomCollapsed = core.NewMemo(cx, func() bool { return spaceSection().RoomsCollapsed })
	a.unjoinedCollapsed = core.NewMemo(cx, func() bool { return !spaceSection().NotJoinedExpanded })
	a.lowPrioCollapsed = core.NewMemo(cx, func() bool { return spaceSection().LowPriorityCollapsed })
	a.leftRoomsCollapsed = core.NewMemo(cx, func() bool { return !spaceSection().LeftRoomsExpanded })
	a.collapsedSubSpaces = core.NewMemoFunc(cx, func() []string { return spaceSection().CollapsedSubSpaces }, slices.Equal[[]string])
	a.collapsedTags = core.NewMemoFunc(cx, func() []string { return spaceSection().CollapsedTags }, slices.Equal[[]string])
}

func (a *App) subscribeAccountPrefs() {
	if a.accountPrefsUnsub != nil {
		a.accountPrefsUnsub()
	}
	if a.accountEntryUnsub != nil {
		a.accountEntryUnsub()
	}
	ps := a.accountPrefs()
	a.accountPrefsUnsub = ps.Subscribe(func(config.AccountPreferences) {
		a.postToRoot(func(*core.Scope) {
			// A queued notification can outlive its account or arrive after a newer save.
			if a.accountPrefsStore == ps {
				a.publishAccountPrefs(ps.Get())
			}
		})
	})
	a.accountEntryUnsub = ps.SubscribeEntry(func(key string) {
		a.postToRoot(func(*core.Scope) {
			if a.accountPrefsStore == ps {
				a.publishAccountEntry(key)
			}
		})
	})
	a.publishAccountPrefs(ps.Get())
	a.publishAccountEntry(config.SettingNotificationRooms)
	a.publishAccountEntry(config.SettingSpaceSections)
	a.publishAccountEntry(config.SettingTranslationRooms)
	a.publishAccountEntry(config.SettingPublicRoomSearchRooms)
}

func (a *App) publishAccountEntry(key string) {
	switch key {
	case config.SettingNotificationRooms:
		if a.roomNotifyRev != nil {
			a.roomNotifyRev.Update(func(n uint64) uint64 { return n + 1 })
		}
	case config.SettingSpaceSections:
		if a.spaceSectionRev != nil {
			a.spaceSectionRev.Update(func(n uint64) uint64 { return n + 1 })
		}
	case config.SettingPublicRoomSearchRooms:
		if a.publicRoomSearchRev != nil {
			a.publicRoomSearchRev.Update(func(n uint64) uint64 { return n + 1 })
		}
	case config.SettingTranslationRooms:
		if a.translationPrefs != nil {
			rooms := a.accountPrefs().TranslationRooms()
			effective := a.translationPrefs.GetUntracked()
			if !maps.Equal(effective.Rooms, rooms) {
				effective.Rooms = rooms
				a.translationPrefs.Set(effective)
			}
		}
	}
}

func (a *App) saveAccountPrefs(change func(*config.AccountPreferences)) {
	next := a.accountPrefs().Save(change)
	if a.accountSnapshot != nil {
		a.publishAccountPrefs(next)
	}
}

func (a *App) publishAccountPrefs(next config.AccountPreferences) {
	prev := a.accountSnapshot.GetUntracked()
	a.accountSnapshot.Set(next)
	if prev.DisableURLPreviews != next.DisableURLPreviews || prev.URLPreviewsInEncrypted != next.URLPreviewsInEncrypted {
		a.notifyStoreChange()
	}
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
		if !a.isReadOnlyRoom(w.room) {
			a.composerDrafts.Set(accountTarget{accountID: accountID, composerTarget: composerTarget{Room: w.room}}, a.composer.draft.GetUntracked())
		}
		a.chatView.SnapshotAndLeaveRoom(w.room, "")
		if a.previewFor(w.room) != nil {
			w.room = ""
			a.setPreview(nil)
		}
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
	a.accountWorkspace = w
	a.cancelOpenRoom()
	a.roomTranslateSession.Set(w.translatedRooms)
	a.selectedSpace.Set(w.space)
	a.selectedInvite.Set(w.invite)
	a.rightPane.Set(w.pane)
	a.selectedRoom.Set(w.room)
	a.composer.clearDraftTranslation()
	var draft mxrich.Draft
	if w.room != "" && !a.isLeftRoom(w.room) {
		draft = a.composerDrafts.GetUntracked(accountTarget{accountID: sess.ID, composerTarget: composerTarget{Room: w.room}})
	}
	a.composer.setDraft(draft)
	a.composer.replyTo.Set(nil)
	a.composer.editing.Set(nil)
	a.threadComposer.clearDraftTranslation()
	a.threadComposer.clearDraft()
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
	a.batchDelete.Set(batchDeleteProgress{})
	if a.threadRoot != nil {
		a.threadRoot.Set("")
	}
	if a.rightPopup != nil {
		a.rightPopup.Set("")
	}
	a.modalState = newModalState(a.rootCx)
	a.modalRev.Update(func(n uint64) uint64 { return n + 1 })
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
	if a.cancelLoginStart != nil || a.addingAccount.GetUntracked() || a.loggingOut.GetUntracked() {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancelLoginStart = cancel
	go func() {
		pending, err := a.accounts.BeginAddAccount(ctx)
		a.postToRoot(func(rootCx *core.Scope) {
			if ctx.Err() != nil {
				if pending != nil {
					go a.accounts.CancelPendingSession(context.Background(), pending)
				}
				return
			}
			cancel()
			a.cancelLoginStart = nil
			if a.accounts.PendingSession() != pending {
				return
			}
			if err != nil {
				a.showErrorToast(err, formatMatrixError(locales.For(rootCx), err))
				return
			}
			a.closeThread()
			if room := a.selectedRoom.GetUntracked(); room != "" {
				a.chatView.SnapshotAndLeaveRoom(room, "")
			}
			a.resetAccountView()
			a.SetLoginSessionError(nil)
			a.addingAccount.Set(true)
			a.accountRev.Update(func(n uint64) uint64 { return n + 1 })
			a.notifyStoreChange()
		})
	}()
}

// cancelAddAccount leaves the add-account flow and discards the uncommitted
// temporary session, returning to the previously active account.
func (a *App) cancelAddAccount(done func()) {
	if a.cancelLoginStart != nil {
		a.cancelLoginStart()
		a.cancelLoginStart = nil
	}
	if a.addingAccount != nil {
		a.addingAccount.Set(false)
	}
	if a.accounts == nil {
		if done != nil {
			done()
		}
		return
	}
	pending := a.accounts.PendingSession()
	go func() {
		_ = a.accounts.CancelPendingSession(context.Background(), pending)
		a.postToRoot(func(*core.Scope) {
			if a.accountRev != nil {
				a.accountRev.Update(func(n uint64) uint64 { return n + 1 })
			}
			a.notifyStoreChange()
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
	if a.accounts == nil || pending == nil || a.pendingCommitBusy || a.authSession() != pending {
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
			_ = a.accounts.CancelPendingSession(context.Background(), pending)
			if adding || a.accounts.AccountCount() == 0 {
				a.ensureLoginSession()
			}
			a.postToRoot(func(*core.Scope) {
				a.pendingCommitBusy = false
				if a.accountRev != nil {
					a.accountRev.Update(func(n uint64) uint64 { return n + 1 })
				}
				a.notifyStoreChange()
			})
		}()
		return
	}
	if !acc.Verified {
		return
	}
	a.pendingCommitBusy = true
	sess, err := a.accounts.CommitPendingSession(pending)
	a.pendingCommitBusy = false
	if err != nil {
		if errors.Is(err, matrix.ErrDuplicateAccount) {
			a.showToast(locales.AccountDuplicateToast(cx, string(acc.UserID)))
			a.cancelAddAccount(nil)
		} else if !errors.Is(err, matrix.ErrPendingAccountNotReady) {
			a.showErrorToast(err, formatMatrixError(locales.For(cx), err))
		}
		return
	}
	if a.addingAccount != nil {
		a.addingAccount.Set(false)
	}
	a.activateSession(sess)
}

func (a *App) activateSession(sess *matrix.AccountSession) {
	if prev := a.activeAccountKey(); prev != sess.ID {
		if a.cancelLoginStart != nil {
			a.cancelAddAccount(nil)
		}
		if a.accounts.Session(prev) != nil {
			a.leaveWorkspace(prev)
		} else {
			a.dropAccountDrafts(prev)
		}
	}
	a.resetAccountView()
	a.chatView.ResetForAccountSwitch()
	a.bindSession(sess, true)
	if a.accountRev != nil {
		a.accountRev.Update(func(n uint64) uint64 { return n + 1 })
	}
	a.notifyStoreChange()
}

func (a *App) reconcileActiveSession() {
	if next := a.accounts.ActiveSession(); next != nil {
		if prev := a.activeAccountKey(); prev != next.ID {
			a.activateSession(next)
		}
		return
	}
	if a.accounts.AccountCount() != 0 {
		return
	}
	// No signed-in accounts remain: prepare a fresh login session.
	if a.addingAccount != nil {
		a.addingAccount.Set(false)
	}
	go func() {
		pending := a.ensureLoginSession()
		a.postToRoot(func(*core.Scope) { a.activateLoginSession(pending) })
	}()
}

// activateLoginSession shows pending unless it was replaced or an account
// signed in meanwhile.
func (a *App) activateLoginSession(pending *matrix.AccountSession) {
	if pending != nil && a.accounts.ActiveSession() == nil && a.accounts.PendingSession() == pending {
		a.activateSession(pending)
	}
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
	if a.cancelLoginStart != nil {
		a.cancelAddAccount(nil)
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
		current := a.accounts.PendingSession()
		go func() {
			_ = a.accounts.CancelPendingSession(context.Background(), current)
			pending := a.ensureLoginSession()
			a.postToRoot(func(rootCx *core.Scope) {
				a.loggingOut.Set(false)
				a.activateLoginSession(pending)
				if done != nil {
					done()
				}
				a.notifyStoreChange()
				a.showToast(locales.CommonLoggedOut(rootCx))
			})
		}()
		return
	}
	a.loggingOut.Set(true)
	go func() {
		_, err := a.accounts.LogoutAccount(context.Background(), accountID)
		removed := err == nil || !a.accounts.HasAccount(accountID)
		var pending *matrix.AccountSession
		if a.accounts.AccountCount() == 0 {
			pending = a.ensureLoginSession()
		}
		a.postToRoot(func(rootCx *core.Scope) {
			a.loggingOut.Set(false)
			if removed {
				delete(a.workspaces, accountID)
				a.dropAccountDrafts(accountID)
				a.activateLoginSession(pending)
				if a.accounts.ActiveSession() != nil {
					a.reconcileActiveSession()
				}
				if done != nil {
					done()
				}
			}
			if err != nil {
				a.showErrorToast(err, formatMatrixError(locales.For(rootCx), err))
				return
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
		global.Rooms = ap.TranslationRooms()
	}
	return global
}
