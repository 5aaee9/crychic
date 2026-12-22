// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"errors"
	"testing"

	"crychic/internal/matrix/media"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func addTransferUpload(a *App, room id.RoomID, name string, sent, total int64) *pendingUpload {
	a.ulNextID++
	u := &pendingUpload{ID: a.ulNextID, RoomID: room, Filename: name, Size: total, Status: uploadActive, Sent: sent, Total: total}
	a.uploads = append(a.uploads, u)
	a.listUploadTransfers()
	return u
}

func uploadRow(a *App, uploadID int) (downloadItem, bool) {
	return a.transferByKey(uploadTransferKey(uploadID))
}

// Composer uploads show in the transfers list next to downloads, toward the
// room they go to, and count toward the sidebar's progress ring.
func TestUploadsListedAsTransfers(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "en-US")
	dl := a.makeDownloadItem("!r2:example.org", "notes.pdf", "application/pdf")
	dl.MXC = "mxc://example.org/notes"
	dl.Total, dl.Downloaded = 400, 100
	a.upsertDownload(dl)
	u := addTransferUpload(a, "!r1:example.org", "photo.png", 50, 200)

	row, ok := uploadRow(a, u.ID)
	if !ok || row.Status != downloadActive || row.RoomName != "Alpha" || row.Downloaded != 50 || row.Total != 200 {
		t.Fatalf("upload row = %+v, %v", row, ok)
	}
	if got := len(a.listDownloads()); got != 2 {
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
	app.Find(`text:"photo.png"`)
	app.Find(`text:"To"`)
	app.Find(`text:"From"`)
	app.Find(`text:"50 B / 200 B (25%)"`)
}

func TestUploadTransferFollowsUpload(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "en-US")
	u := addTransferUpload(a, "!r1:example.org", "big.bin", 0, 1000)

	u.Status, u.Err = uploadFailed, &media.UploadTooLargeError{Limit: 500}
	a.listUploadTransfers()
	if row, _ := uploadRow(a, u.ID); row.Status != downloadFailed || row.UploadErr == nil {
		t.Fatalf("failed upload row = %+v", row)
	}
	a.downloadsOpen.Set(true)
	app.Advance(0)
	app.Find(`text:"Over the 500 B limit"`)

	// Retrying keeps the same row.
	u.Status, u.Err, u.Sent = uploadActive, nil, 10
	a.listUploadTransfers()
	u.Status, u.Sent = uploadDone, 1000
	u.Uploaded = &media.UploadedMedia{Content: &event.MessageEventContent{MsgType: event.MsgFile, Body: "big.bin"}}
	a.listUploadTransfers()
	if got := len(a.listDownloads()); got != 1 {
		t.Fatalf("transfers = %d after retry, want 1", got)
	}
	row, _ := uploadRow(a, u.ID)
	if row.Status != downloadDone || row.UploadErr != nil || row.Downloaded != 1000 {
		t.Fatalf("finished upload row = %+v", row)
	}
	app.Advance(0)
	app.Find(`text:"1000 B · Uploaded"`)

	// Sending takes the upload out of the composer but keeps its row.
	a.consumeUploads(u.target(), []*media.UploadedMedia{u.Uploaded})
	a.listUploadTransfers()
	if row, ok := uploadRow(a, u.ID); !ok || row.Status != downloadDone {
		t.Fatalf("sent upload row = %+v, %v", row, ok)
	}
	a.clearFinishedDownloads()
	if got := len(a.listDownloads()); got != 0 {
		t.Fatalf("transfers = %d after clearing, want 0", got)
	}
}

func TestDiscardedUploadLeavesTransfers(t *testing.T) {
	a, _ := newMutualRoomsUITestApp(t, "en-US")
	kept := addTransferUpload(a, "!r1:example.org", "kept.txt", 0, 10)
	gone := addTransferUpload(a, "!r1:example.org", "gone.txt", 0, 10)
	cancelled := false
	gone.cancel = func() { cancelled = true }

	a.removeUpload(nil, gone.ID)
	if !cancelled {
		t.Fatal("removing an active upload did not cancel it")
	}
	if _, ok := uploadRow(a, gone.ID); ok {
		t.Fatal("discarded upload still listed")
	}

	// A finished upload removed from the list stays out until it changes.
	kept.Status = uploadDone
	a.listUploadTransfers()
	a.removeDownload(uploadTransferKey(kept.ID))
	a.listUploadTransfers()
	if _, ok := uploadRow(a, kept.ID); ok {
		t.Fatal("removed upload came back without a change")
	}
	kept.Status, kept.Err = uploadFailed, errors.New("offline")
	a.listUploadTransfers()
	if row, ok := uploadRow(a, kept.ID); !ok || row.Status != downloadFailed {
		t.Fatalf("changed upload row = %+v, %v", row, ok)
	}
}
