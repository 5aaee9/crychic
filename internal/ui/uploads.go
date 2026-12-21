// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"fmt"
	"image"
	"mime"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/mediacodec"
)

type uploadStatus int

const (
	uploadActive uploadStatus = iota
	uploadDone
	uploadFailed
)

type pendingUpload struct {
	ID        int
	RoomID    id.RoomID
	Thread    id.EventID
	Path      string
	Filename  string
	MIME      string
	Size      int64
	Temporary bool
	IsImage   bool
	Thumb     *matrix.MediaImage
	Status    uploadStatus
	Sent      int64
	Total     int64
	Uploaded  *matrix.UploadedMedia
	Err       error
	cancel    context.CancelFunc
}

func (a *App) bumpUploadRev(cx *core.Scope) {
	if a.ulRev == nil {
		return
	}
	bump := func() {
		a.ulRev.Update(func(n uint64) uint64 { return n + 1 })
		a.listUploadTransfers()
	}
	if cx != nil {
		cx.Post(bump)
		return
	}
	a.scopeMu.RLock()
	root := a.rootCx
	a.scopeMu.RUnlock()
	if root != nil {
		root.Post(bump)
	}
}

// uploadListing is the part of an upload the transfers list shows.
type uploadListing struct {
	status   uploadStatus
	sent     int64
	total    int64
	filename string
	err      string
}

func listingOf(u *pendingUpload) uploadListing {
	l := uploadListing{status: u.Status, sent: u.Sent, total: u.Total, filename: u.Filename}
	if u.Err != nil {
		l.err = u.Err.Error()
	}
	return l
}

// listUploadTransfers mirrors composer uploads into the transfers list. It
// writes only uploads that changed since they were last listed, so one the
// user removed from the list stays out until it changes again, and a sent
// upload keeps its row after it leaves the composer.
func (a *App) listUploadTransfers() {
	var changed []pendingUpload
	a.ulMu.Lock()
	for _, u := range a.uploads {
		l := listingOf(u)
		if prev, ok := a.ulListed[u.ID]; ok && prev == l {
			continue
		}
		if a.ulListed == nil {
			a.ulListed = make(map[int]uploadListing)
		}
		a.ulListed[u.ID] = l
		cp := *u
		cp.cancel, cp.Thumb = nil, nil
		changed = append(changed, cp)
	}
	a.ulMu.Unlock()
	for _, u := range changed {
		a.upsertDownload(a.uploadTransfer(u))
	}
}

// uploadTransfer is the transfers-list row for u, keeping the room it
// already shows so a progress tick does not look the room up again.
func (a *App) uploadTransfer(u pendingUpload) downloadItem {
	it, ok := a.transferByKey(uploadTransferKey(u.ID))
	if !ok {
		it = a.makeDownloadItem(u.RoomID, u.Filename, u.MIME)
		it.UploadID = u.ID
	}
	it.Filename, it.MIME = u.Filename, u.MIME
	it.Downloaded, it.Total = u.Sent, u.Total
	it.UploadErr = nil
	switch u.Status {
	case uploadActive:
		it.Status = downloadActive
	case uploadFailed:
		it.Status = downloadFailed
		it.UploadErr = u.Err
	default:
		it.Status = downloadDone
		if it.Total <= 0 {
			it.Total = u.Size
		}
		it.Downloaded = it.Total
	}
	return it
}

func (a *App) transferByKey(key string) (downloadItem, bool) {
	a.dlMu.RLock()
	defer a.dlMu.RUnlock()
	for _, it := range a.downloads {
		if it.key() == key {
			return it, true
		}
	}
	return downloadItem{}, false
}

// unlistUpload drops a discarded upload from the transfers list.
func (a *App) unlistUpload(uploadID int) {
	a.ulMu.Lock()
	delete(a.ulListed, uploadID)
	a.ulMu.Unlock()
	a.removeDownload(uploadTransferKey(uploadID))
}

func uploadFailureText(cx *core.Scope, err error) string {
	var tooLarge *matrix.UploadTooLargeError
	if errors.As(err, &tooLarge) {
		return locales.UploadTooLarge(cx, formatByteSize(tooLarge.Limit))
	}
	return locales.UploadFailed(cx)
}

// uploadTransferSubtitle is the status line of an upload in the transfers list.
func uploadTransferSubtitle(cx *core.Scope, it downloadItem) string {
	switch it.Status {
	case downloadActive:
		if it.Total > 0 && it.Downloaded > 0 {
			return locales.DlProgress(cx, formatByteSize(it.Downloaded), formatByteSize(it.Total), fmt.Sprintf("%.0f", it.progressPct()))
		}
		return locales.UploadUploading(cx)
	case downloadFailed:
		return uploadFailureText(cx, it.UploadErr)
	default:
		if it.Total > 0 {
			return locales.DlUploadedWithSize(cx, formatByteSize(it.Total))
		}
		return locales.DlUploaded(cx)
	}
}

// localThumbnail decodes the composer preview of a local picture, or
// returns nil when the file is not one it can draw. It blocks, so callers
// run it off the UI thread.
func (a *App) localThumbnail(path string) *matrix.MediaImage {
	mi, err := matrix.DecodeLocalMedia(path, 88)
	if err != nil || mi.SVG != nil && a.vectors.parse(mi) == nil {
		return nil
	}
	return mi
}

func (a *App) pickAndUploadFiles(cx *core.Scope, cs *composerState) {
	target := a.composerTargetOf(cs)
	if target.Room == "" || a.matrix == nil {
		return
	}
	cx.PickFiles(core.PickFilesOptions{
		Multiple: true,
		Title:    locales.UploadPickerTitle(cx),
		Button:   locales.UploadPickerButton(cx),
	}, func(files []core.File, err error) {
		if err != nil {
			a.showToast(locales.UploadPickerFailed(cx))
			return
		}
		if len(files) == 0 {
			return
		}
		a.enqueueUploads(cx, target, files)
	})
}

// inferFileMIME returns a file's MIME type by mediacodec.FileMIME's rule,
// reading the extension from path when name has none.
func inferFileMIME(name, path, existing string, sample []byte) string {
	if filepath.Ext(name) == "" {
		name = path
	}
	return mediacodec.FileMIME(name, sample, existing)
}

func extForMIME(mimeType string) string {
	switch strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0])) {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	case "image/bmp":
		return ".bmp"
	case "application/pdf":
		return ".pdf"
	case "text/plain":
		return ".txt"
	}
	if exts, err := mime.ExtensionsByType(mimeType); err == nil && len(exts) > 0 {
		return exts[0]
	}
	return ""
}

// enqueueDroppedURIs converts platform file: URLs (from drag-and-drop or
// clipboard paste) into core.Files and starts uploading them into target.
func (a *App) enqueueDroppedURIs(cx *core.Scope, target composerTarget, uris []string) {
	if target.Room == "" || len(uris) == 0 {
		return
	}
	var files []core.File
	var skipped int
	for _, raw := range uris {
		f, err := core.FileFromURL(raw)
		if err != nil || f.Path == "" {
			skipped++
			continue
		}
		if f.Name == "" {
			f.Name = filepath.Base(f.Path)
		}
		f.MIME = inferFileMIME(f.Name, f.Path, f.MIME, nil)
		files = append(files, f)
	}
	if len(files) == 0 {
		if skipped > 0 {
			a.showToast(locales.UploadDropFailed(cx))
		}
		return
	}
	a.enqueueUploads(cx, target, files)
}

// enqueuePastedFiles writes clipboard file/image bytes to temporary files and
// enqueues them for upload into target.
func (a *App) enqueuePastedFiles(cx *core.Scope, target composerTarget, pasted []core.PastedFile) {
	if target.Room == "" || len(pasted) == 0 {
		return
	}
	var files []core.File
	for idx, pf := range pasted {
		if len(pf.Data) == 0 {
			continue
		}
		mimeType := inferFileMIME(pf.Name, "", pf.MIME, pf.Data)
		ext := filepath.Ext(pf.Name)
		if ext == "" {
			ext = extForMIME(mimeType)
		}
		name := strings.TrimSpace(pf.Name)
		if name == "" {
			base := "pasted-file"
			if strings.HasPrefix(strings.ToLower(mimeType), "image/") {
				base = "pasted-image"
			}
			if idx > 0 {
				name = fmt.Sprintf("%s-%d%s", base, idx+1, ext)
			} else {
				name = base + ext
			}
		}
		tmp, err := os.CreateTemp("", "crychic-paste-*"+ext)
		if err != nil {
			continue
		}
		tmpPath := tmp.Name()
		if _, err := tmp.Write(pf.Data); err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
			continue
		}
		_ = tmp.Close()
		files = append(files, core.File{
			Path:      tmpPath,
			Name:      name,
			MIME:      mimeType,
			Size:      int64(len(pf.Data)),
			Temporary: true,
		})
	}
	if len(files) > 0 {
		a.enqueueUploads(cx, target, files)
	}
}

func (a *App) handleComposerPaste(cx *core.Scope, cs *composerState, pe core.PasteEvent) {
	target := a.composerTargetOf(cs)
	if target.Room == "" {
		return
	}
	if len(pe.URIs) > 0 {
		a.enqueueDroppedURIs(cx, target, pe.URIs)
	}
	if len(pe.Files) > 0 {
		a.enqueuePastedFiles(cx, target, pe.Files)
	}
}

func (a *App) pasteClipboardMediaIfPresent(cx *core.Scope, cs *composerState) {
	target := a.composerTargetOf(cs)
	if target.Room == "" {
		return
	}
	cx.ReadClipboardFiles(func(uris []string) {
		if len(uris) > 0 {
			a.enqueueDroppedURIs(cx, target, uris)
			return
		}
		cx.ReadClipboardImage(func(img core.ClipboardImage, ok bool, err error) {
			if err != nil || !ok || len(img.PNG) == 0 {
				return
			}
			a.enqueuePastedFiles(cx, target, []core.PastedFile{{
				Name: "pasted-image.png",
				MIME: "image/png",
				Data: img.PNG,
			}})
		})
	})
}

func (a *App) enqueueUploads(cx *core.Scope, target composerTarget, files []core.File) {
	var ids []int
	a.ulMu.Lock()
	for _, f := range files {
		if f.Path == "" {
			continue
		}
		name := f.Name
		if name == "" {
			name = filepath.Base(f.Path)
		}
		size := f.Size
		if size <= 0 {
			if st, err := os.Stat(f.Path); err == nil {
				size = st.Size()
			}
		}
		a.ulNextID++
		entry := &pendingUpload{
			ID:        a.ulNextID,
			RoomID:    target.Room,
			Thread:    target.Thread,
			Path:      f.Path,
			Filename:  name,
			MIME:      f.MIME,
			Size:      size,
			Temporary: f.Temporary,
			IsImage:   strings.HasPrefix(strings.ToLower(f.MIME), "image/") && canDecodeImage(f.MIME) != core.MediaUnsupported,
			Status:    uploadActive,
			Total:     size,
		}
		a.uploads = append(a.uploads, entry)
		ids = append(ids, entry.ID)
	}
	a.ulMu.Unlock()

	if len(ids) == 0 {
		return
	}
	a.bumpUploadRev(cx)
	for _, id := range ids {
		a.startUpload(cx, id)
	}
}

func (a *App) startUpload(cx *core.Scope, uploadID int) {
	if a.matrix == nil {
		return
	}

	var (
		roomID    id.RoomID
		filePath  string
		filename  string
		mimeHint  string
		needThumb bool
	)

	ctx, cancel := context.WithCancel(context.Background())

	a.ulMu.Lock()
	var found bool
	for _, u := range a.uploads {
		if u.ID == uploadID {
			if u.cancel != nil {
				u.cancel()
			}
			u.cancel = cancel
			u.Status = uploadActive
			u.Sent = 0
			u.Err = nil
			u.Uploaded = nil
			roomID = u.RoomID
			filePath = u.Path
			filename = u.Filename
			mimeHint = u.MIME
			// A type no decoder here reads gets no preview to try for.
			needThumb = u.Thumb == nil && canDecodeImage(u.MIME) != core.MediaUnsupported
			found = true
			break
		}
	}
	a.ulMu.Unlock()

	if !found {
		cancel()
		return
	}
	a.bumpUploadRev(cx)

	svc := a.matrix
	go func() {
		defer cancel()

		// Decode a lightweight preview thumbnail for image files right away.
		if needThumb {
			if thumb := a.localThumbnail(filePath); thumb != nil {
				a.ulMu.Lock()
				for _, u := range a.uploads {
					if u.ID == uploadID {
						u.Thumb = thumb
						u.IsImage = true
						break
					}
				}
				a.ulMu.Unlock()
				a.bumpUploadRev(cx)
			}
		}

		uploaded, err := svc.UploadMedia(ctx, roomID, filePath, filename, mimeHint, func(sent, total int64) {
			a.ulMu.Lock()
			for _, u := range a.uploads {
				if u.ID == uploadID {
					u.Sent = sent
					if total > 0 {
						u.Total = total
					}
					break
				}
			}
			a.ulMu.Unlock()
			a.bumpUploadRev(cx)
		})

		if ctx.Err() == context.Canceled {
			return
		}

		a.ulMu.Lock()
		for _, u := range a.uploads {
			if u.ID == uploadID {
				u.cancel = nil
				if err != nil {
					u.Status = uploadFailed
					u.Err = err
				} else {
					u.Status = uploadDone
					u.Uploaded = uploaded
					if u.Total > 0 {
						u.Sent = u.Total
					}
				}
				break
			}
		}
		a.ulMu.Unlock()
		a.bumpUploadRev(cx)
	}()
}

func (a *App) removeUpload(cx *core.Scope, uploadID int) {
	var tempPath string
	var target composerTarget
	a.ulMu.Lock()
	for i, u := range a.uploads {
		if u.ID == uploadID {
			if u.cancel != nil {
				u.cancel()
			}
			if u.Temporary && u.Path != "" {
				tempPath = u.Path
			}
			target = u.target()
			a.uploads = slices.Delete(a.uploads, i, i+1)
			break
		}
	}
	a.ulMu.Unlock()
	if tempPath != "" {
		_ = os.Remove(tempPath)
	}
	a.unlistUpload(uploadID)
	if a.galleryModes[target] == gallerySelected && len(a.roomUploadIDs(target)) < 2 {
		delete(a.galleryModes, target)
	}
	a.bumpUploadRev(cx)
}

// replaceUploadWithEditedImage writes edited as a PNG to a temporary file,
// updates the pending composer upload in place (including its thumbnail), and
// re-uploads it so the edited version is what gets sent.
func (a *App) replaceUploadWithEditedImage(cx *core.Scope, uploadID int, edited *image.RGBA) (string, error) {
	if uploadID <= 0 || edited == nil {
		return "", fmt.Errorf("invalid image")
	}
	editedBytes, editedMIME, err := mediacodec.Encode(edited, mediacodec.PurposeEdited)
	if err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp("", "crychic-edited-*"+mediacodec.ExtFor(editedMIME))
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(editedBytes); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}

	thumb := a.localThumbnail(tmpPath)

	var oldTempPath string
	var found bool
	a.ulMu.Lock()
	for _, u := range a.uploads {
		if u.ID == uploadID {
			if u.cancel != nil {
				u.cancel()
				u.cancel = nil
			}
			if u.Temporary && u.Path != "" {
				oldTempPath = u.Path
			}
			u.Path = tmpPath
			u.Temporary = true
			u.MIME = editedMIME
			u.IsImage = true
			u.Size = int64(len(editedBytes))
			u.Total = u.Size
			u.Sent = 0
			u.Uploaded = nil
			u.Err = nil
			u.Status = uploadActive
			if thumb != nil {
				u.Thumb = thumb
			}
			if ext := strings.ToLower(filepath.Ext(u.Filename)); ext != ".png" {
				base := strings.TrimSuffix(u.Filename, filepath.Ext(u.Filename))
				if base == "" {
					base = "edited-image"
				}
				u.Filename = base + ".png"
			}
			found = true
			break
		}
	}
	a.ulMu.Unlock()

	if !found {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("upload not found")
	}
	if oldTempPath != "" {
		_ = os.Remove(oldTempPath)
	}
	a.bumpUploadRev(cx)
	a.startUpload(cx, uploadID)
	return tmpPath, nil
}

func (a *App) roomUploadIDs(target composerTarget) []int {
	if a.ulRev != nil {
		_ = a.ulRev.Get()
	}
	if target.Room == "" {
		return nil
	}
	a.ulMu.RLock()
	defer a.ulMu.RUnlock()
	var ids []int
	for _, u := range a.uploads {
		if u.target() == target {
			ids = append(ids, u.ID)
		}
	}
	return ids
}

func (a *App) getUploadSnapshot(uploadID int) (pendingUpload, bool) {
	if a.ulRev != nil {
		_ = a.ulRev.Get()
	}
	a.ulMu.RLock()
	defer a.ulMu.RUnlock()
	for _, u := range a.uploads {
		if u.ID == uploadID {
			cp := *u
			cp.cancel = nil
			return cp, true
		}
	}
	return pendingUpload{}, false
}

// roomUploadReadiness summarizes pending uploads for target.
func (a *App) roomUploadReadiness(target composerTarget) (total, active, failed int) {
	if a.ulRev != nil {
		_ = a.ulRev.Get()
	}
	if target.Room == "" {
		return 0, 0, 0
	}
	a.ulMu.RLock()
	defer a.ulMu.RUnlock()
	for _, u := range a.uploads {
		if u.target() != target {
			continue
		}
		total++
		switch u.Status {
		case uploadActive:
			active++
		case uploadFailed:
			failed++
		}
	}
	return total, active, failed
}

func (a *App) readyUploads(target composerTarget) []*matrix.UploadedMedia {
	a.ulMu.RLock()
	defer a.ulMu.RUnlock()
	var ready []*matrix.UploadedMedia
	for _, upload := range a.uploads {
		if upload.target() == target && upload.Status == uploadDone && upload.Uploaded != nil {
			ready = append(ready, upload.Uploaded)
		}
	}
	return ready
}

// Only consume the exact uploads sent. A user can add a file or edit an
// image while a gallery is being prepared, even reusing the same upload ID.
func (a *App) consumeUploads(target composerTarget, uploads []*matrix.UploadedMedia) {
	if len(uploads) == 0 {
		return
	}
	sent := make(map[*matrix.UploadedMedia]bool, len(uploads))
	for _, media := range uploads {
		sent[media] = true
	}
	var tempPaths []string
	a.ulMu.Lock()
	a.uploads = slices.DeleteFunc(a.uploads, func(upload *pendingUpload) bool {
		if upload.target() != target || !sent[upload.Uploaded] {
			return false
		}
		if upload.Temporary && upload.Path != "" {
			tempPaths = append(tempPaths, upload.Path)
		}
		delete(a.ulListed, upload.ID)
		return true
	})
	a.ulMu.Unlock()
	for _, path := range tempPaths {
		_ = os.Remove(path)
	}
	a.ulRev.Update(func(rev uint64) uint64 { return rev + 1 })
}

// composerUploadsTray renders the upward-expanding upload area inside the
// message composer card when the current room has pending/active uploads.
func (a *App) composerUploadsTray(cx *core.Scope, cs *composerState) core.Node {
	idsMemo := core.NewMemoFunc(cx, func() []int {
		return a.roomUploadIDs(a.composerTargetOf(cs))
	}, slices.Equal[[]int])

	return core.Show{
		When: func() bool { return len(idsMemo.Get()) > 0 },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{
					FlexShrink: core.NoShrink,
					Padding:    core.Edges{Left: uiPt(10), Top: uiPt(8), Right: uiPt(10)},
					Gap:        uiPt(8),
				},
				Children: []core.Node{
					core.Scroll{
						Style: core.Style{
							FlexShrink: core.NoShrink,
							MaxHeight:  core.Pt(uiPt(148)),
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{
									Direction: core.Row,
									Wrap:      core.Wrap,
									Gap:       uiPt(8),
								},
								Children: []core.Node{
									core.Each(idsMemo.Get, func(uid int) int { return uid }, func(cx *core.Scope, item func() int, _ func() int) core.Node {
										return a.uploadChip(cx, item)
									}),
								},
							},
						},
					},
					core.Show{
						When: func() bool { return len(idsMemo.Get()) >= 2 && cs.editing.Get() == nil },
						Then: func(cx *core.Scope) core.Node {
							mode := func() galleryMode { return a.galleryMode(a.composerTargetOf(cs)) }
							return a.adwSwitchRowFunc(cx, func() string { return locales.ChatSendAsGallery(cx) }, nil,
								func() bool { return mode() != galleryOff }, func() bool { return mode() == gallerySending },
								func(on bool) {
									target := a.composerTargetOf(cs)
									if on {
										a.setGalleryMode(target, gallerySelected)
									} else {
										a.setGalleryMode(target, galleryOff)
									}
								})
						},
					},
					// Subtle hairline separator between uploads tray and text input
					core.View{
						StyleFunc: func() core.Style {
							return core.Style{
								Height:     core.Pt(1),
								Background: a.roles().Hairline,
							}
						},
					},
				},
			}
		},
	}
}

func (a *App) uploadChip(cx *core.Scope, idAt func() int) core.Node {
	snap := func() pendingUpload {
		u, _ := a.getUploadSnapshot(idAt())
		return u
	}

	return core.View{
		StyleFunc: func() core.Style {
			p := a.roles()
			u := snap()
			bc := p.Border
			if u.Status == uploadFailed {
				bc = p.Danger
			}
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          uiPt(8),
				MinWidth:     core.Pt(uiPt(172)),
				MaxWidth:     core.Pt(uiPt(250)),
				Padding:      core.Edges{Left: uiPt(6), Top: uiPt(5), Right: uiPt(6), Bottom: uiPt(5)},
				CornerRadius: uiPt(9),
				Background:   p.Sidebar,
				BorderWidth:  1,
				BorderColor:  bc,
			}
		},
		Children: []core.Node{
			// Clickable preview trigger (opens image lightbox & editor for local images)
			core.View{
				LabelFunc: func() string {
					u := snap()
					if u.IsImage {
						return locales.UploadPreviewFile(cx, u.Filename)
					}
					return u.Filename
				},
				Tooltip: a.tooltipFunc(func() string {
					if snap().IsImage {
						return locales.UploadPreviewEditImage(cx)
					}
					return ""
				}),
				OnPress: func(core.PressEvent) {
					if u := snap(); u.IsImage && u.Path != "" {
						a.lightbox.Set(lightboxTargetFromUpload(u))
					}
				},
				StyleFunc: func() core.Style {
					st := core.Style{
						Direction:  core.Row,
						AlignItems: core.AlignCenter,
						Gap:        uiPt(8),
						FlexGrow:   1,
						FlexShrink: core.Shrink(1),
						MinWidth:   core.Pt(0),
					}
					if snap().IsImage {
						st.Cursor = core.CursorPointer
					}
					return st
				},
				Children: []core.Node{
					// Leading 36x36 preview thumbnail or progress/status icon
					core.View{
						StyleFunc: func() core.Style {
							return core.Style{
								Width:          core.Pt(uiPt(36)),
								Height:         core.Pt(uiPt(36)),
								FlexShrink:     core.NoShrink,
								CornerRadius:   uiPt(7),
								Overflow:       core.Hidden,
								Background:     a.roles().Hover,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							}
						},
						Children: []core.Node{
							a.pictureView(func() *matrix.MediaImage { return snap().Thumb }, mediaViewSpec{
								Fit: core.Cover,
								Style: core.Style{
									Position: core.Absolute,
									Top:      core.Pt(0),
									Left:     core.Pt(0),
									Right:    core.Pt(0),
									Bottom:   core.Pt(0),
								},
								Backdrop: func() bool { return true },
							}, nil),
							core.Show{
								When: func() bool { return snap().Status == uploadActive },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										StyleFunc: func() core.Style {
											bg := core.Transparent
											if snap().Thumb != nil {
												bg = core.RGBA(0x000000, 0.48)
											}
											return core.Style{
												Position:       core.Absolute,
												Top:            core.Pt(0),
												Left:           core.Pt(0),
												Right:          core.Pt(0),
												Bottom:         core.Pt(0),
												Background:     bg,
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
											}
										},
										Children: []core.Node{
											nsui.ProgressRing{
												Value: func() float32 {
													u := snap()
													if u.Total > 0 {
														pct := float32(u.Sent) * 100 / float32(u.Total)
														if pct > 100 {
															return 100
														}
														return pct
													}
													return 0
												},
												Indeterminate: func() bool {
													u := snap()
													return u.Total <= 0 || u.Sent <= 0
												},
												Size:      uiPt(20),
												LineWidth: uiPt(2.3),
												Tint: func() core.Color {
													if snap().Thumb != nil {
														return core.RGB(0xffffff)
													}
													return a.roles().Accent
												},
											},
										},
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return core.Show{
										When: func() bool { return snap().Thumb == nil || snap().Status == uploadFailed },
										Then: func(cx *core.Scope) core.Node {
											return core.Icon{
												SVGFunc: func() *core.SVG {
													u := snap()
													if u.Status == uploadFailed {
														return lucide.CircleAlert()
													}
													mime := strings.ToLower(u.MIME)
													switch {
													case u.IsImage || strings.HasPrefix(mime, "image/"):
														return lucide.Image()
													case strings.HasPrefix(mime, "video/"):
														return lucide.Film()
													case strings.HasPrefix(mime, "audio/"):
														return lucide.Music()
													default:
														return lucide.FileText()
													}
												},
												StyleFunc: func() core.Style {
													p := a.roles()
													c := p.TextSecondary
													if snap().Status == uploadFailed {
														c = p.Danger
													}
													return core.Style{FontSize: uiPt(16), Color: c}
												},
											}
										},
									}
								},
							},
						},
					},
					// Filename + live progress / status
					core.View{
						Style: core.Style{
							FlexGrow:   1,
							FlexShrink: core.Shrink(1),
							MinWidth:   core.Pt(0),
							Gap:        1,
						},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return snap().Filename },
								MaxLines:    1,
								StyleFunc: func() core.Style {
									return core.Style{
										FontSize:   uiPt(12.5),
										FontWeight: core.FontWeightSemibold,
										Color:      a.roles().Text,
									}
								},
							},
							core.Text{
								ContentFunc: func() string {
									u := snap()
									switch u.Status {
									case uploadActive:
										if u.Total > 0 && u.Sent > 0 {
											pct := int(float64(u.Sent) * 100 / float64(u.Total))
											if pct > 100 {
												pct = 100
											}
											return locales.UploadUploadingPct(cx, strconv.Itoa(pct))
										}
										return locales.UploadUploading(cx)
									case uploadFailed:
										return uploadFailureText(cx, u.Err)
									default:
										if u.Size > 0 {
											return locales.UploadReadyWithSize(cx, formatByteSize(u.Size))
										}
										return locales.UploadReady(cx)
									}
								},
								MaxLines: 1,
								StyleFunc: func() core.Style {
									p := a.roles()
									c := p.TextMuted
									switch snap().Status {
									case uploadActive:
										c = p.Accent
									case uploadFailed:
										c = p.Danger
									}
									return core.Style{
										FontSize: uiPt(11),
										Color:    c,
									}
								},
							},
						},
					},
				},
			},
			// Retry button (only when failed)
			core.Show{
				When: func() bool {
					u := snap()
					var tooLarge *matrix.UploadTooLargeError
					return u.Status == uploadFailed && !errors.As(u.Err, &tooLarge)
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						LabelFunc: func() string { return locales.UploadRetry(cx) },
						Tooltip:   a.tooltipFunc(func() string { return locales.UploadRetry(cx) }),
						OnPress:   func(core.PressEvent) { a.startUpload(cx, idAt()) },
						StyleFunc: func() core.Style {
							return core.Style{
								Width:          core.Pt(uiPt(24)),
								Height:         core.Pt(uiPt(24)),
								FlexShrink:     core.NoShrink,
								CornerRadius:   uiPt(6),
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Hover:          &core.Style{Background: a.roles().Hover},
							}
						},
						Children: []core.Node{
							core.Icon{
								SVG: lucide.RotateCw(),
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(13), Color: a.roles().Accent}
								},
							},
						},
					}
				},
			},
			// Cancel / Remove button
			core.View{
				LabelFunc: func() string { return locales.UploadRemove(cx) },
				Tooltip:   a.tooltipFunc(func() string { return locales.UploadRemove(cx) }),
				OnPress:   func(core.PressEvent) { a.removeUpload(cx, idAt()) },
				StyleFunc: func() core.Style {
					return core.Style{
						Width:          core.Pt(uiPt(24)),
						Height:         core.Pt(uiPt(24)),
						FlexShrink:     core.NoShrink,
						CornerRadius:   uiPt(6),
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						Hover:          &core.Style{Background: a.roles().Hover},
					}
				},
				Children: []core.Node{
					core.Icon{
						SVG: lucide.X(),
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(13), Color: a.roles().TextMuted}
						},
					},
				},
			},
		},
	}
}

func lightboxTargetFromUpload(u pendingUpload) *lightboxTarget {
	if u.Path == "" {
		return nil
	}
	return &lightboxTarget{
		RoomID:    u.RoomID,
		UploadID:  u.ID,
		LocalPath: u.Path,
		Caption:   u.Filename,
		Filename:  u.Filename,
		MIME:      u.MIME,
		Size:      u.Size,
	}
}
