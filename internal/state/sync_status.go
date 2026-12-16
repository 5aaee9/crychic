// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state

// SyncStatus is where the account's sync loop stands, as hicli reports it.
type SyncStatus string

const (
	// SyncWaiting means sync has not started or is paused.
	SyncWaiting SyncStatus = "waiting"
	// SyncOK means the last sync request succeeded.
	SyncOK SyncStatus = "ok"
	// SyncErroring means sync requests fail and are being retried.
	SyncErroring SyncStatus = "erroring"
	// SyncFailed means sync stopped after an error it does not retry.
	SyncFailed SyncStatus = "permanently-failed"
)

// Failing reports whether sync requests are failing, retried or not.
func (s SyncStatus) Failing() bool {
	return s == SyncErroring || s == SyncFailed
}
