// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package calls keeps the MatrixRTC calls of an account: who is in each
// room's call, the invites, the media keys and this device's own membership.
package calls

import (
	"context"
	"sync"

	"github.com/rs/zerolog"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/hicli"
	"crychic/internal/matrix/delayed"
	"crychic/internal/matrix/sticky"
	"crychic/internal/state"
)

// Host is what calls need from the account service around them.
type Host interface {
	MemberName(roomID id.RoomID, userID id.UserID) string
	MemberAvatar(roomID id.RoomID, userID id.UserID) id.ContentURIString
	PowerLevels(ctx context.Context, roomID id.RoomID) *event.PowerLevelsEventContent
	IsIgnored(userID id.UserID) bool
	DelayedEvents() delayed.Support
	// Notify tells the UI that the store changed.
	Notify()
	// IncomingCall announces a new invite, and IncomingCallEnded takes the
	// room's announcement back. Both run after the store is updated.
	IncomingCall(state.IncomingCall)
	IncomingCallEnded(id.RoomID)
}

// Calls keeps the rooms' MatrixRTC calls and this account's membership in one.
type Calls struct {
	host   Host
	client func() *hicli.HiClient
	store  *state.Store
	prefs  func() *config.AccountPrefsStore
	log    zerolog.Logger
	sticky *sticky.Tracker

	// rtc holds the rooms' call memberships.
	rtc rtcTracker
	// call is this device's call membership, nil outside a call.
	callMu       sync.Mutex
	call         *CallSession
	callObserver CallObserver
	callKeys     callKeyStore
	// mesh routes MSC4575 full mesh signals to the call.
	mesh meshState
}

// New returns the calls of one account. client and prefs are looked up on
// each use, since both are replaced while calls live on.
func New(host Host, client func() *hicli.HiClient, store *state.Store, prefs func() *config.AccountPrefsStore, log zerolog.Logger, tracker *sticky.Tracker) *Calls {
	return &Calls{host: host, client: client, store: store, prefs: prefs, log: log, sticky: tracker}
}

// Clear forgets the calls and their keys.
func (s *Calls) Clear() {
	s.rtc.clear()
	s.callKeys.clear()
}
