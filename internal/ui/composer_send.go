// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"strings"

	"crychic/internal/matrix/identity"
	"crychic/internal/matrix/media"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/mxrich"
	"crychic/internal/state"
	"crychic/internal/uiprof"
)

type composerSender interface {
	SendText(context.Context, id.RoomID, mxrich.Draft, matrix.Relation, bool, []*event.BeeperLinkPreview) error
	SendMedia(context.Context, id.RoomID, *media.UploadedMedia, mxrich.Draft, bool, matrix.Relation) error
	SendGallery(context.Context, id.RoomID, matrix.Gallery) error
	SendSticker(context.Context, id.RoomID, state.CustomEmoji, *matrix.ImageSourcePackRef, matrix.Relation) error
}

// composerSender returns what composers send through; nil while signed out.
func (a *App) composerSender() composerSender {
	if a.composerSendHook != nil {
		return a.composerSendHook
	}
	if a.matrix == nil {
		return nil
	}
	return a.matrix
}

// composerCanSend reports whether cs holds something to send to the selected room.
func (a *App) composerCanSend(cs *composerState) bool {
	target := a.composerTargetOf(cs)
	if target.Room == "" || !a.canComposeIn(target.Room) || a.galleryMode(target) == gallerySending {
		return false
	}
	if edit := cs.editing.Get(); edit != nil {
		return edit.IsMediaCaption || !cs.draft.Get().IsBlank()
	}
	total, active, failed := a.roomUploadReadiness(target)
	if active > 0 || failed > 0 {
		return false
	}
	return total > 0 || !cs.draft.Get().IsBlank()
}

// sendComposer sends cs's draft to the selected room, or applies its edit;
// onSent runs once a new message is on its way.
func (a *App) sendComposer(cx *core.Scope, cs *composerState, formatted bool, onSent func(id.RoomID)) {
	target := a.composerTargetOf(cs)
	rid := target.Room
	draft := cs.draft.Get().Trimmed()
	rawText := strings.TrimSpace(draft.RawText())
	mode := a.galleryMode(target)
	if rid == "" || !a.canComposeIn(rid) || mode == gallerySending {
		return
	}
	if a.stopAtEmoteChoice(cs, rid, draft, formatted, onSent) {
		return
	}
	if edit := cs.editing.Get(); edit != nil {
		if a.matrix == nil || (!edit.IsMediaCaption && draft.IsBlank()) {
			return
		}
		isMediaCaption := edit.IsMediaCaption
		previews := cs.takeLinkPreviews(draft)
		origDraft := cs.editOrigDraft
		cs.editing.Set(nil)
		cs.editOrigDraft = mxrich.Draft{}
		cs.clearDraftTranslation()
		cs.clearDraft()
		if !origDraft.IsEmpty() && draft.Equal(origDraft) {
			return
		}
		if origDraft.IsEmpty() && strings.TrimSpace(draft.MarkdownText()) == strings.TrimSpace(edit.OrigBody) {
			return
		}
		targetID := edit.EventID
		editRoom := edit.RoomID
		if editRoom == "" {
			editRoom = rid
		}
		end := a.beginMessageOp(editOp(targetID))
		svc := a.matrix
		go func() {
			var err error
			if isMediaCaption {
				err = svc.EditMediaCaption(context.Background(), editRoom, targetID, draft, formatted, previews)
			} else {
				err = svc.EditMessage(context.Background(), editRoom, targetID, draft, formatted, previews)
			}
			a.postToRoot(func(rootCx *core.Scope) {
				end()
				if svc != a.matrix {
					return
				}
				if err != nil {
					a.showErrorToast(err, locales.ChatEditFailed(rootCx, formatMatrixError(locales.For(rootCx), err)))
				}
			})
		}()
		return
	}
	sender := a.composerSender()
	if sender == nil {
		return
	}
	total, active, failed := a.roomUploadReadiness(target)
	if failed > 0 {
		a.showToast(locales.ChatUploadFailedFirst(cx))
		return
	}
	if active > 0 {
		a.showToast(locales.ChatUploadWait(cx))
		return
	}
	if draft.IsBlank() && total == 0 {
		return
	}
	rel := cs.relation(cs.replyTo.Get())
	uploads := a.readyUploads(target)
	if len(uploads) != total {
		a.showToast(locales.ChatUploadFailedFirst(cx))
		return
	}
	if mode == gallerySelected && total >= 2 {
		gallery := matrix.Gallery{
			Items: uploads, Caption: draft, Formatted: formatted,
			Relation: rel, Previews: cs.linkPreviews(draft),
		}
		a.sendComposerGallery(cx, cs, target, sender, gallery, onSent)
		return
	}
	var cmd *matrix.PreparedCommand
	if total == 0 && !strings.HasPrefix(rawText, "//") && !cs.commandWarning.Get().sendsAsText(rawText) {
		var err error
		if cmd, err = a.matrix.PrepareSlashCommand(rid, rawText, rel); err != nil {
			cs.commandWarning.Set(&commandWarning{text: rawText, err: err})
			return
		}
	}
	cs.commandWarning.Set(nil)
	a.consumeUploads(target, uploads)
	previews := cs.takeLinkPreviews(draft)
	cs.clearDraftTranslation()
	cs.clearDraft()
	cs.replyTo.Set(nil)
	a.recordComposerSend(rid, !draft.IsBlank(), len(uploads), formatted)
	svc := a.matrix
	onSent(rid)
	go func() {
		ctx := context.Background()
		switch len(uploads) {
		case 0:
			if strings.HasPrefix(rawText, "//") {
				draft = draft.StripSlashEscape()
			} else if cmd != nil {
				a.runPreparedCommand(cx, rid, cmd)
				return
			}
			if err := sender.SendText(ctx, rid, draft, rel, formatted, previews); err != nil {
				errCopy := err
				cx.Post(func() {
					a.showErrorToast(errCopy, locales.ChatSendFailed(cx, formatMatrixError(locales.For(cx), errCopy)))
				})
			} else {
				recordSentDraftEmoji(svc, rid, draft, formatted)
			}
		case 1:
			if err := sender.SendMedia(ctx, rid, uploads[0], draft, formatted, rel); err != nil {
				errCopy := err
				cx.Post(func() {
					a.showErrorToast(errCopy, locales.ChatSendFailed(cx, formatMatrixError(locales.For(cx), errCopy)))
				})
			} else {
				recordSentDraftEmoji(svc, rid, draft, formatted)
			}
		default:
			for i, u := range uploads {
				r := matrix.Relation{Thread: target.Thread}
				if i == 0 {
					r = rel
				}
				if err := sender.SendMedia(ctx, rid, u, mxrich.Draft{}, formatted, r); err != nil {
					errCopy := err
					cx.Post(func() {
						a.showErrorToast(errCopy, locales.ChatSendFailed(cx, formatMatrixError(locales.For(cx), errCopy)))
					})
					return
				}
			}
			if !draft.IsBlank() {
				if err := sender.SendText(ctx, rid, draft, matrix.Relation{Thread: target.Thread}, formatted, previews); err != nil {
					errCopy := err
					cx.Post(func() {
						a.showErrorToast(errCopy, locales.ChatSendFailed(cx, formatMatrixError(locales.For(cx), errCopy)))
					})
				} else {
					recordSentDraftEmoji(svc, rid, draft, formatted)
				}
			}
		}
	}()
}

func (a *App) runPreparedCommand(cx *core.Scope, rid id.RoomID, cmd *matrix.PreparedCommand) {
	res, err := cmd.Run(context.Background())
	if err != nil {
		errCopy := err
		cx.Post(func() {
			var termsErr *identity.IdentityTermsRequiredError
			if errors.As(errCopy, &termsErr) {
				a.openIdentityTerms(termsErr, func() {
					go a.runPreparedCommand(cx, rid, cmd)
				})
				return
			}
			a.showErrorToast(errCopy, formatMatrixError(locales.For(cx), errCopy))
		})
		return
	}
	resCopy := res
	cx.Post(func() { a.applyCommandResult(cx, rid, resCopy) })
}

func (a *App) applyCommandResult(cx *core.Scope, rid id.RoomID, res matrix.CommandResult) {
	if res.FeedbackKind == matrix.CmdFeedbackForgotten && res.FeedbackTarget != "" {
		a.cleanupForgottenRoomUI(id.RoomID(res.FeedbackTarget))
	}
	if res.FeedbackKind != matrix.CmdFeedbackNone {
		a.showToast(formatCommandFeedback(locales.For(cx), res))
	} else if res.LocalNotice != "" {
		a.showToast(res.LocalNotice)
	}
	if res.OpenUpgradeRoom && rid != "" {
		a.openDetails(cx, rid)
	}
	if res.PickRoomAvatar && rid != "" {
		a.pickOwnRoomAvatar(cx, rid, nil, nil)
	}
	if res.JoinedRoom != "" {
		a.navigateRoom(res.JoinedRoom)
	}
}

func (a *App) recordComposerSend(rid id.RoomID, hasText bool, count int, formatted bool) {
	a.prof.Record(uiprof.ActorUser, "user.send_message", string(rid), map[string]any{
		"has_text":     hasText,
		"upload_count": count,
		"formatted":    formatted,
	})
}

// stopAtEmoteChoice holds a formatted draft back when one of its :shortcode:
// tokens names images from several packs, and asks which one to send:
// Matrix 1.19 asks clients not to pick one on their own.
func (a *App) stopAtEmoteChoice(cs *composerState, rid id.RoomID, draft mxrich.Draft, formatted bool, onSent func(id.RoomID)) bool {
	raw := strings.TrimSpace(draft.RawText())
	if !formatted || !strings.Contains(raw, ":") || !draftRendersEmotes(raw) {
		cs.emoteChoice.Set(nil)
		return false
	}
	choices := matrix.NewEmoteIndex(a.customEmojiPacks(rid)).AmbiguousTokensInDraft(draft)
	if len(choices) == 0 {
		cs.emoteChoice.Set(nil)
		return false
	}
	cs.emoteChoice.Set(&emoteChoice{draft: draft, formatted: formatted, onSent: onSent, choice: choices[0]})
	return true
}

// draftRendersEmotes reports whether text is sent as a formatted message:
// any text but a slash command other than /me and /notice.
func draftRendersEmotes(text string) bool {
	name, _, isCommand := matrix.ParseSlashCommand(text)
	return !isCommand || name == "me" || name == "notice"
}

// chooseEmote puts cand's own token or customEmote atom in place of the
// ambiguous one in cs's draft and carries on with the send the choice held back.
func (a *App) chooseEmote(cx *core.Scope, cs *composerState, cand matrix.EmoteCandidate) {
	pending := cs.emoteChoice.Get()
	if pending == nil {
		return
	}
	rid := a.composerTargetOf(cs).Room
	index := matrix.NewEmoteIndex(a.customEmojiPacks(rid))
	cs.emoteChoice.Set(nil)
	cs.setDraft(index.ReplaceEmoteCandidateInDraft(cs.draft.Get(), pending.choice.Token, cand))
	a.sendComposer(cx, cs, pending.formatted, pending.onSent)
}

// sendEmoteChoiceAsPlainText sends the draft that stopped at an ambiguous
// :shortcode: as plain text.
func (a *App) sendEmoteChoiceAsPlainText(cx *core.Scope, cs *composerState) {
	pending := cs.emoteChoice.Get()
	if pending == nil {
		return
	}
	cs.emoteChoice.Set(nil)
	a.sendComposer(cx, cs, false, pending.onSent)
}
