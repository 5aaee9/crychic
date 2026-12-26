// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"crypto/ed25519"
	"sync"
	"time"

	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix/mxerr"
	"crychic/internal/matrix/trust"
	"crychic/internal/state"
)

const nfcInviteAutoAcceptTTL = 60 * time.Second

type nfcInviteAutoAccept struct {
	mu      sync.Mutex
	pending map[id.UserID]time.Time
}

func (a *nfcInviteAutoAccept) add(userID id.UserID, now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.pending == nil {
		a.pending = make(map[id.UserID]time.Time)
	}
	a.pending[userID] = now.Add(nfcInviteAutoAcceptTTL)
}

func (a *nfcInviteAutoAccept) take(userID id.UserID, now time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	exp, ok := a.pending[userID]
	if !ok {
		return false
	}
	delete(a.pending, userID)
	return now.Before(exp)
}

func (a *nfcInviteAutoAccept) clear() {
	a.mu.Lock()
	clear(a.pending)
	a.mu.Unlock()
}

// NFCLocalIdentity returns this account's local identity and Ed25519 signing
// callback for an offline NFC exchange.
func (s *Service) NFCLocalIdentity(ctx context.Context) (trust.NFCLocalCard, error) {
	if s.trust == nil {
		return trust.NFCLocalCard{}, mxerr.ErrNotLoggedIn
	}
	return s.trust.NFCLocalIdentity(ctx)
}

// VerifyUserByNFC verifies a peer's Matrix identity using keys proven over NFC
// and cross-signs their master key if both sides are eligible.
func (s *Service) VerifyUserByNFC(ctx context.Context, peerUserID id.UserID, peerDeviceID id.DeviceID, peerDeviceKey, peerMasterKey [ed25519.PublicKeySize]byte) error {
	if s.trust == nil {
		return mxerr.ErrNotLoggedIn
	}
	return s.trust.VerifyUserByNFC(ctx, peerUserID, peerDeviceID, peerDeviceKey, peerMasterKey)
}

// EnsureNFCDM ensures a direct chat exists with peerUserID after an NFC tap.
// Exactly one side (initiate == true, the NFC Reader) creates a new DM when none
// exists; the other side (initiate == false, HCE) accepts any existing direct
// invite or arms a short-lived one-shot auto-accept for the incoming invite.
func (s *Service) EnsureNFCDM(ctx context.Context, peerUserID id.UserID, initiate bool) error {
	if peerUserID == "" || s.client == nil || s.client.API == nil {
		return mxerr.ErrClientUnavailable
	}
	var selfID id.UserID
	var pendingInviteRoom id.RoomID
	s.store.WithRLock(func(st *state.Store) {
		selfID = st.Account.UserID
		for _, inv := range st.Invites {
			if inv.IsDirect && inv.Inviter == peerUserID {
				pendingInviteRoom = inv.RoomID
				break
			}
		}
	})
	if peerUserID == selfID {
		return nil
	}
	if s.findDM(peerUserID) != "" {
		return nil
	}
	if pendingInviteRoom != "" {
		return s.AcceptInvite(ctx, pendingInviteRoom)
	}
	if initiate {
		_, err := s.OpenOrCreateDM(ctx, peerUserID)
		return err
	}
	s.nfcInvites.add(peerUserID, time.Now())
	return nil
}

// autoAcceptNFCInvites joins any incoming direct invites from peers armed by
// EnsureNFCDM(ctx, peer, false).
func (s *Service) autoAcceptNFCInvites(added []state.Invite) {
	if len(added) == 0 {
		return
	}
	now := time.Now()
	for _, inv := range added {
		if !inv.IsDirect || inv.Inviter == "" {
			continue
		}
		if !s.nfcInvites.take(inv.Inviter, now) {
			continue
		}
		rid := inv.RoomID
		inviter := inv.Inviter
		go func() {
			if err := s.AcceptInvite(context.Background(), rid); err != nil {
				s.log.Warn().Err(err).Stringer("room_id", rid).Stringer("inviter", inviter).Msg("Failed to auto-accept NFC direct invite")
			}
		}()
	}
}
