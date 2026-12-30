// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package translation

import (
	"strings"

	"crychic/internal/state"
)

// RequestForMessage snapshots the displayed content, after reply and edit
// processing. Only Matrix HTML populates FormattedBody during decoding.
func RequestForMessage(message *state.Message, languages LanguagePair) (MessageRef, Request, bool) {
	if message == nil || message.IsIgnored || message.IsRedacted || message.IsPending || message.DecryptionError != "" ||
		message.RoomID == "" || message.EventID == "" || message.IsSticker ||
		(message.MediaMXC != "" && message.MediaFilename != "" && message.Body == message.MediaFilename &&
			strings.TrimSpace(message.FormattedBody) == "") {
		return MessageRef{}, Request{}, false
	}
	body, format := message.Body, TextPlain
	if strings.TrimSpace(message.FormattedBody) != "" {
		body, format = message.FormattedBody, TextHTML
	} else if strings.TrimSpace(body) == "" {
		return MessageRef{}, Request{}, false
	}
	ref := MessageRef{RoomID: string(message.RoomID), EventID: string(message.EventID)}
	return ref, Request{
		Languages: languages,
		Format:    format,
		Segments:  []Segment{{Text: body}},
	}, true
}
