// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"context"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"crychic/internal/matrix/media"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/base/textview/highlight"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/mediacodec"
	"crychic/internal/state"
)

// lightboxPixels are a decoded lightbox picture with the image they show,
// keyed by its MXC URI or local path: pixels, or an SVG document. An
// animation also keeps its bytes, which play while its first frame stands
// in for zooming, editing and copying.
type lightboxPixels struct {
	key      string
	img      *image.RGBA
	animated []byte
	vector   *core.SVG
}

// lightboxPicture turns mi into what the lightbox shows, parsing an SVG.
// It blocks, so callers run it off the UI thread.
func (a *App) lightboxPicture(key string, mi *media.Image) lightboxPixels {
	if mi.SVG != nil {
		return lightboxPixels{key: key, vector: a.vectors.parse(mi)}
	}
	return lightboxPixels{key: key, img: mi.RGBA, animated: mi.Animated}
}

func (a *App) imageLightboxDialog(cx *core.Scope) core.Node {
	isVideo := func() bool {
		t := a.lightbox.Get()
		return t != nil && t.IsVideo
	}
	zoomScale := core.NewSignal[float32](cx, 1.0)
	panX := core.NewSignal[core.Points](cx, 0)
	panY := core.NewSignal[core.Points](cx, 0)
	// panning is true while a drag moves a zoomed image, so the stage shows a closed hand.
	panning := core.NewSignal(cx, false)
	stageRef := &core.Ref{}

	animScale := core.NewAnimatedValue(cx, 1.0)
	animPanX := core.NewAnimatedValue(cx, 0)
	animPanY := core.NewAnimatedValue(cx, 0)

	fullscreen := core.NewSignal(cx, false)
	var (
		enteredOSFullScreen bool
		sawOSFullScreen     bool
	)
	retarget := newScopeTimer(cx)
	lightboxFullscreenSpring := core.LayoutTransition{
		Curve:        core.LayoutSpring,
		Response:     260 * time.Millisecond,
		DampingRatio: 1,
	}
	lightboxFullscreenCreate := core.LayoutTransition{
		Curve:    core.LayoutEaseOut,
		Property: core.LayoutOpacity,
		Duration: 160 * time.Millisecond,
	}
	lightboxFullscreenDelete := core.LayoutTransition{
		Curve:    core.LayoutEaseOut,
		Property: core.LayoutOpacity,
		Duration: 140 * time.Millisecond,
	}
	captionHighlighter := highlight.New(cx)
	var (
		captionCachedReady, captionCachedFormatted, captionCachedSpacing bool
		captionCachedSrc                                                 string
		captionCachedBG, captionCachedText                               core.Color
		captionCachedDoc                                                 textview.Document
	)

	// Image editor state (crop, draw with colors, rotate 90°, undo)
	editing := core.NewSignal(cx, false)
	stageCursor := core.NewMemo(cx, func() core.Cursor {
		return lightboxStageCursor(editing.Get(), zoomScale.Get(), panning.Get())
	})
	activeTool := core.NewSignal(cx, editorToolDraw)
	colorIdx := core.NewSignal(cx, 0)
	brushIdx := core.NewSignal(cx, 1) // 0=small, 1=medium, 2=large
	editVer := core.NewSignal[uint64](cx, 100)
	undoCount := core.NewSignal(cx, 0)
	cropActive := core.NewSignal(cx, false)
	cropRectStage := core.NewSignal(cx, core.Bounds{})

	var (
		stageSize       core.Size
		panStartX       core.Points
		panStartY       core.Points
		pinchStartScale float32 = 1.0
		pinchStartX     core.Points
		pinchStartY     core.Points
		editImg         *image.RGBA
		undoStack       []*image.RGBA
		strokeSrc       *image.RGBA
		mosaicCache     map[image.Point]color.RGBA
		drawPrevX       int
		drawPrevY       int
		drawHasPrev     bool
		cropAnchor      core.Point
	)

	var applyTransform func(scale float32, x, y core.Points, animated bool)

	resetEditor := func() {
		editing.Set(false)
		activeTool.Set(editorToolDraw)
		cropActive.Set(false)
		cropRectStage.Set(core.Bounds{})
		editImg = nil
		undoStack = nil
		strokeSrc = nil
		mosaicCache = nil
		undoCount.Set(0)
		drawHasPrev = false
	}

	localRes := core.NewResource(
		cx,
		func() (string, bool) {
			t := a.lightbox.Get()
			if t == nil || t.LocalPath == "" {
				return "", false
			}
			return t.LocalPath, true
		},
		func(_ context.Context, path string, _ core.ResourceInfo) (lightboxPixels, error) {
			mi, err := media.DecodeLocalViewer(path)
			if err != nil {
				return lightboxPixels{}, err
			}
			return a.lightboxPicture(path, mi), nil
		},
	)

	dataRes := core.NewResource(
		cx,
		func() (*lightboxTarget, bool) {
			t := a.lightbox.Get()
			if t == nil || len(t.Data) == 0 {
				return nil, false
			}
			return t, true
		},
		func(_ context.Context, target *lightboxTarget, _ core.ResourceInfo) (lightboxPixels, error) {
			mi, err := media.DecodeViewerBytes(target.Data)
			if err != nil {
				return lightboxPixels{}, err
			}
			return a.lightboxPicture(target.DataKey, mi), nil
		},
	)

	lightboxRef := func(use media.Use, size int) (media.Ref, bool) {
		t := a.lightbox.Get()
		if t == nil || t.IsVideo || t.LocalPath != "" || len(t.Data) > 0 || t.MXC == "" || a.matrix == nil {
			return media.Ref{}, false
		}
		return media.Ref{MXC: t.MXC, File: t.EncFile, MIME: t.MIME, Use: use, Size: size}, true
	}
	origProgress := core.NewSignal(cx, mediaProgress{})
	origRes := core.NewResource(cx, func() (media.Ref, bool) {
		return lightboxRef(media.Original, 0)
	}, func(ctx context.Context, ref media.Ref, info core.ResourceInfo) (lightboxPixels, error) {
		if info.Refetching {
			a.matrix.Media().InvalidateOriginal(ctx, ref.MXC, ref.File)
		}
		var expectedSize int64
		if t := a.lightbox.GetUntracked(); t != nil && t.MXC == ref.MXC {
			expectedSize = t.Size
		}
		cx.Post(func() { origProgress.Set(mediaProgress{total: expectedSize}) })
		mi, err := a.matrix.Media().FetchWithProgress(ctx, ref, func(done, total int64) {
			if total <= 0 && expectedSize > 0 {
				total = expectedSize
			}
			cx.Post(func() { origProgress.Set(mediaProgress{done, total}) })
		})
		if err != nil || mi == nil {
			return lightboxPixels{}, err
		}
		return a.lightboxPicture(string(ref.MXC), mi), nil
	})
	// A resource keeps its last value after its source goes away, and these
	// pixels are kept nowhere else: drop them once the lightbox closes.
	cx.Effect(func() {
		if a.lightbox.Get() == nil {
			dataRes.Mutate(lightboxPixels{})
			origRes.Mutate(lightboxPixels{})
			origProgress.Set(mediaProgress{})
		}
	})

	basePixels := func() (*image.RGBA, uint64) {
		t := a.lightbox.Get()
		if t == nil || t.IsVideo {
			return nil, 0
		}
		if t.LocalPath != "" {
			if p, ok := localRes.Get(); ok && p.key == t.LocalPath && p.img != nil {
				return p.img, 3
			}
			if t.UploadID > 0 {
				if u, ok := a.uploads.Get(t.UploadID); ok && u.Thumb != nil && u.Thumb.RGBA != nil {
					return u.Thumb.RGBA, 1
				}
			}
			return nil, 0
		}
		if len(t.Data) > 0 {
			if p, ok := dataRes.Get(); ok && p.key == t.DataKey && p.img != nil {
				return p.img, 4
			}
			return nil, 0
		}
		if t.MXC == "" || a.matrix == nil {
			return nil, 0
		}
		if p, ok := origRes.Get(); ok && p.key == string(t.MXC) && p.img != nil {
			return p.img, 2
		}
		// Fallback to already-decoded inline preview while the original loads.
		if mi := a.matrix.Media().Peek(t.Thumb); mi != nil && mi.RGBA != nil {
			return mi.RGBA, 1
		}
		return nil, 0
	}

	// currentVector is the SVG document the lightbox shows, drawn as
	// vectors so it stays sharp at every zoom; nil for other pictures.
	currentVector := func() *core.SVG {
		t := a.lightbox.Get()
		if t == nil {
			return nil
		}
		if t.LocalPath != "" {
			if p, ok := localRes.Get(); ok && p.key == t.LocalPath {
				return p.vector
			}
			return nil
		}
		if len(t.Data) > 0 {
			if p, ok := dataRes.Get(); ok && p.key == t.DataKey {
				return p.vector
			}
			return nil
		}
		if p, ok := origRes.Get(); ok && p.key == string(t.MXC) && p.vector != nil {
			return p.vector
		}
		if a.matrix == nil {
			return nil
		}
		if mi := a.matrix.Media().Peek(t.Thumb); mi != nil && mi.SVG != nil {
			doc, _ := a.vectors.peek(mi)
			return doc
		}
		return nil
	}

	// currentAnimation is the encoded animation the lightbox plays; nil for
	// a still picture. The timeline's copy of an animation is the whole
	// upload, so it plays at once and goes on playing, without starting
	// over, when the original's first frame arrives for zooming and editing.
	currentAnimation := func() []byte {
		t := a.lightbox.Get()
		if t == nil || t.IsVideo {
			return nil
		}
		if t.LocalPath != "" {
			if p, ok := localRes.Get(); ok && p.key == t.LocalPath {
				return p.animated
			}
			return nil
		}
		if len(t.Data) > 0 {
			if p, ok := dataRes.Get(); ok && p.key == t.DataKey {
				return p.animated
			}
			return nil
		}
		if a.matrix != nil {
			if mi := a.matrix.Media().Peek(t.Thumb); mi != nil && len(mi.Animated) > 0 {
				return mi.Animated
			}
		}
		if p, ok := origRes.Get(); ok && p.key == string(t.MXC) {
			return p.animated
		}
		return nil
	}

	// pictureErr is why the picture cannot show, once its loads end.
	pictureErr := func() error {
		t := a.lightbox.Get()
		switch {
		case t == nil || t.IsVideo:
			return nil
		case t.LocalPath != "":
			if localRes.Loading() {
				return nil
			}
			return localRes.Err()
		case len(t.Data) > 0:
			if dataRes.Loading() {
				return nil
			}
			return dataRes.Err()
		case origRes.Loading():
			return nil
		}
		return origRes.Err()
	}

	videoCtrl := &videoStageControl{
		loading:         core.NewSignal(cx, false),
		controlsVisible: core.NewSignal(cx, true),
		chromeHovered:   core.NewSignal(cx, false),
	}

	isMediaLoading := func() bool {
		t := a.lightbox.Get()
		if t == nil {
			return false
		}
		if t.IsVideo {
			return videoCtrl.loading.Get()
		}
		switch {
		case t.LocalPath != "":
			return localRes.Loading()
		case len(t.Data) > 0:
			return dataRes.Loading()
		case t.MXC != "":
			return origRes.Loading()
		default:
			return false
		}
	}

	refreshMedia := func() {
		t := a.lightbox.Get()
		if t == nil {
			return
		}
		if t.IsVideo {
			if videoCtrl.refresh != nil {
				videoCtrl.refresh()
			}
			return
		}
		switch {
		case t.LocalPath != "":
			if localRes.Loading() {
				return
			}
			cx.Batch(func() {
				localRes.Mutate(lightboxPixels{})
				localRes.Refetch()
			})
		case len(t.Data) > 0:
			if dataRes.Loading() {
				return
			}
			cx.Batch(func() {
				dataRes.Mutate(lightboxPixels{})
				dataRes.Refetch()
			})
		case t.MXC != "":
			if origRes.Loading() {
				return
			}
			cx.Batch(func() {
				origProgress.Set(mediaProgress{total: t.Size})
				origRes.Mutate(lightboxPixels{})
				origRes.Refetch()
			})
		}
	}

	currentPixels := func() (*image.RGBA, uint64) {
		if editing.Get() && editImg != nil {
			return editImg, editVer.Get()
		}
		return basePixels()
	}

	// stageSource is what the stage's picture shows: the image being
	// edited, else the animation playing, else the still pixels.
	stageSource := func() core.ImageSource {
		if !editing.Get() {
			if anim := currentAnimation(); len(anim) > 0 {
				return core.ImageSource{Data: anim}
			}
		}
		if rgba, ver := currentPixels(); rgba != nil {
			return core.ImageSource{Pixels: rgba, Version: ver}
		}
		return core.ImageSource{}
	}

	zoom := a.newLightboxZoom(cx, stageRef, basePixels,
		func() core.Points {
			if fullscreen.GetUntracked() {
				return 0
			}
			return uiPt(lightboxStagePad)
		},
		func() bool {
			return !editing.GetUntracked() && !fullscreen.GetUntracked() && zoomScale.GetUntracked() <= 1.001 &&
				panX.GetUntracked() == 0 && panY.GetUntracked() == 0
		},
	)

	pushUndo := func() {
		if editImg == nil {
			return
		}
		const maxUndo = 20
		if len(undoStack) >= maxUndo {
			undoStack = undoStack[1:]
		}
		undoStack = append(undoStack, cloneRGBA(editImg))
		undoCount.Set(len(undoStack))
	}

	doUndo := func() {
		if len(undoStack) == 0 {
			return
		}
		editImg = undoStack[len(undoStack)-1]
		undoStack = undoStack[:len(undoStack)-1]
		undoCount.Set(len(undoStack))
		cropActive.Set(false)
		cropRectStage.Set(core.Bounds{})
		editVer.Update(func(v uint64) uint64 { return v + 1 })
	}

	doRotate := func(cw bool) {
		if editImg == nil {
			return
		}
		pushUndo()
		if cw {
			editImg = rotateRGBA90CW(editImg)
		} else {
			editImg = rotateRGBA90CCW(editImg)
		}
		cropActive.Set(false)
		cropRectStage.Set(core.Bounds{})
		editVer.Update(func(v uint64) uint64 { return v + 1 })
	}

	doApplyCrop := func() {
		if editImg == nil || !cropActive.Get() {
			return
		}
		cr := cropRectStage.Get()
		sz := stageSize
		b := editImg.Bounds()
		rx, ry, rw, rh := fitImageRect(float32(sz.Width), float32(sz.Height), b.Dx(), b.Dy(), 12)
		if rw <= 0 || rh <= 0 {
			return
		}
		x0, y0 := stagePointToImagePixel(float32(cr.Origin.X), float32(cr.Origin.Y), rx, ry, rw, rh, b.Dx(), b.Dy())
		x1, y1 := stagePointToImagePixel(float32(cr.Origin.X+cr.Size.Width), float32(cr.Origin.Y+cr.Size.Height), rx, ry, rw, rh, b.Dx(), b.Dy())
		rect := image.Rect(x0, y0, x1, y1).Canon()
		if rect.Dx() < 4 || rect.Dy() < 4 {
			cropActive.Set(false)
			cropRectStage.Set(core.Bounds{})
			return
		}
		pushUndo()
		editImg = cropRGBA(editImg, rect)
		cropActive.Set(false)
		cropRectStage.Set(core.Bounds{})
		editVer.Update(func(v uint64) uint64 { return v + 1 })
	}

	brushRadiusForImage := func(img *image.RGBA) int {
		if img == nil {
			return 4
		}
		edge := max(img.Bounds().Dx(), img.Bounds().Dy())
		scale := float64(edge) / 800.0
		if scale < 0.6 {
			scale = 0.6
		}
		baseR := []float64{3.0, 7.0, 14.0}[brushIdx.Get()]
		r := int(math.Round(baseR * scale))
		if r < 2 {
			r = 2
		}
		return r
	}

	saveEditedImage := func() {
		if editImg == nil {
			resetEditor()
			return
		}
		t := a.lightbox.Get()
		if t == nil {
			resetEditor()
			return
		}
		if t.UploadID > 0 {
			newPath, err := a.replaceUploadWithEditedImage(t.UploadID, editImg)
			if err != nil {
				a.showErrorToast(err, locales.ModalEditSaveFailed(cx, formatMatrixError(locales.For(cx), err)))
				return
			}
			next := *t
			next.LocalPath = newPath
			resetEditor()
			a.lightbox.Set(&next)
			a.showToast(locales.ModalUpdatedImage(cx))
			return
		}
		editedBytes, editedMIME, err := mediacodec.Encode(editImg, mediacodec.PurposeEdited)
		if err != nil {
			a.showToast(locales.ModalEncodeImageFailed(cx))
			return
		}
		editedExt := mediacodec.ExtFor(editedMIME)
		name := t.Filename
		if name == "" {
			name = "edited-image" + editedExt
		} else if ext := filepath.Ext(name); strings.ToLower(ext) != editedExt {
			name = strings.TrimSuffix(name, ext) + editedExt
		}
		editedRGBA := cloneRGBA(editImg)
		editVer.Update(func(v uint64) uint64 { return v + 1 })
		dataKey := fmt.Sprintf("edited-%d", editVer.GetUntracked())
		next := *t
		next.MXC = ""
		next.Thumb = media.Ref{}
		next.EncFile = nil
		next.LocalPath = ""
		next.Data = editedBytes
		next.DataKey = dataKey
		next.MIME = editedMIME
		next.Filename = name
		next.EventID = ""
		next.SenderName = ""
		next.SenderAbbr = ""
		next.SenderAvatarMXC = ""
		next.SenderColorIdx = 0
		next.Timestamp = time.Time{}
		next.Caption = ""
		next.FormattedCaption = ""
		dataRes.Mutate(lightboxPixels{key: dataKey, img: editedRGBA})
		resetEditor()
		applyTransform(1.0, 0, 0, false)
		a.lightbox.Set(&next)
	}

	dlState := func() (downloadItem, bool) {
		t := a.lightbox.Get()
		if t == nil || t.MXC == "" {
			return downloadItem{}, false
		}
		return a.downloadForMXC(t.MXC)
	}

	copyingImage := core.NewSignal(cx, false)

	copyImage := func() {
		t := a.lightbox.Get()
		if t == nil || copyingImage.GetUntracked() {
			return
		}
		if len(t.Data) > 0 {
			imgBytes, isSVG, err := normalizeClipboardImageBytes(t.Data, t.MIME)
			if err != nil {
				a.showErrorToast(err, locales.AttachCopyImageFailed(cx, formatMatrixError(locales.For(cx), err)))
				return
			}
			if isSVG {
				cx.WriteClipboardItems([]core.ClipboardItem{{
					Representations: []core.ClipboardRepresentation{
						{Type: "image/svg+xml", Data: imgBytes},
						{Type: "text/plain", Data: imgBytes},
					},
				}})
			} else {
				cx.SetClipboardImage(imgBytes)
			}
			a.showToast(locales.AttachCopiedImage(cx))
			return
		}
		if t.LocalPath == "" && t.MXC == "" {
			return
		}
		a.copyImageToClipboard(
			cx,
			t.LocalPath,
			t.MXC,
			t.EncFile,
			t.MIME,
			func() { copyingImage.Set(true) },
			func() { copyingImage.Set(false) },
		)
	}

	sendingImage := core.NewSignal(cx, false)

	sendImageToComposer := func() {
		t := a.lightbox.Get()
		if t == nil || t.IsVideo || t.UploadID != 0 || t.ReadOnly || sendingImage.GetUntracked() {
			return
		}
		rid := t.RoomID
		if rid == "" {
			rid = a.selectedRoom.Get()
		}
		if rid == "" || !a.canComposeIn(rid) {
			return
		}
		name := t.Filename
		if name == "" {
			name = "image.png"
		}
		mime := t.MIME
		if mime == "" {
			mime = "image/png"
		}
		stageBytes := func(data []byte, fileName, fileMIME string) {
			if len(data) == 0 {
				return
			}
			if fileMIME == "" {
				fileMIME = "image/png"
			}
			resetEditor()
			applyTransform(1.0, 0, 0, false)
			a.lightbox.Set(nil)
			a.enqueuePastedFiles(composerTarget{Room: rid}, []core.PastedFile{{
				Name: fileName,
				MIME: fileMIME,
				Data: data,
			}})
			a.showToast(locales.ModalAddedImageToComposer(cx))
		}
		if len(t.Data) > 0 {
			stageBytes(t.Data, name, mime)
			return
		}
		if t.LocalPath != "" {
			localPath := t.LocalPath
			sendingImage.Set(true)
			go func() {
				data, err := os.ReadFile(localPath)
				cx.Post(func() {
					sendingImage.Set(false)
					if err != nil {
						a.showErrorToast(err, locales.ModalEditSaveFailed(cx, formatMatrixError(locales.For(cx), err)))
						return
					}
					stageBytes(data, name, mime)
				})
			}()
			return
		}
		if t.MXC != "" && a.matrix != nil {
			mxc, encFile := t.MXC, t.EncFile
			svc := a.matrix
			sendingImage.Set(true)
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				raw, fetchedMIME, err := svc.Media().FetchOriginalBytes(ctx, mxc, encFile)
				if fetchedMIME == "" {
					fetchedMIME = mime
				}
				cx.Post(func() {
					sendingImage.Set(false)
					if err != nil {
						a.showErrorToast(err, locales.ModalEditSaveFailed(cx, formatMatrixError(locales.For(cx), err)))
						return
					}
					stageBytes(raw, name, fetchedMIME)
				})
			}()
			return
		}
		if px, _ := basePixels(); px != nil {
			data, mimeType, err := mediacodec.Encode(px, mediacodec.PurposeClipboard)
			if err != nil {
				a.showToast(locales.ModalEncodeImageFailed(cx))
				return
			}
			stageBytes(data, name, mimeType)
		}
	}

	saveOrReveal := func() {
		t := a.lightbox.Get()
		if t == nil {
			return
		}
		name := t.Filename
		if name == "" {
			name = t.Caption
		}
		if name == "" && t.IsVideo {
			name = "video"
		} else if name == "" {
			name = "image.png"
		}
		if isMobilePlatform(cx) {
			a.saveLightboxMobile(cx, t, name)
			return
		}
		if t.MXC == "" {
			if len(t.Data) > 0 {
				cx.SaveFile(core.SaveOptions{Name: name, Data: t.Data}, func(saved bool, path string, err error) {
					a.showSaveResult(cx, saved, path, name, err)
				})
				return
			}
			if t.LocalPath == "" {
				return
			}
			localPath := t.LocalPath
			go func() {
				data, err := os.ReadFile(localPath)
				if err != nil {
					cx.Post(func() {
						a.showErrorToast(err, locales.ModalEditSaveFailed(cx, formatMatrixError(locales.For(cx), err)))
					})
					return
				}
				cx.Post(func() {
					cx.SaveFile(core.SaveOptions{Name: name, Data: data}, func(saved bool, path string, err error) {
						a.showSaveResult(cx, saved, path, name, err)
					})
				})
			}()
			return
		}
		a.downloadOrRevealAttachment(cx, lightboxMessage(t, name))
	}

	lightboxMsg := func() *state.Message {
		t := a.lightbox.Get()
		if t == nil || t.MXC == "" {
			return nil
		}
		return lightboxMessage(t, t.Filename)
	}

	// openExternally answers a video the player refused: open the saved
	// copy, or save one first.
	openExternally := func() {
		m := lightboxMsg()
		if dl, ok := a.savedAttachment(m); ok {
			a.activateSavedDownload(cx, dl)
			return
		}
		saveOrReveal()
	}

	clampScale := func(s float32) float32 {
		if s < 1.0 {
			return 1.0
		}
		if s > 8.0 {
			return 8.0
		}
		return s
	}

	clampPan := func(scale float32, x, y core.Points) (core.Points, core.Points) {
		if scale <= 1.0 {
			return 0, 0
		}
		sz := stageSize
		maxX := sz.Width * core.Points(scale-1) / 2
		maxY := sz.Height * core.Points(scale-1) / 2
		if x < -maxX {
			x = -maxX
		} else if x > maxX {
			x = maxX
		}
		if y < -maxY {
			y = -maxY
		} else if y > maxY {
			y = maxY
		}
		return x, y
	}

	applyTransform = func(scale float32, x, y core.Points, animated bool) {
		zoomScale.Set(scale)
		panX.Set(x)
		panY.Set(y)
		if animated && !core.Untracked(cx, cx.Env().ReduceMotion) {
			cfg := motionZoomSpring()
			cx.StartAnimation(core.Parallel(
				core.Spring(animScale, float64(scale), cfg),
				core.Spring(animPanX, float64(x), cfg),
				core.Spring(animPanY, float64(y), cfg),
			), nil)
		} else {
			animScale.Set(float64(scale))
			animPanX.Set(float64(x))
			animPanY.Set(float64(y))
		}
	}

	zoomAround := func(fromScale float32, fromX, fromY core.Points, nextScale float32, anchor core.Point, animated bool) {
		nextScale = clampScale(nextScale)
		if fromScale <= 0 {
			fromScale = 1.0
		}
		sz := stageSize
		dx := anchor.X - sz.Width/2
		dy := anchor.Y - sz.Height/2
		ratio := core.Points(nextScale / fromScale)
		nx := dx - (dx-fromX)*ratio
		ny := dy - (dy-fromY)*ratio
		nx, ny = clampPan(nextScale, nx, ny)
		applyTransform(nextScale, nx, ny, animated)
	}

	setZoom := func(next float32, center *core.Point, animated bool) {
		sz := stageSize
		anchor := core.Point{X: sz.Width / 2, Y: sz.Height / 2}
		if center != nil {
			anchor = *center
		}
		zoomAround(zoomScale.Get(), panX.Get(), panY.Get(), next, anchor, animated)
	}

	// Resolve previous/next items from either a custom gallery or the room timeline.
	lightboxNav := func() (prev, next *lightboxTarget) {
		t := a.lightbox.Get()
		if t == nil || editing.Get() {
			return nil, nil
		}
		if len(t.Gallery) > 0 {
			if t.GalleryIndex > 0 {
				prev = t.Gallery[t.GalleryIndex-1]
			}
			if t.GalleryIndex+1 < len(t.Gallery) {
				next = t.Gallery[t.GalleryIndex+1]
			}
			return prev, next
		}
		if t.LocalPath != "" || len(t.Data) > 0 || t.RoomID == "" {
			return nil, nil
		}
		_ = a.rev.Get()
		var imgs []*state.Message
		a.store.WithRLock(func(st *state.Store) {
			for _, m := range st.ActiveTimelineLocked(t.RoomID) {
				if isViewerMessage(m) {
					imgs = append(imgs, m)
				}
			}
		})
		idx := -1
		for i, m := range imgs {
			if t.EventID != "" && m.EventID == t.EventID {
				idx = i
				break
			}
		}
		if idx < 0 {
			for i, m := range imgs {
				if m.MediaMXC == t.MXC {
					idx = i
					break
				}
			}
		}
		if idx < 0 {
			return nil, nil
		}
		if idx > 0 {
			prev = lightboxTargetFromMessage(imgs[idx-1])
		}
		if idx+1 < len(imgs) {
			next = lightboxTargetFromMessage(imgs[idx+1])
		}
		return prev, next
	}

	jumpToTarget := func(target *lightboxTarget) {
		if target == nil {
			return
		}
		resetEditor()
		applyTransform(1.0, 0, 0, false)
		a.lightbox.Set(target)
	}

	const fsResizeRetargetWindow = 400 * time.Millisecond
	animateFullscreenToggle := func() {
		retarget.After(fsResizeRetargetWindow, func() {})
		cx.AnimateLayout(core.LayoutAnimation{
			Create: &lightboxFullscreenCreate,
			Update: &lightboxFullscreenSpring,
			Delete: &lightboxFullscreenDelete,
		})
	}

	enterFullscreen := func() {
		if a.lightbox.GetUntracked() == nil || editing.GetUntracked() || fullscreen.GetUntracked() {
			return
		}
		animateFullscreenToggle()
		fullscreen.Set(true)
		if desktop.CanFullScreen(cx) && !desktop.FullScreen(cx) {
			enteredOSFullScreen = true
			sawOSFullScreen = false
			desktop.SetFullScreen(cx, true)
		}
	}

	exitFullscreenAnimated := func(animate bool) {
		if animate && fullscreen.GetUntracked() {
			animateFullscreenToggle()
		} else {
			retarget.Cancel()
		}
		fullscreen.Set(false)
		if enteredOSFullScreen {
			enteredOSFullScreen = false
			sawOSFullScreen = false
			desktop.SetFullScreen(cx, false)
		}
	}
	exitFullscreen := func() { exitFullscreenAnimated(true) }

	toggleFullscreen := func() {
		if fullscreen.GetUntracked() {
			exitFullscreen()
			return
		}
		enterFullscreen()
	}
	videoCtrl.toggleFullscreen = toggleFullscreen
	cx.Effect(func() {
		if a.lightbox.Get() == nil || !fullscreen.Get() {
			videoCtrl.chromeHovered.Set(false)
		}
	})
	floatingChromeVisible := func() bool {
		if !fullscreen.Get() || !isVideo() {
			return true
		}
		return videoCtrl.controlsVisible.Get()
	}

	desktop.OnFullScreenError(cx, func(error) {
		enteredOSFullScreen = false
		sawOSFullScreen = false
	})

	// Sync lightbox fullscreen when the user or WM leaves OS fullscreen externally.
	cx.Effect(func() {
		osFS := desktop.FullScreen(cx)
		if !fullscreen.GetUntracked() {
			return
		}
		if osFS {
			sawOSFullScreen = true
			return
		}
		if enteredOSFullScreen && sawOSFullScreen {
			enteredOSFullScreen = false
			sawOSFullScreen = false
			animateFullscreenToggle()
			fullscreen.Set(false)
		}
	})

	// Retarget the running fullscreen spring smoothly when the async OS window resize arrives.
	lastWinSize := cx.Env().Window()
	cx.Effect(func() {
		win := cx.Env().Window()
		if win == lastWinSize {
			return
		}
		lastWinSize = win
		if a.lightbox.GetUntracked() != nil && retarget.Active() {
			cx.AnimateLayout(core.LayoutAnimation{Update: &lightboxFullscreenSpring})
		}
	})

	// Restore OS fullscreen and release cached caption doc when lightbox closes.
	cx.Effect(func() {
		if a.lightbox.Get() == nil {
			exitFullscreenAnimated(false)
			captionCachedReady = false
			captionCachedSrc = ""
			captionCachedDoc = textview.Document{}
		}
	})

	cx.Cleanup(func() {
		if enteredOSFullScreen {
			enteredOSFullScreen = false
			sawOSFullScreen = false
			desktop.SetFullScreen(cx, false)
		}
	})

	closeLightbox := func() {
		zoom.shrink(cx)
		exitFullscreenAnimated(false)
		resetEditor()
		applyTransform(1.0, 0, 0, false)
		a.lightbox.Set(nil)
	}

	enterEditMode := func() {
		px, _ := basePixels()
		if px == nil {
			return
		}
		applyTransform(1.0, 0, 0, false)
		editImg = cloneRGBA(px)
		undoStack = nil
		undoCount.Set(0)
		cropActive.Set(false)
		cropRectStage.Set(core.Bounds{})
		activeTool.Set(editorToolDraw)
		editing.Set(true)
		editVer.Update(func(v uint64) uint64 { return v + 1 })
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.lightbox.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeLightbox()
			}
		},
		OnBack: func() bool {
			if fullscreen.GetUntracked() {
				exitFullscreen()
				return true
			}
			if editing.GetUntracked() {
				resetEditor()
				return true
			}
			return false
		},
		LabelFunc: func() string {
			if isVideo() {
				return locales.ModalVideoPlayer(cx)
			}
			return locales.ModalImagePreview(cx)
		},
		TitleFunc: func() string {
			if t := a.lightbox.Get(); t != nil && t.Caption != "" {
				return formatRoomSubtitle(t.Caption)
			}
			if isVideo() {
				return locales.PreviewVideo(cx)
			}
			return locales.ModalImageTitle(cx)
		},
		SizeFunc:         lightboxSize,
		FullScreen:       fullscreen.Get,
		MobileFullScreen: true,
		Zoom:             func() bool { return a.lightboxOrigin != nil && a.lightboxOrigin.Get() != nil },
		Layer:            []core.Node{zoom.Layer()},
		OnClosed:         zoom.closed,
		HeaderExtra: []core.Node{
			// Edit button (enters crop / draw / rotate editor)
			core.Show{
				When: func() bool {
					t := a.lightbox.Get()
					if editing.Get() || t == nil || t.ReadOnly {
						return false
					}
					px, _ := basePixels()
					return px != nil
				},
				Then: func(cx *core.Scope) core.Node {
					return a.adwIconButtonFunc(cx, lucide.Pencil, func() string { return locales.ModalEditImage(cx) }, nil, enterEditMode)
				},
			},
			// Mobile uses the stage's pinch gesture instead of toolbar zoom controls.
			core.Show{
				When: func() bool { return !isVideo() && !isMobilePlatform(cx) },
				Then: func(cx *core.Scope) core.Node {
					return core.Group{
						a.adwIconButtonFunc(cx, lucide.ZoomOut, func() string { return locales.ModalZoomOut(cx) }, nil, func() {
							setZoom(zoomScale.Get()/1.35, nil, true)
						}),
						// Live zoom readout (click to reset to 100%)
						core.View{
							LabelFunc: func() string { return locales.ModalResetZoom(cx) },
							Tooltip:   a.tooltipFunc(func() string { return locales.ModalResetZoom(cx) }),
							OnPress:   func(core.PressEvent) { setZoom(1.0, nil, true) },
							StyleFunc: func() core.Style {
								return core.Style{
									Height:         core.Pt(uiPt(28)),
									Padding:        edgesXY(uiPt(8), 0),
									CornerRadius:   uiPt(7),
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
									Hover:          &core.Style{Background: a.palette(cx).SurfaceHover},
								}
							},
							Children: []core.Node{
								core.Text{
									ContentFunc: func() string {
										pct := int(math.Round(float64(zoomScale.Get()) * 100))
										if pct < 100 {
											pct = 100
										}
										return fmt.Sprintf("%d%%", pct)
									},
									StyleFunc: func() core.Style {
										return core.Style{
											FontSize:   uiPt(12),
											FontWeight: core.FontWeightMedium,
											Color:      a.roles().TextSecondary,
										}
									},
								},
							},
						},
						// Zoom in
						a.adwIconButtonFunc(cx, lucide.ZoomIn, func() string { return locales.ModalZoomIn(cx) }, nil, func() {
							setZoom(zoomScale.Get()*1.35, nil, true)
						}),
					}
				},
			},
			// Refresh / retry media button (hidden while editing or for in-memory bytes)
			core.Show{
				When: func() bool {
					t := a.lightbox.Get()
					return !editing.Get() && t != nil && (t.LocalPath != "" || t.MXC != "")
				},
				Then: func(cx *core.Scope) core.Node {
					return core.Show{
						When: isMediaLoading,
						Then: func(cx *core.Scope) core.Node {
							return adwRowTrailingIcon(nsui.Spinner{
								Size:      uiPt(15),
								LineWidth: uiPt(2),
								Tint:      func() core.Color { return a.roles().Accent },
							})
						},
						Else: func(cx *core.Scope) core.Node {
							return a.adwIconButtonFunc(cx, lucide.RefreshCw, func() string { return locales.ModalRefreshMedia(cx) }, nil, refreshMedia)
						},
					}
				},
			},
			// Copy image to clipboard button (hidden while editing)
			core.Show{
				When: func() bool {
					t := a.lightbox.Get()
					return !editing.Get() && t != nil && (t.LocalPath != "" || t.MXC != "" || len(t.Data) > 0)
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						LabelFunc: func() string { return locales.AttachCopyImage(cx) },
						Tooltip:   a.tooltipFunc(func() string { return locales.AttachCopyImage(cx) }),
						OnPress:   func(core.PressEvent) { copyImage() },
						StyleFunc: func() core.Style {
							return core.Style{
								Width:          core.Pt(uiPt(32)),
								Height:         core.Pt(uiPt(32)),
								CornerRadius:   uiPt(7),
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Hover:          &core.Style{Background: a.palette(cx).SurfaceHover},
							}
						},
						Children: []core.Node{
							core.Show{
								When: copyingImage.Get,
								Then: func(cx *core.Scope) core.Node {
									return nsui.Spinner{
										Size:      uiPt(15),
										LineWidth: uiPt(2),
										Tint:      func() core.Color { return a.roles().Accent },
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return core.Icon{
										SVG: lucide.Copy(),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(16), Color: a.roles().TextSecondary}
										},
									}
								},
							},
						},
					}
				},
			},
			// Save / Show in folder button (hidden while editing or previewing a pending upload)
			core.Show{
				When: func() bool {
					t := a.lightbox.Get()
					return !editing.Get() && t != nil && (t.MXC != "" || ((t.LocalPath != "" || len(t.Data) > 0) && t.UploadID == 0))
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						LabelFunc: func() string {
							if dl, ok := dlState(); ok {
								if dl.Status == downloadDone && dl.Path != "" && !isMobilePlatform(cx) {
									return locales.DlShowInFolderLower(cx)
								}
								if dl.Status == downloadActive {
									if isVideo() {
										return locales.ModalSavingVideo(cx)
									}
									return locales.ModalSavingImage(cx)
								}
							}
							if isVideo() {
								return locales.ModalSaveVideo(cx)
							}
							return locales.ModalSaveImage(cx)
						},
						Tooltip: a.tooltipFunc(func() string {
							if dl, ok := dlState(); ok {
								if dl.Status == downloadDone && dl.Path != "" && !isMobilePlatform(cx) {
									return locales.DlShowInFolderLower(cx)
								}
								if dl.Status == downloadActive {
									return locales.AttachDownloading(cx)
								}
							}
							if isVideo() {
								return locales.ModalSaveVideo(cx)
							}
							return locales.ModalSaveImage(cx)
						}),
						OnPress: func(core.PressEvent) { saveOrReveal() },
						StyleFunc: func() core.Style {
							return core.Style{
								Width:          core.Pt(uiPt(32)),
								Height:         core.Pt(uiPt(32)),
								CornerRadius:   uiPt(7),
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Hover:          &core.Style{Background: a.palette(cx).SurfaceHover},
							}
						},
						Children: []core.Node{
							core.Show{
								When: func() bool {
									dl, ok := dlState()
									return ok && dl.Status == downloadActive
								},
								Then: func(cx *core.Scope) core.Node {
									return nsui.ProgressRing{
										Value: func() float32 {
											dl, _ := dlState()
											return dl.progressPct()
										},
										Indeterminate: func() bool {
											dl, _ := dlState()
											return dl.Total <= 0
										},
										Size:      uiPt(17),
										LineWidth: uiPt(2.2),
										Tint:      func() core.Color { return a.roles().Accent },
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return core.Icon{
										SVGFunc: func() *core.SVG {
											if dl, ok := dlState(); ok && dl.Status == downloadDone && dl.Path != "" && !isMobilePlatform(cx) {
												return lucide.Check()
											}
											return lucide.Download()
										},
										StyleFunc: func() core.Style {
											p := a.roles()
											c := p.TextSecondary
											if dl, ok := dlState(); ok && dl.Status == downloadDone && dl.Path != "" && !isMobilePlatform(cx) {
												c = p.Success
											}
											return core.Style{FontSize: uiPt(16), Color: c}
										},
									}
								},
							},
						},
					}
				},
			},
			// Send image to composer button (hidden while editing, for videos, pending uploads, or read-only rooms)
			core.Show{
				When: func() bool {
					t := a.lightbox.Get()
					if editing.Get() || isVideo() || t == nil || t.UploadID != 0 || t.ReadOnly {
						return false
					}
					rid := t.RoomID
					if rid == "" {
						rid = a.selectedRoom.Get()
					}
					if rid == "" || !a.canComposeIn(rid) {
						return false
					}
					return len(t.Data) > 0 || t.LocalPath != "" || t.MXC != ""
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID:    "lightbox-send-image",
						LabelFunc: func() string { return locales.ModalSendImage(cx) },
						Tooltip:   a.tooltipFunc(func() string { return locales.ModalSendImage(cx) }),
						OnPress:   func(core.PressEvent) { sendImageToComposer() },
						StyleFunc: func() core.Style {
							return core.Style{
								Width:          core.Pt(uiPt(32)),
								Height:         core.Pt(uiPt(32)),
								CornerRadius:   uiPt(7),
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Hover:          &core.Style{Background: a.palette(cx).SurfaceHover},
							}
						},
						Children: []core.Node{
							core.Show{
								When: sendingImage.Get,
								Then: func(cx *core.Scope) core.Node {
									return nsui.Spinner{
										Size:      uiPt(15),
										LineWidth: uiPt(2),
										Tint:      func() core.Color { return a.roles().Accent },
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return core.Icon{
										SVG: lucide.Send(),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(16), Color: a.roles().TextSecondary}
										},
									}
								},
							},
						},
					}
				},
			},
			// File details popover: name, size, resolution and format (hidden while editing)
			core.Show{
				When: func() bool {
					return !editing.Get() && !lightboxMediaDetails(a.lightbox.Get()).empty()
				},
				Then: func(cx *core.Scope) core.Node {
					return a.lightboxDetailsButton(cx, func() mediaDetails { return lightboxMediaDetails(a.lightbox.Get()) }, isVideo)
				},
			},
			// Fullscreen toggle button (hidden while editing)
			core.Show{
				When: func() bool {
					return !editing.Get() && a.lightbox.Get() != nil
				},
				Then: func(cx *core.Scope) core.Node {
					return a.adwIconButtonFunc(cx, lucide.Maximize2, func() string { return locales.ModalEnterFullscreen(cx) }, nil, enterFullscreen)
				},
			},
			// Cancel / Done actions in edit mode (sits in the title bar to the left of Close)
			core.Show{
				When: editing.Get,
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        uiPt(6),
							Margin:     core.Edges{Left: uiPt(6)},
						},
						Children: []core.Node{
							a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, resetEditor),
							a.adwCompactButton(cx, func() string { return locales.EditorDone(cx) }, adwButtonSuggested, saveEditedImage),
						},
					}
				},
			},
		},
		Body: []core.Node{
			core.Func(func(modalCx *core.Scope) core.Node {
				modalCx.OnKey("f", toggleFullscreen)
				modalCx.OnKeyWith("f11", core.KeyOptions{When: core.KeyAlways}, toggleFullscreen)
				return core.Show{
					When: fullscreen.Get,
					Then: func(fsCx *core.Scope) core.Node {
						fsCx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, exitFullscreen)
						return nil
					},
				}
			}),
			// Image Editor Toolbar (visible when editing: Draw, Crop, Rotate, Colors, Undo, Cancel, Done)
			core.Show{
				When: editing.Get,
				Then: func(cx *core.Scope) core.Node {
					toolBtn := func(icon func() *core.SVG, label func() string, active func() bool, onPress func()) core.Node {
						return core.View{
							LabelFunc: label,
							Tooltip:   a.tooltipFunc(label),
							OnPress:   func(core.PressEvent) { onPress() },
							StyleFunc: func() core.Style {
								p := a.palette(cx)
								bg := core.Transparent
								if active != nil && active() {
									bg = p.SurfacePressed
								}
								return core.Style{
									Height:       core.Pt(uiPt(30)),
									Padding:      edgesXY(uiPt(10), 0),
									CornerRadius: uiPt(7),
									Direction:    core.Row,
									AlignItems:   core.AlignCenter,
									Gap:          uiPt(6),
									Background:   bg,
									Cursor:       core.CursorPointer,
									Hover:        &core.Style{Background: p.SurfaceHover},
								}
							},
							Children: []core.Node{
								core.Icon{
									SVG: icon(),
									StyleFunc: func() core.Style {
										p := a.roles()
										c := p.TextSecondary
										if active != nil && active() {
											c = p.Text
										}
										return core.Style{FontSize: uiPt(14), Color: c}
									},
								},
								core.Text{
									ContentFunc: label,
									StyleFunc: func() core.Style {
										p := a.roles()
										c := p.TextSecondary
										if active != nil && active() {
											c = p.Text
										}
										return core.Style{FontSize: uiPt(12.5), FontWeight: core.FontWeightMedium, Color: c}
									},
								},
							},
						}
					}

					localizedColorName := func(raw string) string {
						switch raw {
						case "Red":
							return locales.EditorColorRed(cx)
						case "Yellow":
							return locales.EditorColorYellow(cx)
						case "Green":
							return locales.EditorColorGreen(cx)
						case "Blue":
							return locales.EditorColorBlue(cx)
						case "White":
							return locales.EditorColorWhite(cx)
						case "Black":
							return locales.EditorColorBlack(cx)
						default:
							return raw
						}
					}
					swatches := make([]core.Node, 0, len(editorColorSwatches))
					for i, sw := range editorColorSwatches {
						idx := i
						hex := sw.Hex
						name := sw.Name
						swatches = append(swatches, core.View{
							LabelFunc: func() string { return locales.ModalColorLabel(cx, localizedColorName(name)) },
							Tooltip:   a.tooltipFunc(func() string { return localizedColorName(name) }),
							OnPress: func(core.PressEvent) {
								activeTool.Set(editorToolDraw)
								colorIdx.Set(idx)
							},
							StyleFunc: func() core.Style {
								p := a.palette(cx)
								bw := core.Points(1)
								bc := p.Border
								if colorIdx.Get() == idx {
									bw = uiPt(2)
									bc = p.Text
								}
								return core.Style{
									Width:        core.Pt(uiPt(20)),
									Height:       core.Pt(uiPt(20)),
									CornerRadius: uiPt(999),
									Background:   core.RGB(hex),
									BorderWidth:  bw,
									BorderColor:  bc,
									Cursor:       core.CursorPointer,
								}
							},
						})
					}

					brushSizes := []struct {
						label func(*core.Scope) string
						dot   core.Points
					}{
						{locales.EditorBrushSmall, uiPt(5)},
						{locales.EditorBrushMedium, uiPt(8)},
						{locales.EditorBrushLarge, uiPt(12)},
					}
					brushBtns := make([]core.Node, 0, len(brushSizes))
					for i, bs := range brushSizes {
						idx := i
						dot := bs.dot
						lblFn := bs.label
						brushBtns = append(brushBtns, core.View{
							LabelFunc: func() string { return lblFn(cx) },
							Tooltip:   a.tooltipFunc(func() string { return lblFn(cx) }),
							OnPress: func(core.PressEvent) {
								if t := activeTool.Get(); t != editorToolDraw && t != editorToolBlur && t != editorToolMosaic {
									activeTool.Set(editorToolDraw)
								}
								brushIdx.Set(idx)
							},
							StyleFunc: func() core.Style {
								p := a.palette(cx)
								bg := core.Transparent
								if brushIdx.Get() == idx {
									bg = p.SurfacePressed
								}
								return core.Style{
									Width:          core.Pt(uiPt(24)),
									Height:         core.Pt(uiPt(24)),
									CornerRadius:   uiPt(999),
									Background:     bg,
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
									Cursor:         core.CursorPointer,
									Hover:          &core.Style{Background: p.SurfaceHover},
								}
							},
							Children: []core.Node{
								core.View{
									StyleFunc: func() core.Style {
										return core.Style{
											Width:        core.Pt(dot),
											Height:       core.Pt(dot),
											CornerRadius: uiPt(999),
											Background:   a.palette(cx).Text,
										}
									},
								},
							},
						})
					}

					return core.View{
						TestID: "image-editor-toolbar",
						StyleFunc: func() core.Style {
							p := a.roles()
							return core.Style{
								Direction:   core.Row,
								Wrap:        core.Wrap,
								AlignItems:  core.AlignCenter,
								Padding:     edgesXY(uiPt(12), uiPt(8)),
								Gap:         uiPt(6),
								Background:  p.Sidebar,
								Borders:     core.Edges{Bottom: 1},
								BorderColor: p.Hairline,
							}
						},
						Children: []core.Node{
							toolBtn(lucide.Pencil, func() string { return locales.EditorToolDraw(cx) }, func() bool { return activeTool.Get() == editorToolDraw }, func() {
								activeTool.Set(editorToolDraw)
								cropActive.Set(false)
								cropRectStage.Set(core.Bounds{})
							}),
							toolBtn(lucide.Droplet, func() string { return locales.EditorToolBlur(cx) }, func() bool { return activeTool.Get() == editorToolBlur }, func() {
								activeTool.Set(editorToolBlur)
								cropActive.Set(false)
								cropRectStage.Set(core.Bounds{})
							}),
							toolBtn(lucide.Grid3x3, func() string { return locales.EditorToolMosaic(cx) }, func() bool { return activeTool.Get() == editorToolMosaic }, func() {
								activeTool.Set(editorToolMosaic)
								cropActive.Set(false)
								cropRectStage.Set(core.Bounds{})
							}),
							toolBtn(lucide.Crop, func() string { return locales.EditorToolCrop(cx) }, func() bool { return activeTool.Get() == editorToolCrop }, func() {
								activeTool.Set(editorToolCrop)
							}),
							a.adwIconButtonFunc(cx, lucide.RotateCcw, func() string { return locales.EditorRotateLeft(cx) }, nil, func() { doRotate(false) }),
							a.adwIconButtonFunc(cx, lucide.RotateCw, func() string { return locales.EditorRotateRight(cx) }, nil, func() { doRotate(true) }),
							core.Show{
								When: func() bool { return undoCount.Get() > 0 },
								Then: func(cx *core.Scope) core.Node {
									return a.adwIconButtonFunc(cx, lucide.Undo2, func() string { return locales.EditorUndo(cx) }, nil, doUndo)
								},
							},
							core.Show{
								When: func() bool { return activeTool.Get() == editorToolDraw },
								Then: func(*core.Scope) core.Node {
									return core.View{
										Style: core.Style{
											Direction:  core.Row,
											AlignItems: core.AlignCenter,
											Gap:        uiPt(6),
											Margin:     core.Edges{Left: uiPt(6)},
										},
										Children: swatches,
									}
								},
							},
							core.Show{
								When: func() bool {
									t := activeTool.Get()
									return t == editorToolDraw || t == editorToolBlur || t == editorToolMosaic
								},
								Then: func(*core.Scope) core.Node {
									return core.View{
										Style: core.Style{
											Direction:  core.Row,
											AlignItems: core.AlignCenter,
											Gap:        uiPt(6),
											Margin:     core.Edges{Left: uiPt(6)},
										},
										Children: brushBtns,
									}
								},
							},
							core.Show{
								When: func() bool { return activeTool.Get() == editorToolCrop && cropActive.Get() },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(6), Margin: core.Edges{Left: uiPt(6)}},
										Children: []core.Node{
											a.adwCompactButton(cx, func() string { return locales.EditorApplyCrop(cx) }, adwButtonSuggested, doApplyCrop),
											a.adwCompactButton(cx, func() string { return locales.CommonClear(cx) }, adwButtonRegular, func() {
												cropActive.Set(false)
												cropRectStage.Set(core.Bounds{})
											}),
										},
									}
								},
							},
						},
					}
				},
			},
			// Interactive GPU-transformed image stage with Left/Right edge navigation:
			// - Two-finger touchpad & touchscreen pinch zoom (OnPinch)
			// - Mouse drag & touch drag panning when zoomed (OnPan)
			// - Mouse wheel / Ctrl+wheel zoom & two-finger touchpad pan (OnWheel)
			// - Animated double-click to zoom in (2.5x at pointer) / zoom out (1x fit)
			a.adwContextMenu(
				core.Style{
					FlexGrow:  1,
					MinHeight: core.Pt(0),
				},
				nil,
				core.LayoutBuilder{
					Style: core.Style{
						FlexGrow:  1,
						MinHeight: core.Pt(0),
						Position:  core.Relative,
					},
					Build: func(cx *core.Scope, box core.LayoutBox) core.Node {
						stageBox := func() core.Size {
							return core.Size{Width: box.Width(), Height: box.Height()}
						}
						// Keep zoomed pan offsets within bounds when the stage resizes (e.g. toggling fullscreen).
						cx.Effect(func() {
							sz := stageBox()
							if sz.Width <= 0 || sz.Height <= 0 {
								return
							}
							stageSize = sz
							if s := zoomScale.GetUntracked(); s > 1.0 {
								nx, ny := clampPan(s, panX.GetUntracked(), panY.GetUntracked())
								if nx != panX.GetUntracked() || ny != panY.GetUntracked() {
									applyTransform(s, nx, ny, false)
								}
							}
						})

						return core.Group{
							core.Show{
								When: isVideo,
								Then: func(cx *core.Scope) core.Node {
									return a.videoStage(cx, stageBox, openExternally, videoCtrl)
								},
								Else: func(cx *core.Scope) core.Node {
									return core.View{
										Ref: stageRef,
										OnPress: func(ev core.PressEvent) {
											if editing.Get() {
												return
											}
											if ev.Clicks == 2 {
												if zoomScale.Get() > 1.05 {
													setZoom(1.0, nil, true)
												} else {
													pos := ev.Position
													setZoom(2.5, &pos, true)
												}
											}
										},
										OnPan: func(ev core.PanEvent) {
											if editing.Get() && editImg != nil {
												sz := stageSize
												sx, sy := float32(ev.Position.X), float32(ev.Position.Y)
												if sb, ok := stageRef.Bounds(); ok && sb.Size.Width > 0 && sb.Size.Height > 0 {
													sz = sb.Size
													sx = float32(ev.PagePosition.X - sb.Origin.X)
													sy = float32(ev.PagePosition.Y - sb.Origin.Y)
												}
												// Invert current zoom/pan transform so drawing and cropping
												// follow the cursor accurately at any zoom level.
												ux, uy := unzoomStagePoint(
													sx, sy,
													float32(sz.Width), float32(sz.Height),
													zoomScale.Get(), float32(panX.Get()), float32(panY.Get()),
												)
												b := editImg.Bounds()
												rx, ry, rw, rh := fitImageRect(float32(sz.Width), float32(sz.Height), b.Dx(), b.Dy(), 12)
												if rw <= 0 || rh <= 0 {
													return
												}
												switch activeTool.Get() {
												case editorToolDraw, editorToolBlur, editorToolMosaic:
													tool := activeTool.Get()
													px, py := stagePointToImagePixel(ux, uy, rx, ry, rw, rh, b.Dx(), b.Dy())
													col := editorColorSwatches[colorIdx.Get()].RGBA
													rad := brushRadiusForImage(editImg)
													applyStroke := func(x0, y0, x1, y1 int) {
														switch tool {
														case editorToolDraw:
															drawBrushSegment(editImg, x0, y0, x1, y1, col, rad)
														case editorToolBlur:
															effRad := max(6, rad*3)
															blurK := min(28, max(3, effRad/2))
															drawBlurSegment(editImg, strokeSrc, x0, y0, x1, y1, effRad, blurK)
														case editorToolMosaic:
															effRad := max(6, rad*3)
															blockSize := max(4, effRad/2)
															drawMosaicSegment(editImg, strokeSrc, x0, y0, x1, y1, effRad, blockSize, mosaicCache)
														}
													}
													switch ev.Phase {
													case core.GestureBegan:
														pushUndo()
														if len(undoStack) > 0 {
															strokeSrc = undoStack[len(undoStack)-1]
														}
														if tool == editorToolMosaic {
															mosaicCache = make(map[image.Point]color.RGBA)
														} else {
															mosaicCache = nil
														}
														applyStroke(px, py, px, py)
														drawPrevX, drawPrevY, drawHasPrev = px, py, true
														editVer.Update(func(v uint64) uint64 { return v + 1 })
													case core.GestureChanged:
														if !drawHasPrev {
															drawPrevX, drawPrevY, drawHasPrev = px, py, true
														}
														applyStroke(drawPrevX, drawPrevY, px, py)
														drawPrevX, drawPrevY = px, py
														editVer.Update(func(v uint64) uint64 { return v + 1 })
													case core.GestureEnded:
														if drawHasPrev {
															applyStroke(drawPrevX, drawPrevY, px, py)
															editVer.Update(func(v uint64) uint64 { return v + 1 })
														}
														drawHasPrev = false
														strokeSrc = nil
														mosaicCache = nil
													}
												case editorToolCrop:
													clampPt := func(x, y float32) core.Point {
														if x < rx {
															x = rx
														} else if x > rx+rw {
															x = rx + rw
														}
														if y < ry {
															y = ry
														} else if y > ry+rh {
															y = ry + rh
														}
														return core.Point{X: core.Points(x), Y: core.Points(y)}
													}
													p := clampPt(ux, uy)
													switch ev.Phase {
													case core.GestureBegan:
														cropAnchor = p
														cropActive.Set(true)
														cropRectStage.Set(core.Bounds{Origin: p})
													case core.GestureChanged, core.GestureEnded:
														x0, y0 := cropAnchor.X, cropAnchor.Y
														x1, y1 := p.X, p.Y
														if x1 < x0 {
															x0, x1 = x1, x0
														}
														if y1 < y0 {
															y0, y1 = y1, y0
														}
														cropRectStage.Set(core.Bounds{
															Origin: core.Point{X: x0, Y: y0},
															Size:   core.Size{Width: x1 - x0, Height: y1 - y0},
														})
													}
												}
												return
											}
											switch ev.Phase {
											case core.GestureBegan:
												panStartX = panX.Get()
												panStartY = panY.Get()
												panning.Set(zoomScale.Get() > 1.0)
											case core.GestureChanged, core.GestureEnded:
												s := zoomScale.Get()
												if s > 1.0 {
													nx, ny := clampPan(s, panStartX+ev.Translation.X, panStartY+ev.Translation.Y)
													applyTransform(s, nx, ny, false)
												}
												if ev.Phase == core.GestureEnded {
													panning.Set(false)
												}
											case core.GestureCancelled:
												panning.Set(false)
											}
										},
										OnPinch: func(ev core.GestureEvent) {
											switch ev.Phase {
											case core.GestureBegan:
												pinchStartScale = zoomScale.Get()
												pinchStartX = panX.Get()
												pinchStartY = panY.Get()
											case core.GestureChanged, core.GestureEnded:
												if ev.Value > 0 {
													zoomAround(pinchStartScale, pinchStartX, pinchStartY, pinchStartScale*ev.Value, ev.Position, false)
												}
											}
										},
										OnWheel: func(ev core.WheelEvent) bool {
											if ev.Modifiers.Control || !ev.Touchpad {
												factor := float32(math.Exp(float64(ev.Delta.Y) * 0.004))
												zoomAround(zoomScale.Get(), panX.Get(), panY.Get(), zoomScale.Get()*factor, ev.Position, false)
												return true
											}
											if s := zoomScale.Get(); s > 1.0 {
												nx, ny := clampPan(s, panX.Get()+ev.Delta.X, panY.Get()+ev.Delta.Y)
												applyTransform(s, nx, ny, false)
											}
											return true
										},
										StyleFunc: func() core.Style {
											return core.Style{
												Width:          core.Pct(100),
												Height:         core.Pct(100),
												Position:       core.Relative,
												Overflow:       core.Hidden,
												Background:     a.roles().Rail,
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
												Cursor:         stageCursor.Get(),
											}
										},
										Children: []core.Node{
											core.View{
												StyleFunc: func() core.Style {
													pad := core.All(uiPt(lightboxStagePad))
													if fullscreen.Get() {
														pad = core.All(0)
													}
													opacity := core.Alpha(1)
													if zoom.hidden.Get() {
														opacity = core.Alpha(0)
													}
													return core.Style{
														Opacity:        opacity,
														Width:          core.Pct(100),
														Height:         core.Pct(100),
														Position:       core.Relative,
														Padding:        pad,
														AlignItems:     core.AlignCenter,
														JustifyContent: core.JustifyCenter,
														Animated: &core.AnimatedStyle{
															TranslateX: animPanX,
															TranslateY: animPanY,
															Scale:      animScale,
														},
													}
												},
												Children: []core.Node{
													core.Show{
														When: func() bool { return currentVector() != nil },
														Then: func(cx *core.Scope) core.Node {
															return a.vectorView(currentVector, mediaViewSpec{
																Fit:   core.Contain,
																Style: fillBox,
																Backdrop: func() bool {
																	t := a.lightbox.Get()
																	return t != nil && !t.IsSticker
																},
															})
														},
														Else: func(cx *core.Scope) core.Node {
															return core.Show{
																When: func() bool { return !stageSource().Empty() },
																Then: func(cx *core.Scope) core.Node {
																	return core.Image{
																		TestID:     "lightbox-picture",
																		SourceFunc: stageSource,
																		ResizeMode: core.Contain,
																		Style: core.Style{
																			Width:  core.Pct(100),
																			Height: core.Pct(100),
																		},
																	}
																},
																Else: func(cx *core.Scope) core.Node {
																	return core.Show{
																		When: func() bool { return pictureErr() != nil },
																		Then: func(cx *core.Scope) core.Node {
																			return core.View{
																				Style: core.Style{AlignItems: core.AlignCenter, Gap: uiPt(12), Padding: core.All(uiPt(24))},
																				Children: []core.Node{
																					a.adwStatusPageFunc(cx, lucide.ImageOff, func() string { return locales.ModalImageFailed(cx) }, func() string {
																						return formatMatrixError(locales.For(cx), pictureErr())
																					}),
																					a.adwCompactButton(cx, func() string { return locales.CommonRetry(cx) }, adwButtonRegular, refreshMedia),
																				},
																			}
																		},
																		Else: func(*core.Scope) core.Node {
																			return a.mediaProgressRing(origProgress.Get, uiPt(28), uiPt(2.5), func() core.Color { return a.roles().Accent })
																		},
																	}
																},
															}
														},
													},
													// Determinate progress ring overlay while the original image downloads over a cached thumbnail.
													// An animation already playing is the whole upload, so it shows no ring.
													core.Show{
														When: func() bool {
															if !origRes.Loading() || len(currentAnimation()) > 0 {
																return false
															}
															return !stageSource().Empty() || currentVector() != nil
														},
														Then: func(*core.Scope) core.Node {
															return core.View{
																TestID: "lightbox-original-progress",
																StyleFunc: func() core.Style {
																	p := a.roles()
																	return core.Style{
																		Position:       core.Absolute,
																		Width:          core.Pt(uiPt(44)),
																		Height:         core.Pt(uiPt(44)),
																		CornerRadius:   uiPt(999),
																		Background:     p.Popover,
																		BorderWidth:    1,
																		BorderColor:    p.Border,
																		AlignItems:     core.AlignCenter,
																		JustifyContent: core.JustifyCenter,
																		PointerEvents:  core.PointerEventsNone,
																	}
																},
																Children: []core.Node{
																	a.mediaProgressRing(origProgress.Get, uiPt(24), uiPt(2.5), func() core.Color { return a.roles().Accent }),
																},
															}
														},
													},
													// Crop selection frame overlay (inside transformed container so it zooms/pans with the image)
													core.Show{
														When: func() bool { return editing.Get() && activeTool.Get() == editorToolCrop && cropActive.Get() },
														Then: func(cx *core.Scope) core.Node {
															return core.View{
																PointerEvents: core.PointerEventsNone,
																StyleFunc: func() core.Style {
																	cr := cropRectStage.Get()
																	accent := a.palette(cx).Accent
																	return core.Style{
																		Position:    core.Absolute,
																		Left:        core.Pt(cr.Origin.X),
																		Top:         core.Pt(cr.Origin.Y),
																		Width:       core.Pt(cr.Size.Width),
																		Height:      core.Pt(cr.Size.Height),
																		BorderWidth: uiPt(2),
																		BorderColor: accent,
																		Background:  accent.Faded(0.14),
																	}
																},
															}
														},
													},
												},
											},
										},
									}
								},
							},
							// Left middle edge navigation button (Previous item)
							core.Show{
								When: func() bool {
									prev, _ := lightboxNav()
									return prev != nil
								},
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										LabelFunc:    func() string { return locales.ModalPrevMedia(cx) },
										Tooltip:      a.tooltipFunc(func() string { return locales.ModalPrevMedia(cx) }),
										OnMouseEnter: func(core.MouseEvent) { videoCtrl.chromeHovered.Set(true) },
										OnMouseLeave: func(core.MouseEvent) { videoCtrl.chromeHovered.Set(false) },
										OnPress: func(core.PressEvent) {
											if prev, _ := lightboxNav(); prev != nil {
												jumpToTarget(prev)
											}
										},
										StyleFunc: func() core.Style {
											p := a.roles()
											op := core.Alpha(1)
											pe := core.PointerEventsAuto
											if !floatingChromeVisible() {
												op = core.Alpha(0)
												pe = core.PointerEventsNone
											}
											return core.Style{
												Position:       core.Absolute,
												Left:           core.Pt(uiPt(12)),
												Top:            core.Pct(50),
												Transform:      core.Transform{TranslateY: uiPt(-18)},
												ZIndex:         10,
												Width:          core.Pt(uiPt(36)),
												Height:         core.Pt(uiPt(36)),
												CornerRadius:   uiPt(999),
												Background:     p.Popover,
												BorderWidth:    1,
												BorderColor:    p.Border,
												Shadows:        []core.BoxShadow{{Offset: core.Point{Y: uiPt(2)}, Blur: uiPt(8), Color: p.Shadow}},
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
												Opacity:        op,
												PointerEvents:  pe,
												Hover:          &core.Style{Background: p.Fill},
												Transition: core.Transition{
													Duration:   180 * time.Millisecond,
													Easing:     snappyCurve,
													Properties: core.TransitionOpacity | core.TransitionBackground,
												},
											}
										},
										Children: []core.Node{
											core.Icon{
												SVG: lucide.ChevronLeft(),
												StyleFunc: func() core.Style {
													return core.Style{FontSize: uiPt(18), Color: a.palette(cx).Text}
												},
											},
										},
									}
								},
							},
							// Right middle edge navigation button (Next item)
							core.Show{
								When: func() bool {
									_, next := lightboxNav()
									return next != nil
								},
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										LabelFunc:    func() string { return locales.ModalNextMedia(cx) },
										Tooltip:      a.tooltipFunc(func() string { return locales.ModalNextMedia(cx) }),
										OnMouseEnter: func(core.MouseEvent) { videoCtrl.chromeHovered.Set(true) },
										OnMouseLeave: func(core.MouseEvent) { videoCtrl.chromeHovered.Set(false) },
										OnPress: func(core.PressEvent) {
											if _, next := lightboxNav(); next != nil {
												jumpToTarget(next)
											}
										},
										StyleFunc: func() core.Style {
											p := a.roles()
											op := core.Alpha(1)
											pe := core.PointerEventsAuto
											if !floatingChromeVisible() {
												op = core.Alpha(0)
												pe = core.PointerEventsNone
											}
											return core.Style{
												Position:       core.Absolute,
												Right:          core.Pt(uiPt(12)),
												Top:            core.Pct(50),
												Transform:      core.Transform{TranslateY: uiPt(-18)},
												ZIndex:         10,
												Width:          core.Pt(uiPt(36)),
												Height:         core.Pt(uiPt(36)),
												CornerRadius:   uiPt(999),
												Background:     p.Popover,
												BorderWidth:    1,
												BorderColor:    p.Border,
												Shadows:        []core.BoxShadow{{Offset: core.Point{Y: uiPt(2)}, Blur: uiPt(8), Color: p.Shadow}},
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
												Opacity:        op,
												PointerEvents:  pe,
												Hover:          &core.Style{Background: p.Fill},
												Transition: core.Transition{
													Duration:   180 * time.Millisecond,
													Easing:     snappyCurve,
													Properties: core.TransitionOpacity | core.TransitionBackground,
												},
											}
										},
										Children: []core.Node{
											core.Icon{
												SVG: lucide.ChevronRight(),
												StyleFunc: func() core.Style {
													return core.Style{FontSize: uiPt(18), Color: a.palette(cx).Text}
												},
											},
										},
									}
								},
							},
							// Top-right floating controls in fullscreen mode
							core.Show{
								When: fullscreen.Get,
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										TestID:       "lightbox-fullscreen-controls",
										OnMouseEnter: func(core.MouseEvent) { videoCtrl.chromeHovered.Set(true) },
										OnMouseLeave: func(core.MouseEvent) { videoCtrl.chromeHovered.Set(false) },
										StyleFunc: func() core.Style {
											op := core.Alpha(1)
											ty := core.Points(0)
											pe := core.PointerEventsAuto
											if !floatingChromeVisible() {
												op = core.Alpha(0)
												ty = uiPt(-6)
												pe = core.PointerEventsNone
											}
											st := core.Style{
												Position:      core.Absolute,
												Top:           core.Pt(uiPt(12)),
												Right:         core.Pt(uiPt(12)),
												ZIndex:        20,
												Direction:     core.Row,
												AlignItems:    core.AlignCenter,
												Gap:           uiPt(8),
												Opacity:       op,
												Transform:     core.Transform{TranslateY: ty},
												PointerEvents: pe,
												Transition: core.Transition{
													Duration:   180 * time.Millisecond,
													Easing:     snappyCurve,
													Properties: core.TransitionOpacity | core.TransitionTransform,
												},
											}
											// A phone page is clear of the vertical bar already.
											if a.verticalBar.taken() > 0 && !a.isMobileLayout() {
												st.MarginEnv.Right = core.EnvSafeArea
											}
											return st
										},
										Children: []core.Node{
											core.View{
												TestID:    "lightbox-exit-fullscreen",
												HitSlop:   rowTouchHitSlop(cx, 32, 8),
												Role:      core.RoleButton,
												LabelFunc: func() string { return locales.ModalExitFullscreen(cx) },
												Tooltip:   a.tooltipFunc(func() string { return locales.ModalExitFullscreen(cx) }),
												OnPress:   func(core.PressEvent) { exitFullscreen() },
												StyleFunc: func() core.Style {
													p := a.roles()
													st := a.mediaOverlaySurfaceStyle(uiPt(8))
													st.Width = core.Pt(uiPt(32))
													st.Height = core.Pt(uiPt(32))
													st.FlexShrink = core.NoShrink
													st.AlignItems = core.AlignCenter
													st.JustifyContent = core.JustifyCenter
													st.Hover = &core.Style{Background: p.Fill}
													st.Active = &core.Style{Background: p.Active}
													return st
												},
												Children: []core.Node{
													core.Icon{
														SVG: lucide.Minimize2(),
														StyleFunc: func() core.Style {
															return core.Style{FontSize: uiPt(15), Color: a.palette(cx).Text}
														},
													},
												},
											},
											a.adwCloseButton(cx, closeLightbox),
										},
									}
								},
							},
						}
					},
				},
				core.Show{
					When: func() bool { return !editing.Get() },
					Then: func(cx *core.Scope) core.Node {
						return core.Show{
							When: fullscreen.Get,
							Then: func(cx *core.Scope) core.Node {
								return a.adwContextMenuItemFunc(lucide.Minimize2, func() string { return locales.ModalExitFullscreen(cx) }, exitFullscreen)
							},
							Else: func(cx *core.Scope) core.Node {
								return a.adwContextMenuItemFunc(lucide.Maximize2, func() string { return locales.ModalEnterFullscreen(cx) }, enterFullscreen)
							},
						}
					},
				},
				a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.AttachCopyImage(cx) }, copyImage),
				a.attachmentMenuItems(cx, lightboxMsg),
				core.Show{
					When: func() bool { return zoomScale.Get() > 1.05 },
					Then: func(cx *core.Scope) core.Node {
						return a.adwContextMenuItemFunc(lucide.RotateCcw, func() string { return locales.ModalResetZoomTitle(cx) }, func() {
							setZoom(1.0, nil, true)
						})
					},
				},
				core.Show{
					When: func() bool { return lightboxCopyName(a.lightbox.Get()) != "" },
					Then: func(cx *core.Scope) core.Node {
						return a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.AttachCopyFileName(cx) }, func() {
							if name := lightboxCopyName(a.lightbox.Get()); name != "" {
								cx.SetClipboard(name)
								a.showToast(locales.AttachCopiedFileName(cx))
							}
						})
					},
				},
			),
			// Original message bar (without the image) at the bottom of the popup
			core.Show{
				When: func() bool {
					t := a.lightbox.Get()
					return !fullscreen.Get() && t != nil && !t.ReadOnly && t.LocalPath == "" && len(t.Data) == 0 && (t.SenderName != "" || strings.TrimSpace(t.Caption) != "" || strings.TrimSpace(t.FormattedCaption) != "")
				},
				Then: func(cx *core.Scope) core.Node {
					hoveredLink := core.NewSignal(cx, "")
					openSenderDetails := func() {
						if t := a.lightbox.Get(); t != nil && t.Sender != "" {
							a.openUserDetails(cx, t.Sender, t.RoomID)
						}
					}
					jumpToOriginal := func() {
						t := a.lightbox.Get()
						if t == nil || t.EventID == "" {
							return
						}
						rid, eid := t.RoomID, t.EventID
						closeLightbox()
						a.jumpToMessage(rid, eid)
					}
					captionMsg := func() *state.Message {
						t := a.lightbox.Get()
						if t == nil {
							return nil
						}
						return &state.Message{
							EventID:       t.EventID,
							RoomID:        t.RoomID,
							Sender:        t.Sender,
							SenderName:    t.SenderName,
							Body:          strings.TrimSpace(t.Caption),
							FormattedBody: t.FormattedCaption,
						}
					}
					hasCaption := func() bool {
						t := a.lightbox.Get()
						if t == nil {
							return false
						}
						if strings.TrimSpace(t.FormattedCaption) != "" {
							return true
						}
						body := strings.TrimSpace(t.Caption)
						filename := strings.TrimSpace(t.Filename)
						return body != "" && filename != "" && body != filename
					}
					return core.View{
						StyleFunc: func() core.Style {
							p := a.roles()
							align := core.AlignCenter
							if hasCaption() {
								align = core.AlignStart
							}
							return core.Style{
								FlexShrink:  core.NoShrink,
								Direction:   core.Row,
								AlignItems:  align,
								Gap:         uiPt(12),
								Padding:     edgesXY(uiPt(16), uiPt(10)),
								Background:  p.Sidebar,
								Borders:     core.Edges{Top: 1},
								BorderColor: p.Hairline,
							}
						},
						Children: []core.Node{
							core.View{
								OnPress: func(core.PressEvent) { openSenderDetails() },
								Style: core.Style{
									CornerRadius: uiPt(999),
									Cursor:       core.CursorPointer,
									FlexShrink:   core.NoShrink,
									Hover:        &core.Style{Opacity: core.Alpha(0.88)},
								},
								Children: []core.Node{
									a.adwAvatar(
										cx,
										func() id.ContentURIString {
											if t := a.lightbox.Get(); t != nil {
												return t.SenderAvatarMXC
											}
											return ""
										},
										func() string {
											if t := a.lightbox.Get(); t != nil && t.SenderAbbr != "" {
												return t.SenderAbbr
											}
											return "?"
										},
										func() int {
											if t := a.lightbox.Get(); t != nil {
												return t.SenderColorIdx
											}
											return 0
										},
										uiPt(36), uiPt(999), uiPt(14),
									),
								},
							},
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: uiPt(2)},
								Children: []core.Node{
									core.View{
										Style: core.Style{
											Direction:  core.Row,
											AlignItems: core.AlignCenter,
											Gap:        uiPt(8),
											MinWidth:   core.Pt(0),
										},
										Children: []core.Node{
											core.View{
												TestID: "lightbox-sender-pill",
												Role:   core.RoleButton,
												LabelFunc: func() string {
													if t := a.lightbox.Get(); t != nil {
														return t.SenderName
													}
													return ""
												},
												OnPress: func(core.PressEvent) { openSenderDetails() },
												StyleFunc: func() core.Style {
													return core.Style{
														FlexShrink:   core.Shrink(1),
														MinWidth:     core.Pt(0),
														CornerRadius: uiPt(4),
														Cursor:       core.CursorPointer,
														Hover:        &core.Style{Opacity: core.Alpha(0.82)},
													}
												},
												Children: []core.Node{
													core.Text{
														ContentFunc: func() string {
															if t := a.lightbox.Get(); t != nil {
																return t.SenderName
															}
															return ""
														},
														MaxLines:      1,
														EllipsizeMode: core.EllipsizeTail,
														StyleFunc: func() core.Style {
															idx := 0
															if t := a.lightbox.Get(); t != nil {
																idx = t.SenderColorIdx
															}
															return core.Style{
																FontSize:   a.chatTextPt(uiPt(14)),
																FontWeight: core.FontWeightBold,
																Color:      a.roles().IdentityColor(idx),
															}
														},
													},
												},
											},
											core.Text{
												ContentFunc: func() string {
													if t := a.lightbox.Get(); t != nil && !t.Timestamp.IsZero() {
														return locales.DateMonthDayTime(cx, t.Timestamp.Local())
													}
													return ""
												},
												MaxLines: 1,
												StyleFunc: func() core.Style {
													return core.Style{
														FontSize:   a.chatTextPt(uiPt(11.5)),
														Color:      a.palette(cx).Scrollbar,
														AutoMargin: core.SideLeft,
														FlexShrink: core.NoShrink,
													}
												},
											},
										},
									},
									core.Show{
										When: hasCaption,
										Then: func(capCx *core.Scope) core.Node {
											return core.Scroll{
												Style: core.Style{MaxHeight: core.Pt(uiPt(88))},
												Children: []core.Node{
													a.richTextView(capCx, richTextViewOptions{
														TestID: "lightbox-caption",
														DocumentFunc: func() textview.Document {
															t := a.lightbox.Get()
															if t == nil {
																return textview.Document{}
															}
															formatted := strings.TrimSpace(t.FormattedCaption) != ""
															src := strings.TrimSpace(t.Caption)
															if formatted {
																src = t.FormattedCaption
															}
															p := a.roles()
															spacing := a.autoSpacing.Get()
															if captionCachedReady && captionCachedSpacing == spacing && captionCachedFormatted == formatted && captionCachedSrc == src && captionCachedBG == p.Sidebar && captionCachedText == p.Text {
																return captionCachedDoc
															}
															captionCachedDoc = messageBodyDocument(src, formatted, spacing, p.Sidebar, p.Text)
															captionCachedReady, captionCachedFormatted, captionCachedSrc = true, formatted, src
															captionCachedSpacing = spacing
															captionCachedBG, captionCachedText = p.Sidebar, p.Text
															return captionCachedDoc
														},
														MsgAt:             captionMsg,
														HoveredLink:       hoveredLink,
														Highlighter:       captionHighlighter,
														CodeBlockMaxLines: 4,
														TextScale:         a.chatTextScaleFactor,
													}),
												},
											}
										},
									},
								},
							},
							core.Show{
								When: func() bool {
									t := a.lightbox.Get()
									return t != nil && t.EventID != ""
								},
								Then: func(btnCx *core.Scope) core.Node {
									return a.adwIconButtonFunc(
										btnCx,
										lucide.ArrowUpRight,
										func() string { return locales.ChatJumpToMessage(btnCx) },
										nil,
										jumpToOriginal,
									)
								},
							},
						},
					}
				},
			},
		},
	})
}

// lightboxSize computes a responsive lightbox size that stays comfortably
// bounded on compact/half-screen windows while scaling up on large desktops.
func lightboxSize(win core.Size) (core.Points, core.Points) {
	maxW := max(uiPt(core.Points(240)), win.Width-uiPt(48))
	maxH := max(uiPt(core.Points(200)), win.Height-uiPt(48))
	w := min(uiPt(core.Points(1200)), min(maxW, max(uiPt(core.Points(760)), win.Width*0.72)))
	h := min(uiPt(core.Points(900)), min(maxH, max(uiPt(core.Points(560)), win.Height*0.80)))
	return w, h
}

// lightboxCopyName is what Copy File Name copies for t: its file name, or
// the body that stands for one when the sender gave none, as in the message
// menu. A sticker's body describes the sticker rather than naming a file, so
// a sticker has nothing to copy and the item stays hidden, as it does there.
func lightboxCopyName(t *lightboxTarget) string {
	if t == nil || t.IsSticker {
		return ""
	}
	return cmp.Or(t.Filename, t.Caption)
}

// lightboxMessage is the attachment t shows, saved under name.
func lightboxMessage(t *lightboxTarget, name string) *state.Message {
	return &state.Message{
		RoomID:        t.RoomID,
		MediaMXC:      t.MXC,
		MediaFile:     t.EncFile,
		MediaFilename: name,
		Body:          name,
		MediaMime:     t.MIME,
		MediaSize:     t.Size,
	}
}

// lightboxStageCursor is the pointer over the image stage: an open hand while
// a zoomed image can be dragged, a closed hand while it is being dragged.
func lightboxStageCursor(editing bool, scale float32, panning bool) core.Cursor {
	switch {
	case editing:
		return core.CursorAuto
	case panning:
		return core.CursorGrabbing
	case scale > 1.0:
		return core.CursorGrab
	default:
		return core.CursorAuto
	}
}
