// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"strings"

	"crychic/internal/matrix/identity"
	"crychic/internal/matrix/media"

	"github.com/nsgo-dev/nsgo/base/richeditor"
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
	SendText(context.Context, id.RoomID, string, matrix.Relation, bool, []*event.BeeperLinkPreview) error
	SendMedia(context.Context, id.RoomID, *media.UploadedMedia, string, bool, matrix.Relation) error
	SendGallery(context.Context, id.RoomID, matrix.Gallery) error
	SendSticker(context.Context, id.RoomID, state.CustomEmoji, *matrix.ImageSourcePackRef, matrix.Relation) error
}

type richComposerSender interface {
	SendRichText(context.Context, id.RoomID, *richeditor.Node, string, matrix.Relation, bool, []*event.BeeperLinkPreview) error
	SendRichMedia(context.Context, id.RoomID, *media.UploadedMedia, *richeditor.Node, string, bool, matrix.Relation) error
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
		return edit.IsMediaCaption || strings.TrimSpace(cs.text.Get()) != ""
	}
	total, active, failed := a.roomUploadReadiness(target)
	if active > 0 || failed > 0 {
		return false
	}
	return total > 0 || strings.TrimSpace(cs.text.Get()) != ""
}

// sendComposer sends cs's draft to the selected room, or applies its edit;
// onSent runs once a new message is on its way.
func (a *App) sendComposer(cx *core.Scope, cs *composerState, formatted bool, onSent func(id.RoomID)) {
	target := a.composerTargetOf(cs)
	rid := target.Room
	rawText := cs.text.Get()
	text := strings.TrimSpace(rawText)
	doc := cs.editor.RichDocFor(rawText)
	mode := a.galleryMode(target)
	if rid == "" || !a.canComposeIn(rid) || mode == gallerySending {
		return
	}
	if a.stopAtEmoteChoice(cs, rid, doc, text, formatted, onSent) {
		return
	}
	if edit := cs.editing.Get(); edit != nil {
		if a.matrix == nil || (!edit.IsMediaCaption && text == "") {
			return
		}
		isMediaCaption := edit.IsMediaCaption
		previews := cs.takeLinkPreviews(rawText)
		cs.editing.Set(nil)
		cs.clearDraftTranslation()
		cs.text.Set("")
		if text == strings.TrimSpace(edit.OrigBody) {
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
				err = svc.EditRichMediaCaption(context.Background(), editRoom, targetID, doc, text, formatted, previews)
			} else {
				err = svc.EditRichMessage(context.Background(), editRoom, targetID, doc, text, formatted, previews)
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
	if text == "" && total == 0 {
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
			Items: uploads, Caption: text, CaptionDoc: doc, Formatted: formatted,
			Relation: rel, Previews: cs.linkPreviews(rawText),
		}
		a.sendComposerGallery(cx, cs, target, sender, gallery, onSent)
		return
	}
	var cmd *matrix.PreparedCommand
	if total == 0 && !strings.HasPrefix(text, "//") && !cs.commandWarning.Get().sendsAsText(text) {
		var err error
		if cmd, err = a.matrix.PrepareSlashCommand(rid, text, rel); err != nil {
			cs.commandWarning.Set(&commandWarning{text: text, err: err})
			return
		}
	}
	cs.commandWarning.Set(nil)
	a.consumeUploads(target, uploads)
	previews := cs.takeLinkPreviews(rawText)
	cs.clearDraftTranslation()
	cs.text.Set("")
	cs.replyTo.Set(nil)
	a.recordComposerSend(rid, text, len(uploads), formatted)
	svc := a.matrix
	onSent(rid)
	sendText := func(ctx context.Context, r matrix.Relation) error {
		if rs, ok := sender.(richComposerSender); ok {
			return rs.SendRichText(ctx, rid, doc, text, r, formatted, previews)
		}
		return sender.SendText(ctx, rid, text, r, formatted, previews)
	}
	sendMedia := func(ctx context.Context, u *media.UploadedMedia, captionDoc *richeditor.Node, caption string, r matrix.Relation) error {
		if rs, ok := sender.(richComposerSender); ok {
			return rs.SendRichMedia(ctx, rid, u, captionDoc, caption, formatted, r)
		}
		return sender.SendMedia(ctx, rid, u, caption, formatted, r)
	}
	go func() {
		ctx := context.Background()
		switch len(uploads) {
		case 0:
			if strings.HasPrefix(text, "//") {
				text = text[1:]
				if doc != nil {
					doc = mxrich.StripSlashEscape(doc)
				}
			} else if cmd != nil {
				a.runPreparedCommand(cx, rid, cmd)
				return
			}
			if err := sendText(ctx, rel); err != nil {
				errCopy := err
				cx.Post(func() {
					a.showErrorToast(errCopy, locales.ChatSendFailed(cx, formatMatrixError(locales.For(cx), errCopy)))
				})
			} else {
				recordSentRichTextEmoji(svc, rid, doc, text, formatted)
			}
		case 1:
			if err := sendMedia(ctx, uploads[0], doc, text, rel); err != nil {
				errCopy := err
				cx.Post(func() {
					a.showErrorToast(errCopy, locales.ChatSendFailed(cx, formatMatrixError(locales.For(cx), errCopy)))
				})
			} else {
				recordSentRichTextEmoji(svc, rid, doc, text, formatted)
			}
		default:
			for i, u := range uploads {
				r := matrix.Relation{Thread: target.Thread}
				if i == 0 {
					r = rel
				}
				if err := sendMedia(ctx, u, nil, "", r); err != nil {
					errCopy := err
					cx.Post(func() {
						a.showErrorToast(errCopy, locales.ChatSendFailed(cx, formatMatrixError(locales.For(cx), errCopy)))
					})
					return
				}
			}
			if text != "" {
				if err := sendText(ctx, matrix.Relation{Thread: target.Thread}); err != nil {
					errCopy := err
					cx.Post(func() {
						a.showErrorToast(errCopy, locales.ChatSendFailed(cx, formatMatrixError(locales.For(cx), errCopy)))
					})
				} else {
					recordSentRichTextEmoji(svc, rid, doc, text, formatted)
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

func (a *App) recordComposerSend(rid id.RoomID, text string, count int, formatted bool) {
	a.prof.Record(uiprof.ActorUser, "user.send_message", string(rid), map[string]any{
		"has_text":     text != "",
		"upload_count": count,
		"formatted":    formatted,
	})
}

// stopAtEmoteChoice holds a formatted draft back when one of its :shortcode:
// tokens names images from several packs, and asks which one to send:
// Matrix 1.19 asks clients not to pick one on their own.
func (a *App) stopAtEmoteChoice(cs *composerState, rid id.RoomID, doc *richeditor.Node, text string, formatted bool, onSent func(id.RoomID)) bool {
	if !formatted || !strings.Contains(text, ":") || !draftRendersEmotes(text) {
		cs.emoteChoice.Set(nil)
		return false
	}
	idx := matrix.NewEmoteIndex(a.customEmojiPacks(rid))
	var choices []matrix.EmoteChoice
	if doc != nil {
		choices = idx.AmbiguousTokensInDoc(doc)
	} else {
		choices = idx.AmbiguousTokens(text)
	}
	if len(choices) == 0 {
		cs.emoteChoice.Set(nil)
		return false
	}
	cs.emoteChoice.Set(&emoteChoice{text: text, formatted: formatted, onSent: onSent, choice: choices[0]})
	return true
}

// draftRendersEmotes reports whether text is sent as a formatted message:
// any text but a slash command other than /me and /notice.
func draftRendersEmotes(text string) bool {
	name, _, isCommand := matrix.ParseSlashCommand(text)
	return !isCommand || name == "me" || name == "notice"
}

// chooseEmote puts cand's own token in place of the ambiguous one in cs's
// draft and carries on with the send the choice held back.
func (a *App) chooseEmote(cx *core.Scope, cs *composerState, cand matrix.EmoteCandidate) {
	pending := cs.emoteChoice.Get()
	if pending == nil {
		return
	}
	rid := a.composerTargetOf(cs).Room
	index := matrix.NewEmoteIndex(a.customEmojiPacks(rid))
	cs.emoteChoice.Set(nil)
	cs.text.Set(index.ReplaceEmoteCandidate(cs.text.Get(), pending.choice.Token, cand))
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
