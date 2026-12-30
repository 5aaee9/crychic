// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strings"
	"unicode/utf8"

	"maunium.net/go/mautrix/id"

	"crychic/internal/mxrich"
)

// A composer target's draft is kept here while its composer shows another
// room or thread, and moves back into the composer when it returns. Each
// account keeps its own drafts until it signs out.

// composerDraft returns the saved draft of target in the active account.
func (a *App) composerDraft(target composerTarget) mxrich.Draft {
	return a.composerDrafts.GetUntracked(a.accountTargetOf(target))
}

// saveComposerDraft keeps draft as target's draft in the active account; an
// empty draft drops it.
func (a *App) saveComposerDraft(target composerTarget, draft mxrich.Draft) {
	if draft.IsEmpty() {
		a.composerDrafts.Set(a.accountTargetOf(target), mxrich.Draft{})
		return
	}
	a.composerDrafts.Set(a.accountTargetOf(target), draft)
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

// roomListDraftMaxBytes bounds how much of a draft the room list parses: its
// one line shows far less, and a long pasted draft would cost a parse on every
// update of the row.
const roomListDraftMaxBytes = 1024

// roomListDraft returns the saved draft of roomID's timeline in the active
// account, following it and the account, or "" when it holds no text.
func (a *App) roomListDraft(roomID id.RoomID) string {
	accountID := a.activeAccountKey()
	if a.activeAccountID != nil {
		accountID = a.activeAccountID.Get()
	}
	saved := a.composerDrafts.Get(accountTarget{accountID: accountID, composerTarget: composerTarget{Room: roomID}})
	if saved.IsBlank() {
		return ""
	}
	draft := clipUTF8(saved.MarkdownText(), roomListDraftMaxBytes)
	if strings.TrimSpace(draft) == "" {
		return ""
	}
	return draft
}

// clipUTF8 cuts s to at most maxBytes without splitting a character.
func clipUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
