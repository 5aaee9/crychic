// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/rs/zerolog"
	"go.mau.fi/util/dbutil"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/id"

	"crychic/internal/cache"
	"crychic/internal/config"
	"crychic/internal/config/configtest"
	"crychic/internal/custody"
	"crychic/internal/matrix"
	"crychic/internal/mxrich"
	"crychic/internal/secretstore"
	"crychic/internal/secretstore/secretstoretest"
	"crychic/internal/state"
	"crychic/internal/theme"
)

func newSingleAccountTestSession(t *testing.T, a *App, store *cache.Store, secrets secretstore.Store) *matrix.AccountSession {
	t.Helper()
	dirs := config.Dirs{Data: t.TempDir()}
	svc, err := matrix.NewService(dirs, zerolog.Nop(), a.store, store, a.NotifyStateChanged, secrets)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Stop)
	prefs := a.accountPrefs()
	svc.SetAccountPrefsStore(prefs)
	svc.SetNotificationHandler(a)
	return &matrix.AccountSession{Dirs: dirs, Store: a.store, Prefs: prefs, Cache: store, Service: svc}
}

func newMultiAccountTestApp(t *testing.T) (*App, *matrix.AccountManager, *matrix.AccountSession, *matrix.AccountSession, *nsgotest.App) {
	t.Helper()
	return newMultiAccountTestAppWith(t, &secretstoretest.Memory{})
}

func newMultiAccountTestAppWith(t *testing.T, secrets secretstore.Store, opts ...nsgotest.Option) (*App, *matrix.AccountManager, *matrix.AccountSession, *matrix.AccountSession, *nsgotest.App) {
	t.Helper()
	dirs := config.Dirs{Config: t.TempDir(), Data: t.TempDir(), Cache: t.TempDir(), Logs: t.TempDir()}
	if err := config.EnsureDirs(dirs); err != nil {
		t.Fatal(err)
	}
	prefs := config.DefaultPreferences()
	prefsStore := configtest.PrefsStore(t, dirs.Config, prefs)
	mgr := matrix.NewAccountManager(dirs, prefsStore, zerolog.Nop(), secrets)
	t.Cleanup(mgr.FlushAndStop)

	if err := mgr.LoadLocal(t.Context()); err != nil {
		t.Fatal(err)
	}

	addAccount := func(user id.UserID, display string, roomID id.RoomID, roomName string) *matrix.AccountSession {
		sess, err := mgr.BeginAddAccount(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		sess.Store.WithLock(func(st *state.Store) {
			st.Account.Initialized = true
			st.Account.LoggedIn = true
			st.Account.Verified = true
			st.Account.UserID = user
			st.Account.DisplayName = display
			st.Account.HomeserverURL = "https://example.org"
			st.Account.SyncStatus = "ok"
			st.Rooms[roomID] = &state.Room{
				ID:   roomID,
				Name: roomName,
				Abbr: state.AbbrFor(roomName),
			}
			st.UpsertMessageLocked(roomID, &state.Message{
				EventID:    id.EventID("$m-" + roomName),
				RoomID:     roomID,
				Sender:     "@other:example.org",
				SenderName: "Other",
				Body:       "Hello in " + roomName,
				Timestamp:  time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC),
			})
		})
		committed, err := mgr.CommitPendingAccount()
		if err != nil {
			t.Fatal(err)
		}
		return committed
	}

	sessA := addAccount("@alice:example.org", "Alice", "!alpha:example.org", "Alpha Room")
	sessB := addAccount("@bob:example.org", "Bob", "!beta:example.org", "Beta Room")
	// Start on Alice so both accounts are loaded and Alice is active.
	if _, err := mgr.SwitchAccount(sessA.ID); err != nil {
		t.Fatal(err)
	}

	a := NewApp(dirs, prefsStore, sessA.Store)
	a.BindAccountManager(mgr)
	drv := nsgotest.Start(t, a.Root, append([]nsgotest.Option{nsgotest.Size(1100, 720)}, opts...)...)
	drv.Settle()
	return a, mgr, sessA, sessB, drv
}

func TestMultiAccountSwitchDiscardsLinkConfirmation(t *testing.T) {
	a, _, alice, bob, drv := newMultiAccountTestApp(t)
	link := linkConfirm{Shown: "https://example.org", URL: "https://other.example.org"}
	a.openLinkConfirm(link)
	drv.Settle()
	drv.Find("text:" + link.URL)
	for _, session := range []*matrix.AccountSession{bob, alice} {
		if !a.switchAccount(session.ID) {
			t.Fatal("switch failed")
		}
		drv.Settle()
		if a.hasModal("link-confirm") || slices.Contains(drv.Texts(), link.URL) {
			t.Fatal("link confirmation survived account switch")
		}
	}
	a.openLinkConfirm(link)
	drv.Settle()
	drv.Find("text:" + link.URL)
}

func TestMultiAccountPreferencesFollowActiveStore(t *testing.T) {
	a, _, alice, bob, drv := newMultiAccountTestApp(t)
	alice.Prefs.Update(func(p *config.AccountPreferences) {
		p.Notifications.Sound = false
		p.PrivateReadReceipts = true
	})
	if !a.switchAccount(bob.ID) {
		t.Fatal("switch to Bob failed")
	}
	drv.Settle()
	if !a.notifyPrefs.Get().Sound || a.privateReadReceipts.Get() {
		t.Fatal("queued Alice preferences reached Bob")
	}
	bob.Prefs.Update(func(p *config.AccountPreferences) {
		p.RoomSort = config.RoomSortName
	})
	bob.Prefs.SetTranslationRoom("!beta:example.org", config.RoomTranslationPrefs{AutoTranslate: true})
	drv.Settle()
	if a.roomSort.Get() != config.RoomSortName || !a.translationPrefs.Get().Rooms["!beta:example.org"].AutoTranslate {
		t.Fatal("active store changes did not reach the workspace")
	}
	if !a.switchAccount(alice.ID) {
		t.Fatal("switch back failed")
	}
	if a.notifyPrefs.Get().Sound || !a.privateReadReceipts.Get() || len(a.translationPrefs.Get().Rooms) != 0 {
		t.Fatal("Alice preferences not restored synchronously")
	}
}

func TestMultiAccountScheduledEditDoesNotRestoreIntoNewAccount(t *testing.T) {
	a, _, _, bob, drv := newMultiAccountTestApp(t)
	release := make(chan struct{})
	a.scheduledActionFn = func(context.Context, scheduledAction, id.RoomID, id.DelayID) error {
		<-release
		return nil
	}
	busy := core.NewSignal[id.DelayID](a.rootCx, "")
	a.runScheduledAction(a.rootCx, scheduledCancel, "!room:example.org", "delay", busy, func() { a.composer.setText("Alice's scheduled message") })
	switched := a.switchAccount(bob.ID)
	a.composer.setText("Bob's draft")
	close(release)
	if !switched {
		t.Fatal("switch failed")
	}
	waitUntil(t, drv, "scheduled cancel", func() bool { return busy.GetUntracked() == "" })
	if got := a.composer.markdownUntracked(); got != "Bob's draft" {
		t.Fatalf("draft overwritten: %q", got)
	}
}

func TestMultiAccountGalleryCompletesInOriginalWorkspace(t *testing.T) {
	a, _, alice, bob, drv := newMultiAccountTestApp(t)
	drv.Press("text:Alpha Room")
	drv.Advance(roomOpenHoldMax)
	drv.Settle()
	target := a.composerTargetOf(a.composer)
	addReadyFile(a, target, "first")
	addReadyFile(a, target, "second")
	rec := &composerRecorder{calls: make(chan composerSendCall, 1), results: make(chan error, 1)}
	a.composerSendHook = rec
	a.composer.setText("caption")
	a.setGalleryMode(target, gallerySelected)
	a.sendComposer(a.rootCx, a.composer, true, func(id.RoomID) { t.Error("inactive account took focus") })
	rec.next(t)
	if !a.switchAccount(bob.ID) {
		t.Fatal("switch to Bob failed")
	}
	a.saveComposerDraft(composerTarget{Room: target.Room}, mxrich.MarkdownDraft("caption"))
	a.setGalleryMode(target, gallerySelected)
	rec.results <- nil
	waitUntil(t, drv, "gallery completion", func() bool { return a.galleryModes.Get(accountTarget{alice.ID, target}) == galleryOff })
	if a.composerDraft(composerTarget{Room: target.Room}).MarkdownText() != "caption" || a.galleryMode(target) != gallerySelected {
		t.Fatal("Alice's send changed Bob's draft or gallery")
	}
	if !a.switchAccount(alice.ID) || a.composer.markdownUntracked() != "" {
		t.Fatal("sent caption restored as draft")
	}
}

func TestMultiAccountManagerSwitchPreservesDraft(t *testing.T) {
	a, mgr, alice, bob, drv := newMultiAccountTestApp(t)
	drv.Press("text:Alpha Room")
	drv.Advance(roomOpenHoldMax)
	drv.Settle()
	a.composer.setText("alice draft")
	if _, err := mgr.SwitchAccount(bob.ID); err != nil {
		t.Fatal(err)
	}
	drv.Settle()
	if a.store != bob.Store || a.composer.markdownUntracked() != "" {
		t.Fatal("manager switch did not isolate Bob's workspace")
	}
	if !a.switchAccount(alice.ID) {
		t.Fatal("switch back failed")
	}
	if got := a.composer.markdownUntracked(); got != "alice draft" {
		t.Fatalf("restored draft: %q", got)
	}
	a.composer.setText("updated draft")
	drv.Settle()
	if got := a.composer.markdownUntracked(); got != "updated draft" {
		t.Fatalf("queued activation replaced draft: %q", got)
	}
}

func TestMultiAccountSwitcherSwitchesAndIsolatesState(t *testing.T) {
	a, _, sessA, sessB, drv := newMultiAccountTestApp(t)

	// Mark Bob's room with an unread highlight so the switcher shows an unread badge.
	sessB.Store.WithLock(func(st *state.Store) {
		st.Rooms["!beta:example.org"].UnreadHighlights = 2
		st.Rooms["!beta:example.org"].UnreadNotifs = 2
	})
	a.onAccountChanged(sessB.ID)
	drv.Settle()

	// Alice is active: Alpha Room is visible, unread badge for Bob appears on switcher trigger.
	drv.Find("text:Alpha Room")
	drv.Find("id:account-switcher-unread-badge >> text:2")

	// Open Alpha Room and type an unsent draft; also set Alice's room sort to Name.
	// The rooms never load here, so each opens once the hold runs out.
	drv.Press("text:Alpha Room")
	drv.Advance(roomOpenHoldMax)
	drv.Settle()
	a.composer.setText("draft for alice")
	a.setRoomSort(config.RoomSortName)
	a.setPrivateReadReceipts(true)
	drv.Settle()

	// Open switcher popover and switch to Bob.
	drv.Press("id:account-switcher-trigger")
	drv.Settle()
	drv.Find("id:account-switcher-popover")
	drv.Find("id:account-switcher-popover >> text:@alice:example.org")
	drv.Find("id:account-switcher-popover >> text:@bob:example.org")
	drv.Find("id:account-switcher-popover >> text:2")

	drv.Press("id:account-switcher-row-" + sessB.ID)
	drv.Settle()

	if got := a.activeAccountKey(); got != sessB.ID {
		t.Fatalf("activeAccountKey = %q, want %q", got, sessB.ID)
	}
	drv.Find("text:Beta Room")
	if a.roomSort.Get() != config.RoomSortActivity {
		t.Fatalf("Bob roomSort = %q, want default activity", a.roomSort.Get())
	}
	if a.privateReadReceipts.Get() {
		t.Fatal("Bob inherited Alice's PrivateReadReceipts")
	}
	if got := a.composer.markdown(); got != "" {
		t.Fatalf("Bob inherited Alice's draft: %q", got)
	}

	// Open Beta Room and write Bob's draft.
	drv.Press("text:Beta Room")
	drv.Advance(roomOpenHoldMax)
	drv.Settle()
	a.composer.setText("draft for bob")
	drv.Settle()

	// Switch back to Alice: Alpha Room, draft, sort, and privacy prefs restore cleanly.
	drv.Press("id:account-switcher-trigger")
	drv.Settle()
	drv.Press("id:account-switcher-row-" + sessA.ID)
	drv.Settle()

	if got := a.activeAccountKey(); got != sessA.ID {
		t.Fatalf("activeAccountKey = %q, want %q", got, sessA.ID)
	}
	if got := a.selectedRoom.Get(); got != "!alpha:example.org" {
		t.Fatalf("selectedRoom = %q, want !alpha:example.org", got)
	}
	if got := a.composer.markdown(); got != "draft for alice" {
		t.Fatalf("Alice draft = %q, want %q", got, "draft for alice")
	}
	if a.roomSort.Get() != config.RoomSortName {
		t.Fatalf("Alice roomSort = %q, want name", a.roomSort.Get())
	}
	if !a.privateReadReceipts.Get() {
		t.Fatal("Alice PrivateReadReceipts was not restored")
	}

	// Right-click on the account switcher trigger still opens the account context menu.
	drv.RightClick("id:account-switcher-trigger")
	drv.Settle()
	drv.Find("text:Copy Matrix ID")
}

func TestMultiAccountThreadDraftStaysWithWorkspace(t *testing.T) {
	a, _, alice, bob, drv := newMultiAccountTestApp(t)
	drv.Press("text:Alpha Room")
	drv.Advance(roomOpenHoldMax)
	drv.Settle()
	target := composerTarget{Room: a.selectedRoom.GetUntracked(), Thread: "$m-Alpha Room"}
	a.threadRoot.Set(target.Thread)
	a.rightPane.Set("thread")
	a.threadComposer.setText("unfinished reply")
	a.roomTranslateSession.Set(map[id.RoomID]bool{target.Room: true})
	if !a.switchAccount(bob.ID) {
		t.Fatal("switch to Bob failed")
	}
	drv.Settle()
	if a.threadComposer.markdownUntracked() != "" || !a.composerDraft(target).IsEmpty() || a.roomTranslateSession.GetUntracked()[target.Room] || a.rightPane.GetUntracked() == "thread" {
		t.Fatal("Bob inherited Alice's thread or translation state")
	}
	a.saveComposerDraft(target, mxrich.MarkdownDraft("Bob's reply"))
	if !a.switchAccount(alice.ID) {
		t.Fatal("switch to Alice failed")
	}
	drv.Settle()
	if a.composerDraft(target).MarkdownText() != "unfinished reply" || !a.roomTranslateSession.GetUntracked()[target.Room] {
		t.Fatal("Alice lost her unfinished thread reply or translation state")
	}
}

func TestMultiAccountAddAccountAndCancelDiscardsPending(t *testing.T) {
	a, mgr, sessA, _, drv := newMultiAccountTestApp(t)

	drv.Press("id:account-switcher-trigger")
	drv.Settle()
	drv.Press("id:account-switcher-add")
	waitUntil(t, drv, "addingAccount becomes true", func() bool {
		return a.addingAccount.Get() && mgr.PendingSession() != nil
	})

	drv.Find("id:login-back-button")
	drv.Find("text:Add account")

	// Back cancels add-account, removes the pending session, and returns to Alice.
	drv.Press("id:login-back-button")
	waitUntil(t, drv, "pending session discarded and workspace restored", func() bool {
		return !a.addingAccount.Get() && mgr.PendingSession() == nil
	})
	if got := a.activeAccountKey(); got != sessA.ID {
		t.Fatalf("activeAccountKey = %q, want %q", got, sessA.ID)
	}
	drv.Find("text:Alpha Room")
}

type slowDeleteSecrets struct {
	secretstoretest.Memory
	deleting chan struct{}
	release  <-chan struct{}
}

func (s *slowDeleteSecrets) Delete(key string) error {
	select {
	case s.deleting <- struct{}{}:
	case <-s.release:
	}
	<-s.release
	return s.Memory.Delete(key)
}

func TestMultiAccountRestartAddWhileCanceling(t *testing.T) {
	ctx, release := context.WithCancel(t.Context())
	defer release()
	keys := &slowDeleteSecrets{deleting: make(chan struct{}), release: ctx.Done()}
	a, mgr, alice, _, drv := newMultiAccountTestAppWith(t, keys)
	start := func() {
		drv.Press("id:account-switcher-trigger")
		drv.Settle()
		drv.Press("id:account-switcher-add")
	}
	start()
	waitUntil(t, drv, "first login", func() bool { return a.addingAccount.Get() && mgr.PendingSession() != nil })
	first := mgr.PendingSession()
	drv.Press("id:login-back-button")
	select {
	case <-keys.deleting:
	case <-time.After(uiWaitLimit):
		t.Fatal("cancel did not start removing the first session")
	}
	drv.Settle()
	start()
	release()

	waitUntil(t, drv, "new login after cancellation", func() bool {
		pending := mgr.PendingSession()
		return a.addingAccount.Get() && pending != nil && pending != first
	})
	second := mgr.PendingSession()
	drv.Settle()
	drv.Find("id:login-back-button")
	if second == nil || mgr.PendingSession() != second || a.authSession() != second || mgr.ActiveSession() != alice {
		t.Fatal("previous cancellation displaced the new login or the signed-in account")
	}
}

func TestMultiAccountDuplicateLoginRejected(t *testing.T) {
	a, mgr, sessA, _, drv := newMultiAccountTestApp(t)

	drv.Press("id:account-switcher-trigger")
	drv.Settle()
	drv.Press("id:account-switcher-add")
	waitUntil(t, drv, "pending session ready", func() bool {
		return a.addingAccount.Get() && mgr.PendingSession() != nil
	})

	// Simulate signing in with an already signed-in UserID on the pending session.
	pending := mgr.PendingSession()
	pending.Store.WithLock(func(st *state.Store) {
		st.Account.LoggedIn = true
		st.Account.UserID = "@alice:example.org"
	})
	a.handlePendingStateChange(a.rootCx, pending)

	waitUntil(t, drv, "duplicate pending session replaced", func() bool {
		cur := mgr.PendingSession()
		return !a.pendingCommitBusy && cur != nil && cur.ID != pending.ID
	})
	if mgr.AccountCount() != 2 {
		t.Fatalf("AccountCount = %d, want 2", mgr.AccountCount())
	}
	if a.activeAccountKey() != sessA.ID {
		t.Fatalf("activeAccountKey = %q, want %q", a.activeAccountKey(), sessA.ID)
	}
}

func confirmMultiAccountLogout(t *testing.T, a *App, drv *nsgotest.App) {
	t.Helper()
	drv.Press("id:account-switcher-trigger")
	drv.Settle()
	drv.Press("id:account-switcher-logout")
	drv.Settle()
	drv.Press("id:logout-confirm")
	waitUntil(t, drv, "logout result", func() bool { return !a.loggingOut.Get() })
	drv.Settle()
}

func TestMultiAccountLogoutRegistryFailureKeepsWorkspace(t *testing.T) {
	a, mgr, alice, _, drv := newMultiAccountTestApp(t)
	drv.Press("text:Alpha Room")
	drv.Advance(roomOpenHoldMax)
	drv.Settle()
	a.composer.setText("unfinished message")
	thread := composerTarget{Room: "!alpha:example.org", Thread: "$m-Alpha Room"}
	a.saveComposerDraft(thread, mxrich.MarkdownDraft("unfinished reply"))
	if err := a.prefsStore.DB().Close(); err != nil {
		t.Fatal(err)
	}

	confirmMultiAccountLogout(t, a, drv)
	if mgr.AccountCount() != 2 || mgr.ActiveSession() != alice || a.activeAccountKey() != alice.ID {
		t.Fatal("failed logout changed the signed-in account")
	}
	if a.selectedRoom.Get() != thread.Room || a.composer.markdown() != "unfinished message" {
		t.Error("failed logout changed Alice's room or open draft")
	}
	if got := a.composerDraft(thread).MarkdownText(); got != "unfinished reply" {
		t.Errorf("saved thread draft after failed logout = %q", got)
	}
	if got := a.toastText.Get(); got == "" || got == "Logged out" {
		t.Errorf("logout feedback = %q, want a registry error", got)
	}
}

func TestMultiAccountLogoutReportsCleanupFailure(t *testing.T) {
	a, mgr, alice, bob, drv := newMultiAccountTestApp(t)
	// Keep settings.db writable but prevent removal of the account directory.
	parent := filepath.Dir(alice.Dirs.Config)
	if err := os.Chmod(parent, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(parent, 0o700); err != nil {
			t.Error(err)
		}
	})
	if err := os.Mkdir(filepath.Join(parent, "probe"), 0o700); err == nil {
		t.Skip("directory permissions do not restrict this test process")
	}

	confirmMultiAccountLogout(t, a, drv)
	if mgr.AccountCount() != 1 || mgr.Session(alice.ID) != nil || a.activeAccountKey() != bob.ID {
		t.Fatal("cleanup failure must not undo account removal")
	}
	drv.Find("text:Beta Room")
	if _, err := os.Stat(alice.Dirs.Config); err != nil {
		t.Fatalf("expected Alice's directory to remain after failed cleanup: %v", err)
	}
	if got := a.toastText.Get(); got == "" || got == "Logged out" {
		t.Errorf("logout feedback = %q, want a cleanup error", got)
	}
}

func TestMultiAccountLogoutSwitchesToRemainingAndThenLogin(t *testing.T) {
	a, mgr, _, sessB, drv := newMultiAccountTestApp(t)

	// Open switcher and confirm logging Alice out of this device.
	drv.Press("id:account-switcher-trigger")
	drv.Settle()
	drv.Press("id:account-switcher-logout")
	drv.Settle()
	drv.Find("id:logout-account-pill")
	drv.Find("text:Log out \uFFFC from this device?")
	drv.Press("id:logout-cancel")
	drv.Settle()
	if a.hasModal("logout") || mgr.AccountCount() != 2 {
		t.Fatal("cancelling logout should keep the account signed in")
	}
	drv.Press("id:account-switcher-trigger")
	drv.Settle()
	drv.Press("id:account-switcher-logout")
	drv.Settle()
	drv.Press("id:logout-confirm")

	waitUntil(t, drv, "switched to Bob after Alice logged out", func() bool {
		return !a.loggingOut.Get() && a.activeAccountKey() == sessB.ID && mgr.AccountCount() == 1
	})
	drv.Find("text:Beta Room")

	a.saveComposerDraft(composerTarget{Room: "!beta:example.org"}, mxrich.MarkdownDraft("private draft"))
	// Log out Bob (the last account) -> transitions to login view with fresh pending session.
	drv.Press("id:account-switcher-trigger")
	drv.Settle()
	drv.Press("id:account-switcher-logout")
	drv.Settle()
	drv.Press("id:logout-confirm")

	waitUntil(t, drv, "all accounts logged out and login screen shown", func() bool {
		return !a.loggingOut.Get() && mgr.AccountCount() == 0 && mgr.PendingSession() != nil
	})
	drv.Find("text:Choose a Homeserver")
	if len(a.composerDrafts.Keys()) != 0 || len(a.workspaces) != 0 {
		t.Fatal("login retained signed-out workspaces")
	}
}

func TestSettingsLogoutConfirmsAccountFromThisDevice(t *testing.T) {
	a, mgr, _, sessB, drv := newMultiAccountTestApp(t)

	a.openSettingsTab("general")
	drv.Settle()
	drv.Press(`role:dialog >> text:"Log Out"`)
	drv.Settle()
	pill := drv.Find("id:logout-account-pill")
	desc := drv.Find("text:Log out \uFFFC from this device?")
	pillX, descX := pill.Bounds().Origin.X, desc.Bounds().Origin.X
	if pillX <= descX {
		t.Fatal("account pill should stay inline after the leading text")
	}
	a.onAccountChanged(mgr.ActiveAccountID())
	drv.Settle()
	if got := drv.Find("id:logout-account-pill").Bounds().Origin.X; got != pillX {
		t.Fatalf("account pill moved from %.1f to %.1f after account refresh", pillX, got)
	}
	if got := drv.Find("text:Log out \uFFFC from this device?").Bounds().Origin.X; got != descX {
		t.Fatalf("sentence moved from %.1f to %.1f after account refresh", descX, got)
	}
	if !slices.Contains(drv.Texts(), "Alice") {
		t.Fatal("confirmation should name the account being logged out")
	}

	// Switching interface language updates the logout dialog description live without restart.
	drv.SetEnvironment(core.Environment{Locale: "zh-Hans"})
	drv.Settle()
	drv.Find("text:要在这台设备上退出登录 \uFFFC 吗？")
	drv.SetEnvironment(core.Environment{Locale: "en"})
	drv.Settle()
	drv.Find("text:Log out \uFFFC from this device?")

	drv.Press("id:logout-cancel")
	drv.Settle()
	if a.hasModal("logout") || mgr.AccountCount() != 2 {
		t.Fatal("cancelling logout should keep settings and the account open")
	}

	drv.Press(`role:dialog >> text:"Log Out"`)
	drv.Settle()
	drv.Press("id:logout-confirm")
	waitUntil(t, drv, "switched to Bob after settings logout", func() bool {
		return !a.loggingOut.Get() && a.activeAccountKey() == sessB.ID && mgr.AccountCount() == 1
	})
	if a.hasModal("logout") || a.settingsOpen.Get() {
		t.Fatal("logout dialog and settings should close")
	}
	drv.Find("text:Beta Room")
}

func TestNotificationSummaryOpensAccountRoomList(t *testing.T) {
	a, _, _, bob, drv := newMultiAccountTestApp(t)
	id := inboxNotificationPrefix + bob.ID
	if err := a.rootCx.ShowNotification(core.Notification{ID: id, Title: "Bob"}, nil); err != nil {
		t.Fatal(err)
	}
	drv.Settle()
	drv.PressNotification(id)
	drv.Settle()
	if a.activeAccountKey() != bob.ID || a.selectedSpace.Get() != state.SpaceIDHome || a.activePane.Get() != paneRooms {
		t.Fatal("summary did not open Bob's room list")
	}
}

func TestMultiAccountNotificationRoutingAndBadgeAggregation(t *testing.T) {
	a, mgr, sessA, sessB, drv := newMultiAccountTestApp(t)

	// Unread highlights across both accounts aggregate into the dock badge.
	sessA.Store.WithLock(func(st *state.Store) {
		st.Rooms["!alpha:example.org"].UnreadHighlights = 1
	})
	sessB.Store.WithLock(func(st *state.Store) {
		st.Rooms["!beta:example.org"].UnreadHighlights = 3
	})
	a.onAccountChanged(sessA.ID)
	a.onAccountChanged(sessB.ID)
	drv.Settle()
	if got := mgr.TotalBadgeCount(); got != 4 {
		t.Fatalf("TotalBadgeCount = %d, want 4", got)
	}

	// Notification IDs encode accountID cleanly and round-trip.
	nid := notificationIDOf(matrix.Notification{
		AccountID: sessB.ID,
		RoomID:    "!beta:example.org",
	})
	accID, rid, root, ok := parseNotificationID(nid)
	if !ok || accID != sessB.ID || rid != "!beta:example.org" || root != "" {
		t.Fatalf("parseNotificationID(%q) = (%q, %q, %q, %v)", nid, accID, rid, root, ok)
	}

	// Thread notification ID also preserves accountID and thread root.
	tnid := notificationIDOf(matrix.Notification{
		AccountID:  sessB.ID,
		RoomID:     "!beta:example.org",
		ThreadRoot: "$root1",
	})
	accID, rid, root, ok = parseNotificationID(tnid)
	if !ok || accID != sessB.ID || rid != "!beta:example.org" || root != "$root1" {
		t.Fatalf("parseNotificationID(%q) = (%q, %q, %q, %v)", tnid, accID, rid, root, ok)
	}

	// Pressing Bob's notification switches to Bob and opens Beta Room.
	a.OnAccountNotification(matrix.Notification{
		AccountID:          sessB.ID,
		AccountUserID:      "@bob:example.org",
		AccountDisplayName: "Bob",
		RoomID:             "!beta:example.org",
		RoomName:           "Beta Room",
		Messages:           notificationTextMessages("Other", "Ping Bob"),
	})
	drv.Settle()
	if len(drv.Notifications) == 0 {
		t.Fatal("expected background account notification to be posted")
	}
	if drv.Notifications[len(drv.Notifications)-1].ID != nid {
		t.Fatalf("notification ID = %q, want %q", drv.Notifications[len(drv.Notifications)-1].ID, nid)
	}
	drv.PressNotification(nid)
	drv.Advance(roomOpenHoldMax)
	drv.Settle()
	if got := a.activeAccountKey(); got != sessB.ID {
		t.Fatalf("activeAccountKey after notification press = %q, want %q", got, sessB.ID)
	}
	if got := a.selectedRoom.Get(); got != "!beta:example.org" {
		t.Fatalf("selectedRoom after notification press = %q, want !beta:example.org", got)
	}

	// Silencing Bob's account prefs suppresses Bob's highlights from TotalBadgeCount.
	sessB.Prefs.SetNotificationsEnabled(false)
	if got := mgr.TotalBadgeCount(); got != 1 {
		t.Fatalf("TotalBadgeCount with Bob silenced = %d, want 1", got)
	}
}

func TestMultiAccountMergedUnreadBadgeAndSettingsToggle(t *testing.T) {
	a, mgr, sessA, sessB, drv := newMultiAccountTestApp(t)

	// Add a third account (Charlie) so Alice has two background accounts.
	sessC, err := mgr.BeginAddAccount(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	sessC.Store.WithLock(func(st *state.Store) {
		st.Account.Initialized = true
		st.Account.LoggedIn = true
		st.Account.Verified = true
		st.Account.UserID = "@charlie:example.org"
		st.Account.DisplayName = "Charlie"
		st.Account.HomeserverURL = "https://example.org"
		st.Account.SyncStatus = "ok"
		st.Rooms["!gamma:example.org"] = &state.Room{
			ID:           "!gamma:example.org",
			Name:         "Gamma Room",
			Abbr:         state.AbbrFor("Gamma Room"),
			UnreadNotifs: 4,
		}
	})
	sessC, err = mgr.CommitPendingAccount()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.SwitchAccount(sessA.ID); err != nil {
		t.Fatal(err)
	}

	// Bob has 2 highlights included in 5 total notifications plus 1 invite (6 total, highlighted);
	// Charlie has 4 regular notifications. Trigger badge merges both into 10 (highlighted).
	sessB.Store.WithLock(func(st *state.Store) {
		st.Rooms["!beta:example.org"].UnreadHighlights = 2
		st.Rooms["!beta:example.org"].UnreadNotifs = 5
		st.Invites["!inv:example.org"] = state.Invite{RoomID: "!inv:example.org"}
	})
	a.onAccountChanged(sessB.ID)
	drv.Settle()

	if total, hl := a.backgroundAccountsUnread(); total != 10 || !hl {
		t.Fatalf("backgroundAccountsUnread = (%d, %v), want (10, true)", total, hl)
	}
	drv.Find("id:account-switcher-unread-badge >> text:10")

	// Popover rows show each background account's merged total (6 for Bob, 4 for Charlie).
	drv.Press("id:account-switcher-trigger")
	drv.Settle()
	drv.Find("id:account-switcher-row-" + sessB.ID + " >> text:6")
	drv.Find("id:account-switcher-row-" + sessC.ID + " >> text:4")
	drv.Press("id:account-switcher-trigger")
	drv.Settle()

	// Clearing Bob's highlights and invite leaves only regular notifications (3 + 4 = 7, non-highlight).
	sessB.Store.WithLock(func(st *state.Store) {
		st.Rooms["!beta:example.org"].UnreadHighlights = 0
		st.Rooms["!beta:example.org"].UnreadNotifs = 3
		delete(st.Invites, "!inv:example.org")
	})
	a.onAccountChanged(sessB.ID)
	drv.Settle()

	if total, hl := a.backgroundAccountsUnread(); total != 7 || hl {
		t.Fatalf("backgroundAccountsUnread after clearing highlights = (%d, %v), want (7, false)", total, hl)
	}
	drv.Find("id:account-switcher-unread-badge >> text:7")

	// Turn off the badge in Settings -> Interface: trigger badge hides, preference persists,
	// while per-account badges inside the switcher popover remain visible.
	a.openSettingsTab("interface")
	drv.Settle()
	sw := drv.Find("label:Background Account Unread Badge")
	if !sw.Props.Checked {
		t.Fatal("expected Background Account Unread Badge switch initially checked")
	}
	drv.Press("label:Background Account Unread Badge")
	drv.Settle()
	if drv.Find("label:Background Account Unread Badge").Props.Checked {
		t.Fatal("expected Background Account Unread Badge switch unchecked after toggle")
	}
	if !a.prefsStore.Get().HideBackgroundAccountUnreadBadge {
		t.Fatal("expected HideBackgroundAccountUnreadBadge persisted as true")
	}
	a.settingsOpen.Set(false)
	drv.Settle()

	if got := drv.Query("id:account-switcher-unread-badge"); len(got) != 0 {
		t.Fatalf("expected trigger unread badge hidden when disabled, found %d", len(got))
	}
	drv.Press("id:account-switcher-trigger")
	drv.Settle()
	drv.Find("id:account-switcher-row-" + sessB.ID + " >> text:3")
	drv.Find("id:account-switcher-row-" + sessC.ID + " >> text:4")
}

func TestLongAccountNamesEllipsizeInSidebarChipAndSwitcher(t *testing.T) {
	longName := strings.Repeat("Long Account Display Name ", 8)
	longID := id.UserID("@" + strings.Repeat("long-account-localpart-", 8) + ":example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.Initialized = true
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.IsGuest = true
		s.Account.UserID = longID
		s.Account.DisplayName = longName
		s.Account.HomeserverURL = "https://example.org"
		s.Account.SyncStatus = state.SyncOK
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Settle()

	assertEllipsized := func(label string, text *nsgotest.View, bounds core.Bounds) {
		t.Helper()
		if text.MaxLines != 1 || text.Ellipsize != core.EllipsizeTail {
			t.Fatalf("%s MaxLines=%d Ellipsize=%v, want MaxLines=1 EllipsizeTail", label, text.MaxLines, text.Ellipsize)
		}
		win := text.WindowFrame()
		if win.Size.Width <= 0 {
			t.Fatalf("%s has no visible width: %+v", label, win)
		}
		if win.Origin.X+win.Size.Width > bounds.Origin.X+bounds.Size.Width+0.5 {
			t.Fatalf("%s overflows its container: text=%+v container=%+v", label, win, bounds)
		}
	}

	trigger := app.Find("id:account-switcher-trigger")
	triggerWin := trigger.WindowFrame()
	chipName := app.Find("id:account-switcher-trigger >> text:" + longName)
	assertEllipsized("sidebar account name", chipName, triggerWin)
	chipID := app.Find("id:account-switcher-trigger >> text:" + string(longID))
	assertEllipsized("sidebar account ID", chipID, triggerWin)

	badge := app.Find("id:account-switcher-trigger >> id:guest-badge")
	badgeWin := badge.WindowFrame()
	chipNameWin := chipName.WindowFrame()
	if badgeWin.Size.Width <= 0 || badgeWin.Origin.X < chipNameWin.Origin.X+chipNameWin.Size.Width {
		t.Fatalf("guest badge pushed out or overlapped by long account name: name=%+v badge=%+v", chipNameWin, badgeWin)
	}
	if badgeWin.Origin.X+badgeWin.Size.Width > triggerWin.Origin.X+triggerWin.Size.Width+0.5 {
		t.Fatalf("guest badge pushed past account chip: badge=%+v trigger=%+v", badgeWin, triggerWin)
	}

	app.Press("id:account-switcher-trigger")
	app.Settle()
	row := app.Find("id:account-switcher-row-local")
	rowWin := row.WindowFrame()
	rowName := app.Find("id:account-switcher-row-local >> text:" + longName)
	assertEllipsized("switcher account name", rowName, rowWin)
	rowID := app.Find("id:account-switcher-row-local >> text:" + string(longID))
	assertEllipsized("switcher account ID", rowID, rowWin)
}

type lockedTestSecrets struct {
	secretstoretest.Memory
	locked bool
}

func (s *lockedTestSecrets) Get(key string) (string, bool, error) {
	if s.locked {
		return "", false, core.ErrSecretsUnavailable
	}
	return s.Memory.Get(key)
}

func startLockedAccount(t *testing.T) (*matrix.AccountManager, *lockedTestSecrets, *nsgotest.App) {
	t.Helper()
	dirs := config.Dirs{Config: t.TempDir(), Data: t.TempDir(), Cache: t.TempDir(), Logs: t.TempDir()}
	prefs := configtest.PrefsStore(t, dirs.Data, config.DefaultPreferences())
	keys := &lockedTestSecrets{}
	d, err := config.AccountDirs(dirs, "a")
	if err != nil {
		t.Fatal(err)
	}
	if err = config.EnsureDirs(d); err != nil {
		t.Fatal(err)
	}
	svc, err := matrix.NewService(d, zerolog.Nop(), state.NewStore(), nil, func() {}, keys)
	if err != nil {
		t.Fatal(err)
	}
	if err = svc.LoadLocal(t.Context()); err != nil {
		t.Fatal(err)
	}
	svc.Stop()
	db, err := custody.OpenMatrixDB("file:"+filepath.Join(d.Data, "matrix.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := dbutil.NewWithDB(db, "sqlite3")
	if err != nil {
		t.Fatal(err)
	}
	// Keep session loading offline by seeding the cached master key.
	store := crypto.NewSQLCryptoStore(raw, dbutil.ZeroLogger(zerolog.Nop()), "", "", nil)
	if err = store.PutCrossSigningKey(t.Context(), "@a:example.org", id.XSUsageMaster, "test-master"); err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec("INSERT INTO account(user_id,device_id,access_token,homeserver_url,next_batch) VALUES ('@a:example.org','DEV','','http://127.0.0.1:1','s1')")
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	if err = config.SaveAccountRegistry(t.Context(), prefs.DB(), config.AccountRegistry{Accounts: []config.AccountEntry{{ID: "a", UserID: "@a:example.org"}}}); err != nil {
		t.Fatal(err)
	}

	mgr := matrix.NewAccountManager(dirs, prefs, zerolog.Nop(), keys)
	if err = mgr.LoadLocal(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = mgr.SetDatabaseEncryption(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	mgr.FlushAndStop()
	keys.locked = true
	mgr = matrix.NewAccountManager(dirs, prefs, zerolog.Nop(), keys)
	t.Cleanup(mgr.FlushAndStop)
	if err = mgr.LoadLocal(t.Context()); err != nil {
		t.Fatal(err)
	}
	a := NewApp(dirs, prefs, state.NewStore())
	a.BindAccountManager(mgr)
	drv := nsgotest.Start(t, a.Root, nsgotest.Size(360, 720))
	drv.Settle()
	return mgr, keys, drv
}

func TestLockedAccountsStartup(t *testing.T) {
	mgr, keys, drv := startLockedAccount(t)
	requireTexts(t, drv, "Local data locked", "Allow access to your system’s secure storage, then try again.", "Unlock Again", "Quit", "@a:example.org")
	drv.Press("text:Unlock Again")
	waitUntil(t, drv, "permission toast", func() bool {
		return drv.Exists("text:Could not unlock. Check system secure storage permissions and try again.")
	})
	if !mgr.HasLockedAccounts() {
		t.Fatal("failed unlock dropped account")
	}
	keys.locked = false
	drv.Press("text:Unlock Again")
	waitUntil(t, drv, "account unlocked", func() bool {
		return mgr.ActiveAccountID() == "a" && !mgr.HasLockedAccounts() && !drv.Exists("text:Local data locked")
	})
}

func TestAccountSwitcherLockedRow(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), state.NewStore())
	closed := false
	item := func() matrix.AccountSummary {
		return matrix.AccountSummary{ID: "a", UserID: "@a:example.org", Locked: true}
	}
	drv := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.shownRoles = core.NewMemo(cx, func() theme.Roles { return theme.Roles{} })
		a.modalState = newModalState(cx)
		return a.accountSwitcherRow(cx, item, func() { closed = true }, nil, nil)
	})
	drv.Settle()
	drv.Find("id:account-unlock-a")
	drv.Find("text:Unlock")
	drv.Press("id:account-remove-locked-a")
	drv.Settle()
	target, ok := modalPayload[removeLockedTarget](a, "remove-locked-account")
	if !closed || !ok || target.ID != "a" || target.Label != "@a:example.org" {
		t.Fatalf("closed=%v ok=%v target=%+v", closed, ok, target)
	}
}

func TestLockedAccountRemoveFlow(t *testing.T) {
	mgr, _, drv := startLockedAccount(t)
	const remove = "id:account-remove-locked-a"
	drv.Press(remove)
	drv.Settle()
	drv.Find("text:Remove Local Data?")
	drv.Press("text:Cancel")
	drv.Settle()
	if !mgr.HasLockedAccounts() || drv.Exists("text:Remove Local Data?") {
		t.Fatal("cancel did not preserve locked account and dismiss dialog")
	}
	drv.Press(remove)
	drv.Settle()
	drv.Press("text:Remove Local Data >> nth=1")
	waitUntil(t, drv, "fresh login", func() bool {
		return mgr.AccountCount() == 0 && mgr.PendingSession() != nil && drv.Exists("text:Choose a Homeserver") && !drv.Exists("text:Remove Local Data?")
	})
}

func startPassphraseLockedAccount(t *testing.T, passphrase string) (*matrix.AccountManager, *nsgotest.App) {
	t.Helper()
	dirs := config.Dirs{Config: t.TempDir(), Data: t.TempDir(), Cache: t.TempDir(), Logs: t.TempDir()}
	prefs := configtest.PrefsStore(t, dirs.Data, config.DefaultPreferences())
	keys := &lockedTestSecrets{}
	d, err := config.AccountDirs(dirs, "a")
	if err != nil {
		t.Fatal(err)
	}
	if err = config.EnsureDirs(d); err != nil {
		t.Fatal(err)
	}
	svc, err := matrix.NewService(d, zerolog.Nop(), state.NewStore(), nil, func() {}, keys)
	if err != nil {
		t.Fatal(err)
	}
	if err = svc.LoadLocal(t.Context()); err != nil {
		t.Fatal(err)
	}
	svc.Stop()
	db, err := custody.OpenMatrixDB("file:"+filepath.Join(d.Data, "matrix.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := dbutil.NewWithDB(db, "sqlite3")
	if err != nil {
		t.Fatal(err)
	}
	store := crypto.NewSQLCryptoStore(raw, dbutil.ZeroLogger(zerolog.Nop()), "", "", nil)
	if err = store.PutCrossSigningKey(t.Context(), "@a:example.org", id.XSUsageMaster, "test-master"); err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec("INSERT INTO account(user_id,device_id,access_token,homeserver_url,next_batch) VALUES ('@a:example.org','DEV','','http://127.0.0.1:1','s1')")
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	if err = config.SaveAccountRegistry(t.Context(), prefs.DB(), config.AccountRegistry{Accounts: []config.AccountEntry{{ID: "a", UserID: "@a:example.org"}}}); err != nil {
		t.Fatal(err)
	}

	mgr := matrix.NewAccountManager(dirs, prefs, zerolog.Nop(), keys)
	if err = mgr.LoadLocal(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = mgr.EnablePassphrase(t.Context(), passphrase); err != nil {
		t.Fatal(err)
	}
	mgr.FlushAndStop()

	mgr = matrix.NewAccountManager(dirs, prefs, zerolog.Nop(), nil)
	t.Cleanup(mgr.FlushAndStop)
	if err = mgr.LoadLocal(t.Context()); err != nil {
		t.Fatal(err)
	}
	a := NewApp(dirs, prefs, state.NewStore())
	a.BindAccountManager(mgr)
	drv := nsgotest.Start(t, a.Root, nsgotest.Size(420, 720))
	drv.Settle()
	return mgr, drv
}

func TestPassphraseLockedAccountsStartup(t *testing.T) {
	mgr, drv := startPassphraseLockedAccount(t, "secret-pass")
	requireTexts(t, drv, "Local data locked", "Enter your passphrase to unlock your accounts on this device.", "Unlock", "Quit", "@a:example.org")

	drv.Press(`text:"Unlock"`)
	drv.Find("text:Enter a passphrase.")

	drv.Type("role:textbox", "wrong-pass")
	drv.Press(`text:"Unlock"`)
	drv.WaitFor("text:Incorrect passphrase.", 10*time.Second)
	if !mgr.HasLockedAccounts() || mgr.PassphraseUnlocked() {
		t.Fatal("wrong passphrase unlocked account")
	}

	drv.Clear("role:textbox")
	drv.Type("role:textbox", "secret-pass")
	drv.Press(`text:"Unlock"`)
	waitUntil(t, drv, "passphrase unlocked", func() bool {
		return mgr.ActiveAccountID() == "a" && !mgr.HasLockedAccounts() && mgr.PassphraseUnlocked() && !drv.Exists("text:Local data locked")
	})
}

func TestPassphraseLockedAccountsOnPhone(t *testing.T) {
	const height, statusBar, keyboard = 874, 62, 336
	mgr, drv := startPassphraseLockedAccount(t, "secret-pass")
	env := core.Environment{OS: core.OSAndroid, Idiom: core.IdiomPhone, Locale: "en-US", SafeArea: core.Edges{Top: statusBar, Bottom: 34}}
	drv.SetEnvironment(env)
	drv.Resize(402, height)
	drv.Settle()
	requireTexts(t, drv, "Local data locked", "Unlock")

	drv.Type("role:textbox", "secret-pass")
	env.KeyboardHeight = keyboard
	drv.SetEnvironment(env)
	drv.Settle()
	unlock := drv.Find(`text:"Unlock"`).WindowFrame()
	if bottom := unlock.Origin.Y + unlock.Size.Height; bottom > height-keyboard {
		t.Fatalf("unlock button ends at %v with keyboard, want above %v", bottom, height-keyboard)
	}
	if title := drv.Find(`text:"Local data locked"`).WindowFrame(); title.Origin.Y < statusBar {
		t.Fatalf("title starts at %v with keyboard, want below the status bar at %v", title.Origin.Y, statusBar)
	}

	drv.Press(`text:"Unlock"`)
	waitUntil(t, drv, "passphrase unlocked with the keyboard open", func() bool { return mgr.PassphraseUnlocked() })
}

func TestPassphraseLockedAccountRemoveLastRecoversFreshLogin(t *testing.T) {
	mgr, drv := startPassphraseLockedAccount(t, "forgotten-pass")
	drv.Press("id:account-remove-locked-a")
	drv.Settle()
	drv.Find("text:Remove Local Data?")
	drv.Press("text:Remove Local Data >> nth=1")
	waitUntil(t, drv, "fresh login after removing last locked account", func() bool {
		return mgr.AccountCount() == 0 && !mgr.PassphraseEnabled() && mgr.PendingSession() != nil && drv.Exists("text:Choose a Homeserver")
	})
}
