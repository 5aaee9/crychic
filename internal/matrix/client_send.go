// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"strings"
	"time"

	"crychic/internal/matrix/media"

	"github.com/nsgo-dev/nsgo/base/richeditor"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"

	"crychic/internal/msc"
	"crychic/internal/mxrich"
	"crychic/internal/state"
	"crychic/internal/voicemsg"
)

// SendText sends a text message into a room (with Markdown formatting,
// MSC2545 custom emoji expansion, and @user mention links unless formatted is
// false), bundling previews from LinkPreviewForSend.
func (s *Service) SendText(ctx context.Context, roomID id.RoomID, text string, rel Relation, formatted bool, previews []*event.BeeperLinkPreview) error {
	return s.sendText(ctx, roomID, nil, text, rel, formatted, previews)
}

// SendRichText sends a message authored in the rich editor AST directly via
// mxrich.EncodeMatrix (falling back to text when doc is nil).
func (s *Service) SendRichText(ctx context.Context, roomID id.RoomID, doc *richeditor.Node, text string, rel Relation, formatted bool, previews []*event.BeeperLinkPreview) error {
	return s.sendText(ctx, roomID, doc, text, rel, formatted, previews)
}

func (s *Service) sendText(ctx context.Context, roomID id.RoomID, doc *richeditor.Node, text string, rel Relation, formatted bool, previews []*event.BeeperLinkPreview) error {
	content, relatesTo, mentions := s.buildRichMessage(ctx, roomID, doc, text, rel, formatted)
	if content == nil {
		return nil
	}
	// Pass "" as the raw text argument so hicli.SendMessage preserves our
	// pre-built content.Body, content.Format, and content.FormattedBody instead
	// of re-rendering Markdown and overwriting them.
	evt, err := s.client.SendMessage(ctx, roomID, content, nil, "", relatesTo, mentions, previews)
	if err != nil {
		return err
	}
	if evt != nil {
		s.ingestSingleEvent(roomID, evt)
		s.notify()
	}
	return nil
}

// buildRichMessage renders doc (when non-nil) or text for roomID the way
// SendRichText/SendText sends it, and returns the relation and mentions of rel
// to send with it. It returns a nil content when there is nothing to send.
func (s *Service) buildRichMessage(ctx context.Context, roomID id.RoomID, doc *richeditor.Node, text string, rel Relation, formatted bool) (*event.MessageEventContent, *event.RelatesTo, *event.Mentions) {
	if roomID == "" {
		return nil, nil, nil
	}
	if doc != nil {
		if mxrich.IsBlankDoc(doc) {
			return nil, nil, nil
		}
		relatesTo, mentions := s.relatesTo(roomID, rel)
		return s.renderRichContent(ctx, roomID, doc, formatted), relatesTo, mentions
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, nil, nil
	}

	relatesTo, mentions := s.relatesTo(roomID, rel)
	return s.renderTextContent(ctx, roomID, text, formatted), relatesTo, mentions
}

// renderRichContent encodes a live Rich Text AST for text and media captions.
func (s *Service) renderRichContent(ctx context.Context, roomID id.RoomID, doc *richeditor.Node, formatted bool) *event.MessageEventContent {
	var packs []state.CustomEmojiPack
	var members []state.Member
	if formatted {
		plain := mxrich.EncodePlainText(doc)
		if strings.Contains(plain, ":") {
			packs = s.GetCustomEmojiPacks(ctx, roomID)
		}
		members = s.roomMembersSnapshot(roomID)
	}
	return BuildRichTextContent(doc, formatted, packs, members)
}

// renderTextContent builds the text content for text and media caption
// messages, without any relation or mentions of a reply.
func (s *Service) renderTextContent(ctx context.Context, roomID id.RoomID, text string, formatted bool) *event.MessageEventContent {
	var packs []state.CustomEmojiPack
	if formatted && strings.Contains(text, ":") {
		packs = s.GetCustomEmojiPacks(ctx, roomID)
	}
	var members []state.Member
	if formatted && strings.Contains(text, "@") {
		members = s.roomMembersSnapshot(roomID)
	}
	return BuildTextContentFull(text, formatted, packs, members)
}

// Finish prebuilt messages like hicli.SendMessage, excluding the sender
// from reply mentions. Scheduled messages and galleries cannot be edits.
func composeMessageContent(base *event.MessageEventContent, relatesTo *event.RelatesTo, mentions *event.Mentions, previews []*event.BeeperLinkPreview, self id.UserID) *event.MessageEventContent {
	content := *base
	if content.Mentions == nil {
		content.Mentions = &event.Mentions{}
	} else {
		copied := *content.Mentions
		copied.UserIDs = append([]id.UserID(nil), copied.UserIDs...)
		content.Mentions = &copied
	}
	if mentions != nil {
		content.Mentions.Room = content.Mentions.Room || mentions.Room
		for _, userID := range mentions.UserIDs {
			if userID != self {
				content.Mentions.Add(userID)
			}
		}
	}
	content.BeeperLinkPreviews = previews
	content.RelatesTo = relatesTo
	return &content
}

// SendSticker sends a Matrix m.sticker event to roomID, optionally replying to
// rel (mentioning the replied-to sender) and attaching MSC4459 image source pack metadata when known.
func (s *Service) SendSticker(ctx context.Context, roomID id.RoomID, sticker state.CustomEmoji, sourcePack *ImageSourcePackRef, rel Relation) error {
	if s == nil || s.client == nil {
		return errors.New("not connected")
	}
	if roomID == "" || !validPackMXC(sticker.URL) {
		return errors.New("invalid sticker")
	}
	payload := imagePackStickerContent(sticker)
	if relatesTo, mentions := s.relatesTo(roomID, rel); relatesTo != nil {
		payload["m.relates_to"] = relatesTo
		if mentions != nil && s.client.Account != nil && rel.ReplyTo.Sender != s.client.Account.UserID {
			payload["m.mentions"] = mentions
		}
	}
	if sourcePack != nil && sourcePack.RoomID != "" {
		packMap := map[string]ImageSourcePackRef{string(sticker.URL): *sourcePack}
		for _, key := range msc.ImageSourcePacks.Writes() {
			payload[key] = packMap
		}
	}
	return s.sendEventWithEcho(ctx, roomID, event.EventSticker, payload)
}

func (s *Service) sendEventWithEcho(ctx context.Context, to id.RoomID, evtType event.Type, content any) error {
	ev, err := s.client.Send(ctx, to, evtType, content, false, false)
	if err != nil {
		return err
	}
	if ev != nil {
		s.ingestSingleEvent(to, ev)
		s.notify()
	}
	return nil
}

func imagePackStickerContent(sticker state.CustomEmoji) map[string]any {
	body := sticker.Body
	if body == "" {
		body = sticker.Shortcode
	}
	if body == "" {
		body = "Sticker"
	}
	info := make(map[string]jsontext.Value)
	if sticker.ImageInfo != "" {
		_ = json.Unmarshal([]byte(sticker.ImageInfo), &info)
	} else {
		// Older recent items retain only the metadata needed for their preview.
		if sticker.MIME != "" {
			info["mimetype"], _ = json.Marshal(sticker.MIME)
		}
		if sticker.Width > 0 {
			info["w"], _ = json.Marshal(sticker.Width)
		}
		if sticker.Height > 0 {
			info["h"], _ = json.Marshal(sticker.Height)
		}
		if sticker.Size > 0 {
			info["size"], _ = json.Marshal(sticker.Size)
		}
	}
	if info == nil {
		info = make(map[string]jsontext.Value)
	}
	return map[string]any{"body": body, "url": string(sticker.URL), "info": info}
}

// UploadMedia uploads a local file for the given room, encrypting it when the
// room is encrypted, and reports progress through onProgress.
func (s *Service) UploadMedia(
	ctx context.Context,
	roomID id.RoomID,
	filePath string,
	filename string,
	mimeHint string,
	onProgress func(media.UploadProgress),
) (*media.UploadedMedia, error) {
	if s.media == nil {
		return nil, errors.New("media manager unavailable")
	}
	encrypt := s.IsRoomEncrypted(ctx, roomID)
	return s.media.UploadMedia(ctx, filePath, filename, mimeHint, encrypt, onProgress)
}

// voiceFilename is the file name every voice message goes by.
const voiceFilename = "Voice message.ogg"

// UploadVoice uploads a recorded Ogg Opus voice message for the given room
// and marks it as one (MSC3245), with the duration and waveform MSC1767
// audio carries. Send it with SendMedia.
func (s *Service) UploadVoice(
	ctx context.Context,
	roomID id.RoomID,
	filePath string,
	rec voicemsg.Result,
	onProgress func(media.UploadProgress),
) (*media.UploadedMedia, error) {
	media, err := s.UploadMedia(ctx, roomID, filePath, voiceFilename, "audio/ogg", onProgress)
	if err != nil {
		return nil, err
	}
	markVoice(media.Content, rec)
	return media, nil
}

func markVoice(content *event.MessageEventContent, rec voicemsg.Result) {
	ms := int(rec.Duration.Milliseconds())
	content.MsgType = event.MsgAudio
	if content.Info == nil {
		content.Info = &event.FileInfo{}
	}
	content.Info.MimeType = "audio/ogg"
	content.Info.Duration = ms
	content.MSC1767Audio = &event.MSC1767Audio{Duration: ms, Waveform: rec.Waveform}
	content.MSC3245Voice = &event.MSC3245Voice{}
}

// SendMedia sends a previously uploaded media message (with an optional
// caption and reply target) and ingests the optimistic event. The caption is
// rendered as SendText renders text, formatted unless formatted is false.
func (s *Service) SendMedia(
	ctx context.Context,
	roomID id.RoomID,
	media *media.UploadedMedia,
	caption string,
	formatted bool,
	rel Relation,
) error {
	return s.sendMedia(ctx, roomID, media, nil, caption, formatted, rel)
}

// SendRichMedia sends a previously uploaded media message whose caption was
// authored in the rich editor AST (falling back to caption when doc is nil).
func (s *Service) SendRichMedia(
	ctx context.Context,
	roomID id.RoomID,
	media *media.UploadedMedia,
	doc *richeditor.Node,
	caption string,
	formatted bool,
	rel Relation,
) error {
	return s.sendMedia(ctx, roomID, media, doc, caption, formatted, rel)
}

func (s *Service) sendMedia(
	ctx context.Context,
	roomID id.RoomID,
	media *media.UploadedMedia,
	doc *richeditor.Node,
	caption string,
	formatted bool,
	rel Relation,
) error {
	if media == nil || media.Content == nil || roomID == "" {
		return nil
	}
	contentCopy := *media.Content
	var relatesTo *event.RelatesTo
	var mentions *event.Mentions
	if text, rt, m := s.buildRichMessage(ctx, roomID, doc, caption, rel, formatted); text != nil {
		// The caption replaces the body, so the filename stays in its own
		// field (Matrix 1.10 media captions).
		if contentCopy.FileName == "" {
			contentCopy.FileName = contentCopy.Body
		}
		contentCopy.Body = text.Body
		contentCopy.Format = text.Format
		contentCopy.FormattedBody = text.FormattedBody
		contentCopy.Mentions = text.Mentions
		relatesTo, mentions = rt, m
	} else {
		relatesTo, mentions = s.relatesTo(roomID, rel)
	}
	// An empty text makes hicli send the content as built here.
	evt, err := s.client.SendMessage(ctx, roomID, &contentCopy, media.Extra, "", relatesTo, mentions, nil)
	if err != nil {
		return err
	}
	if evt != nil {
		s.ingestSingleEvent(roomID, evt)
		s.notify()
	}
	return nil
}

// ToggleReaction sends or redacts an emoji reaction on an event, updating the
// local timeline state immediately so own reactions appear and disappear live.
func (s *Service) ToggleReaction(ctx context.Context, roomID id.RoomID, eventID id.EventID, emoji string) error {
	if roomID == "" || eventID == "" || emoji == "" {
		return nil
	}

	var reacted bool
	var ownReactionID id.EventID
	s.store.WithRLock(func(st *state.Store) {
		check := func(msgs []*state.Message) {
			for _, m := range msgs {
				if m != nil && m.EventID == eventID {
					for _, r := range m.Reactions {
						if r.Key == emoji && r.Reacted {
							reacted = true
							ownReactionID = r.OwnEventID
						}
					}
				}
			}
		}
		check(st.ActiveTimelineLocked(roomID))
		if !reacted && st.FocusedTimelines[roomID] != nil {
			check(st.Timelines[roomID])
		}
	})

	// If the local state holds a pending echo ID ("~...") or no ID yet, resolve
	// the authoritative server reaction event ID from hicli's local DB.
	if reacted && (ownReactionID == "" || strings.HasPrefix(string(ownReactionID), "~")) && s.client != nil && s.client.DB != nil {
		if ev, err := s.client.DB.Event.GetByID(ctx, roomID, eventID); err == nil && ev != nil {
			if err := s.client.DB.Event.FillReactionCounts(ctx, roomID, []*database.Event{ev}); err == nil {
				for _, candidate := range ev.OwnReactions[emoji] {
					if candidate != "" && !strings.HasPrefix(string(candidate), "~") {
						ownReactionID = candidate
						break
					}
				}
			}
		}
	}

	if reacted {
		if ownReactionID == "" || strings.HasPrefix(string(ownReactionID), "~") {
			return errors.New("reaction is still sending")
		}
		if _, err := s.client.Client.RedactEvent(ctx, roomID, ownReactionID); err != nil {
			return err
		}
		s.store.WithTrackedLock(func(st *state.Store) {
			applyLocalReactionDeltaLocked(st, roomID, eventID, emoji, "", -1)
		})
		s.notify()
		return nil
	}

	var payload any = &event.ReactionEventContent{
		RelatesTo: event.RelatesTo{
			Type:    event.RelAnnotation,
			EventID: eventID,
			Key:     emoji,
		},
	}
	if strings.HasPrefix(emoji, "mxc://") {
		if ref := s.findCustomEmojiSourcePack(ctx, roomID, id.ContentURIString(emoji)); ref != nil {
			packMap := map[string]ImageSourcePackRef{emoji: *ref}
			content := map[string]any{
				"m.relates_to": map[string]any{
					"rel_type": string(event.RelAnnotation),
					"event_id": string(eventID),
					"key":      emoji,
				},
			}
			for _, key := range msc.ImageSourcePacks.Writes() {
				content[key] = packMap
			}
			payload = content
		}
	}
	sentEvt, err := s.client.Send(ctx, roomID, event.EventReaction, payload, false, false)
	if err != nil {
		return err
	}
	var ownID id.EventID
	if sentEvt != nil {
		ownID = sentEvt.ID
	}
	s.store.WithTrackedLock(func(st *state.Store) {
		applyLocalReactionDeltaLocked(st, roomID, eventID, emoji, ownID, +1)
	})
	s.notify()
	return nil
}

// CanRedactMessage reports whether the logged-in user can delete a message sent
// by sender in roomID (always true for own messages, or when the user's power
// level meets the room's redact threshold, defaulting to 50).
func (s *Service) CanRedactMessage(ctx context.Context, roomID id.RoomID, sender id.UserID) bool {
	if s == nil || roomID == "" {
		return false
	}
	self := s.selfUserID()
	if self == "" {
		return false
	}
	if sender != "" && sender == self {
		return true
	}
	if s.client == nil || s.client.ClientStore == nil {
		return false
	}
	pl, err := s.client.ClientStore.GetPowerLevels(ctx, roomID)
	if err != nil || pl == nil {
		return false
	}
	return pl.GetUserLevel(self) >= pl.Redact()
}

// RedactMessage deletes an event in roomID with an optional reason, updating
// local timeline state immediately so the verbose deletion notice appears live.
func (s *Service) RedactMessage(ctx context.Context, roomID id.RoomID, eventID id.EventID, reason string) error {
	if roomID == "" || eventID == "" {
		return nil
	}
	if strings.HasPrefix(string(eventID), "~") {
		return errors.New("message is still sending")
	}
	reason = strings.TrimSpace(reason)
	var extra mautrix.ReqRedact
	if reason != "" {
		extra.Reason = reason
	}
	resp, err := s.client.Client.RedactEvent(ctx, roomID, eventID, extra)
	if err != nil {
		return err
	}
	if resp != nil {
		s.timeline.markRedacted(eventID, resp.EventID)
	}
	self := s.selfUserID()
	selfName := ""
	if self != "" {
		selfName = s.roomState.MemberName(roomID, self)
	}
	s.store.WithTrackedLock(func(st *state.Store) {
		st.ForEachRoomTimelineLocked(roomID, func(msgs []*state.Message) bool {
			changed := false
			for i, msg := range msgs {
				if msg != nil && msg.EventID == eventID {
					cp := *msg
					cp.MarkRedacted(self, selfName, reason)
					msgs[i] = &cp
					changed = true
				}
			}
			return changed
		})
	})
	s.notify()
	return nil
}

// EditMessage sends an m.replace edit for targetEventID (with Markdown and
// custom emoji expansion when formatted is true) and updates local state once
// the homeserver accepts it.
func (s *Service) EditMessage(ctx context.Context, roomID id.RoomID, targetEventID id.EventID, newText string, formatted bool, previews []*event.BeeperLinkPreview) error {
	return s.editMessage(ctx, roomID, targetEventID, nil, newText, formatted, previews)
}

// EditRichMessage sends an m.replace edit for targetEventID from a live rich
// editor AST (falling back to newText when doc is nil).
func (s *Service) EditRichMessage(ctx context.Context, roomID id.RoomID, targetEventID id.EventID, doc *richeditor.Node, newText string, formatted bool, previews []*event.BeeperLinkPreview) error {
	return s.editMessage(ctx, roomID, targetEventID, doc, newText, formatted, previews)
}

func (s *Service) editMessage(ctx context.Context, roomID id.RoomID, targetEventID id.EventID, doc *richeditor.Node, newText string, formatted bool, previews []*event.BeeperLinkPreview) error {
	if roomID == "" || targetEventID == "" {
		return nil
	}
	if doc != nil {
		if mxrich.IsBlankDoc(doc) {
			return nil
		}
	} else {
		newText = strings.TrimSpace(newText)
		if newText == "" {
			return nil
		}
	}
	if strings.HasPrefix(string(targetEventID), "~") {
		return errors.New("message is still sending")
	}
	var content *event.MessageEventContent
	if doc != nil {
		content = s.renderRichContent(ctx, roomID, doc, formatted)
	} else {
		content = s.renderTextContent(ctx, roomID, newText, formatted)
	}
	relatesTo := &event.RelatesTo{
		Type:    event.RelReplace,
		EventID: targetEventID,
	}
	if _, err := s.client.SendMessageAndWait(ctx, roomID, content, nil, "", relatesTo, nil, previews); err != nil {
		return err
	}
	edit := editContent{Body: content.Body, FormattedBody: content.FormattedBody}
	if len(previews) > 0 {
		edit.LinkPreview = LinkPreviewState(previews[0])
	}
	now := time.Now()
	s.store.WithTrackedLock(func(st *state.Store) {
		st.ForEachRoomTimelineLocked(roomID, func(msgs []*state.Message) bool {
			changed := false
			for i, msg := range msgs {
				if msg != nil && msg.EventID == targetEventID && msg.AcceptsEdits() {
					cp := *msg
					edit.applyTo(&cp)
					cp.IsEdited = true
					cp.EditedAt = now
					msgs[i] = &cp
					changed = true
				}
			}
			return changed
		})
	})
	s.notify()
	return nil
}

// ResendMessage retries sending a failed local event by its transaction ID,
// immediately transitioning the timeline row back to the "sending" state.
func (s *Service) ResendMessage(ctx context.Context, roomID id.RoomID, txnID string) error {
	if roomID == "" || txnID == "" || s.client == nil {
		return nil
	}
	setError := func(sendError string) {
		s.store.WithTrackedLock(func(st *state.Store) {
			for i, msg := range st.Timelines[roomID] {
				if msg != nil && msg.TransactionID == txnID {
					cp := *msg
					cp.SendError = sendError
					if sendError == "" {
						cp.SendAborted = false
					}
					cp.IsPending = true
					st.Timelines[roomID][i] = &cp
					st.TimelineRev[roomID]++
					st.MarkRoomDirtyLocked(roomID, state.DomainTimeline)
					break
				}
			}
		})
		s.notify()
	}
	setError("")
	if _, err := s.client.Resend(ctx, txnID); err != nil {
		setError(err.Error())
		return err
	}
	return nil
}

// CancelSending cancels a sending or failed message. The SendComplete it
// causes removes the message, or marks it aborted when its request had
// already started.
func (s *Service) CancelSending(ctx context.Context, txnID string) error {
	if s.client == nil {
		return errors.New("not connected")
	}
	return s.client.CancelSend(ctx, txnID)
}
