// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"image"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/matrix/media"
	"crychic/internal/state"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/rs/zerolog"
	mxattachment "maunium.net/go/mautrix/crypto/attachment"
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

func TestTransfersInSharedRoomFollowAccount(t *testing.T) {
	const room = "!shared:example.org"
	dirs := config.Dirs{Config: t.TempDir(), Data: t.TempDir(), Cache: t.TempDir(), Logs: t.TempDir()}
	db, err := config.OpenSettingsDB(dirs.Data)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	mgr := matrix.NewAccountManager(dirs, config.NewPrefsStore(db, config.DefaultPreferences()), zerolog.Nop(), nil)
	t.Cleanup(mgr.FlushAndStop)
	if err := mgr.LoadLocal(t.Context()); err != nil {
		t.Fatal(err)
	}
	join := func(user id.UserID) *matrix.AccountSession {
		t.Helper()
		sess, err := mgr.BeginAddAccount(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		sess.Store.WithLock(func(st *state.Store) {
			st.Account = state.AccountState{UserID: user, Initialized: true, LoggedIn: true, Verified: true, HomeserverURL: "https://example.org"}
			st.Rooms[room] = &state.Room{ID: room, Name: "Shared", HistoryStart: state.HistoryReached}
		})
		joined, err := mgr.CommitPendingAccount()
		if err != nil {
			t.Fatal(err)
		}
		return joined
	}
	bob := join("@bob:example.org")
	alice := join("@alice:example.org")
	a, app := newMutualRoomsUITestApp(t, "en-US")
	a.BindAccountManager(mgr)
	a.openRoom(room)
	app.Settle()

	path := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(path, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	target := a.composerTargetOf(a.composer)
	if target.Room != room {
		t.Fatalf("Alice opened %q, want %q", target.Room, room)
	}
	a.enqueueUploads(target, []core.File{{Path: path, Name: "notes.txt"}, {Path: path, Name: "retry.txt"}})
	waitUntil(t, app, "both uploads to fail offline", func() bool {
		_, _, failed := a.roomUploadReadiness(target)
		return failed == 2
	})
	ids := a.roomUploadIDs(target)
	if len(ids) != 2 {
		t.Fatalf("Alice's attachments = %v", ids)
	}
	ready := &media.UploadedMedia{Content: &event.MessageEventContent{MsgType: event.MsgFile, Body: "notes.txt"}}
	a.changeUpload(ids[0], func(u *pendingUpload) { u.Status, u.Err, u.Uploaded = uploadDone, nil, ready })
	item := a.makeDownloadItem(room, "notes.txt", "text/plain")
	item.MXC, item.Status, item.Path = "mxc://example.org/notes", downloadDone, path
	a.downloads.Set(item)
	msg := &state.Message{RoomID: room, MediaMXC: item.MXC}
	if got, ok := a.savedAttachment(msg); !ok || got.Path != path {
		t.Fatal("Alice cannot find her saved attachment")
	}

	if !a.switchAccount(bob.ID) {
		t.Fatal("switch to Bob failed")
	}
	a.openRoom(room)
	app.Settle()
	bobTarget := a.composerTargetOf(a.composer)
	if bobTarget.Room != room {
		t.Fatalf("Bob opened %q, want %q", bobTarget.Room, room)
	}
	if got := a.roomUploadIDs(bobTarget); len(got) != 0 {
		t.Errorf("Bob inherited Alice's composer attachments: %v", got)
	}
	if got := a.readyUploads(bobTarget); len(got) != 0 {
		t.Error("Bob's send would include Alice's attachment")
	}
	if got, ok := a.savedAttachment(msg); ok {
		t.Errorf("Bob reused Alice's saved path %q", got.Path)
	}

	// Only Bob's homeserver rejects this file for size. A retry offered
	// while Bob is active must still use Alice's upload limit.
	bob.Service.Media().SetUploadSizeLimit(1)
	a.downloadsOpen.Set(true)
	app.Settle()
	const retry = `role:dialog Transfers >> label:"Retry"`
	if app.Exists(retry) {
		app.Press(retry)
		waitUntil(t, app, "offline retry", func() bool {
			row, ok := uploadRow(a, ids[1])
			return ok && row.Status == downloadFailed
		})
		row, _ := uploadRow(a, ids[1])
		var tooLarge *media.UploadTooLargeError
		if errors.As(row.UploadErr, &tooLarge) {
			t.Errorf("Alice's retry hit Bob's upload limit: %v", tooLarge)
		}
	}
	a.downloadsOpen.Set(false)
	if !a.switchAccount(alice.ID) {
		t.Fatal("switch back to Alice failed")
	}
	app.Settle()
	if got := a.readyUploads(a.composerTargetOf(a.composer)); len(got) != 1 || got[0] != ready {
		t.Error("Alice lost her ready attachment after switching back")
	}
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

// blockingDownload is a resumable download that runs until its context
// ends, counting the times it was told to drop what it kept.
type blockingDownload struct {
	discarded int
}

func (d *blockingDownload) job(item downloadItem) *downloadJob {
	return &downloadJob{
		item: item,
		save: func(ctx context.Context, _ string, progress func(int64, int64)) (string, error) {
			progress(40, 100)
			<-ctx.Done()
			return "", context.Cause(ctx)
		},
		discard: func() { d.discarded++ },
	}
}

func transferRow(a *App, key string) downloadItem {
	it, _ := a.downloads.Get(key)
	return it
}

// The transfers list pauses, resumes, cancels and retries a download from
// its row, and moves a saved one to the Trash.
func TestTransferRowPausesResumesCancelsAndRetries(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "en-US")
	d := &blockingDownload{}
	item := a.makeDownloadItem("!r1:example.org", "film.mkv", "video/x-matroska")
	item.MXC = "mxc://example.org/film"
	item.Total = 100
	key := item.key()
	app.Post(func() {
		a.downloadsOpen.Set(true)
		a.runDownloadJob(d.job(item))
	})
	waitUntil(t, app, "download progress", func() bool { return transferRow(a, key).Downloaded == 40 })
	app.Find(`role:dialog Transfers >> label:"Pause"`)
	app.Find(`role:dialog Transfers >> label:"Cancel"`)

	app.Press(`role:dialog Transfers >> label:"Pause"`)
	app.Settle()
	if row := transferRow(a, key); row.Status != downloadPaused || row.Downloaded != 40 {
		t.Fatalf("paused row = %+v, want paused at 40 bytes", row)
	}
	app.Find(`role:dialog Transfers >> text:"Paused · 40 B / 100 B (40%)"`)
	if d.discarded != 0 {
		t.Fatal("pausing dropped what had arrived")
	}
	if active, _, _ := a.activeDownloadSummary(); active != 0 {
		t.Fatalf("active transfers = %d while paused, want 0", active)
	}
	// Clear leaves a paused download, which is not finished.
	a.clearFinishedDownloads()
	if _, ok := a.downloads.Get(key); !ok {
		t.Fatal("Clear dropped a paused download")
	}

	app.Press(`role:dialog Transfers >> label:"Resume"`)
	app.Settle()
	if row := transferRow(a, key); row.Status != downloadActive {
		t.Fatalf("resumed row = %+v, want active", row)
	}

	app.Press(`role:dialog Transfers >> label:"Cancel"`)
	app.Settle()
	if row := transferRow(a, key); row.Status != downloadCancelled || row.Downloaded != 0 {
		t.Fatalf("cancelled row = %+v", row)
	}
	app.Find(`role:dialog Transfers >> text:"Cancelled"`)
	if app.Exists(`role:dialog Transfers >> label:"Pause"`) {
		t.Fatal("a cancelled download still offers Pause")
	}

	app.Press(`role:dialog Transfers >> label:"Retry"`)
	waitUntil(t, app, "retried download progress", func() bool {
		row := transferRow(a, key)
		return row.Status == downloadActive && row.Downloaded == 40
	})

	// Cancelling a paused download drops what it kept.
	app.Press(`role:dialog Transfers >> label:"Pause"`)
	app.Settle()
	app.Press(`role:dialog Transfers >> label:"Cancel"`)
	app.Settle()
	if d.discarded != 1 {
		t.Fatalf("discarded %d times after cancelling a paused download, want 1", d.discarded)
	}
	a.clearFinishedDownloads()
	if _, ok := a.downloads.Get(key); ok {
		t.Fatal("Clear kept a cancelled download")
	}
	if len(a.downloadJobs) != 0 {
		t.Fatalf("jobs = %d after clearing, want none", len(a.downloadJobs))
	}
}

func TestSavedAttachmentDoesNotMatchDifferentEncryption(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "en-US")
	a.bindSession(&matrix.AccountSession{ID: "alice", Store: a.store, Service: matrix.NewLocalService(a.store)}, false)
	const mxc = "mxc://example.org/shared"
	msg := &state.Message{RoomID: "!r1:example.org", MediaMXC: mxc, MediaFilename: "notes.txt", MediaMime: "text/plain"}
	encrypted := func() event.EncryptedFileInfo {
		file := mxattachment.NewEncryptedFile()
		file.Encrypt([]byte("hello"))
		return event.EncryptedFileInfo{URL: mxc, EncryptedFile: *file}
	}
	original, different := encrypted(), encrypted()
	msg.MediaFile = &original
	a.downloadOrRevealAttachment(a.rootCx, msg)
	waitUntil(t, app, "offline download", func() bool {
		rows := a.downloads.Items()
		return len(rows) == 1 && rows[0].Status == downloadFailed
	})
	item := a.downloads.Items()[0]
	item.Path, item.Status = filepath.Join(t.TempDir(), "notes.txt"), downloadDone
	if err := os.WriteFile(item.Path, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.downloads.Set(item)
	if saved, ok := a.savedAttachment(msg); !ok || saved.Path != item.Path {
		t.Fatal("same encrypted attachment did not find its saved file")
	}
	other := &state.Message{RoomID: msg.RoomID, MediaMXC: mxc, MediaFilename: msg.MediaFilename, MediaMime: msg.MediaMime}
	if _, ok := a.savedAttachment(other); ok {
		t.Error("plaintext attachment reused an encrypted attachment's saved file")
	}
	key, iv, hash := original, original, original
	key.Key, iv.InitVector, hash.Hashes = different.Key, different.InitVector, different.Hashes
	for _, variant := range []struct {
		field string
		file  *event.EncryptedFileInfo
	}{{"key", &key}, {"IV", &iv}, {"hash", &hash}} {
		other.MediaFile = variant.file
		if _, ok := a.savedAttachment(other); ok {
			t.Errorf("different %s reused a saved file", variant.field)
		}
	}
	other.MediaFile = &different
	a.downloadOrRevealAttachment(a.rootCx, other)
	if a.downloads.Len() != 2 {
		t.Error("downloads with different encryption keys shared a transfer row")
	}
}

func TestPauseWaitsForPartialBeforeResumeOrDiscard(t *testing.T) {
	for _, action := range []string{"Resume", "Cancel"} {
		t.Run(action, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, app := newMutualRoomsUITestApp(t, "en-US")
				item := a.makeDownloadItem("!r1:example.org", "film.mkv", "video/x-matroska")
				item.MXC = "mxc://example.org/film"
				d := &blockingDownload{}
				job := d.job(item)
				first := job.save
				register := make(chan struct{})
				var attempts int
				job.save = func(ctx context.Context, dir string, progress func(int64, int64)) (string, error) {
					attempts++
					if attempts == 1 {
						path, err := first(ctx, dir, progress)
						<-register
						return path, err
					}
					return first(ctx, dir, progress)
				}
				a.downloadsOpen.Set(true)
				a.runDownloadJob(job)
				synctest.Wait()
				app.Settle()
				app.Press(`role:dialog Transfers >> label:"Pause"`)
				app.Settle()
				app.Press(`role:dialog Transfers >> label:"` + action + `"`)
				app.Settle()
				synctest.Wait()
				if attempts != 1 || d.discarded != 0 {
					t.Errorf("before partial registration: attempts=%d, discards=%d", attempts, d.discarded)
				}
				close(register)
				synctest.Wait()
				app.Settle()
				synctest.Wait()
				app.Settle()
				row := transferRow(a, item.key())
				if action == "Resume" {
					a.cancelTransfer(item.key())
					if attempts != 2 || d.discarded != 0 || row.Status != downloadActive || row.Downloaded != 40 {
						t.Errorf("resumed: attempts=%d, discards=%d, row=%+v", attempts, d.discarded, row)
					}
				} else if attempts != 1 || d.discarded != 1 || row.Status != downloadCancelled || row.Downloaded != 0 {
					t.Errorf("cancelled: attempts=%d, discards=%d, row=%+v", attempts, d.discarded, row)
				}
			})
		})
	}
}

func TestOpeningDownloadSurvivesPopupClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, app := newMutualRoomsUITestApp(t, "en-US")
		item := a.makeDownloadItem("!r1:example.org", "notes.txt", "text/plain")
		item.MXC = "mxc://example.org/notes"
		item.Path = filepath.Join(t.TempDir(), item.Filename)
		item.Status, item.Openable = downloadDone, true
		if err := os.WriteFile(item.Path, []byte("hello"), 0o600); err != nil {
			t.Fatal(err)
		}
		app.Post(func() {
			a.downloads.Set(item)
			popup := a.rootCx.Child()
			a.openDownload(popup, item)
			popup.Dispose()
		})
		app.Settle()
		synctest.Wait()
		app.Settle()
		if len(app.OpenedFiles) != 1 || app.OpenedFiles[0].Path != item.Path {
			t.Fatalf("opened %v, want %q", app.OpenedFiles, item.Path)
		}
	})
}

func TestSavedDownloadMovesToTrash(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "en-US")
	path := filepath.Join(t.TempDir(), "notes.pdf")
	if err := os.WriteFile(path, []byte("pdf"), 0o600); err != nil {
		t.Fatal(err)
	}
	item := a.makeDownloadItem("!r1:example.org", "notes.pdf", "application/pdf")
	item.MXC = "mxc://example.org/notes"
	item.Status, item.Path, item.Total = downloadDone, path, 3
	app.Post(func() {
		a.downloads.Set(item)
		popup := a.rootCx.Child()
		a.deleteDownloadedFile(popup, item)
		popup.Dispose()
	})
	waitUntil(t, app, "trashed download", func() bool { return a.downloads.Len() == 0 })
	if len(app.TrashedFiles) != 1 || app.TrashedFiles[0] != path {
		t.Fatalf("trashed %v, want %q", app.TrashedFiles, path)
	}

	// A file the Trash refuses keeps its row.
	app.TrashFile = func(string) (string, error) { return "", core.ErrNoTrash }
	app.Post(func() {
		a.downloads.Set(item)
		a.deleteDownloadedFile(a.rootCx, item)
	})
	app.Settle()
	if _, ok := a.downloads.Get(item.key()); !ok {
		t.Fatal("a download the Trash refused left the list")
	}
}
