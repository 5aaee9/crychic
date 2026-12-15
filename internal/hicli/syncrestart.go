// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"time"

	"github.com/rs/zerolog"

	"crychic/internal/backoff"
)

// maxSyncRestarts is how many times in a row sync starts itself again after
// a fatal error. Past that it waits for Retry now or a network change, so an
// error that every attempt hits does not keep the client busy.
const maxSyncRestarts = 5

// syncRestartBackoff paces those restarts. A fatal sync error usually means
// local storage failed, so the wait is long enough for that to clear.
var syncRestartBackoff = backoff.Slow

// scheduleSyncRestart starts sync again after a backoff, unless it already
// restarted maxSyncRestarts times without a successful sync in between.
func (h *HiClient) scheduleSyncRestart(log zerolog.Logger) {
	restart := int(h.syncRestarts.Add(1))
	if restart > maxSyncRestarts {
		log.Warn().Int("restarts", restart-1).Msg("Sync keeps failing, not restarting it on its own again")
		return
	}
	delay := syncRestartBackoff.Delay(restart - 1)
	log.Info().Int("restart", restart).Dur("restart_in", delay).Msg("Restarting sync after a fatal error")
	timer := time.AfterFunc(delay, func() {
		if h.IsSyncing() || !h.IsLoggedIn() {
			return
		}
		h.Sync()
	})
	if old := h.syncRestartTimer.Swap(timer); old != nil {
		old.Stop()
	}
}

// cancelSyncRestart drops a pending restart, for when sync is stopped on
// purpose.
func (h *HiClient) cancelSyncRestart() {
	if timer := h.syncRestartTimer.Swap(nil); timer != nil {
		timer.Stop()
	}
}
