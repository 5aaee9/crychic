// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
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
	var eventID id.EventID
	s.store.WithRLock(func(st *state.Store) {
		var messages []*state.Message
		if thread != "" {
			if tt := st.ThreadTimelines[roomID]; tt != nil && tt.RootID == thread {
				messages = tt.Messages
			}
		}
		if messages == nil {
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
	if m.IsPending || m.IsStatus || m.IsRedacted || m.DecryptionError != "" ||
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
// m.new_content when the message was edited. It returns the event type to
// resend the content with.
func (s *Service) fuduContent(ctx context.Context, roomID id.RoomID, eventID id.EventID) (event.Type, json.RawMessage, bool) {
	ev := s.fuduSourceEvent(ctx, roomID, eventID)
	if ev == nil || ev.RoomID != roomID || ev.RedactedBy != "" {
		return event.Type{}, nil, false
	}
	rawType := ev.Type
	content := json.RawMessage(ev.Content)
	if ev.DecryptedType != "" {
		rawType = ev.DecryptedType
		content = json.RawMessage(ev.Decrypted)
	}
	if edit := s.lastEditOf(ev); edit != nil {
		editContent := edit.Content
		if edit.DecryptedType != "" {
			editContent = edit.Decrypted
		}
		var parsed struct {
			NewContent json.RawMessage `json:"m.new_content"`
		}
		if json.Unmarshal(editContent, &parsed) == nil && len(parsed.NewContent) > 0 && string(parsed.NewContent) != "null" {
			content = parsed.NewContent
		}
	}
	if len(content) == 0 || string(content) == "null" {
		return event.Type{}, nil, false
	}
	switch rawType {
	case event.EventMessage.Type:
		return event.EventMessage, content, true
	case event.EventSticker.Type:
		return event.EventSticker, content, true
	default:
		return event.Type{}, nil, false
	}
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
