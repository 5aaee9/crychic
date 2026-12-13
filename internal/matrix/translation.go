// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"strings"

	"crychic/internal/state"
	"crychic/internal/translation"
)

// BuildTranslationRequest snapshots the displayed content, after reply and edit
// processing. Only Matrix HTML populates FormattedBody during decoding.
func BuildTranslationRequest(message *state.Message, languages translation.LanguagePair) (translation.MessageRef, translation.Request, bool) {
	if message == nil || message.IsRedacted || message.IsPending || message.DecryptionError != "" ||
		message.RoomID == "" || message.EventID == "" || message.IsSticker ||
		(message.MediaMXC != "" && message.MediaFilename != "" && message.Body == message.MediaFilename &&
			strings.TrimSpace(message.FormattedBody) == "") {
		return translation.MessageRef{}, translation.Request{}, false
	}
	body, format := message.Body, translation.TextPlain
	if strings.TrimSpace(message.FormattedBody) != "" {
		body, format = message.FormattedBody, translation.TextHTML
	} else if strings.TrimSpace(body) == "" {
		return translation.MessageRef{}, translation.Request{}, false
	}
	ref := translation.MessageRef{RoomID: string(message.RoomID), EventID: string(message.EventID)}
	return ref, translation.Request{
		Languages: languages,
		Format:    format,
		Segments:  []translation.Segment{{Text: body}},
	}, true
}
