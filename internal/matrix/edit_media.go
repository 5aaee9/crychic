// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base/richeditor"
	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/msc"
	"crychic/internal/mxrich"
	"crychic/internal/state"
)

// EditMediaCaption replaces targetEventID's media caption. An empty caption
// removes it. Other fields stay as the original event sent them, recovering a
// legacy media filename from body when it has none; only body, filename,
// format, formatted_body, mentions and bundled link previews change.
func (s *Service) EditMediaCaption(
	ctx context.Context,
	roomID id.RoomID,
	targetEventID id.EventID,
	caption string,
	formatted bool,
	previews []*event.BeeperLinkPreview,
) error {
	return s.editMediaCaption(ctx, roomID, targetEventID, nil, caption, formatted, previews)
}

// EditRichMediaCaption replaces targetEventID's media caption from a live rich
// editor AST (falling back to caption when doc is nil).
func (s *Service) EditRichMediaCaption(
	ctx context.Context,
	roomID id.RoomID,
	targetEventID id.EventID,
	doc *richeditor.Node,
	caption string,
	formatted bool,
	previews []*event.BeeperLinkPreview,
) error {
	return s.editMediaCaption(ctx, roomID, targetEventID, doc, caption, formatted, previews)
}

func (s *Service) editMediaCaption(
	ctx context.Context,
	roomID id.RoomID,
	targetEventID id.EventID,
	doc *richeditor.Node,
	caption string,
	formatted bool,
	previews []*event.BeeperLinkPreview,
) error {
	caption = strings.TrimSpace(caption)
	if doc != nil && mxrich.IsBlankDoc(doc) {
		doc = nil
		caption = ""
	}
	if roomID == "" || targetEventID == "" {
		return nil
	}
	if s.client == nil {
		return mxerr.ErrClientUnavailable
	}
	if strings.HasPrefix(string(targetEventID), "~") {
		return errors.New("message is still sending")
	}
	ev := s.loadEvent(ctx, roomID, targetEventID)
	if ev == nil || ev.RedactedBy != "" {
		return errors.New("original media message not found")
	}
	if ev.DecryptionError != "" && len(ev.Decrypted) == 0 {
		return errors.New("original media message cannot be decrypted")
	}
	if rawEventType(ev) != event.EventMessage.Type {
		return errors.New("message is not a media message")
	}
	replacement, edit, err := s.buildMediaCaptionEdit(ctx, roomID, targetEventID, ev, doc, caption, formatted, previews)
	if err != nil {
		return err
	}
	if _, err := s.client.SendRawMessageAndWait(ctx, roomID, replacement); err != nil {
		return err
	}
	now := time.Now()
	s.store.WithTrackedLock(func(st *state.Store) {
		st.ForEachRoomTimelineLocked(roomID, func(msgs []*state.Message) bool {
			changed := false
			for _, msg := range msgs {
				if msg != nil && msg.EventID == targetEventID && msg.AcceptsEdits() {
					edit.applyTo(msg)
					msg.IsEdited = true
					msg.EditedAt = now
					changed = true
				}
			}
			return changed
		})
	})
	s.notify()
	return nil
}

func rawEventType(ev *database.Event) string {
	if ev.DecryptedType != "" {
		return ev.DecryptedType
	}
	return ev.Type
}

func rawEventContent(ev *database.Event) []byte {
	if ev.DecryptedType != "" && len(ev.Decrypted) > 0 {
		return ev.Decrypted
	}
	return ev.Content
}

func isMediaMessageType(msgType string) bool {
	if state.IsGalleryType(msgType) {
		return true
	}
	switch event.MessageType(msgType) {
	case event.MsgImage, event.MsgVideo, event.MsgAudio, event.MsgFile:
		return true
	}
	return false
}

// buildMediaCaptionEdit builds the m.replace content for a media caption edit
// and the editContent to apply to the local timeline once the server accepts it.
func (s *Service) buildMediaCaptionEdit(
	ctx context.Context,
	roomID id.RoomID,
	targetEventID id.EventID,
	ev *database.Event,
	doc *richeditor.Node,
	caption string,
	formatted bool,
	previews []*event.BeeperLinkPreview,
) (map[string]json.RawMessage, editContent, error) {
	raw := rawEventContent(ev)
	if editEv := s.lastEditOf(ev); editEv != nil && editEv.RedactedBy == "" {
		editRaw := rawEventContent(editEv)
		if nc := gjson.GetBytes(editRaw, "m\\.new_content"); nc.IsObject() {
			raw = []byte(nc.Raw)
		}
	}
	base := unmarshalJSONObject(raw)
	if base == nil {
		return nil, editContent{}, errors.New("message content is invalid")
	}
	msgType := gjson.GetBytes(raw, "msgtype").Str
	if !isMediaMessageType(msgType) {
		return nil, editContent{}, errors.New("message is not a media message")
	}
	for _, key := range []string{"m.relates_to", "m.mentions", "m.new_content"} {
		delete(base, key)
	}
	for _, key := range msc.URLPreviews.Writes() {
		delete(base, key)
	}

	filename := ""
	if !state.IsGalleryType(msgType) {
		filename = gjson.GetBytes(raw, "filename").Str
		if filename == "" {
			filename = gjson.GetBytes(raw, "body").Str
		}
		if filename == "" {
			return nil, editContent{}, errors.New("media message has no filename")
		}
		filenameRaw, err := marshalVerbatim(filename)
		if err != nil {
			return nil, editContent{}, err
		}
		base["filename"] = filenameRaw
	}

	effectiveBody := caption
	if doc == nil && caption == "" {
		if state.IsGalleryType(msgType) {
			effectiveBody = ""
		} else {
			effectiveBody = filename
		}
		delete(base, "format")
		delete(base, "formatted_body")
		base["m.mentions"] = json.RawMessage(`{}`)
	} else {
		var text *event.MessageEventContent
		if doc != nil {
			text = s.renderRichContent(ctx, roomID, doc, formatted)
		} else {
			text = s.renderTextContent(ctx, roomID, caption, formatted)
		}
		effectiveBody = text.Body
		delete(base, "format")
		delete(base, "formatted_body")
		if text.Format != "" && text.FormattedBody != "" {
			formatRaw, err := marshalVerbatim(string(text.Format))
			if err != nil {
				return nil, editContent{}, err
			}
			formattedRaw, err := marshalVerbatim(text.FormattedBody)
			if err != nil {
				return nil, editContent{}, err
			}
			base["format"] = formatRaw
			base["formatted_body"] = formattedRaw
		}
		if text.Mentions != nil && (len(text.Mentions.UserIDs) > 0 || text.Mentions.Room) {
			mentionsRaw, err := marshalVerbatim(text.Mentions)
			if err != nil {
				return nil, editContent{}, err
			}
			base["m.mentions"] = mentionsRaw
		} else {
			base["m.mentions"] = json.RawMessage(`{}`)
		}
	}
	bodyRaw, err := marshalVerbatim(effectiveBody)
	if err != nil {
		return nil, editContent{}, err
	}
	base["body"] = bodyRaw

	if len(previews) > 0 {
		previewsRaw, err := marshalVerbatim(previews)
		if err != nil {
			return nil, editContent{}, err
		}
		for _, key := range msc.URLPreviews.Writes() {
			base[key] = previewsRaw
		}
	}
	newContentRaw, err := marshalVerbatim(base)
	if err != nil {
		return nil, editContent{}, err
	}

	top := make(map[string]json.RawMessage, len(base)+2)
	for key, value := range base {
		top[key] = value
	}
	delete(top, "format")
	delete(top, "formatted_body")
	fallbackRaw, err := marshalVerbatim("* " + effectiveBody)
	if err != nil {
		return nil, editContent{}, err
	}
	relRaw, err := marshalVerbatim(&event.RelatesTo{
		Type:    event.RelReplace,
		EventID: targetEventID,
	})
	if err != nil {
		return nil, editContent{}, err
	}
	top["body"] = fallbackRaw
	top["m.relates_to"] = relRaw
	top["m.new_content"] = newContentRaw

	edit := editContentFromNewContent(gjson.ParseBytes(newContentRaw))
	return top, edit, nil
}
