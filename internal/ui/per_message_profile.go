// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strings"

	"maunium.net/go/mautrix/event"

	"crychic/internal/locales"
	"crychic/internal/state"
)

// PMPMessageBody returns m's body with the sender-supplied PMP fallback
// prefix removed for timeline display.
func PMPMessageBody(m *state.Message) string {
	if m == nil {
		return ""
	}
	body := m.Body
	if p := m.PerMessageProfile; p != nil && p.HasFallback && p.DisplayName != "" {
		body = strings.TrimPrefix(body, p.DisplayName+": ")
	}
	return body
}

// PMPMessageFormattedBody returns m's HTML body with the PMP fallback
// element removed for timeline display.
func PMPMessageFormattedBody(m *state.Message) string {
	if m == nil {
		return ""
	}
	formatted := m.FormattedBody
	if p := m.PerMessageProfile; p != nil && p.HasFallback && p.DisplayName != "" && formatted != "" {
		formatted = event.HTMLProfileFallbackRegex.ReplaceAllLiteralString(formatted, "")
	}
	return formatted
}

// timelineMessageBodyText formats m's plain timeline body, including its
// localized placeholders for redacted, undecryptable, unsupported or
// unrenderable messages.
func timelineMessageBodyText(msgs locales.Messages, m *state.Message) string {
	if m == nil {
		return ""
	}
	if m.IsRedacted || m.DecryptionError != "" || m.UnsupportedType != "" || m.Unrenderable {
		return formatMessageBodyText(msgs, m)
	}
	return PMPMessageBody(m)
}

// perMessageProfileOverridden reports whether m's per-message profile changes
// the displayed name or avatar from the sender's account.
func perMessageProfileOverridden(m *state.Message) bool {
	if m == nil || m.PerMessageProfile == nil {
		return false
	}
	meta := m.DisplayAccount()
	return m.DisplayName() != meta.DisplayName() || m.Avatar() != meta.Avatar()
}
