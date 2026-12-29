// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"context"
	"fmt"
	"image"
	"math"
	"os"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/base/textview/highlight"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix/media"
	"crychic/internal/state"
	"crychic/internal/theme"
)

type lightboxSource uint8

const (
	lightboxEmpty lightboxSource = iota
	lightboxFile
	lightboxData
	lightboxMXC
)

// Only a decoded original can start an edit. A preview may stand in for
// display and zoom, even if fetching the original fails.
type lightboxMedia struct {
	target   *lightboxTarget
	source   lightboxSource
	original *image.RGBA
	preview  *image.RGBA
	vector   *core.SVG
	animated []byte
	loading  bool
	err      error
}

func resolveLightboxMedia(t *lightboxTarget) lightboxMedia {
	m := lightboxMedia{target: t}
	switch {
	case t == nil:
	case t.LocalPath != "":
		m.source = lightboxFile
	case len(t.Data) > 0:
		m.source = lightboxData
	case t.MXC != "":
		m.source = lightboxMXC
	}
	return m
}

func (m lightboxMedia) pixels() (*image.RGBA, uint64) {
	if m.original != nil {
		return m.original, 2
	}
	if m.preview != nil {
		return m.preview, 1
	}
	return nil, 0
}

func (m lightboxMedia) editable() bool {
	return m.source != lightboxEmpty && !m.target.IsVideo && !m.target.ReadOnly && !m.loading && m.err == nil &&
		m.original != nil && !m.original.Bounds().Empty()
}

func (a *App) lightboxPicture(cx *core.Scope, progress *core.Signal[mediaProgress]) *core.Resource[lightboxMedia] {
	return core.NewResource(cx, func() (lightboxMedia, bool) {
		m := resolveLightboxMedia(a.lightbox.Get())
		return m, m.source != lightboxEmpty && !m.target.IsVideo && (m.source != lightboxMXC || a.matrix != nil)
	}, func(ctx context.Context, m lightboxMedia, info core.ResourceInfo) (lightboxMedia, error) {
		t := m.target
		var picture *media.Image
		var err error
		switch m.source {
		case lightboxFile:
			picture, err = media.DecodeLocalViewer(t.LocalPath)
		case lightboxData:
			picture, err = media.DecodeViewerBytes(t.Data)
		case lightboxMXC:
			ref := media.Ref{MXC: t.MXC, File: t.EncFile, MIME: t.MIME, Use: media.Original}
			if info.Refetching {
				a.matrix.Media().InvalidateOriginal(ctx, ref.MXC, ref.File)
			}
			picture, err = a.matrix.Media().FetchWithProgress(ctx, ref, func(done, total int64) {
				if total <= 0 {
					total = t.Size
				}
				cx.Post(func() {
					if ctx.Err() == nil && a.lightbox.GetUntracked() == t {
						progress.Set(mediaProgress{done, total})
					}
				})
			})
		}
		if err != nil || picture == nil {
			return m, err
		}
		if picture.SVG != nil {
			m.vector = a.vectors.parse(picture)
		} else {
			m.original, m.animated = picture.RGBA, picture.Animated
		}
		return m, nil
	})
}

func (a *App) displayedMedia(res *core.Resource[lightboxMedia]) lightboxMedia {
	t := a.lightbox.Get()
	m, ok := res.Get()
	// Resources keep their previous result across source changes and errors.
	if !ok || m.target != t || res.State() == core.ResourceErrored {
		m = resolveLightboxMedia(t)
	}
	if t == nil || t.IsVideo {
		return m
	}
	m.loading = res.Loading()
	if res.State() == core.ResourceErrored {
		m.err = res.Err()
	}
	switch m.source {
	case lightboxFile:
		if m.original == nil && m.vector == nil && t.UploadID > 0 {
			if upload, ok := a.uploads.Get(t.UploadID); ok && upload.Thumb != nil {
				m.preview = upload.Thumb.RGBA
			}
		}
	case lightboxMXC:
		if a.matrix == nil {
			return m
		}
		if thumb := a.matrix.Media().Peek(t.Thumb); thumb != nil {
			// The timeline already has the entire animation. Keep playing
			// those bytes when the editor's first frame arrives.
			if len(thumb.Animated) > 0 {
				m.animated = thumb.Animated
			}
			if m.original == nil && m.vector == nil {
				m.preview = thumb.RGBA
				if thumb.SVG != nil {
					m.vector, _ = a.vectors.peek(thumb)
				}
			}
		}
	}
	return m
}

type lightboxActions struct {
	edit, zoom, refresh, copyImage, save, fullscreen bool
	sendTo                                           id.RoomID
	copyName                                         string
	details                                          mediaDetails
}

func (a *App) lightboxActions(m lightboxMedia, editing bool) lightboxActions {
	t := m.target
	if t == nil {
		return lightboxActions{}
	}
	actions := lightboxActions{zoom: !t.IsVideo}
	if editing {
		return actions
	}
	actions.fullscreen = true
	actions.edit = m.editable()
	actions.refresh = m.source == lightboxFile || m.source == lightboxMXC
	actions.copyImage = !t.IsVideo && m.source != lightboxEmpty
	actions.copyName = lightboxCopyName(t)
	actions.save = m.source == lightboxMXC || (m.source != lightboxEmpty && t.UploadID == 0)
	actions.details = m.details()
	if actions.copyImage && !t.ReadOnly && t.UploadID == 0 {
		room := t.RoomID
		if room == "" {
			room = a.selectedRoom.Get()
		}
		if room != "" && a.canComposeIn(room) {
			actions.sendTo = room
		}
	}
	return actions
}

type lightboxNeighbors struct {
	prev, next *lightboxTarget
}

func (a *App) lightboxNavigation(cx *core.Scope) *core.Memo[lightboxNeighbors] {
	type galleryKey struct {
		target                 *lightboxTarget
		timelineRev, focusedID uint64
	}
	key := core.NewMemo(cx, func() galleryKey {
		t := a.lightbox.Get()
		if t == nil || len(t.Gallery) > 0 {
			return galleryKey{target: t}
		}
		if t.RoomID == "" || resolveLightboxMedia(t).source != lightboxMXC {
			return galleryKey{}
		}
		observe := a.observeService
		if a.selectedRoom != nil && a.selectedRoom.Get() == t.RoomID {
			observe = a.observeActiveTimeline
		}
		result := galleryKey{target: t}
		withStore(a, observe, func(st *state.Store) {
			if focused := st.FocusedTimelines[t.RoomID]; focused != nil {
				result.timelineRev, result.focusedID = focused.Rev, focused.Session
			} else {
				result.timelineRev = st.TimelineRev[t.RoomID]
			}
		})
		return result
	})
	return core.NewMemo(cx, func() lightboxNeighbors {
		t := key.Get().target
		var pair lightboxNeighbors
		if t == nil {
			return pair
		}
		if len(t.Gallery) > 0 {
			if index := t.GalleryIndex; index >= 0 && index < len(t.Gallery) {
				if index > 0 {
					pair.prev = t.Gallery[index-1]
				}
				if index+1 < len(t.Gallery) {
					pair.next = t.Gallery[index+1]
				}
			}
			return pair
		}
		// Only galleryKey changes should trigger a timeline scan.
		return core.Untracked(cx, func() lightboxNeighbors {
			return readActiveTimeline(a, t.timelineNeighbors)
		})
	})
}

func (t *lightboxTarget) timelineNeighbors(st *state.Store) lightboxNeighbors {
	timeline := st.ActiveTimelineLocked(t.RoomID)
	index := -1
	for i, msg := range timeline {
		if msg == nil {
			continue
		}
		if t.EventID != "" && msg.EventID == t.EventID && isViewerMessage(msg) {
			index = i
			break
		}
		if index < 0 && msg.MediaMXC == t.MXC && isViewerMessage(msg) {
			index = i
			if t.EventID == "" {
				break
			}
		}
	}
	if index < 0 {
		return lightboxNeighbors{}
	}
	neighbor := func(step int) *lightboxTarget {
		for i := index + step; i >= 0 && i < len(timeline); i += step {
			if msg := timeline[i]; msg != nil && isViewerMessage(msg) {
				return lightboxTargetFromMessage(msg)
			}
		}
		return nil
	}
	return lightboxNeighbors{prev: neighbor(-1), next: neighbor(1)}
}

func (a *App) imageLightboxDialog(cx *core.Scope, onClosed func()) core.Node {
	isVideo := func() bool {
		t := a.lightbox.Get()
		return t != nil && t.IsVideo
	}
	zoomScale := core.NewSignal[float32](cx, 1.0)
	panX := core.NewSignal[core.Points](cx, 0)
	panY := core.NewSignal[core.Points](cx, 0)
	// panning is true while a drag moves a zoomed image, so the stage shows a closed hand.
	panning := core.NewSignal(cx, false)
	dialogRef := new(core.Ref)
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

	editor := core.NewSignalFunc(cx, imageEditor{brush: 1, version: 100}, nil)
	editing := core.NewMemo(cx, func() bool { return editor.Get().pixels != nil })
	resetEditor := func() {
		e := editor.GetUntracked()
		editor.Set(imageEditor{color: e.color, brush: e.brush, version: e.version})
	}
	stageCursor := core.NewMemo(cx, func() core.Cursor {
		return lightboxStageCursor(editing.Get(), zoomScale.Get(), panning.Get())
	})

	var (
		stageSize       core.Size
		displaySize     core.Size
		panStartX       core.Points
		panStartY       core.Points
		pinchStartScale float32 = 1.0
		pinchStartX     core.Points
		pinchStartY     core.Points
	)
	var applyTransform func(scale float32, x, y core.Points, animated bool)

	videoCtrl := &videoStageControl{
		loading:         core.NewSignal(cx, false),
		controlsVisible: core.NewSignal(cx, true),
		chromeHovered:   core.NewSignal(cx, false),
	}
	origProgress := core.NewSignal(cx, mediaProgress{})
	picture := a.lightboxPicture(cx, origProgress)
	current := core.NewMemoFunc(cx, func() lightboxMedia { return a.displayedMedia(picture) }, nil)
	cx.Effect(func() {
		t := a.lightbox.Get()
		resetEditor()
		if t == nil || t.IsVideo {
			picture.Mutate(lightboxMedia{})
		}
		progress := mediaProgress{}
		if t != nil {
			progress.total = t.Size
		}
		origProgress.Set(progress)
	})
	isMediaLoading := func() bool {
		if isVideo() {
			return videoCtrl.loading.Get()
		}
		return current.Get().loading
	}
	refreshMedia := func() {
		m := current.Get()
		if m.target == nil || editing.Get() {
			return
		}
		if m.target.IsVideo {
			if videoCtrl.refresh != nil {
				videoCtrl.refresh()
			}
		} else if !m.loading {
			cx.Batch(func() {
				origProgress.Set(mediaProgress{total: m.target.Size})
				picture.Mutate(lightboxMedia{})
				picture.Refetch()
			})
		}
	}
	stageSource := func() core.ImageSource {
		if e := editor.Get(); e.pixels != nil {
			return core.ImageSource{Pixels: e.pixels, Version: e.version}
		}
		m := current.Get()
		if len(m.animated) > 0 {
			return core.ImageSource{Data: m.animated}
		}
		if rgba, version := m.pixels(); rgba != nil {
			return core.ImageSource{Pixels: rgba, Version: version}
		}
		return core.ImageSource{}
	}
	currentVector := func() *core.SVG { return current.Get().vector }
	zoom := a.newLightboxZoom(cx, stageRef,
		func() (*image.RGBA, uint64) { return current.Get().pixels() },
		func() core.Points { return lightboxPadding(fullscreen.GetUntracked()) },
		func() bool {
			return !editing.GetUntracked() && !fullscreen.GetUntracked() && zoomScale.GetUntracked() <= 1.001 &&
				panX.GetUntracked() == 0 && panY.GetUntracked() == 0
		},
	)

	saveEditedImage := func() {
		e := editor.GetUntracked()
		t := a.lightbox.GetUntracked()
		if e.pixels == nil || t == nil {
			return
		}
		var next *lightboxTarget
		if t.UploadID > 0 {
			path, err := a.replaceUploadWithEditedImage(t.UploadID, e.pixels)
			if err != nil {
				a.showErrorToast(err, locales.ModalEditSaveFailed(cx, formatMatrixError(locales.For(cx), err)))
				return
			}
			upload, ok := a.uploads.Get(t.UploadID)
			if !ok {
				return
			}
			next = e.editedTarget(t, upload.MIME, upload.Size)
			next.LocalPath, next.Caption = path, upload.Filename
			a.showToast(locales.ModalUpdatedImage(cx))
		} else {
			var err error
			next, err = e.export(t)
			if err != nil {
				a.showToast(locales.ModalEncodeImageFailed(cx))
				return
			}
		}
		cx.Batch(func() {
			applyTransform(1, 0, 0, false)
			loaded := resolveLightboxMedia(next)
			loaded.original = e.pixels
			picture.Mutate(loaded)
			a.lightbox.Set(next)
		})
	}
	actions := core.NewMemo(cx, func() lightboxActions { return a.lightboxActions(current.Get(), editing.Get()) })

	dlState := func() (downloadItem, bool) {
		m := current.Get()
		t := m.target
		if m.source != lightboxMXC {
			return downloadItem{}, false
		}
		return a.downloadForMXC(t.MXC)
	}

	saving := func() bool {
		dl, ok := dlState()
		return ok && dl.Status == downloadActive
	}
	canReveal := func() bool {
		dl, ok := dlState()
		return ok && dl.Status == downloadDone && dl.Path != "" && !isMobilePlatform(cx)
	}
	saveLabel := func() string {
		if canReveal() {
			return locales.DlShowInFolderLower(cx)
		}
		if isVideo() {
			return locales.ModalSaveVideo(cx)
		}
		return locales.ModalSaveImage(cx)
	}

	copyingImage := core.NewSignal(cx, false)

	copyImage := func() {
		m := current.GetUntracked()
		t := m.target
		if !actions.GetUntracked().copyImage || copyingImage.GetUntracked() {
			return
		}
		if m.source == lightboxData {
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
		m := current.GetUntracked()
		t := m.target
		rid := actions.GetUntracked().sendTo
		if rid == "" || sendingImage.GetUntracked() {
			return
		}
		name := cmp.Or(t.Filename, "image.png")
		mime := cmp.Or(t.MIME, "image/png")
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
		switch m.source {
		case lightboxData:
			stageBytes(t.Data, name, mime)
		case lightboxFile:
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
		case lightboxMXC:
			if a.matrix == nil {
				return
			}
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
		}
	}

	saveOrReveal := func() {
		m := current.GetUntracked()
		t := m.target
		if !actions.GetUntracked().save {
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
		if m.source == lightboxMXC {
			a.downloadOrRevealAttachment(cx, lightboxMessage(t, name))
			return
		}
		opts := core.SaveOptions{Name: name}
		if m.source == lightboxData {
			opts.Data = t.Data
		} else {
			opts.Path = t.LocalPath
		}
		cx.SaveFile(opts, func(saved bool, path string, err error) {
			a.showSaveResult(cx, saved, path, name, err)
		})
	}

	lightboxMsg := func() *state.Message {
		m := current.Get()
		t := m.target
		if m.source != lightboxMXC {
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
		maxX := max(0, (displaySize.Width*core.Points(scale)-stageSize.Width)/2)
		maxY := max(0, (displaySize.Height*core.Points(scale)-stageSize.Height)/2)
		return min(max(x, -maxX), maxX), min(max(y, -maxY), maxY)
	}

	applyTransform = func(scale float32, x, y core.Points, animated bool) {
		zoomScale.Set(scale)
		panX.Set(x)
		panY.Set(y)
		if animated && !editing.GetUntracked() && !core.Untracked(cx, cx.Env().ReduceMotion) {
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

	const fsResizeRetargetWindow = 400 * time.Millisecond
	animateFullscreenToggle := func() {
		retarget.After(fsResizeRetargetWindow, func() {})
		dialogRef.AnimateLayout(core.LayoutAnimation{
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
			dialogRef.AnimateLayout(core.LayoutAnimation{Update: &lightboxFullscreenSpring})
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

	neighbors := a.lightboxNavigation(cx)
	navigationButton := func(forward bool) core.Node {
		label, icon := locales.ModalPrevMedia, lucide.ChevronLeft
		if forward {
			label, icon = locales.ModalNextMedia, lucide.ChevronRight
		}
		target := func() *lightboxTarget {
			if editing.Get() {
				return nil
			}
			if forward {
				return neighbors.Get().next
			}
			return neighbors.Get().prev
		}
		return core.Show{
			When: func() bool { return target() != nil },
			Then: func(cx *core.Scope) core.Node {
				title := func() string { return label(cx) }
				return core.View{
					LabelFunc:    title,
					Tooltip:      a.tooltipFunc(title),
					InertFunc:    func() bool { return !floatingChromeVisible() },
					OnMouseEnter: func(core.MouseEvent) { videoCtrl.chromeHovered.Set(true) },
					OnMouseLeave: func(core.MouseEvent) { videoCtrl.chromeHovered.Set(false) },
					OnPress: func(core.PressEvent) {
						if next := target(); next != nil {
							applyTransform(1, 0, 0, false)
							a.lightbox.Set(next)
						}
					},
					StyleFunc: func() core.Style {
						style := core.Style{
							Position:       core.Absolute,
							Top:            core.Pct(50),
							Transform:      core.Transform{TranslateY: uiPt(-18)},
							ZIndex:         10,
							Width:          core.Pt(uiPt(36)),
							Height:         core.Pt(uiPt(36)),
							CornerRadius:   uiPt(999),
							Background:     theme.ColorPopover,
							BorderWidth:    1,
							BorderColor:    theme.ColorBorder,
							Shadows:        []core.BoxShadow{{Offset: core.Point{Y: uiPt(2)}, Blur: uiPt(8), Color: theme.ColorShadow}},
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Hover:          &core.Style{Background: theme.ColorFill},
							Transition: core.Transition{
								Duration:   motionQuick,
								Easing:     snappyCurve,
								Properties: core.TransitionOpacity | core.TransitionBackground,
							},
						}
						if forward {
							style.Right = core.Pt(uiPt(12))
						} else {
							style.Left = core.Pt(uiPt(12))
						}
						if !floatingChromeVisible() {
							style.Opacity = core.Alpha(0)
						}
						return style
					},
					Children: []core.Node{core.Icon{SVG: icon(), Style: core.Style{FontSize: uiPt(18), Color: theme.ColorText}}},
				}
			},
		}
	}

	enterEditMode := func() {
		m := current.GetUntracked()
		if !actions.GetUntracked().edit || m.target != a.lightbox.GetUntracked() {
			return
		}
		applyTransform(1, 0, 0, false)
		previous := editor.GetUntracked()
		e := newImageEditor(m.original)
		e.color, e.brush, e.version = previous.color, previous.brush, previous.version+1
		editor.Set(e)
	}

	actionStyle := mediaIconButtonStyle(32, 7)
	actionStyle.Cursor = core.CursorPointer
	actionStyle.Hover = &core.Style{Background: theme.ColorHover}
	actionStyle.Active = &core.Style{Background: theme.ColorActive}
	imageAction := func(testID string, icon *core.SVG, label func() string, busy func() bool, press func()) core.Node {
		return base.Button{
			TestID:    testID,
			LabelFunc: label,
			Tooltip:   a.tooltipFunc(label),
			Busy:      busy,
			OnPress:   func(core.PressEvent) { press() },
			Style:     actionStyle,
			Children: []core.Node{core.Show{
				When: busy,
				Then: func(*core.Scope) core.Node {
					return nsui.Spinner{
						Size:      uiPt(15),
						LineWidth: uiPt(2),
						Tint:      func() core.Color { return a.roles().Accent },
					}
				},
				Else: func(*core.Scope) core.Node {
					return core.Icon{
						SVG:   icon,
						Style: core.Style{FontSize: uiPt(16), Color: theme.ColorTextSecondary},
					}
				},
			}},
		}
	}

	popup := a.adwPopup(cx, adwPopupSpec{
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
		OnClosed: func() {
			zoom.closed()
			if onClosed != nil {
				onClosed()
			}
		},
		HeaderExtra: []core.Node{
			core.Show{
				When: func() bool { return actions.Get().edit },
				Then: func(cx *core.Scope) core.Node {
					return a.adwIconButtonFunc(cx, lucide.Pencil, func() string { return locales.ModalEditImage(cx) }, nil, enterEditMode)
				},
			},
			// Mobile uses the stage's pinch gesture instead of toolbar zoom controls.
			core.Show{
				When: func() bool { return actions.Get().zoom && !isMobilePlatform(cx) },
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
							Style: core.Style{
								Height:         core.Pt(uiPt(28)),
								Padding:        edgesXY(uiPt(8), 0),
								CornerRadius:   uiPt(7),
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Hover:          &core.Style{Background: theme.ColorHover},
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
									Style: core.Style{
										FontSize:   uiPt(12),
										FontWeight: core.FontWeightMedium,
										Color:      theme.ColorTextSecondary,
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
			core.Show{
				When: func() bool { return actions.Get().refresh },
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
			core.Show{
				When: func() bool { return actions.Get().copyImage },
				Then: func(cx *core.Scope) core.Node {
					return imageAction("", lucide.Copy(), func() string { return locales.AttachCopyImage(cx) }, copyingImage.Get, copyImage)
				},
			},
			core.Show{
				When: func() bool { return actions.Get().save },
				Then: func(cx *core.Scope) core.Node {
					return base.Button{
						LabelFunc: func() string {
							if !saving() {
								return saveLabel()
							}
							if isVideo() {
								return locales.ModalSavingVideo(cx)
							}
							return locales.ModalSavingImage(cx)
						},
						Tooltip: a.tooltipFunc(func() string {
							if saving() {
								return locales.AttachDownloading(cx)
							}
							return saveLabel()
						}),
						Busy:    saving,
						OnPress: func(core.PressEvent) { saveOrReveal() },
						Style:   actionStyle,
						Children: []core.Node{
							core.Show{
								When: saving,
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
											if canReveal() {
												return lucide.Check()
											}
											return lucide.Download()
										},
										StyleFunc: func() core.Style {
											c := theme.ColorTextSecondary
											if canReveal() {
												c = theme.ColorSuccess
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
			core.Show{
				When: func() bool { return actions.Get().sendTo != "" },
				Then: func(cx *core.Scope) core.Node {
					return imageAction("lightbox-send-image", lucide.Send(), func() string { return locales.ModalSendImage(cx) }, sendingImage.Get, sendImageToComposer)
				},
			},
			core.Show{
				When: func() bool { return !actions.Get().details.empty() },
				Then: func(cx *core.Scope) core.Node {
					return a.lightboxDetailsButton(cx, func() mediaDetails { return actions.Get().details }, isVideo)
				},
			},
			core.Show{
				When: func() bool { return actions.Get().fullscreen },
				Then: func(cx *core.Scope) core.Node {
					return a.adwIconButtonFunc(cx, lucide.Maximize2, func() string { return locales.ModalEnterFullscreen(cx) }, nil, enterFullscreen)
				},
			},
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
			core.Show{
				When: editing.Get,
				Then: func(cx *core.Scope) core.Node { return a.imageEditorToolbar(cx, editor) },
			},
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
						display := core.NewMemo(cx, func() imageDisplay {
							pixels := editor.Get().pixels
							if pixels == nil {
								m := current.Get()
								if m.vector != nil || len(m.animated) > 0 {
									return imageDisplay{}
								}
								pixels, _ = m.pixels()
							}
							if pixels == nil {
								return imageDisplay{}
							}
							return lightboxDisplay(stageBox(), pixels.Bounds().Size(), fullscreen.Get())
						})
						// Re-clamp when a crop or rotation changes the fitted frame, too.
						cx.Effect(func() {
							sz := stageBox()
							if sz.Width <= 0 || sz.Height <= 0 {
								return
							}
							stageSize = sz
							displaySize = display.Get().frame.Size
							if displaySize.Width <= 0 || displaySize.Height <= 0 {
								displaySize = sz
							}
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
											if e := editor.GetUntracked(); e.pixels != nil {
												point := ev.Position
												if frame, ok := stageRef.Bounds(); ok && frame.Size.Width > 0 && frame.Size.Height > 0 {
													point.X = ev.PagePosition.X - frame.Origin.X
													point.Y = ev.PagePosition.Y - frame.Origin.Y
												}
												size := stageBox()
												x, y := unzoomStagePoint(
													float32(point.X), float32(point.Y), float32(size.Width), float32(size.Height),
													zoomScale.Get(), float32(panX.Get()), float32(panY.Get()),
												)
												e.pan(ev.Phase, core.Point{X: core.Points(x), Y: core.Points(y)}, display.Get())
												editor.Set(e)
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
												Background:     theme.ColorRail,
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
												Cursor:         stageCursor.Get(),
											}
										},
										Children: []core.Node{
											core.View{
												StyleFunc: func() core.Style {
													pad := core.All(lightboxPadding(fullscreen.Get()))
													if display.Get().frame.Size.Width > 0 {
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
																		StyleFunc: func() core.Style {
																			if frame := display.Get().frame; frame.Size.Width > 0 && frame.Size.Height > 0 {
																				return core.Style{
																					Position: core.Absolute,
																					Left:     core.Pt(frame.Origin.X),
																					Top:      core.Pt(frame.Origin.Y),
																					Width:    core.Pt(frame.Size.Width),
																					Height:   core.Pt(frame.Size.Height),
																				}
																			}
																			return core.Style{Width: core.Pct(100), Height: core.Pct(100)}
																		},
																	}
																},
																Else: func(cx *core.Scope) core.Node {
																	return core.Show{
																		When: func() bool { return current.Get().err != nil },
																		Then: func(cx *core.Scope) core.Node {
																			return core.View{
																				Style: core.Style{AlignItems: core.AlignCenter, Gap: uiPt(12), Padding: core.All(uiPt(24))},
																				Children: []core.Node{
																					a.adwStatusPageFunc(cx, lucide.ImageOff, func() string { return locales.ModalImageFailed(cx) }, func() string {
																						return formatMatrixError(locales.For(cx), current.Get().err)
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
															m := current.Get()
															return m.source == lightboxMXC && m.loading && len(m.animated) == 0 && (m.preview != nil || m.vector != nil)
														},
														Then: func(*core.Scope) core.Node {
															return core.View{
																TestID: "lightbox-original-progress",
																Style: core.Style{
																	Position:       core.Absolute,
																	Width:          core.Pt(uiPt(44)),
																	Height:         core.Pt(uiPt(44)),
																	CornerRadius:   uiPt(999),
																	Background:     theme.ColorPopover,
																	BorderWidth:    1,
																	BorderColor:    theme.ColorBorder,
																	AlignItems:     core.AlignCenter,
																	JustifyContent: core.JustifyCenter,
																	PointerEvents:  core.PointerEventsNone,
																},
																Children: []core.Node{
																	a.mediaProgressRing(origProgress.Get, uiPt(24), uiPt(2.5), func() core.Color { return a.roles().Accent }),
																},
															}
														},
													},
													// Crop selection frame overlay (inside transformed container so it zooms/pans with the image)
													core.Show{
														When: func() bool { return !editor.Get().crop.Empty() },
														Then: func(cx *core.Scope) core.Node {
															return core.View{
																PointerEvents: core.PointerEventsNone,
																StyleFunc: func() core.Style {
																	cr := display.Get().cropFrame(editor.Get().crop)
																	accent := a.roles().Accent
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
							navigationButton(false),
							navigationButton(true),
							// Top-right floating controls in fullscreen mode
							core.Show{
								When: fullscreen.Get,
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										TestID:       "lightbox-fullscreen-controls",
										InertFunc:    func() bool { return !floatingChromeVisible() },
										OnMouseEnter: func(core.MouseEvent) { videoCtrl.chromeHovered.Set(true) },
										OnMouseLeave: func(core.MouseEvent) { videoCtrl.chromeHovered.Set(false) },
										StyleFunc: func() core.Style {
											op := core.Alpha(1)
											ty := core.Points(0)
											if !floatingChromeVisible() {
												op = core.Alpha(0)
												ty = uiPt(-6)
											}
											st := core.Style{
												Position:   core.Absolute,
												Top:        core.Pt(uiPt(12)),
												Right:      core.Pt(uiPt(12)),
												ZIndex:     20,
												Direction:  core.Row,
												AlignItems: core.AlignCenter,
												Gap:        uiPt(8),
												Opacity:    op,
												Transform:  core.Transform{TranslateY: ty},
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
												Style: core.Style{
													Width:          core.Pt(uiPt(32)),
													Height:         core.Pt(uiPt(32)),
													FlexShrink:     core.NoShrink,
													AlignItems:     core.AlignCenter,
													JustifyContent: core.JustifyCenter,
													CornerRadius:   uiPt(8),
													Background:     theme.ColorPopover,
													BorderWidth:    1,
													BorderColor:    theme.ColorBorder,
													Shadows:        []core.BoxShadow{{Offset: core.Point{Y: uiPt(2)}, Blur: uiPt(10), Color: theme.ColorShadow}},
													Hover:          &core.Style{Background: theme.ColorFill},
													Active:         &core.Style{Background: theme.ColorActive},
												},
												Children: []core.Node{
													core.Icon{SVG: lucide.Minimize2(), Style: core.Style{FontSize: uiPt(15), Color: theme.ColorText}},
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
					When: func() bool { return actions.Get().fullscreen },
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
				core.Show{
					When: func() bool { return actions.Get().copyImage },
					Then: func(cx *core.Scope) core.Node {
						return a.adwContextMenuItemDisabledFunc(lucide.Copy, func() string { return locales.AttachCopyImage(cx) }, copyingImage.Get, copyImage)
					},
				},
				core.Show{
					When: func() bool { return actions.Get().save },
					Then: func(cx *core.Scope) core.Node {
						return core.Show{
							When: func() bool { return current.Get().source == lightboxMXC },
							Then: func(cx *core.Scope) core.Node { return a.attachmentMenuItems(cx, lightboxMsg) },
							Else: func(cx *core.Scope) core.Node {
								return a.adwContextMenuItemFunc(lucide.Download, saveLabel, saveOrReveal)
							},
						}
					},
				},
				core.Show{
					When: func() bool { return actions.Get().zoom && zoomScale.Get() > 1.05 },
					Then: func(cx *core.Scope) core.Node {
						return a.adwContextMenuItemFunc(lucide.RotateCcw, func() string { return locales.ModalResetZoomTitle(cx) }, func() {
							setZoom(1.0, nil, true)
						})
					},
				},
				core.Show{
					When: func() bool { return actions.Get().copyName != "" },
					Then: func(cx *core.Scope) core.Node {
						return a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.AttachCopyFileName(cx) }, func() {
							if name := actions.Get().copyName; name != "" {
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
					return !fullscreen.Get() && t != nil && !t.ReadOnly && current.Get().source == lightboxMXC && (t.SenderName != "" || strings.TrimSpace(t.Caption) != "" || strings.TrimSpace(t.FormattedCaption) != "")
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
								Background:  theme.ColorSidebar,
								Borders:     core.Edges{Top: 1},
								BorderColor: theme.ColorHairline,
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
												Style: core.Style{
													FlexShrink:   core.Shrink(1),
													MinWidth:     core.Pt(0),
													CornerRadius: uiPt(4),
													Cursor:       core.CursorPointer,
													Hover:        &core.Style{Opacity: core.Alpha(0.82)},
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
														Color:      theme.ColorTextSubtle,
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
	return withLightboxDialogRef(popup, dialogRef)
}

// base.Dialog has no popup ref. Bind its card inside the modal so the frame,
// header and both media stages resize together, including on OS resize.
func withLightboxDialogRef(node core.Node, ref *core.Ref) core.Node {
	switch n := node.(type) {
	case base.Dialog:
		return core.Func(func(cx *core.Scope) core.Node {
			return withLightboxDialogRef(n.Render(cx), ref)
		})
	case core.Modal:
		for i, child := range n.Children {
			if view, ok := child.(core.View); ok && view.Role == core.RoleDialog {
				view.Ref = ref
				n.Children[i] = view
				break
			}
		}
		return n
	}
	wrapped, _ := core.WrapRegion(node, func(_ *core.Scope, child core.Node) core.Node {
		return withLightboxDialogRef(child, ref)
	})
	return wrapped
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
