// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix"
	"crychic/internal/state"
)

// composerState is the draft of one message composer: its text and the
// message it replies to or edits.
type composerState struct {
	text    *core.Signal[string]
	replyTo *core.Signal[*state.ReplyRef]
	editing *core.Signal[*state.EditRef]
	// thread returns the root of the thread the composer posts into; nil for
	// the main timeline's composer.
	thread func() id.EventID
	// onSent brings the timeline the composer posts into to its new
	// message, set by the composer view; nil until the view is built.
	onSent func(id.RoomID)
	// linkPreview is the preview a send bundles, set by the composer view.
	linkPreview func() *event.BeeperLinkPreview
	// dismissedPreview is the link whose preview the user removed.
	dismissedPreview *core.Signal[string]
	// commandWarning is why the draft did not run as a slash command; nil
	// once the draft changes.
	commandWarning *core.Signal[*commandWarning]
	// emoteChoice is a :shortcode: in the draft that several images answer
	// to, waiting for the user to pick one before the draft is sent; nil
	// once the draft changes.
	emoteChoice *core.Signal[*emoteChoice]
	// Draft translation state for the current composer text.
	translating         *core.Signal[bool]
	translationOriginal *core.Signal[string]
	translationResult   *core.Signal[string]
	translationCancel   context.CancelFunc
	translationSeq      uint64
	// voice is the voice recording the composer shows in place of its
	// input, and recorder the one running; nil while idle.
	voice                 *core.Signal[*voiceView]
	voiceTranscriptDraft  *core.Signal[string]
	voiceTranscriptEdited bool
	recorder              *voiceRecorder
	// emojiPanel is the emoji panel a mobile layout opens below the input.
	emojiPanel *emojiPanel
	// editor is the mounted rich editor handle for imperative focus and edits.
	editor *richEditorHandle
}

func (cs *composerState) focusEditor() {
	if cs != nil && cs.editor != nil {
		cs.editor.Focus()
	}
}

// emoteChoice holds the send that stopped at an ambiguous :shortcode:.
type emoteChoice struct {
	text      string
	formatted bool
	onSent    func(id.RoomID)
	choice    matrix.EmoteChoice
}

// commandWarning holds a slash command draft that failed local validation.
type commandWarning struct {
	text string
	err  error
}

// sendsAsText reports whether sending the same draft again posts it as a
// message: only text that names no command can mean that.
func (w *commandWarning) sendsAsText(text string) bool {
	var cmdErr *matrix.CommandError
	return w != nil && w.text == text && errors.As(w.err, &cmdErr) && cmdErr.Kind == matrix.CmdErrUnknown
}

func newComposerState(cx *core.Scope) *composerState {
	return &composerState{
		text:    core.NewSignal(cx, ""),
		replyTo: core.NewSignal[*state.ReplyRef](cx, nil),
		editing: core.NewSignal[*state.EditRef](cx, nil),

		dismissedPreview:     core.NewSignal(cx, ""),
		commandWarning:       core.NewSignal[*commandWarning](cx, nil),
		emoteChoice:          core.NewSignal[*emoteChoice](cx, nil),
		translating:          core.NewSignal(cx, false),
		translationOriginal:  core.NewSignal(cx, ""),
		translationResult:    core.NewSignal(cx, ""),
		voice:                core.NewSignal[*voiceView](cx, nil),
		voiceTranscriptDraft: core.NewSignal(cx, ""),
		emojiPanel:           newEmojiPanel(cx),
	}
}

func (cs *composerState) cancelDraftTranslation() {
	if cs == nil {
		return
	}
	cs.translationSeq++
	if cs.translationCancel != nil {
		cs.translationCancel()
		cs.translationCancel = nil
	}
	if cs.translating != nil {
		cs.translating.Set(false)
	}
}

func (cs *composerState) clearDraftTranslation() {
	if cs == nil {
		return
	}
	cs.cancelDraftTranslation()
	if cs.translationOriginal != nil {
		cs.translationOriginal.Set("")
	}
	if cs.translationResult != nil {
		cs.translationResult.Set("")
	}
}

// takeLinkPreviews returns the previews to bundle with text and forgets the
// dismissed link, as the draft that dismissed it is being sent.
func (cs *composerState) takeLinkPreviews(text string) []*event.BeeperLinkPreview {
	cs.dismissedPreview.Set("")
	return cs.linkPreviews(text)
}

// linkPreviews returns the previews to bundle with text.
func (cs *composerState) linkPreviews(text string) []*event.BeeperLinkPreview {
	if cs.linkPreview == nil {
		return nil
	}
	p := cs.linkPreview()
	if p == nil || p.MatchedURL != matrix.LinkPreviewCandidate(cs.editor.PlainTextFor(text)) {
		return nil
	}
	return []*event.BeeperLinkPreview{p}
}

// isMain reports whether cs is the main timeline's composer, which owns the
// window-wide paste and paging keys.
func (cs *composerState) isMain() bool { return cs.thread == nil }

func (cs *composerState) threadRoot() id.EventID {
	if cs.thread == nil {
		return ""
	}
	return cs.thread()
}

// relation is where cs sends a message replying to reply.
func (cs *composerState) relation(reply *state.ReplyRef) matrix.Relation {
	return matrix.Relation{ReplyTo: reply, Thread: cs.threadRoot()}
}

// composerTarget is where a composer posts, and where its drafts and uploads
// belong: a room's main timeline or one of its threads.
type composerTarget struct {
	Room   id.RoomID
	Thread id.EventID
}

func (u *pendingUpload) target() composerTarget {
	return composerTarget{Room: u.RoomID, Thread: u.Thread}
}

func (u *pendingUpload) accountTarget() accountTarget {
	return accountTarget{accountID: u.AccountID, composerTarget: u.target()}
}

func (a *App) composerTargetOf(cs *composerState) composerTarget {
	return composerTarget{Room: a.selectedRoom.Get(), Thread: cs.threadRoot()}
}
