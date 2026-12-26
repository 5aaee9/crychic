// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"errors"
	"image"
	"testing"

	"crychic/internal/matrix/media"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func addTransferUpload(a *App, room id.RoomID, name string, sent, total int64) pendingUpload {
	a.ulNextID++
	u := pendingUpload{ID: a.ulNextID, RoomID: room, Filename: name, Size: total, Status: uploadActive, Sent: sent, Total: total}
	a.uploads.Set(u)
	a.changeUpload(u.ID, func(*pendingUpload) {})
	return u
}

func uploadRow(a *App, uploadID int) (downloadItem, bool) {
	return a.downloads.Get(uploadTransferKey(uploadID))
}

// Composer uploads show in the transfers list next to downloads, toward the
// room they go to, and count toward the sidebar's progress ring.
func TestUploadsListedAsTransfers(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "en-US")
	dl := a.makeDownloadItem("!r2:example.org", "notes.pdf", "application/pdf")
	dl.MXC = "mxc://example.org/notes"
	dl.Total, dl.Downloaded = 400, 100
	a.downloads.Set(dl)
	u := addTransferUpload(a, "!r1:example.org", "photo.png", 50, 200)

	row, ok := uploadRow(a, u.ID)
	if !ok || row.Status != downloadActive || row.RoomName != "Alpha" || row.Downloaded != 50 || row.Total != 200 {
		t.Fatalf("upload row = %+v, %v", row, ok)
	}
	if got := a.downloads.Len(); got != 2 {
		t.Fatalf("transfers = %d, want the download and the upload", got)
	}
	if active, pct, ind := a.activeDownloadSummary(); active != 2 || ind || pct != 25 {
		t.Fatalf("summary = %d %v %v, want 2 transfers at 25%%", active, pct, ind)
	}
	// A download of the same file never mistakes the upload for its own.
	if _, found := a.downloadForMXC(""); found {
		t.Fatal("empty MXC matched a row")
	}

	a.downloadsOpen.Set(true)
	app.Advance(0)
	app.Find(`text:"Transfers"`)
	app.Find(`role:dialog Transfers >> text:"photo.png"`)
	app.Find(`role:dialog Transfers >> text:"To"`)
	app.Find(`role:dialog Transfers >> text:"From"`)
	app.Find(`role:dialog Transfers >> text:"50 B / 200 B (25%)"`)
}

func TestUploadTransferFollowsUpload(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "en-US")
	u := addTransferUpload(a, "!r1:example.org", "big.bin", 0, 1000)

	a.changeUpload(u.ID, func(u *pendingUpload) { u.Status, u.Err = uploadFailed, &media.UploadTooLargeError{Limit: 500} })
	if row, _ := uploadRow(a, u.ID); row.Status != downloadFailed || row.UploadErr == nil {
		t.Fatalf("failed upload row = %+v", row)
	}
	a.downloadsOpen.Set(true)
	app.Advance(0)
	app.Find(`role:dialog Transfers >> text:"Over the 500 B limit"`)

	// Retrying keeps the same row.
	a.changeUpload(u.ID, func(u *pendingUpload) { u.Status, u.Err, u.Sent = uploadActive, nil, 10 })
	uploaded := &media.UploadedMedia{Content: &event.MessageEventContent{MsgType: event.MsgFile, Body: "big.bin"}}
	a.changeUpload(u.ID, func(u *pendingUpload) { u.Status, u.Sent, u.Uploaded = uploadDone, 1000, uploaded })
	if got := a.downloads.Len(); got != 1 {
		t.Fatalf("transfers = %d after retry, want 1", got)
	}
	row, _ := uploadRow(a, u.ID)
	if row.Status != downloadDone || row.UploadErr != nil || row.Downloaded != 1000 {
		t.Fatalf("finished upload row = %+v", row)
	}
	app.Advance(0)
	app.Find(`role:dialog Transfers >> text:"1000 B · Uploaded"`)

	// Sending takes the upload out of the composer but keeps its row.
	a.consumeUploads(u.target(), []*media.UploadedMedia{uploaded})
	if ids := a.roomUploadIDs(u.target()); len(ids) != 0 {
		t.Fatalf("composer still holds %v after sending", ids)
	}
	if row, ok := uploadRow(a, u.ID); !ok || row.Status != downloadDone {
		t.Fatalf("sent upload row = %+v, %v", row, ok)
	}
	a.clearFinishedDownloads()
	if got := a.downloads.Len(); got != 0 {
		t.Fatalf("transfers = %d after clearing, want 0", got)
	}
}

func TestDiscardedUploadLeavesTransfers(t *testing.T) {
	a, _ := newMutualRoomsUITestApp(t, "en-US")
	kept := addTransferUpload(a, "!r1:example.org", "kept.txt", 0, 10)
	gone := addTransferUpload(a, "!r1:example.org", "gone.txt", 0, 10)
	cancelled := false
	a.changeUpload(gone.ID, func(u *pendingUpload) { u.cancel = func() { cancelled = true } })

	a.removeUpload(gone.ID)
	if !cancelled {
		t.Fatal("removing an active upload did not cancel it")
	}
	if _, ok := uploadRow(a, gone.ID); ok {
		t.Fatal("discarded upload still listed")
	}

	// A finished upload removed from the list stays out until it changes.
	a.changeUpload(kept.ID, func(u *pendingUpload) { u.Status = uploadDone })
	a.downloads.Delete(uploadTransferKey(kept.ID))
	addTransferUpload(a, "!r1:example.org", "other.txt", 0, 10)
	if _, ok := uploadRow(a, kept.ID); ok {
		t.Fatal("removed upload came back without a change")
	}
	a.changeUpload(kept.ID, func(u *pendingUpload) { u.Status, u.Err = uploadFailed, errors.New("offline") })
	if row, ok := uploadRow(a, kept.ID); !ok || row.Status != downloadFailed {
		t.Fatalf("changed upload row = %+v, %v", row, ok)
	}
}

// A progress tick runs the readers of that transfer, not of every one.
func TestTransferProgressRunsItsOwnReaders(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "en-US")
	one := addTransferUpload(a, "!r1:example.org", "one.txt", 0, 10)
	two := addTransferUpload(a, "!r1:example.org", "two.txt", 0, 10)
	runs := map[int]int{}
	app.Post(func() {
		for _, uploadID := range []int{one.ID, two.ID} {
			a.rootCx.Effect(func() {
				a.uploads.Get(uploadID)
				uploadRow(a, uploadID)
				runs[uploadID]++
			})
		}
	})
	app.Settle()
	a.postToRoot(func(*core.Scope) { a.changeUpload(one.ID, func(u *pendingUpload) { u.Sent = 5 }) })
	app.Settle()
	if runs[one.ID] != 2 || runs[two.ID] != 1 {
		t.Fatalf("runs = %v, want only the changed upload to run again", runs)
	}
	if keys := a.transferKeys(); len(keys) != 2 || keys[0] != uploadTransferKey(two.ID) {
		t.Fatalf("transfers = %v, want the newest first", keys)
	}
}

func TestUploadPhasesVisibleInComposerAndTransfers(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "en-US")
	a.openRoom("!r1:example.org")
	app.Advance(0)

	a.ulNextID++
	u := pendingUpload{
		ID:       a.ulNextID,
		RoomID:   "!r1:example.org",
		Filename: "clip.mp4",
		MIME:     "video/mp4",
		Size:     200,
		Total:    200,
		Status:   uploadActive,
		Phase:    media.UploadPreparing,
	}
	a.uploads.Set(u)
	a.changeUpload(u.ID, func(*pendingUpload) {})
	a.downloadsOpen.Set(true)
	app.Advance(0)

	composerH := app.Find("id:chat-composer").Frame.Size.Height
	checkPhase := func(wantInd bool, wantChip, wantTransfer string) {
		t.Helper()
		row, ok := uploadRow(a, u.ID)
		if !ok {
			t.Fatal("missing upload transfer row")
		}
		if got := row.ringIndeterminate(); got != wantInd {
			t.Fatalf("phase %v: ringIndeterminate = %v, want %v", row.UploadPhase, got, wantInd)
		}
		if active, _, ind := a.activeDownloadSummary(); active != 1 || ind != wantInd {
			t.Fatalf("phase %v: activeDownloadSummary = (%d, _, %v), want (1, _, %v)", row.UploadPhase, active, ind, wantInd)
		}
		app.Find(`id:chat-composer >> text:"` + wantChip + `"`)
		app.Find(`role:dialog Transfers >> text:"` + wantTransfer + `"`)
		if h := app.Find("id:chat-composer").Frame.Size.Height; h != composerH {
			t.Fatalf("phase %v shifted composer height from %v to %v", row.UploadPhase, composerH, h)
		}
	}

	checkPhase(true, "Preparing…", "Preparing…")

	// Entering UploadUploading before any byte moves stays indeterminate.
	a.changeUpload(u.ID, func(u *pendingUpload) {
		u.Phase = media.UploadUploading
		u.Sent = 0
	})
	app.Advance(0)
	checkPhase(true, "Uploading...", "Uploading...")

	// Moving bytes switches both chip and Transfers to determinate progress.
	a.changeUpload(u.ID, func(u *pendingUpload) {
		u.Phase = media.UploadUploading
		u.Sent = 50
	})
	app.Advance(0)
	checkPhase(false, "Uploading 25%", "50 B / 200 B (25%)")

	// Waiting on video thumbnail switches back to indeterminate with explicit copy.
	a.changeUpload(u.ID, func(u *pendingUpload) {
		u.Phase = media.UploadThumbnailing
		u.Sent = 200
	})
	app.Advance(0)
	checkPhase(true, "Creating thumbnail…", "Creating thumbnail…")

	// Receiving the video preview sets Thumb without marking the video as an image.
	a.changeUpload(u.ID, func(u *pendingUpload) {
		u.Thumb = &media.Image{RGBA: image.NewRGBA(image.Rect(0, 0, 16, 9))}
		u.Phase = media.UploadFinishing
	})
	app.Advance(0)
	checkPhase(true, "Finishing…", "Finishing…")
	if cur, _ := a.uploads.Get(u.ID); cur.Thumb == nil || cur.IsImage {
		t.Fatalf("video preview = (thumb=%v, isImage=%v), want thumb without isImage", cur.Thumb != nil, cur.IsImage)
	}

	// Completion clears active status in both composer and Transfers.
	a.changeUpload(u.ID, func(u *pendingUpload) {
		u.Status = uploadDone
	})
	app.Advance(0)
	app.Find(`id:chat-composer >> text:"200 B · Ready"`)
	app.Find(`role:dialog Transfers >> text:"200 B · Uploaded"`)
}
