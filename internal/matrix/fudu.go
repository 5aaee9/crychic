// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strings"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/state"
)

const msgTypeSticker = "m.sticker"

// lastFuduEvent returns the newest repeatable m.text or m.sticker event in the
// room, reading the open thread's timeline when thread is set. Status changes,
// redactions, pending messages and other message types are skipped.
func (s *Service) lastFuduEvent(roomID id.RoomID, thread id.EventID) (id.EventID, bool) {
	if s.store == nil {
		return "", false
	}
	var eventID id.EventID
	s.store.WithRLock(func(st *state.Store) {
		var messages []*state.Message
		if thread != "" {
			if tt := st.ThreadTimelines[roomID]; tt != nil && tt.RootID == thread {
				messages = tt.Messages
			}
		} else {
			messages = st.ActiveTimelineLocked(roomID)
		}
		for i := len(messages) - 1; i >= 0; i-- {
			if repeatableMessage(messages[i]) {
				eventID = messages[i].EventID
				return
			}
		}
	})
	return eventID, eventID != ""
}

func repeatableMessage(m *state.Message) bool {
	if m == nil || m.Sender == "" || m.EventID == "" {
		return false
	}
	if m.IsPending || m.IsStatus || m.IsIgnored || m.IsRedacted || m.DecryptionError != "" ||
		m.UnsupportedType != "" || m.Unrenderable || m.Forward != nil {
		return false
	}
	if m.IsSticker || m.MsgType == msgTypeSticker {
		return m.MediaMXC != "" || m.MediaFile != nil
	}
	return m.MsgType == string(event.MsgText) && strings.TrimSpace(m.Body) != "" &&
		m.MediaMXC == "" && len(m.Gallery) == 0 && m.Location == nil && m.Poll == nil
}

// fuduContent loads eventID's raw content for /fudu, using the latest edit's
// m.new_content when the message was edited. It strips original relations and
// mentions, applies the current reply/thread relation, and returns the event
// type and JSON payload to send.
func (s *Service) fuduContent(
	ctx context.Context,
	roomID id.RoomID,
	eventID id.EventID,
	relatesTo *event.RelatesTo,
	mentions *event.Mentions,
) (event.Type, jsontext.Value, bool) {
	ev := s.fuduSourceEvent(ctx, roomID, eventID)
	if ev == nil || ev.RoomID != roomID || ev.RedactedBy != "" {
		return event.Type{}, nil, false
	}
	rawType := ev.Type
	rawContent := ev.Content
	if ev.DecryptedType != "" {
		rawType = ev.DecryptedType
		rawContent = ev.Decrypted
	}
	var evtType event.Type
	switch rawType {
	case event.EventMessage.Type:
		evtType = event.EventMessage
	case event.EventSticker.Type:
		evtType = event.EventSticker
	default:
		return event.Type{}, nil, false
	}

	orig := unmarshalJSONObject(rawContent)
	if orig == nil {
		return event.Type{}, nil, false
	}
	fields := orig
	if edit := s.lastEditOf(ev); edit != nil {
		editContent := edit.Content
		if edit.DecryptedType != "" {
			editContent = edit.Decrypted
		}
		var parsed struct {
			NewContent jsontext.Value `json:"m.new_content"`
		}
		if json.Unmarshal(editContent, &parsed) == nil {
			if edited := unmarshalJSONObject(parsed.NewContent); edited != nil {
				fields = edited
			}
		}
	}

	hadReply := hasReplyRelation(orig["m.relates_to"])
	delete(fields, "m.relates_to")
	delete(fields, "m.mentions")
	delete(fields, "m.new_content")
	if evtType == event.EventMessage && hadReply {
		if _, err := stripReplyFallback(fields); err != nil {
			return event.Type{}, nil, false
		}
	}

	if relatesTo != nil {
		rawRel, err := marshalVerbatim(relatesTo)
		if err != nil {
			return event.Type{}, nil, false
		}
		fields["m.relates_to"] = rawRel
	}
	var outMentions event.Mentions
	if mentions != nil {
		self := s.selfUserID()
		for _, userID := range mentions.UserIDs {
			if userID != "" && userID != self {
				outMentions.Add(userID)
			}
		}
		outMentions.Room = mentions.Room
	}
	if len(outMentions.UserIDs) > 0 || outMentions.Room {
		rawMentions, err := marshalVerbatim(outMentions)
		if err != nil {
			return event.Type{}, nil, false
		}
		fields["m.mentions"] = rawMentions
	} else if evtType == event.EventMessage {
		fields["m.mentions"] = jsontext.Value(`{}`)
	}

	out, err := marshalVerbatim(fields)
	if err != nil {
		return event.Type{}, nil, false
	}
	return evtType, out, true
}

func unmarshalJSONObject(raw []byte) map[string]jsontext.Value {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' {
		return nil
	}
	var obj map[string]jsontext.Value
	if json.Unmarshal(raw, &obj) != nil || obj == nil {
		return nil
	}
	return obj
}

func hasReplyRelation(raw jsontext.Value) bool {
	rel := unmarshalJSONObject(raw)
	if rel == nil {
		return false
	}
	return unmarshalJSONObject(rel["m.in_reply_to"]) != nil
}

func (s *Service) fuduSourceEvent(ctx context.Context, roomID id.RoomID, eventID id.EventID) *database.Event {
	if s.eventCache != nil {
		s.mu.Lock()
		ev := s.eventCache.GetByID(eventID)
		s.mu.Unlock()
		if ev != nil {
			return ev
		}
	}
	if s.client != nil && s.client.DB != nil {
		if ev, err := s.client.DB.Event.GetByID(ctx, roomID, eventID); err == nil {
			return ev
		}
	}
	return nil
}
