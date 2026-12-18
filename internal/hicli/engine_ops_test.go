// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"errors"
	"testing"

	"maunium.net/go/mautrix/event"

	"crychic/internal/hicli/jsoncmd"
)

func TestRestoreSlidingCursorsAndClearUnverifiedNextBatch(t *testing.T) {
	h := newSendTestServer(t).client
	ctx := t.Context()
	h.Account.NextBatch = "s1"
	if err := h.DB.Account.Put(ctx, h.Account); err != nil {
		t.Fatal(err)
	}

	if err := h.RestoreSlidingCursors(ctx, "pos1", "td1"); err != nil {
		t.Fatalf("RestoreSlidingCursors: %v", err)
	}
	if h.Account.SlidingPos != "pos1" || h.Account.SlidingToDeviceSince != "td1" {
		t.Fatalf("in-memory cursors = (%q, %q), want (pos1, td1)", h.Account.SlidingPos, h.Account.SlidingToDeviceSince)
	}
	// Must not overwrite already populated cursors.
	if err := h.RestoreSlidingCursors(ctx, "pos2", "td2"); err != nil {
		t.Fatalf("second RestoreSlidingCursors: %v", err)
	}
	if h.Account.SlidingPos != "pos1" || h.Account.SlidingToDeviceSince != "td1" {
		t.Fatalf("overwrote cursors: (%q, %q)", h.Account.SlidingPos, h.Account.SlidingToDeviceSince)
	}

	// Verified sessions keep their next_batch.
	h.VerificationState = jsoncmd.VerificationState{IsVerified: true}
	cleared, err := h.ClearUnverifiedNextBatch(ctx)
	if err != nil || cleared || h.Account.NextBatch != "s1" {
		t.Fatalf("verified ClearUnverifiedNextBatch = (%v, %v, %q), want (false, nil, s1)", cleared, err, h.Account.NextBatch)
	}

	// Unverified, idle sessions clear both in-memory and stored next_batch.
	h.VerificationState = jsoncmd.VerificationState{}
	cleared, err = h.ClearUnverifiedNextBatch(ctx)
	if err != nil || !cleared || h.Account.NextBatch != "" {
		t.Fatalf("unverified ClearUnverifiedNextBatch = (%v, %v, %q), want (true, nil, empty)", cleared, err, h.Account.NextBatch)
	}
	acc, err := h.DB.Account.Get(ctx, h.Account.UserID)
	if err != nil {
		t.Fatal(err)
	}
	if acc.NextBatch != "" || acc.SlidingPos != "pos1" || acc.SlidingToDeviceSince != "td1" {
		t.Fatalf("stored account = (%q, %q, %q), want ('', pos1, td1)", acc.NextBatch, acc.SlidingPos, acc.SlidingToDeviceSince)
	}
}

func TestOutboundGroupSessionOperations(t *testing.T) {
	h, ctx := encryptedHistoryClient(t, string(event.HistoryVisibilityShared))
	shareSession(t, h, ctx)

	rotated, err := h.RotateSharedOutboundGroupSessions(ctx)
	if err != nil || rotated != 1 {
		t.Fatalf("RotateSharedOutboundGroupSessions = (%d, %v), want (1, nil)", rotated, err)
	}
	if got := outboundSession(t, h, ctx); got != nil {
		t.Fatalf("after rotate session = %v, want nil", got)
	}

	// Unshared session is skipped by RotateShared, but removed by Discard.
	sess := shareSession(t, h, ctx)
	sess.Shared = false
	if err := h.CryptoStore.AddOutboundGroupSession(ctx, sess); err != nil {
		t.Fatal(err)
	}
	rotated, err = h.RotateSharedOutboundGroupSessions(ctx)
	if err != nil || rotated != 0 {
		t.Fatalf("unshared RotateShared = (%d, %v), want (0, nil)", rotated, err)
	}
	if err := h.DiscardOutboundGroupSession(ctx, sendTestRoom); err != nil {
		t.Fatalf("DiscardOutboundGroupSession: %v", err)
	}
	if got := outboundSession(t, h, ctx); got != nil {
		t.Fatalf("after discard session = %v, want nil", got)
	}

	var noStore HiClient
	if err := noStore.DiscardOutboundGroupSession(ctx, sendTestRoom); !errors.Is(err, ErrCryptoStoreUnavailable) {
		t.Fatalf("nil store err = %v, want ErrCryptoStoreUnavailable", err)
	}
}
