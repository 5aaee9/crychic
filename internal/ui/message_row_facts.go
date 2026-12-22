// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/state"
)

// threadSummaryRowHeight is the estimated height of a thread summary row,
// including its top margin.
const threadSummaryRowHeight = core.Points(37)

func isPollMessage(m *state.Message) bool {
	return m != nil && !m.IsRedacted && m.Poll != nil
}

func canRerequestKey(m *state.Message) bool {
	return m != nil && !m.IsRedacted && m.DecryptionError != "" && m.MegolmSessionID != "" && m.RoomID != "" && m.Sender != ""
}
