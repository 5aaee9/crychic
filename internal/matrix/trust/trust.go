// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package trust verifies this device, keeps the account's encryption identity
// and judges the devices that messages come from.
package trust

import (
	"context"
	"encoding/json/jsontext"
	"sync"

	"github.com/rs/zerolog"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli"
	"crychic/internal/hicli/database"
	"crychic/internal/state"
)

// Host is what trust needs from the account service around it.
type Host interface {
	// Notify tells the UI that the store changed.
	Notify()
	StoreLocalAccount(*database.Account)
	// LoggingOut reports whether a logout is replacing the client.
	LoggingOut() bool
	// ScansQRCodes reports whether this device can scan the verification QR
	// code another device shows.
	ScansQRCodes() bool
	// Reload loads the session again once this device is verified.
	Reload(context.Context)
	IsIgnored(userID id.UserID) bool
	UpdateAccountData(ctx context.Context, typ string, build func(jsontext.Value) (any, bool, error)) error
}

// Trust verifies this device, holds the account's encryption identity and
// judges the devices that messages come from.
type Trust struct {
	host   Host
	client func() *hicli.HiClient
	store  *state.Store
	log    zerolog.Logger

	// verifier belongs to one client; Init replaces it.
	verifier *verifier

	senderMu       sync.Mutex
	senderInsecure senderTrustCache

	// keyBackupPrefMu serializes key backup choice writes; keyBackupPrefs is
	// guarded by the store lock.
	keyBackupPrefMu sync.Mutex
	keyBackupPrefs  keyBackupPrefs
}

// New returns the trust state of one account. client is looked up on
// each use, since Logout replaces it.
func New(host Host, client func() *hicli.HiClient, store *state.Store, log zerolog.Logger) *Trust {
	return &Trust{host: host, client: client, store: store, log: log, senderInsecure: make(senderTrustCache)}
}

// ClearSenders forgets what is known of the devices messages came from.
func (s *Trust) ClearSenders() {
	s.senderMu.Lock()
	clear(s.senderInsecure)
	s.senderMu.Unlock()
}

func (s *Trust) selfUserID() id.UserID {
	var uid id.UserID
	s.store.WithRLock(func(st *state.Store) { uid = st.Account.UserID })
	return uid
}
