// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

// A composer target's draft is kept here while its composer shows another
// room or thread, and moves back into the composer when it returns. Each
// account keeps its own drafts until it signs out.

// composerDraft returns the saved draft of target in the active account.
func (a *App) composerDraft(target composerTarget) string {
	return a.composerDrafts.GetUntracked(a.accountTargetOf(target))
}

// saveComposerDraft keeps text as target's draft in the active account; an
// empty text drops it.
func (a *App) saveComposerDraft(target composerTarget, text string) {
	a.composerDrafts.Set(a.accountTargetOf(target), text)
}

// dropRoomDrafts drops the drafts of a room's timeline and threads.
func (a *App) dropRoomDrafts(key accountRoomKey) {
	a.composerDrafts.DeleteFunc(func(t accountTarget) bool {
		return t.accountID == key.accountID && t.Room == key.roomID
	})
}

// dropAccountDrafts drops every draft of an account that signed out.
func (a *App) dropAccountDrafts(accountID string) {
	a.composerDrafts.DeleteFunc(func(t accountTarget) bool { return t.accountID == accountID })
}
