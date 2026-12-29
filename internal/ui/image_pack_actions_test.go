// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"crychic/internal/matrix"
)

func TestImagePackDeleteConfirmKeepsPackOnCancel(t *testing.T) {
	a, _, driver := newInviteTestApp(t, 390, 740, nil)
	a.openImagePackActionDialog(imagePackAction{room: "!cats:example.org", pack: matrix.RoomEmotePackStatus{Name: "Cats"}})
	driver.Settle()
	driver.Find("text:Delete Pack >> nth=0")
	driver.Find(`text:"Delete Cats? Subscribers will no longer see it in their picker."`)
	driver.Press("text:Cancel")
	if a.hasModal("image-pack-action") {
		t.Fatal("confirmation stayed open")
	}
}
