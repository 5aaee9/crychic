// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix"
	"crychic/internal/state"
)

// openUpgradedRoomDetails shows the details of the joined room !r1, upgraded
// to rep by a moderator on upgrader.example, and follows the upgrade.
func openUpgradedRoomDetails(a *App, app *nsgotest.App, rep id.RoomID) {
	a.detailsData.Set(&matrix.RoomDetails{
		ID:                   "!r1:example.org",
		Name:                 "Alpha",
		Abbr:                 "A",
		TombstoneReplacement: rep,
		TombstoneVia:         []string{"upgrader.example"},
	})
	a.detailsRoom.Set("!r1:example.org")
	app.Advance(0)
	app.Press("text:Open New Room")
	app.Advance(0)
}

func TestRoomUpgradePreviewsUnjoinedReplacementThroughVia(t *testing.T) {
	const rep = id.RoomID("!AbCdEfGhIjKlMnOpQrStUvWxYz0123456789abcdefg")
	a, app := newMutualRoomsUITestApp(t, "en-US")
	openUpgradedRoomDetails(a, app, rep)

	if got := a.detailsRoom.Get(); got != rep {
		t.Fatalf("detailsRoom = %q, want the replacement %q", got, rep)
	}
	d := a.detailsData.Get()
	if d == nil || !d.Unjoined {
		t.Fatalf("details = %+v, want an unjoined preview", d)
	}
	if d.JoinTarget != string(rep) {
		t.Fatalf("JoinTarget = %q, want %q", d.JoinTarget, rep)
	}
	if want := []string{"upgrader.example"}; !slices.Equal(d.JoinVia, want) {
		t.Fatalf("JoinVia = %v, want %v", d.JoinVia, want)
	}
	if got := a.selectedRoom.Get(); got != "!r1:example.org" {
		t.Fatalf("selectedRoom = %q, want the open room kept", got)
	}
}

func TestRoomUpgradePreviewLoadsReplacementSummary(t *testing.T) {
	const rep = id.RoomID("!AbCdEfGhIjKlMnOpQrStUvWxYz0123456789abcdefg")
	a, app := newMutualRoomsUITestApp(t, "en-US")
	var gotVia []string
	a.roomSummaryFn = func(_ context.Context, target string, via []string) (*state.SpaceChildRoom, error) {
		gotVia = slices.Clone(via)
		return &state.SpaceChildRoom{ID: id.RoomID(target), Name: "Alpha 2", Abbr: "A"}, nil
	}
	openUpgradedRoomDetails(a, app, rep)

	waitUntil(t, app, "the replacement summary", func() bool {
		d := a.detailsData.Get()
		return d != nil && d.Name == "Alpha 2"
	})
	if want := []string{"upgrader.example"}; !slices.Equal(gotVia, want) {
		t.Fatalf("summary via = %v, want %v", gotVia, want)
	}
}

func TestRoomUpgradeOpensJoinedReplacement(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "en-US")
	openUpgradedRoomDetails(a, app, "!r2:example.org")

	if got := a.selectedRoom.Get(); got != "!r2:example.org" {
		t.Fatalf("selectedRoom = %q, want !r2:example.org", got)
	}
	if got := a.detailsRoom.Get(); got != "" {
		t.Fatalf("detailsRoom = %q, want the details closed", got)
	}
}

func TestRoomUpgradeOpensInvitedReplacement(t *testing.T) {
	const rep = id.RoomID("!invited:example.org")
	a, app := newMutualRoomsUITestApp(t, "en-US")
	a.store.WithLock(func(st *state.Store) {
		st.Invites[rep] = state.Invite{RoomID: rep, Name: "Alpha 2", Abbr: "A", Inviter: "@mod:upgrader.example"}
	})
	a.NotifyStateChanged()
	app.Advance(0)
	openUpgradedRoomDetails(a, app, rep)

	if got := a.selectedInvite.Get(); got != rep {
		t.Fatalf("selectedInvite = %q, want %q", got, rep)
	}
	if got := a.detailsRoom.Get(); got != "" {
		t.Fatalf("detailsRoom = %q, want the details closed", got)
	}
}

func TestRoomUpgradePreviewsUnjoinedPredecessorThroughVia(t *testing.T) {
	const pred = id.RoomID("!old:example.org")
	a, app := newMutualRoomsUITestApp(t, "en-US")
	a.detailsData.Set(&matrix.RoomDetails{
		ID:             "!r1:example.org",
		Name:           "Alpha",
		Abbr:           "A",
		Predecessor:    pred,
		PredecessorVia: []string{"upgrader.example"},
	})
	a.detailsRoom.Set("!r1:example.org")
	app.Advance(0)
	app.Press("text:Open Previous Room")
	app.Advance(0)

	d := a.detailsData.Get()
	if a.detailsRoom.Get() != pred || d == nil || !d.Unjoined {
		t.Fatalf("details of %q = %+v, want an unjoined preview of %q", a.detailsRoom.Get(), d, pred)
	}
	if want := []string{"upgrader.example"}; !slices.Equal(d.JoinVia, want) {
		t.Fatalf("JoinVia = %v, want %v", d.JoinVia, want)
	}
}
