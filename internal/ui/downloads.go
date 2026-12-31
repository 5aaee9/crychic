// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"crychic/internal/matrix/media"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"

	"crychic/internal/theme"
)

type downloadStatus uint8

const (
	downloadActive downloadStatus = iota
	downloadDone
	downloadFailed
	// downloadPaused keeps what arrived, for Resume to continue from.
	downloadPaused
	// downloadCancelled was stopped by the user; Retry starts it over.
	downloadCancelled
)

// finished reports whether the transfer is over, for Clear to drop it. A
// paused download is not: it waits to be resumed.
func (s downloadStatus) finished() bool {
	return s == downloadDone || s == downloadFailed || s == downloadCancelled
}

// downloadSaveFunc runs one attempt of a download into dir, reporting its
// progress, until ctx ends.
type downloadSaveFunc func(ctx context.Context, dir string, progress func(int64, int64)) (string, error)

// downloadJob is how to run a row of the transfers list again, for Pause,
// Resume, Cancel and Retry.
type downloadJob struct {
	item   downloadItem
	save   downloadSaveFunc
	onDone func(*core.Scope, downloadItem)
	// discard drops what a stopped attempt kept for the next to resume
	// from. A job without one cannot pause, since nothing would resume.
	discard func()
	// cancel stops the running attempt, with media.ErrDownloadPaused as
	// the cause to keep what arrived; nil when none runs.
	cancel  context.CancelCauseFunc
	attempt int
	done    <-chan struct{}
}

// A paused save registers its partial on return. Queue the next save or
// discard behind it without waiting on the UI goroutine.
func (job *downloadJob) queue(work func()) {
	previous := job.done
	done := make(chan struct{})
	job.done = done
	go func() {
		if previous != nil {
			<-previous
		}
		work()
		close(done)
	}()
}

// downloadItem is one row of the transfers list: a download, an image pack
// export, or a composer upload when UploadID is set.
type downloadItem struct {
	AccountID     string
	MXC           id.ContentURIString
	FileKey       string
	ExportKey     string
	UploadID      int
	Filename      string
	MIME          string
	Path          string
	RoomID        id.RoomID
	RoomName      string
	RoomAbbr      string
	RoomAvatarMXC id.ContentURIString
	RoomColorIdx  int
	// Downloaded is the bytes moved so far, sent for an upload.
	Downloaded  int64
	Total       int64
	Status      downloadStatus
	UploadPhase media.UploadPhase
	Error       string
	// UploadErr is why an upload failed.
	UploadErr error
	// Openable is safeToOpen of the saved file.
	Openable bool
}

func (d downloadItem) key() string {
	if d.UploadID != 0 {
		return uploadTransferKey(d.UploadID)
	}
	if d.ExportKey != "" {
		return d.ExportKey
	}
	key := d.FileKey
	if key == "" {
		key = media.FileKey(d.MXC, nil)
	}
	return d.AccountID + "\x00" + key
}

func (d downloadItem) progressPct() float32 {
	if d.Total <= 0 {
		return 0
	}
	pct := float32(d.Downloaded) * 100 / float32(d.Total)
	if pct < 0 {
		return 0
	}
	if pct > 100 {
		return 100
	}
	return pct
}

func (d downloadItem) ringIndeterminate() bool {
	if d.UploadID != 0 {
		return d.UploadPhase != media.UploadUploading || d.Total <= 0 || d.Downloaded <= 0
	}
	return d.Total <= 0
}

func uploadTransferKey(uploadID int) string {
	return "upload:" + strconv.Itoa(uploadID)
}

func (a *App) downloadForMXC(mxc id.ContentURIString) (downloadItem, bool) {
	return a.downloadForFile(mxc, nil)
}

func (a *App) downloadForFile(mxc id.ContentURIString, file *event.EncryptedFileInfo) (downloadItem, bool) {
	if mxc == "" {
		return downloadItem{}, false
	}
	item := downloadItem{AccountID: a.trackedAccountKey(), MXC: mxc, FileKey: media.FileKey(mxc, file)}
	return a.downloads.Get(item.key())
}

func (a *App) activeDownloadSummary() (active int, pct float32, indeterminate bool) {
	var sumDown, sumTotal int64
	allKnown := true
	for _, it := range a.downloads.Items() {
		if it.Status == downloadActive {
			active++
			if it.UploadID != 0 && (it.UploadPhase != media.UploadUploading || it.Downloaded <= 0) {
				allKnown = false
				continue
			}
			sumDown += it.Downloaded
			if it.Total > 0 && it.ExportKey == "" {
				sumTotal += it.Total
			} else {
				allKnown = false
			}
		}
	}
	if active == 0 {
		return 0, 0, false
	}
	if !allKnown || sumTotal <= 0 {
		return active, 0, true
	}
	p := float32(sumDown) * 100 / float32(sumTotal)
	if p > 100 {
		p = 100
	}
	return active, p, false
}

// transferKeys returns the keys of the transfers list, newest first.
func (a *App) transferKeys() []string {
	keys := slices.Clone(a.downloads.Keys())
	slices.Reverse(keys)
	return keys
}

func (a *App) clearFinishedDownloads() {
	for _, it := range a.downloads.Items() {
		if it.Status.finished() {
			a.forgetDownloadJob(it.key())
		}
	}
	a.downloads.Replace(slices.DeleteFunc(a.downloads.Items(), func(it downloadItem) bool { return it.Status.finished() }))
}

// Leave the type to the system rather than trust the sender's MIME type.
func (a *App) openDownload(_ *core.Scope, it downloadItem) {
	if it.Status != downloadDone || it.Path == "" || !it.Openable {
		return
	}
	// Save As may have replaced the file since the download finished.
	go func() {
		openable := safeToOpen(it.Path)
		a.postToRoot(func(cx *core.Scope) {
			if !openable {
				if isMobilePlatform(cx) {
					a.shareDownload(cx, it)
				} else {
					a.revealSavedFile(cx, it.Path)
				}
				return
			}
			cx.OpenFile(core.SharedFile{Path: it.Path}, func(opened bool, err error) {
				if err != nil {
					a.showErrorToast(err, locales.DlOpenFailed(cx, formatMatrixError(locales.For(cx), err)))
				} else if !opened {
					a.showToast(locales.DlNoAppAvailable(cx))
				}
			})
		})
	}()
}

func (a *App) revealSavedFile(cx *core.Scope, path string) {
	if isMobilePlatform(cx) {
		a.shareFile(cx, path, filepath.Base(path), "")
		return
	}
	desktop.RevealFile(cx, path, func(err error) {
		if err != nil {
			a.showErrorToast(err, locales.DlOpenFailed(cx, formatMatrixError(locales.For(cx), err)))
		}
	})
}

func (a *App) shareFile(cx *core.Scope, path, name, mimeType string) {
	if path == "" {
		return
	}
	name = cmp.Or(name, filepath.Base(path))
	mimeType = cmp.Or(mimeType, inferFileMIME(name, path, "", nil))
	cx.Share(core.ShareOptions{Files: []core.SharedFile{{
		Path: path,
		Name: name,
		MIME: mimeType,
	}}}, func(shown bool, err error) {
		switch {
		case err != nil:
			a.showErrorToast(err, locales.DlShareFailed(cx, formatMatrixError(locales.For(cx), err)))
		case !shown:
			a.showToast(locales.DlShareUnavailable(cx))
		}
	})
}

func (a *App) shareDownload(cx *core.Scope, it downloadItem) {
	a.shareFile(cx, it.Path, it.Filename, it.MIME)
}

// activateSavedDownload opens or shares a finished download on mobile, and
// reveals it in the file manager on desktop.
func (a *App) activateSavedDownload(cx *core.Scope, it downloadItem) {
	if isMobilePlatform(cx) {
		if it.Openable {
			a.openDownload(cx, it)
		} else {
			a.shareDownload(cx, it)
		}
		return
	}
	a.revealSavedFile(cx, it.Path)
}

func (a *App) savedDownloadIcon(cx *core.Scope, it downloadItem) *core.SVG {
	if isMobilePlatform(cx) {
		if it.Openable {
			return lucide.ExternalLink()
		}
		return lucide.Share2()
	}
	return lucide.FolderOpen()
}

func (a *App) savedDownloadLabel(cx *core.Scope, it downloadItem) string {
	if isMobilePlatform(cx) {
		if it.Openable {
			return locales.AttachOpenInAppLower(cx)
		}
		return locales.DlShare(cx)
	}
	return locales.DlShowInFolderLower(cx)
}

func (a *App) savedDownloadMenuLabel(cx *core.Scope, it downloadItem) string {
	if isMobilePlatform(cx) {
		if it.Openable {
			return locales.AttachOpenInApp(cx)
		}
		return locales.DlShare(cx)
	}
	return locales.DlShowInFolder(cx)
}

// savedAttachment is the finished download of m.
func (a *App) savedAttachment(m *state.Message) (downloadItem, bool) {
	if m == nil || m.MediaMXC == "" {
		return downloadItem{}, false
	}
	dl, ok := a.downloadForFile(m.MediaMXC, m.MediaFile)
	return dl, ok && dl.Status == downloadDone && dl.Path != ""
}

// openAttachment hands a saved attachment to another app. It never
// downloads, so opening is always a separate choice from saving.
func (a *App) openAttachment(cx *core.Scope, m *state.Message) {
	if dl, ok := a.savedAttachment(m); ok {
		a.openDownload(cx, dl)
	}
}

// downloadOrRevealAttachment saves m into Downloads, or shows the saved copy
// in the file manager.
func (a *App) downloadOrRevealAttachment(cx *core.Scope, m *state.Message) {
	a.downloadAttachment(cx, m, a.activateSavedDownload, nil)
}

// saveAttachmentAs asks where to save m, then downloads it there with its
// progress in Transfers. Mobile platforms cannot name a destination before
// downloading, so the file downloads into the app's storage and the system
// save dialog copies it to where the user chooses.
func (a *App) saveAttachmentAs(cx *core.Scope, m *state.Message) {
	if m == nil || m.MediaMXC == "" || a.matrix == nil {
		return
	}
	if dl, ok := a.downloadForFile(m.MediaMXC, m.MediaFile); ok && dl.Status == downloadActive {
		return
	}
	name := media.SanitizeFilename(attachmentTitle(locales.For(cx), m))
	if isMobilePlatform(cx) {
		a.downloadAttachmentForSave(cx, m, func(cx *core.Scope, dl downloadItem) {
			a.saveDownload(cx, dl, name, false)
		})
		return
	}
	mxc, encFile, expected := m.MediaMXC, m.MediaFile, m.MediaSize
	item := a.makeAttachmentDownload(m, name)
	manager := a.matrix.Media()
	cx.ChooseSaveDestination(core.SaveOptions{Name: name, Start: a.downloadsDir()}, func(path string, err error) {
		if err != nil {
			a.showErrorToast(err, locales.DlFailedDetail(cx, formatMatrixError(locales.For(cx), err)))
			return
		}
		if path == "" {
			return
		}
		item.Filename = filepath.Base(path)
		a.runDownloadJob(&downloadJob{
			item: item,
			save: func(ctx context.Context, _ string, progress func(int64, int64)) (string, error) {
				return manager.SaveAttachmentAs(ctx, mxc, encFile, path, expected, progress)
			},
			discard: func() { manager.DiscardPartialDownload(mxc, encFile) },
		})
	})
}

// downloadAttachmentForSave downloads m into the app's storage when needed,
// then calls export on the engine goroutine with the finished download.
func (a *App) downloadAttachmentForSave(cx *core.Scope, m *state.Message, export func(*core.Scope, downloadItem)) {
	a.downloadAttachment(cx, m, export, export)
}

func (a *App) downloadAttachment(cx *core.Scope, m *state.Message, onExisting, onDownloaded func(*core.Scope, downloadItem)) {
	if m == nil || m.MediaMXC == "" || a.matrix == nil {
		return
	}
	mxc := m.MediaMXC
	if dl, ok := a.downloadForFile(mxc, m.MediaFile); ok {
		if dl.Status == downloadActive {
			return
		}
		if dl.Status == downloadDone && dl.Path != "" {
			if _, err := os.Stat(dl.Path); err == nil {
				if onExisting != nil {
					onExisting(cx, dl)
				}
				return
			}
			a.downloads.Delete(dl.key())
		}
	}
	name := attachmentTitle(locales.For(cx), m)
	encFile := m.MediaFile
	expected := m.MediaSize
	item := a.makeAttachmentDownload(m, name)
	media := a.matrix.Media()
	a.runDownloadJob(&downloadJob{
		item: item,
		save: func(ctx context.Context, dir string, progress func(int64, int64)) (string, error) {
			return media.DownloadAttachment(ctx, mxc, encFile, name, dir, expected, progress)
		},
		onDone:  onDownloaded,
		discard: func() { media.DiscardPartialDownload(mxc, encFile) },
	})
}

// exportDownload saves a finished download to the system photo library for
// images and through the system save dialog for other files.
func (a *App) exportDownload(cx *core.Scope, dl downloadItem, name string) {
	a.saveDownload(cx, dl, name, true)
}

func (a *App) saveDownload(cx *core.Scope, it downloadItem, name string, preferPhoto bool) {
	if it.Path == "" {
		return
	}
	name = cmp.Or(name, it.Filename, filepath.Base(it.Path))
	mimeType := cmp.Or(it.MIME, inferFileMIME(name, it.Path, "", nil))
	onResult := func(saved bool, path string, err error) {
		a.showSaveResult(cx, saved, path, name, err)
	}
	if preferPhoto {
		if photoMIME, ok := photoSaveMIME(mimeType, name); ok {
			cx.SavePhoto(core.PhotoSaveOptions{Name: name, MIME: photoMIME, Path: it.Path}, onResult)
			return
		}
	}
	cx.SaveFile(core.SaveOptions{Path: it.Path, Name: name, MIME: mimeType}, onResult)
}

func (a *App) saveDownloadAs(cx *core.Scope, it downloadItem) {
	a.saveDownload(cx, it, it.Filename, false)
}

func (a *App) shareAttachment(cx *core.Scope, m *state.Message) {
	a.downloadAttachmentForSave(cx, m, a.shareDownload)
}

func (a *App) attachmentMenuActions(msgAt func() *state.Message) (download, saveAs, open, share messageMenuAction) {
	available := func() bool { m := msgAt(); return m != nil && !m.IsRedacted && m.MediaMXC != "" }
	downloading := func() bool {
		m := msgAt()
		if m == nil {
			return false
		}
		dl, ok := a.downloadForFile(m.MediaMXC, m.MediaFile)
		return ok && dl.Status == downloadActive
	}
	saved := func() (downloadItem, bool) { return a.savedAttachment(msgAt()) }
	download = messageMenuAction{
		ID: "download", When: available,
		Icon: func() *core.SVG {
			if dl, ok := saved(); ok {
				return a.savedDownloadIcon(a.chatRootScope(), dl)
			}
			return lucide.Download()
		},
		Label: func(cx *core.Scope) string {
			if dl, ok := saved(); ok {
				return a.savedDownloadMenuLabel(cx, dl)
			}
			return locales.AttachDownload(cx)
		},
		OnSelect: func(cx *core.Scope) { a.downloadOrRevealAttachment(cx, msgAt()) },
	}
	saveAs = messageMenuAction{
		ID: "save-as", Icon: lucide.Save, Label: locales.AttachSaveAs, When: available,
		OnSelect: func(cx *core.Scope) { a.saveAttachmentAs(cx, msgAt()) },
	}
	// On mobile, the primary saved-download action already opens openable files
	// and shares non-openable ones, so hide the secondary action that would
	// duplicate it.
	open = messageMenuAction{
		ID: "open-in-app", Icon: lucide.ExternalLink, Label: locales.AttachOpenInApp,
		When:     func() bool { dl, ok := saved(); return ok && dl.Openable && !a.mobilePlatform() },
		OnSelect: func(cx *core.Scope) { a.openAttachment(cx, msgAt()) },
	}
	share = messageMenuAction{
		ID: "share", Icon: lucide.Share2, Label: locales.DlShare,
		When: func() bool {
			if dl, ok := saved(); ok && !dl.Openable {
				return false
			}
			return available() && !downloading() && a.mobilePlatform()
		},
		OnSelect: func(cx *core.Scope) { a.shareAttachment(cx, msgAt()) },
	}
	return download, saveAs, open, share
}

func (a *App) attachmentMenuItems(cx *core.Scope, msgAt func() *state.Message) core.Node {
	download, saveAs, open, share := a.attachmentMenuActions(msgAt)
	item := func(cx *core.Scope, action messageMenuAction) core.Node {
		return a.adwContextMenuItemFunc(action.Icon, func() string { return action.Label(cx) }, func() { action.OnSelect(cx) })
	}
	return core.Show{
		When: func() bool { _, ok := a.savedAttachment(msgAt()); return ok },
		Then: func(cx *core.Scope) core.Node {
			return core.Group{
				item(cx, download),
				core.Show{When: open.When, Then: func(cx *core.Scope) core.Node { return item(cx, open) }},
				core.Show{When: share.When, Then: func(cx *core.Scope) core.Node { return item(cx, share) }},
				item(cx, saveAs),
			}
		},
		Else: func(cx *core.Scope) core.Node {
			return core.Group{
				item(cx, download),
				core.Show{When: share.When, Then: func(cx *core.Scope) core.Node { return item(cx, share) }},
				item(cx, saveAs),
			}
		},
	}
}

func (a *App) makeAttachmentDownload(m *state.Message, name string) downloadItem {
	item := a.makeDownloadItem(m.RoomID, name, m.MediaMime)
	item.MXC = m.MediaMXC
	item.FileKey = media.FileKey(m.MediaMXC, m.MediaFile)
	item.Total = m.MediaSize
	return item
}

func (a *App) makeDownloadItem(roomID id.RoomID, name, mime string) downloadItem {
	item := readTimelineRoom(a, roomID, func(room *state.Room) downloadItem {
		return downloadItem{
			RoomName:      room.Name,
			RoomAbbr:      room.Abbr,
			RoomAvatarMXC: room.AvatarMXC,
			RoomColorIdx:  room.ColorIndex,
		}
	})
	if item.RoomName == "" {
		item.RoomName = string(roomID)
		item.RoomAbbr = state.AbbrFor(item.RoomName)
		item.RoomColorIdx = state.ColorIndexFor(item.RoomName)
	}
	item.AccountID = a.activeAccountKey()
	item.Filename = name
	item.MIME = mime
	item.RoomID = roomID
	item.Status = downloadActive
	return item
}

// runDownload shows item in Transfers and runs save off the engine goroutine,
// with the folder it saves into: the user's Downloads folder as the system
// names it, XDG_DOWNLOAD_DIR on Linux, or "" for the media manager's
// ~/Downloads where it names none. Cancel stops save through its context.
func (a *App) runDownload(item downloadItem, save downloadSaveFunc) {
	a.runDownloadJob(&downloadJob{item: item, save: save})
}

// runDownloadJob is runDownload with an optional job.onDone callback on the
// engine goroutine after the file is downloaded. With onDone set, the
// caller decides how to report the finished download.
func (a *App) runDownloadJob(job *downloadJob) {
	key := job.item.key()
	if current, ok := a.downloads.Get(key); ok && current.Status == downloadActive {
		return
	}
	if old := a.downloadJobs[key]; old != nil {
		job.done = old.done
	}
	a.downloads.Set(job.item)
	a.startDownloadJob(job)
}

// startDownloadJob runs one attempt of job. Only the latest attempt of the
// row's current job changes the row, so a paused or cancelled attempt that
// ends late leaves it as the user set it.
func (a *App) startDownloadJob(job *downloadJob) {
	key := job.item.key()
	job.attempt++
	attempt := job.attempt
	ctx, cancel := context.WithCancelCause(context.Background())
	job.cancel = cancel
	a.downloadJobs[key] = job
	current := func() bool { return a.downloadJobs[key] == job && job.attempt == attempt }
	dir := a.downloadsDir()
	item := job.item
	job.queue(func() {
		saved, err := job.save(ctx, dir, func(done, total int64) {
			a.postToRoot(func(*core.Scope) {
				if !current() || ctx.Err() != nil {
					return
				}
				cur := item
				cur.Downloaded, cur.Total = done, total
				a.downloads.Set(cur)
			})
		})
		stopped := ctx.Err() != nil
		cancel(nil)
		openable := err == nil && safeToOpen(saved)
		a.postToRoot(func(cx *core.Scope) {
			if !current() {
				return
			}
			job.cancel = nil
			cur := item
			if err != nil {
				if stopped {
					// Pause or Cancel already set the row.
					return
				}
				cur.Status = downloadFailed
				cur.Error = err.Error()
				if prev, ok := a.downloads.Get(key); ok {
					cur.Downloaded, cur.Total = prev.Downloaded, prev.Total
				}
				a.downloads.Set(cur)
				a.showErrorToast(err, locales.DlFailedDetail(cx, formatMatrixError(locales.For(cx), err)))
				return
			}
			// A download that finished as it was stopped is saved all the same.
			delete(a.downloadJobs, key)
			cur.Status = downloadDone
			cur.Path = saved
			cur.Filename = filepath.Base(saved)
			cur.Openable = openable
			if info, err := os.Stat(saved); err == nil {
				cur.Downloaded, cur.Total = info.Size(), info.Size()
			}
			a.downloads.Set(cur)
			if job.onDone != nil {
				job.onDone(cx, cur)
				return
			}
			a.showToast(locales.DlSavedToast(cx, cur.Filename))
		})
	})
}

// canPauseDownload reports whether the row's download is running and can
// resume where it stops.
func (a *App) canPauseDownload(it downloadItem) bool {
	job, ok := a.downloadJobs[it.key()]
	return ok && job != nil && it.Status == downloadActive && it.UploadID == 0 && job.discard != nil && job.cancel != nil
}

// pauseDownload stops the row's download, keeping what arrived.
func (a *App) pauseDownload(key string) {
	it, ok := a.downloads.Get(key)
	job, hasJob := a.downloadJobs[key]
	if !ok || !hasJob || job == nil || job.cancel == nil || !a.canPauseDownload(it) {
		return
	}
	job.cancel(media.ErrDownloadPaused)
	job.cancel = nil
	it.Status = downloadPaused
	a.downloads.Set(it)
}

// resumeDownload continues a paused download, and retryDownload runs a
// failed or cancelled transfer again; both start the job's next attempt.
func (a *App) resumeDownload(key string) {
	it, ok := a.downloads.Get(key)
	job, hasJob := a.downloadJobs[key]
	if !ok || !hasJob || job == nil || it.Status != downloadPaused {
		return
	}
	it.Status = downloadActive
	a.downloads.Set(it)
	a.startDownloadJob(job)
}

// canRetryTransfer reports whether Retry may run the row again: a failed
// or cancelled download, or a failed upload that was not refused for its
// size.
func (a *App) canRetryTransfer(it downloadItem) bool {
	if it.UploadID != 0 {
		var tooLarge *media.UploadTooLargeError
		return it.Status == downloadFailed && !errors.As(it.UploadErr, &tooLarge)
	}
	return (it.Status == downloadFailed || it.Status == downloadCancelled) && a.downloadJobs[it.key()] != nil
}

func (a *App) retryTransfer(key string) {
	it, ok := a.downloads.Get(key)
	if !ok || !a.canRetryTransfer(it) {
		return
	}
	if it.UploadID != 0 {
		a.startUpload(it.UploadID)
		return
	}
	job, ok := a.downloadJobs[key]
	if !ok || job == nil {
		return
	}
	it.Status = downloadActive
	it.Error = ""
	it.Downloaded = 0
	a.downloads.Set(it)
	a.startDownloadJob(job)
}

// canCancelTransfer reports whether Cancel may stop the row: a running or
// paused download, or a running upload.
func (a *App) canCancelTransfer(it downloadItem) bool {
	if it.UploadID != 0 {
		return it.Status == downloadActive
	}
	return (it.Status == downloadActive || it.Status == downloadPaused) && a.downloadJobs[it.key()] != nil
}

// cancelTransfer stops the row and drops what it kept, so Retry starts over.
// A cancelled upload leaves the composer, as its own remove button does.
func (a *App) cancelTransfer(key string) {
	it, ok := a.downloads.Get(key)
	if !ok || !a.canCancelTransfer(it) {
		return
	}
	if it.UploadID != 0 {
		a.removeUpload(it.UploadID)
		return
	}
	job, ok := a.downloadJobs[key]
	if !ok || job == nil {
		return
	}
	if job.cancel != nil {
		// Any cause but a pause drops what arrived.
		job.cancel(context.Canceled)
		job.cancel = nil
	} else if job.discard != nil {
		job.queue(job.discard)
	}
	// The attempt that was running no longer changes the row.
	job.attempt++
	it.Status = downloadCancelled
	it.Downloaded = 0
	a.downloads.Set(it)
}

// forgetDownloadJob drops the job of a finished or paused row leaving the
// list, with anything it kept to resume from.
func (a *App) forgetDownloadJob(key string) {
	job, ok := a.downloadJobs[key]
	if !ok || job == nil || job.cancel != nil {
		return
	}
	if it, ok := a.downloads.Get(key); ok && it.Status != downloadCancelled && job.discard != nil {
		job.queue(job.discard)
	}
	delete(a.downloadJobs, key)
}

func (a *App) removeTransferRow(key string) {
	if it, ok := a.downloads.Get(key); !ok || it.Status == downloadActive {
		return
	}
	a.forgetDownloadJob(key)
	a.downloads.Delete(key)
}

// deleteDownloadedFile moves a saved download to the Trash on desktop, where
// the user can get it back, and removes it from the app's storage on mobile,
// where it is the app's own copy. The row leaves the list either way.
func (a *App) deleteDownloadedFile(_ *core.Scope, it downloadItem) {
	if it.Status != downloadDone || it.Path == "" {
		return
	}
	cx := a.chatRootScope()
	key, path, name := it.key(), it.Path, it.Filename
	gone := func() {
		if cur, ok := a.downloads.Get(key); ok && cur.Path == path {
			a.downloads.Delete(key)
		}
	}
	if isMobilePlatform(cx) {
		go func() {
			err := os.Remove(path)
			cx.Post(func() {
				if err != nil && !errors.Is(err, os.ErrNotExist) {
					a.showErrorToast(err, locales.DlDeleteFailed(cx, formatMatrixError(locales.For(cx), err)))
					return
				}
				gone()
				a.showToast(locales.DlDeleted(cx, name))
			})
		}()
		return
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		gone()
		return
	}
	desktop.TrashFile(cx, path, func(_ string, err error) {
		if err != nil {
			a.showErrorToast(err, locales.DlTrashFailed(cx, formatMatrixError(locales.For(cx), err)))
			return
		}
		gone()
		a.showToast(locales.DlMovedToTrash(cx, name))
	})
}

func (a *App) deleteDownloadLabel(cx *core.Scope) string {
	if isMobilePlatform(cx) {
		return locales.DlDeleteFile(cx)
	}
	return locales.DlMoveToTrash(cx)
}

func (a *App) downloadsDialog(cx *core.Scope, onClosed func()) core.Node {
	hasFinished := func() bool {
		return slices.ContainsFunc(a.downloads.Items(), func(it downloadItem) bool { return it.Status.finished() })
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open:     a.downloadsOpen.Get,
		OnClosed: onClosed,
		OnOpenChange: func(open bool, _ base.Reason) {
			a.downloadsOpen.Set(open)
		},
		TitleFunc:        func() string { return locales.DlTitle(cx) },
		Width:            uiPt(420),
		Height:           uiPt(460),
		MobileFullScreen: true,
		HeaderExtra: []core.Node{
			core.Show{
				When: hasFinished,
				Then: func(cx *core.Scope) core.Node {
					return a.adwCompactButton(cx, func() string { return locales.CommonClear(cx) }, adwButtonRegular, func() {
						a.clearFinishedDownloads()
					})
				},
			},
		},
		Body: []core.Node{
			a.downloadsListBody(cx),
		},
	})
}

func (a *App) downloadsListBody(cx *core.Scope) core.Node {
	return core.Show{
		When: func() bool { return a.downloads.Len() > 0 || a.updateListed(cx) },
		Then: func(cx *core.Scope) core.Node {
			return core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Padding: core.All(uiPt(12)), Gap: uiPt(8)},
						Children: []core.Node{
							core.Show{When: func() bool { return a.updateListed(cx) }, Then: a.updateRow},
							core.Each(a.transferKeys, func(key string) string { return key }, func(cx *core.Scope, key func() string, _ func() int) core.Node {
								return a.downloadRow(cx, func() downloadItem {
									it, _ := a.downloads.Get(key())
									return it
								})
							}),
						},
					},
				},
			}
		},
		Else: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
				Children: []core.Node{
					a.adwStatusPageFunc(cx, lucide.ArrowDownUp, func() string { return locales.DlNoTransfersTitle(cx) }, func() string { return locales.DlNoTransfersDesc(cx) }),
				},
			}
		},
	}
}

func (a *App) downloadRow(cx *core.Scope, item func() downloadItem) core.Node {
	statusSubtitle := func() string {
		it := item()
		if it.UploadID != 0 {
			return uploadTransferSubtitle(cx, it)
		}
		switch it.Status {
		case downloadActive:
			if it.ExportKey != "" && it.Total > 0 {
				return locales.StickerExportProgress(cx, fmt.Sprintf("%.0f", it.progressPct()))
			}
			if it.Total > 0 {
				return locales.DlProgress(cx, formatByteSize(it.Downloaded), formatByteSize(it.Total), fmt.Sprintf("%.0f", it.progressPct()))
			}
			if it.Downloaded > 0 {
				return formatByteSize(it.Downloaded)
			}
			return locales.AttachDownloading(cx)
		case downloadPaused:
			if it.Total > 0 {
				return locales.DlPausedProgress(cx, formatByteSize(it.Downloaded), formatByteSize(it.Total), fmt.Sprintf("%.0f", it.progressPct()))
			}
			return locales.DlPaused(cx)
		case downloadCancelled:
			return locales.DlCancelled(cx)
		case downloadFailed:
			if it.Error != "" {
				return it.Error
			}
			return locales.DlFailed(cx)
		default:
			if it.Total > 0 {
				return locales.DlSavedWithSize(cx, formatByteSize(it.Total))
			}
			return locales.AttachSaved(cx)
		}
	}

	row := core.View{
		Style: core.Style{
			Direction:    core.Row,
			AlignItems:   core.AlignCenter,
			Gap:          uiPt(10),
			Padding:      edgesXY(uiPt(12), uiPt(10)),
			CornerRadius: uiPt(10),
			Background:   theme.ColorCard,
			BorderWidth:  1,
			BorderColor:  theme.ColorBorder,
		},
		Children: []core.Node{
			// File icon
			core.View{
				Style: core.Style{
					Width:          core.Pt(uiPt(34)),
					Height:         core.Pt(uiPt(34)),
					CornerRadius:   uiPt(8),
					Background:     theme.ColorHover,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				},
				Children: []core.Node{
					core.Icon{
						SVG:   lucide.FileText(),
						Style: core.Style{FontSize: uiPt(16), Color: theme.ColorTextSecondary},
					},
				},
			},
			// Filename + "From/To <room icon> <room name>" + live progress / status
			core.View{
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: uiPt(3)},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return item().Filename },
						MaxLines:    1,
						Style: core.Style{
							FontSize:   uiPt(13.5),
							FontWeight: core.FontWeightSemibold,
							Color:      theme.ColorText,
						},
					},
					core.Show{
						When: func() bool { return item().RoomName != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								OnPress: func(core.PressEvent) {
									it := item()
									if it.AccountID != "" && it.AccountID != a.activeAccountKey() {
										if !a.switchAccount(it.AccountID) {
											return
										}
									}
									if it.RoomID != "" {
										a.openRoom(it.RoomID)
										a.downloadsOpen.Set(false)
										a.closeUserDeck()
									}
								},
								Style: core.Style{
									Direction:  core.Row,
									AlignItems: core.AlignCenter,
									Gap:        uiPt(5),
								},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string {
											if item().UploadID != 0 {
												return locales.DlTo(cx)
											}
											return locales.DlFrom(cx)
										},
										Style: core.Style{FontSize: uiPt(11.5), Color: theme.ColorTextSubtle},
									},
									a.adwAvatar(
										cx,
										func() id.ContentURIString { return item().RoomAvatarMXC },
										func() string { return item().RoomAbbr },
										func() int { return item().RoomColorIdx },
										uiPt(15), uiPt(999), uiPt(8.5),
									),
									core.Text{
										ContentFunc: func() string { return item().RoomName },
										MaxLines:    1,
										Style: core.Style{
											FlexGrow:   1,
											MinWidth:   core.Pt(0),
											FontSize:   uiPt(11.5),
											FontWeight: core.FontWeightMedium,
											Color:      theme.ColorTextSecondary,
										},
									},
								},
							}
						},
					},
					core.Text{
						ContentFunc: statusSubtitle,
						MaxLines:    1,
						StyleFunc: func() core.Style {
							p := a.roles()
							c := p.TextMuted
							if item().Status == downloadFailed {
								c = p.Danger
							}
							return core.Style{FontSize: uiPt(11.5), Color: c}
						},
					},
				},
			},
			// Trailing controls: ProgressRing, Pause and Cancel while active,
			// Resume and Cancel while paused, Retry once stopped, and Open +
			// Show in folder when done
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(2)},
				Children: []core.Node{
					core.Show{
						When: func() bool { return item().Status == downloadActive },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Width: core.Pt(uiPt(28)), Height: core.Pt(uiPt(28)), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
								Children: []core.Node{
									nsui.ProgressRing{
										Value: func() float32 {
											it := item()
											if it.ringIndeterminate() {
												return 0
											}
											return it.progressPct()
										},
										Indeterminate: func() bool { return item().ringIndeterminate() },
										Size:          uiPt(20),
										LineWidth:     uiPt(2.2),
										Tint:          func() core.Color { return a.roles().Accent },
									},
								},
							}
						},
					},
					core.Show{
						When: func() bool { return a.canPauseDownload(item()) },
						Then: func(cx *core.Scope) core.Node {
							return a.adwIconButtonFunc(cx, lucide.Pause, func() string { return locales.DlPause(cx) }, nil, func() {
								a.pauseDownload(item().key())
							})
						},
					},
					core.Show{
						When: func() bool { return item().Status == downloadPaused },
						Then: func(cx *core.Scope) core.Node {
							return a.adwIconButtonFunc(cx, lucide.Play, func() string { return locales.DlResume(cx) }, nil, func() {
								a.resumeDownload(item().key())
							})
						},
					},
					core.Show{
						When: func() bool { return a.canRetryTransfer(item()) },
						Then: func(cx *core.Scope) core.Node {
							return a.adwIconButtonFunc(cx, lucide.RotateCw, func() string { return locales.CommonRetry(cx) }, nil, func() {
								a.retryTransfer(item().key())
							})
						},
					},
					core.Show{
						When: func() bool { return a.canCancelTransfer(item()) },
						Then: func(cx *core.Scope) core.Node {
							return a.adwIconButtonFunc(cx, lucide.X, func() string { return locales.CommonCancel(cx) }, nil, func() {
								a.cancelTransfer(item().key())
							})
						},
					},
					core.Show{
						When: func() bool { return item().Status == downloadDone && item().Path != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.Group{
								core.Show{
									When: func() bool { return item().Openable },
									Then: func(cx *core.Scope) core.Node {
										return a.adwIconButtonFunc(cx, lucide.ExternalLink, func() string { return locales.AttachOpenInAppLower(cx) }, nil, func() {
											a.openDownload(cx, item())
										})
									},
								},
								core.Show{
									When: func() bool { return isMobilePlatform(cx) },
									Then: func(cx *core.Scope) core.Node {
										return a.adwIconButton(cx, core.Icon{Symbol: &core.Symbol{Name: "square.and.arrow.up"}, SVGFunc: lucide.Share2}, func() string { return locales.DlShare(cx) }, nil, func() {
											a.shareDownload(cx, item())
										})
									},
									Else: func(cx *core.Scope) core.Node {
										return a.adwIconButtonFunc(cx, lucide.FolderOpen, func() string { return locales.DlShowInFolderLower(cx) }, nil, func() {
											a.revealSavedFile(cx, item().Path)
										})
									},
								},
							}
						},
					},
				},
			},
		},
	}

	if nativeDesktopMenu(cx) || (cx.Env().OS() == core.OSIOS && !cx.Env().Simulated()) {
		return nativeContextMenu(cx, row, func() []dropdownItem {
			return a.nativeDownloadMenuItems(cx, item())
		}, nil)
	}
	return a.adwContextMenu(core.Style{}, nil, row, a.adwMenuRows(cx, a.downloadMenuItems(cx, item))...)
}

// A native popup can outlive the transfer it describes. Progress may advance,
// but an action must not follow a replacement file or a new attempt.
func (a *App) nativeDownloadMenuItems(cx *core.Scope, it downloadItem) []dropdownItem {
	key := it.key()
	job := a.downloadJobs[key]
	attempt := 0
	if job != nil {
		attempt = job.attempt
	}
	items := a.downloadMenuItems(cx, func() downloadItem { return it })
	for i, action := range items {
		if action.onSelect == nil {
			continue
		}
		items[i].onSelect = func() {
			cur, ok := a.downloads.Get(key)
			if !ok || cur.Status != it.Status || cur.AccountID != it.AccountID || cur.UploadID != it.UploadID ||
				cur.Path != it.Path || cur.Filename != it.Filename || cur.Openable != it.Openable ||
				a.downloadJobs[key] != job || (job != nil && job.attempt != attempt) {
				return
			}
			action.onSelect()
		}
	}
	return items
}

func (a *App) downloadMenuItems(cx *core.Scope, item func() downloadItem) []dropdownItem {
	saved := func() bool {
		it := item()
		return it.Status == downloadDone && it.Path != ""
	}
	shareable := func() bool { return saved() && isMobilePlatform(cx) }
	deletable := func() bool { return saved() && item().UploadID == 0 }
	return []dropdownItem{
		{icon: lucide.Pause, symbol: "pause", label: func() string { return locales.DlPause(cx) },
			visible: func() bool { return a.canPauseDownload(item()) }, onSelect: func() { a.pauseDownload(item().key()) }},
		{icon: lucide.Play, symbol: "play", label: func() string { return locales.DlResume(cx) },
			visible: func() bool { return item().Status == downloadPaused }, onSelect: func() { a.resumeDownload(item().key()) }},
		{icon: lucide.RotateCw, symbol: "arrow.clockwise", label: func() string { return locales.CommonRetry(cx) },
			visible: func() bool { return a.canRetryTransfer(item()) }, onSelect: func() { a.retryTransfer(item().key()) }},
		{icon: lucide.X, symbol: "xmark", label: func() string { return locales.CommonCancel(cx) },
			visible: func() bool { return a.canCancelTransfer(item()) }, onSelect: func() { a.cancelTransfer(item().key()) }},
		{separator: true, visible: func() bool {
			it := item()
			return a.canPauseDownload(it) || it.Status == downloadPaused || a.canRetryTransfer(it) || a.canCancelTransfer(it)
		}},
		{icon: lucide.ExternalLink, symbol: "arrow.up.forward.app", label: func() string { return locales.AttachOpenInApp(cx) },
			visible: func() bool { return saved() && item().Openable }, onSelect: func() { a.openDownload(cx, item()) }},
		{icon: lucide.Share2, symbol: "square.and.arrow.up", label: func() string { return locales.DlShare(cx) },
			visible: shareable, onSelect: func() { a.shareDownload(cx, item()) }},
		{icon: lucide.Save, symbol: "square.and.arrow.down", label: func() string { return locales.AttachSaveAs(cx) },
			visible: shareable, onSelect: func() { a.saveDownloadAs(cx, item()) }},
		{icon: lucide.FolderOpen, symbol: "folder", label: func() string { return locales.DlShowInFolder(cx) },
			visible: func() bool { return saved() && !isMobilePlatform(cx) }, onSelect: func() { a.revealSavedFile(cx, item().Path) }},
		{separator: true, visible: saved},
		{icon: lucide.Copy, symbol: "doc.on.doc", label: func() string { return locales.AttachCopyFileName(cx) }, onSelect: func() {
			if name := item().Filename; name != "" {
				cx.SetClipboard(name)
				a.showToast(locales.AttachCopiedFileName(cx))
			}
		}},
		{icon: lucide.ListX, symbol: "minus.circle", label: func() string { return locales.DlRemoveFromList(cx) },
			visible: func() bool { return item().Status != downloadActive }, onSelect: func() { a.removeTransferRow(item().key()) }},
		{separator: true, visible: deletable},
		{icon: lucide.Trash, symbol: "trash", destructive: true, label: func() string { return a.deleteDownloadLabel(cx) },
			visible: deletable, onSelect: func() { a.deleteDownloadedFile(cx, item()) }},
	}
}

// transferState holds the download and upload queues, oldest first. downloads
// is the transfers list, by downloadItem.key; composer uploads are mirrored
// into it.
type transferState struct {
	downloads *core.Collection[string, downloadItem]
	uploads   *core.Collection[int, pendingUpload]
	ulNextID  int
	// downloadJobs holds, by downloadItem.key and on the engine goroutine,
	// how to run each download row again, until it finishes or leaves.
	downloadJobs map[string]*downloadJob
}

func newTransferState(cx *core.Scope) transferState {
	return transferState{
		downloads:    core.NewCollectionFunc(cx, downloadItem.key, nil, nil),
		uploads:      core.NewCollectionFunc(cx, func(u pendingUpload) int { return u.ID }, nil, nil),
		downloadJobs: make(map[string]*downloadJob),
	}
}

// downloadsDir is the user's Downloads folder as the system names it, or ""
// where it names none. Mobile platforms have no user Downloads folder the
// app can write to, so downloads stay in the app's cache until saved or
// shared.
func (a *App) downloadsDir() string {
	cx := a.chatRootScope()
	if cx == nil {
		return ""
	}
	if isMobilePlatform(cx) {
		if base := cmp.Or(a.dirs.Cache, cx.CacheDir(), os.TempDir()); base != "" {
			return filepath.Join(base, "downloads")
		}
		return ""
	}
	dir, err := desktop.UserDir(cx, desktop.DownloadsDir)
	if err != nil {
		return ""
	}
	return dir
}
