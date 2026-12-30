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
	"time"

	"crychic/internal/matrix/media"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/mediacodec"

	"crychic/internal/theme"
)

type uploadStatus int

const (
	uploadActive uploadStatus = iota
	uploadDone
	uploadFailed
)

type pendingUpload struct {
	ID        int
	AccountID string
	RoomID    id.RoomID
	Thread    id.EventID
	Path      string
	Filename  string
	MIME      string
	Size      int64
	Temporary bool
	IsImage   bool
	Thumb     *media.Image
	Status    uploadStatus
	Phase     media.UploadPhase
	Sent      int64
	Total     int64
	Uploaded  *media.UploadedMedia
	Err       error
	cancel    context.CancelFunc
}

// changeUpload applies change to an upload and to its row in the transfers
// list. A row the user removed comes back with the next change, and a sent
// upload keeps its row after it leaves the composer.
func (a *App) changeUpload(uploadID int, change func(*pendingUpload)) bool {
	var next pendingUpload
	ok := a.uploads.Update(uploadID, func(u pendingUpload) pendingUpload {
		change(&u)
		next = u
		return u
	})
	if ok {
		a.downloads.Set(a.uploadTransfer(next))
	}
	return ok
}

// uploadTransfer is the transfers-list row for u, keeping the room it
// already shows so a progress tick does not look the room up again.
func (a *App) uploadTransfer(u pendingUpload) downloadItem {
	it, ok := a.downloads.Get(uploadTransferKey(u.ID))
	if !ok {
		it = a.makeDownloadItem(u.RoomID, u.Filename, u.MIME)
		it.UploadID = u.ID
		it.AccountID = u.AccountID
	}
	it.Filename, it.MIME = u.Filename, u.MIME
	it.UploadPhase = u.Phase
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

func uploadFailureText(cx *core.Scope, err error) string {
	var tooLarge *media.UploadTooLargeError
	if errors.As(err, &tooLarge) {
		return locales.UploadTooLarge(cx, formatByteSize(tooLarge.Limit))
	}
	return locales.UploadFailed(cx)
}

func uploadPhaseText(cx *core.Scope, phase media.UploadPhase) string {
	switch phase {
	case media.UploadPreparing:
		return locales.UploadPreparing(cx)
	case media.UploadThumbnailing:
		return locales.UploadCreatingThumbnail(cx)
	case media.UploadFinishing:
		return locales.UploadFinishing(cx)
	default:
		return locales.UploadUploading(cx)
	}
}

// uploadTransferSubtitle is the status line of an upload in the transfers list.
func uploadTransferSubtitle(cx *core.Scope, it downloadItem) string {
	switch it.Status {
	case downloadActive:
		if it.UploadPhase == media.UploadUploading && it.Total > 0 && it.Downloaded > 0 {
			return locales.DlProgress(cx, formatByteSize(it.Downloaded), formatByteSize(it.Total), fmt.Sprintf("%.0f", it.progressPct()))
		}
		return uploadPhaseText(cx, it.UploadPhase)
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
func (a *App) localThumbnail(path string) *media.Image {
	mi, err := media.DecodeLocalMedia(path, 88)
	if err != nil || mi.SVG != nil && a.vectors.parse(mi) == nil {
		return nil
	}
	return mi
}

func (a *App) pickAndUploadFiles(cx *core.Scope, cs *composerState) {
	target := a.accountTargetOf(a.composerTargetOf(cs))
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
		a.enqueueAccountUploads(target, files)
	})
}

// canTakeComposerPhoto reports whether the composer's add menu offers
// taking a photo: on phones and tablets whose system camera TakePhoto can show.
func canTakeComposerPhoto(cx *core.Scope) bool {
	return isMobilePlatform(cx) && cx.Env().CanTakePhoto()
}

// takePhotoAndUpload shows the system camera and uploads the photo taken
// into the room cs writes to, as a picked or pasted image would be.
func (a *App) takePhotoAndUpload(cx *core.Scope, cs *composerState) {
	target := a.accountTargetOf(a.composerTargetOf(cs))
	if target.Room == "" {
		return
	}
	cx.TakePhoto(core.PhotoOptions{}, func(photo *core.PickedFile, err error) {
		switch {
		case err != nil:
			a.showToast(locales.CallCameraFailed(cx))
		case photo == nil:
		case photo.TooLarge > 0:
			a.showToast(locales.ImagePickTooLarge(cx))
		case len(photo.Data) == 0:
			a.showToast(locales.ImagePickReadFailed(cx))
		default:
			name := strings.TrimSpace(photo.Name)
			if name == "" {
				name = "photo-" + time.Now().Format("20060102-150405") + ".jpg"
			}
			a.enqueueAccountUploads(target, pastedFiles([]core.PastedFile{{Name: name, MIME: photo.MIME, Data: photo.Data}}))
		}
	})
}

// pickMediaAndUpload shows the system's photo picker and uploads the photos
// and videos picked into the room cs writes to.
func (a *App) pickMediaAndUpload(cx *core.Scope, cs *composerState) {
	target := a.accountTargetOf(a.composerTargetOf(cs))
	if target.Room == "" {
		return
	}
	cx.PickMedia(core.PickMediaOptions{Multiple: true}, func(files []core.File, err error) {
		if err != nil {
			a.showToast(locales.ComposerPhotoLibraryFailed(cx))
			return
		}
		a.enqueueAccountUploads(target, files)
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
	a.enqueueUploads(target, a.droppedFiles(cx, uris))
}

func (a *App) droppedFiles(cx *core.Scope, uris []string) []core.File {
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
	if len(files) == 0 && skipped > 0 {
		a.showToast(locales.UploadDropFailed(cx))
	}
	return files
}

// enqueuePastedFiles writes clipboard file/image bytes to temporary files and
// enqueues them for upload into target.
func (a *App) enqueuePastedFiles(target composerTarget, pasted []core.PastedFile) {
	if target.Room == "" || len(pasted) == 0 {
		return
	}
	a.enqueueUploads(target, pastedFiles(pasted))
}

func pastedFiles(pasted []core.PastedFile) []core.File {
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
	return files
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
		a.enqueuePastedFiles(target, pe.Files)
	}
}

func (a *App) pasteClipboardMediaIfPresent(cx *core.Scope, cs *composerState) {
	target := a.accountTargetOf(a.composerTargetOf(cs))
	if target.Room == "" {
		return
	}
	cx.ReadClipboardFiles(func(uris []string) {
		if len(uris) > 0 {
			a.enqueueAccountUploads(target, a.droppedFiles(cx, uris))
			return
		}
		cx.ReadClipboardImage(func(img core.ClipboardImage, ok bool, err error) {
			if err != nil || !ok || len(img.PNG) == 0 {
				return
			}
			a.enqueueAccountUploads(target, pastedFiles([]core.PastedFile{{
				Name: "pasted-image.png",
				MIME: "image/png",
				Data: img.PNG,
			}}))
		})
	})
}

func (a *App) enqueueUploads(target composerTarget, files []core.File) {
	a.enqueueAccountUploads(a.accountTargetOf(target), files)
}

func (a *App) enqueueAccountUploads(target accountTarget, files []core.File) {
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
		upload := pendingUpload{
			ID:        a.ulNextID,
			AccountID: target.accountID,
			RoomID:    target.Room,
			Thread:    target.Thread,
			Path:      f.Path,
			Filename:  name,
			MIME:      f.MIME,
			Size:      size,
			Temporary: f.Temporary,
			IsImage:   strings.HasPrefix(strings.ToLower(f.MIME), "image/") && canDecodeImage(f.MIME) != core.MediaUnsupported,
			Status:    uploadActive,
			Phase:     media.UploadPreparing,
			Total:     size,
		}
		a.uploads.Set(upload)
		a.downloads.Set(a.uploadTransfer(upload))
		a.startUpload(upload.ID)
	}
}

func (a *App) startUpload(uploadID int) {
	upload, ok := a.uploads.Get(uploadID)
	if !ok {
		return
	}
	svc := a.accountService(upload.AccountID)
	if svc == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	var started pendingUpload
	if !a.changeUpload(uploadID, func(u *pendingUpload) {
		if u.cancel != nil {
			u.cancel()
		}
		u.cancel = cancel
		u.Status = uploadActive
		u.Phase = media.UploadPreparing
		u.Sent = 0
		u.Err = nil
		u.Uploaded = nil
		started = *u
	}) {
		cancel()
		return
	}
	// update changes the upload unless this attempt was cancelled meanwhile.
	update := func(change func(*pendingUpload)) {
		a.postToRoot(func(*core.Scope) {
			if ctx.Err() == nil {
				a.changeUpload(uploadID, change)
			}
		})
	}
	// A type no decoder here reads gets no preview to try for.
	needThumb := started.Thumb == nil && canDecodeImage(started.MIME) != core.MediaUnsupported
	go func() {
		// Decode a lightweight preview thumbnail for image files right away.
		if needThumb {
			if thumb := a.localThumbnail(started.Path); thumb != nil {
				update(func(u *pendingUpload) {
					u.Thumb = thumb
					u.IsImage = true
				})
			}
		}

		uploaded, err := svc.UploadMedia(ctx, started.RoomID, started.Path, started.Filename, started.MIME, func(p media.UploadProgress) {
			update(func(u *pendingUpload) {
				u.Phase = p.Phase
				u.Sent = p.Sent
				if p.Total > 0 {
					u.Total = p.Total
				}
				if p.Thumbnail != nil {
					u.Thumb = p.Thumbnail
				}
			})
		})
		update(func(u *pendingUpload) {
			cancel()
			u.cancel = nil
			if err != nil {
				u.Status = uploadFailed
				u.Err = err
				return
			}
			u.Status = uploadDone
			u.Uploaded = uploaded
			if u.Total > 0 {
				u.Sent = u.Total
			}
		})
	}()
}

func (a *App) removeUpload(uploadID int) {
	u, ok := a.uploads.Get(uploadID)
	if !ok {
		return
	}
	if u.cancel != nil {
		u.cancel()
	}
	a.uploads.Delete(uploadID)
	a.downloads.Delete(uploadTransferKey(uploadID))
	if u.Temporary && u.Path != "" {
		_ = os.Remove(u.Path)
	}
	if key := u.accountTarget(); a.galleryModes.Get(key) == gallerySelected && len(a.accountUploads(key)) < 2 {
		a.galleryModes.Set(key, galleryOff)
	}
}

// replaceUploadWithEditedImage writes edited as a PNG to a temporary file,
// updates the pending composer upload in place (including its thumbnail), and
// re-uploads it so the edited version is what gets sent.
func (a *App) replaceUploadWithEditedImage(uploadID int, edited *image.RGBA) (string, error) {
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
	if !a.changeUpload(uploadID, func(u *pendingUpload) {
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
		u.Phase = media.UploadPreparing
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
	}) {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("upload not found")
	}
	if oldTempPath != "" {
		_ = os.Remove(oldTempPath)
	}
	a.startUpload(uploadID)
	return tmpPath, nil
}

// targetUploads returns the uploads waiting in target's composer.
func (a *App) targetUploads(target composerTarget) []pendingUpload {
	return a.accountUploads(a.accountTargetOf(target))
}

func (a *App) accountUploads(target accountTarget) []pendingUpload {
	if target.Room == "" {
		return nil
	}
	return slices.DeleteFunc(a.uploads.Items(), func(u pendingUpload) bool { return u.accountTarget() != target })
}

func (a *App) roomUploadIDs(target composerTarget) []int {
	var ids []int
	for _, u := range a.targetUploads(target) {
		ids = append(ids, u.ID)
	}
	return ids
}

// roomUploadReadiness summarizes pending uploads for target.
func (a *App) roomUploadReadiness(target composerTarget) (total, active, failed int) {
	for _, u := range a.targetUploads(target) {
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

func (a *App) readyUploads(target composerTarget) []*media.UploadedMedia {
	var ready []*media.UploadedMedia
	for _, u := range a.targetUploads(target) {
		if u.Status == uploadDone && u.Uploaded != nil {
			ready = append(ready, u.Uploaded)
		}
	}
	return ready
}

// Only consume the exact uploads sent. A user can add a file or edit an
// image while a gallery is being prepared, even reusing the same upload ID.
func (a *App) consumeUploads(target composerTarget, uploads []*media.UploadedMedia) {
	a.consumeAccountUploads(a.accountTargetOf(target), uploads)
}

func (a *App) consumeAccountUploads(target accountTarget, uploads []*media.UploadedMedia) {
	for _, u := range a.accountUploads(target) {
		if u.Uploaded == nil || !slices.Contains(uploads, u.Uploaded) {
			continue
		}
		a.uploads.Delete(u.ID)
		if u.Temporary && u.Path != "" {
			_ = os.Remove(u.Path)
		}
	}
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
						Style: core.Style{
							Height:     core.Pt(1),
							Background: theme.ColorHairline,
						},
					},
				},
			}
		},
	}
}

func (a *App) uploadChip(cx *core.Scope, idAt func() int) core.Node {
	snap := func() pendingUpload {
		u, _ := a.uploads.Get(idAt())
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
						Style: core.Style{
							Width:          core.Pt(uiPt(36)),
							Height:         core.Pt(uiPt(36)),
							FlexShrink:     core.NoShrink,
							CornerRadius:   uiPt(7),
							Overflow:       core.Hidden,
							Background:     theme.ColorHover,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
						},
						Children: []core.Node{
							a.pictureView(func() *media.Image { return snap().Thumb }, mediaViewSpec{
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
													if u.Phase != media.UploadUploading || u.Total <= 0 {
														return 0
													}
													pct := float32(u.Sent) * 100 / float32(u.Total)
													if pct > 100 {
														return 100
													}
													return pct
												},
												Indeterminate: func() bool {
													u := snap()
													return u.Phase != media.UploadUploading || u.Total <= 0 || u.Sent <= 0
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
										Else: func(cx *core.Scope) core.Node {
											return core.Show{
												When: func() bool { return strings.HasPrefix(strings.ToLower(snap().MIME), "video/") },
												Then: func(cx *core.Scope) core.Node {
													return core.View{
														PointerEvents: core.PointerEventsNone,
														Style: core.Style{
															Width:          core.Pt(uiPt(18)),
															Height:         core.Pt(uiPt(18)),
															CornerRadius:   uiPt(999),
															Background:     core.RGBA(0x000000, 0.52),
															AlignItems:     core.AlignCenter,
															JustifyContent: core.JustifyCenter,
														},
														Children: []core.Node{
															core.Icon{
																SVG: lucide.Play(),
																Style: core.Style{
																	FontSize: uiPt(9),
																	Color:    core.RGB(0xffffff),
																	Margin:   core.Edges{Left: uiPt(1)},
																},
															},
														},
													}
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
								Style: core.Style{
									FontSize:   uiPt(12.5),
									FontWeight: core.FontWeightSemibold,
									Color:      theme.ColorText,
								},
							},
							core.Text{
								ContentFunc: func() string {
									u := snap()
									switch u.Status {
									case uploadActive:
										if u.Phase == media.UploadUploading && u.Total > 0 && u.Sent > 0 {
											pct := int(float64(u.Sent) * 100 / float64(u.Total))
											if pct > 100 {
												pct = 100
											}
											return locales.UploadUploadingPct(cx, strconv.Itoa(pct))
										}
										return uploadPhaseText(cx, u.Phase)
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
					var tooLarge *media.UploadTooLargeError
					return u.Status == uploadFailed && !errors.As(u.Err, &tooLarge)
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						LabelFunc: func() string { return locales.UploadRetry(cx) },
						Tooltip:   a.tooltipFunc(func() string { return locales.UploadRetry(cx) }),
						OnPress:   func(core.PressEvent) { a.startUpload(idAt()) },
						Style: core.Style{
							Width:          core.Pt(uiPt(24)),
							Height:         core.Pt(uiPt(24)),
							FlexShrink:     core.NoShrink,
							CornerRadius:   uiPt(6),
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Hover:          &core.Style{Background: theme.ColorHover},
						},
						Children: []core.Node{
							core.Icon{
								SVG:   lucide.RotateCw(),
								Style: core.Style{FontSize: uiPt(13), Color: theme.ColorAccent},
							},
						},
					}
				},
			},
			// Cancel / Remove button
			core.View{
				LabelFunc: func() string { return locales.UploadRemove(cx) },
				Tooltip:   a.tooltipFunc(func() string { return locales.UploadRemove(cx) }),
				OnPress:   func(core.PressEvent) { a.removeUpload(idAt()) },
				Style: core.Style{
					Width:          core.Pt(uiPt(24)),
					Height:         core.Pt(uiPt(24)),
					FlexShrink:     core.NoShrink,
					CornerRadius:   uiPt(6),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Hover:          &core.Style{Background: theme.ColorHover},
				},
				Children: []core.Node{
					core.Icon{
						SVG:   lucide.X(),
						Style: core.Style{FontSize: uiPt(13), Color: theme.ColorTextMuted},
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
