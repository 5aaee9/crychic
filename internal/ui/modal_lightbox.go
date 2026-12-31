// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"context"
	"image"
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

// Profile media can open above a message viewer. Each dialog owns its
// target and zoom origin until its closing transition finishes.
type lightboxSession struct {
	*core.Signal[*lightboxTarget]
	origin *core.Signal[*lightboxOrigin]
}

func newLightboxSession(cx *core.Scope) *lightboxSession {
	return &lightboxSession{
		Signal: core.NewSignal[*lightboxTarget](cx, nil),
		origin: core.NewSignal[*lightboxOrigin](cx, nil),
	}
}

func (a *App) bindLightbox(cx *core.Scope, key string, viewer *lightboxSession) {
	bindLazyModal(a, cx, key, func() bool { return viewer.Get() != nil }, func(cx *core.Scope, onClosed func()) core.Node {
		return a.imageLightboxDialog(cx, viewer, onClosed)
	})
}

type lightboxSource uint8

const (
	lightboxEmpty lightboxSource = iota
	lightboxFile
	lightboxData
	lightboxMXC
)

type lightboxRequest struct {
	account string
	target  *lightboxTarget
	mgr     *media.Manager
}

func (viewer *lightboxSession) request(a *App) lightboxRequest {
	return lightboxRequest{account: a.trackedAccountKey(), target: viewer.Get(), mgr: a.mediaManager()}
}

// Only a decoded original can start an edit. A preview may stand in for
// display and zoom, even if fetching the original fails.
type lightboxMedia struct {
	lightboxRequest
	source   lightboxSource
	original *image.RGBA
	preview  *image.RGBA
	vector   *core.SVG
	animated []byte
	loading  bool
	err      error
}

func resolveLightboxMedia(t *lightboxTarget) lightboxMedia {
	return lightboxRequest{target: t}.resolve()
}

func (r lightboxRequest) resolve() lightboxMedia {
	m := lightboxMedia{lightboxRequest: r}
	t := r.target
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

func (a *App) lightboxPicture(cx *core.Scope, viewer *lightboxSession, progress *core.Signal[mediaProgress]) *core.Resource[lightboxMedia] {
	return core.NewResource(cx, func() (lightboxMedia, bool) {
		m := viewer.request(a).resolve()
		return m, m.source != lightboxEmpty && !m.target.IsVideo && (m.source != lightboxMXC || m.mgr != nil)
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
				m.mgr.InvalidateOriginal(ctx, ref.MXC, ref.File)
			}
			picture, err = m.mgr.FetchWithProgress(ctx, ref, func(done, total int64) {
				if total <= 0 {
					total = t.Size
				}
				cx.Post(func() {
					if ctx.Err() == nil && viewer.request(a) == m.lightboxRequest {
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

func (a *App) displayedMedia(viewer *lightboxSession, res *core.Resource[lightboxMedia]) lightboxMedia {
	req := viewer.request(a)
	t := req.target
	m, ok := res.Get()
	// Resources keep their previous result across source changes and errors.
	if !ok || m.lightboxRequest != req || res.State() == core.ResourceErrored {
		m = req.resolve()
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
		if m.mgr == nil {
			return m
		}
		if thumb := m.mgr.Peek(t.Thumb); thumb != nil {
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

func (a *App) lightboxNavigation(cx *core.Scope, target func() *lightboxTarget) *core.Memo[lightboxNeighbors] {
	type galleryKey struct {
		target                 *lightboxTarget
		timelineRev, focusedID uint64
	}
	key := core.NewMemo(cx, func() galleryKey {
		t := target()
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

func (a *App) imageLightboxDialog(cx *core.Scope, viewer *lightboxSession, onClosed func()) core.Node {
	isVideo := func() bool {
		t := viewer.Get()
		return t != nil && t.IsVideo
	}
	dialogRef := new(core.Ref)
	fullscreen := core.NewSignal(cx, false)
	viewport := newLightboxViewport(cx, fullscreen)
	var (
		enteredOSFullScreen bool
		sawOSFullScreen     bool
	)
	retarget := newScopeTimer(cx)
	fullscreenMotion := motionSurfaceLayoutAnim()
	fullscreenMotion.Update.Response = motionNav
	fullscreenMotion.Update.DampingRatio = 1
	captionHighlighter := highlight.New(cx)
	var (
		captionCachedReady, captionCachedFormatted, captionCachedSpacing bool
		captionCachedSrc                                                 string
		captionCachedBG, captionCachedText                               core.Color
		captionCachedDoc                                                 textview.Document
	)

	fullscreenMedia := func() bool { return fullscreen.Get() || a.isMobileLayout() }
	videoCtrl := &videoStageControl{
		fullscreenMedia: fullscreenMedia,
		loading:         core.NewSignal(cx, false),
		controlsVisible: core.NewSignal[*core.Memo[bool]](cx, nil),
	}
	origProgress := core.NewSignal(cx, mediaProgress{})
	picture := a.lightboxPicture(cx, viewer, origProgress)
	// A close cancels the request immediately. Keep its last rendered image
	// and caption until the modal leaves, including exits without a flight.
	var displayed lightboxMedia
	current := core.NewMemoFunc(cx, func() lightboxMedia {
		if viewer.Get() != nil || displayed.target == nil || displayed.target.IsVideo {
			displayed = a.displayedMedia(viewer, picture)
		}
		return displayed
	}, nil)
	shownTarget := core.NewMemo(cx, func() *lightboxTarget { return current.Get().target })
	cx.Effect(func() {
		t := viewer.request(a).target
		if t == nil {
			picture.Mutate(lightboxMedia{})
			return
		}
		viewport.resetEditor()
		viewport.resetZoom(false)
		if t.IsVideo {
			picture.Mutate(lightboxMedia{})
		}
		origProgress.Set(mediaProgress{total: t.Size})
	})
	isMediaLoading := func() bool {
		if isVideo() {
			return videoCtrl.loading.Get()
		}
		return current.Get().loading
	}
	refreshMedia := func() {
		m := current.Get()
		if m.target == nil || viewport.editing.Get() {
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
		if e := viewport.editor.Get(); e.pixels != nil {
			return core.ImageSource{Pixels: e.pixels, Version: e.version}
		}
		m := current.Get()
		if m.vector != nil {
			return core.ImageSource{}
		}
		if len(m.animated) > 0 {
			return core.ImageSource{Data: m.animated}
		}
		if rgba, version := m.pixels(); rgba != nil {
			return core.ImageSource{Pixels: rgba, Version: version}
		}
		return core.ImageSource{}
	}
	currentVector := func() *core.SVG { return current.Get().vector }
	zoom := viewer.newLightboxZoom(cx, &viewport.stage,
		func() (*image.RGBA, uint64) { return current.Get().pixels() },
		func() core.Points { return lightboxPadding(fullscreen.GetUntracked()) },
		viewport.canShrink,
	)

	closeLightbox := func() {
		zoom.shrink(cx)
		viewer.Set(nil)
	}

	saveEditedImage := func() {
		e := viewport.editor.GetUntracked()
		t := viewer.GetUntracked()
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
			if index := next.GalleryIndex; index >= 0 && index < len(next.Gallery) {
				next.Gallery[index] = next
			}
			viewer.Set(next)
			loaded := viewer.request(a).resolve()
			loaded.original = e.pixels
			picture.Mutate(loaded)
		})
	}
	actions := core.NewMemo(cx, func() lightboxActions { return a.lightboxActions(current.Get(), viewport.editing.Get()) })

	dlState := func() (downloadItem, bool) {
		m := current.Get()
		t := m.target
		if m.source != lightboxMXC {
			return downloadItem{}, false
		}
		return a.downloadForFile(t.MXC, t.EncFile)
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
			func() bool {
				copyingImage.Set(false)
				return viewer.request(a) == m.lightboxRequest
			},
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
		stageBytes := func(data []byte, fileMIME string, err error) {
			sendingImage.Set(false)
			if viewer.request(a) != m.lightboxRequest {
				return
			}
			if err != nil {
				a.showErrorToast(err, locales.ModalEditSaveFailed(cx, formatMatrixError(locales.For(cx), err)))
				return
			}
			if len(data) == 0 {
				return
			}
			closeLightbox()
			a.enqueuePastedFiles(composerTarget{Room: rid}, []core.PastedFile{{
				Name: name,
				MIME: cmp.Or(fileMIME, mime),
				Data: data,
			}})
			a.showToast(locales.ModalAddedImageToComposer(cx))
		}
		switch m.source {
		case lightboxData:
			stageBytes(t.Data, mime, nil)
		case lightboxFile:
			localPath := t.LocalPath
			sendingImage.Set(true)
			go func() {
				data, err := os.ReadFile(localPath)
				cx.Post(func() { stageBytes(data, mime, err) })
			}()
		case lightboxMXC:
			if m.mgr == nil {
				return
			}
			mxc, encFile := t.MXC, t.EncFile
			sendingImage.Set(true)
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				raw, fetchedMIME, err := m.mgr.FetchOriginalBytes(ctx, mxc, encFile)
				cx.Post(func() { stageBytes(raw, fetchedMIME, err) })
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

	const fsResizeRetargetWindow = 400 * time.Millisecond
	animateFullscreenToggle := func() {
		retarget.After(fsResizeRetargetWindow, func() {})
		dialogRef.AnimateLayout(fullscreenMotion)
	}

	enterFullscreen := func() {
		if viewer.GetUntracked() == nil || viewport.editing.GetUntracked() || fullscreen.GetUntracked() {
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
		if viewer.GetUntracked() != nil && retarget.Active() {
			dialogRef.AnimateLayout(core.LayoutAnimation{Update: fullscreenMotion.Update})
		}
	})

	// Restore OS fullscreen and release cached caption doc when lightbox closes.
	cx.Effect(func() {
		if viewer.Get() == nil && !zoom.closing.Get() {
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

	neighbors := a.lightboxNavigation(cx, shownTarget.Get)
	target := func(forward bool) *lightboxTarget {
		if viewport.editing.Get() {
			return nil
		}
		if forward {
			return neighbors.Get().next
		}
		return neighbors.Get().prev
	}
	navigate := func(forward bool) {
		if next := target(forward); next != nil && viewport.scale.Get() == 1 {
			viewer.Set(next)
		}
	}
	chrome := newLightboxChrome(cx, navigate)
	visible := func(zone lightboxZone) bool {
		if shown := videoCtrl.controlsVisible.Get(); shown != nil && touchInput(cx) {
			return shown.Get()
		}
		return chrome.visible(zone)
	}
	navigationButton := func(forward bool) core.Node {
		label, icon, zone := locales.ModalPrevMedia, lucide.ChevronLeft, lightboxLeft
		if forward {
			label, icon, zone = locales.ModalNextMedia, lucide.ChevronRight, lightboxRight
		}
		hidden := func() bool { return viewport.scale.Get() > 1 || !visible(zone) }
		return core.Show{
			When: func() bool { return target(forward) != nil },
			Then: func(cx *core.Scope) core.Node {
				title := func() string { return label(cx) }
				return core.View{
					Role:      core.RoleButton,
					LabelFunc: title,
					Tooltip:   a.tooltipFunc(title),
					HitSlop:   core.All(uiPt(6)),
					InertFunc: hidden,
					OnPress:   func(core.PressEvent) { navigate(forward) },
					StyleFunc: func() core.Style {
						style := core.Style{
							Position:       core.Absolute,
							Top:            core.Pct(50),
							Transform:      core.Transform{TranslateY: uiPt(-18)},
							ZIndex:         10,
							Width:          core.Pt(uiPt(36)),
							Height:         core.Pt(uiPt(36)),
							CornerRadius:   uiPt(999),
							Background:     core.RGBA(0x000000, 0.38),
							Color:          core.RGB(0xffffff),
							Cursor:         core.CursorPointer,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Hover:          &core.Style{Background: core.RGBA(0x000000, 0.62)},
							Transition:     motionTransitionBgOpacity(),
						}
						if forward {
							style.Right = core.Pt(uiPt(12))
						} else {
							style.Left = core.Pt(uiPt(12))
						}
						if hidden() {
							style.Opacity = core.Alpha(0)
						}
						if fullscreenMedia() {
							return a.floatingNavigationStyle(cx, style)
						}
						return style
					},
					Children: []core.Node{core.Icon{SVG: icon(), Style: core.Style{FontSize: uiPt(18)}}},
				}
			},
		}
	}

	enterEditMode := func() {
		m := current.GetUntracked()
		if !actions.GetUntracked().edit || m.target != viewer.GetUntracked() {
			return
		}
		viewport.startEdit(m.original)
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
		Open: func() bool { return viewer.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeLightbox()
			}
		},
		LocalBack: func() func() {
			if fullscreen.GetUntracked() {
				return exitFullscreen
			}
			if viewport.editing.GetUntracked() {
				return viewport.resetEditor
			}
			return nil
		},
		LabelFunc: func() string {
			if isVideo() {
				return locales.ModalVideoPlayer(cx)
			}
			return locales.ModalImagePreview(cx)
		},
		TitleFunc: func() string {
			if t := shownTarget.Get(); t != nil && t.Caption != "" {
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
		Zoom:             zoom.shell,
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
							viewport.zoomCentered(viewport.scale.Get() / lightboxZoomStep)
						}),
						// Live zoom readout (click to reset to 100%)
						core.View{
							LabelFunc: func() string { return locales.ModalResetZoom(cx) },
							Tooltip:   a.tooltipFunc(func() string { return locales.ModalResetZoom(cx) }),
							OnPress:   func(core.PressEvent) { viewport.resetZoom(true) },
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
									ContentFunc: viewport.zoomLabel,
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
							viewport.zoomCentered(viewport.scale.Get() * lightboxZoomStep)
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
				When: viewport.editing.Get,
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        uiPt(6),
							Margin:     core.Edges{Left: uiPt(6)},
						},
						Children: []core.Node{
							a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, viewport.resetEditor),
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
				When: viewport.editing.Get,
				Then: func(cx *core.Scope) core.Node { return a.imageEditorToolbar(cx, viewport.editor) },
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
						display := viewport.layout(cx, stageBox, stageSource)

						return chrome.stage(cx, box, fullscreen.Get,
							core.Show{
								When: isVideo,
								Then: func(cx *core.Scope) core.Node {
									stage := a.videoStage(cx, viewer, stageBox, openExternally, videoCtrl)
									stage.OnPress = func(ev core.PressEvent) {
										if videoCtrl.controlsVisible.GetUntracked() == nil {
											chrome.onTap(cx, ev)
										}
									}
									stage.OnPan = chrome.onPan
									stage.PanActivation = core.PanActivation{ActiveOffsetX: uiPt(defaultSwipePanActiveX), FailOffsetY: uiPt(defaultSwipePanFailY)}
									return stage
								},
								Else: func(cx *core.Scope) core.Node {
									cx.OnKey("left", func() { navigate(false) })
									cx.OnKey("right", func() { navigate(true) })
									return viewport.view(chrome, stageBox, display, zoom.stageOpacity,
										core.Show{
											When: func() bool { return currentVector() != nil },
											Then: func(cx *core.Scope) core.Node {
												return a.vectorView(currentVector, mediaViewSpec{
													Fit:   core.Contain,
													Style: fillBox,
													Backdrop: func() bool {
														t := shownTarget.Get()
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
															StyleFunc:  func() core.Style { return display.Get().pictureStyle() },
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
									)
								},
							},
							navigationButton(false),
							navigationButton(true),
							// Top-right floating controls in fullscreen mode
							core.Show{
								When: fullscreen.Get,
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										TestID:    "lightbox-fullscreen-controls",
										InertFunc: func() bool { return !visible(lightboxTop) },
										StyleFunc: func() core.Style {
											op := core.Alpha(1)
											ty := core.Points(0)
											if !visible(lightboxTop) {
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
												Transition: motionTransitionMedia(core.TransitionOpacity | core.TransitionTransform),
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
						)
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
					When: func() bool { return actions.Get().zoom && viewport.zoomed() },
					Then: func(cx *core.Scope) core.Node {
						return a.adwContextMenuItemFunc(lucide.RotateCcw, func() string { return locales.ModalResetZoomTitle(cx) }, func() {
							viewport.resetZoom(true)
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
					t := shownTarget.Get()
					return !fullscreen.Get() && t != nil && !t.ReadOnly && current.Get().source == lightboxMXC && (t.SenderName != "" || strings.TrimSpace(t.Caption) != "" || strings.TrimSpace(t.FormattedCaption) != "")
				},
				Then: func(cx *core.Scope) core.Node {
					hoveredLink := core.NewSignal(cx, "")
					openSenderDetails := func() {
						if t := viewer.Get(); t != nil && t.Sender != "" {
							a.openUserDetails(cx, t.Sender, t.RoomID)
						}
					}
					jumpToOriginal := func() {
						t := viewer.Get()
						if t == nil || t.EventID == "" {
							return
						}
						rid, eid := t.RoomID, t.EventID
						closeLightbox()
						a.jumpToMessage(rid, eid)
					}
					captionMsg := func() *state.Message {
						t := shownTarget.Get()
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
						t := shownTarget.Get()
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
											if t := shownTarget.Get(); t != nil {
												return t.SenderAvatarMXC
											}
											return ""
										},
										func() string {
											if t := shownTarget.Get(); t != nil && t.SenderAbbr != "" {
												return t.SenderAbbr
											}
											return "?"
										},
										func() int {
											if t := shownTarget.Get(); t != nil {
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
													if t := shownTarget.Get(); t != nil {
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
															if t := shownTarget.Get(); t != nil {
																return t.SenderName
															}
															return ""
														},
														MaxLines:      1,
														EllipsizeMode: core.EllipsizeTail,
														StyleFunc: func() core.Style {
															idx := 0
															if t := shownTarget.Get(); t != nil {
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
													if t := shownTarget.Get(); t != nil && !t.Timestamp.IsZero() {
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
															t := shownTarget.Get()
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
									t := shownTarget.Get()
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
	return withLightboxDialogRef(popup, dialogRef, zoom.closing.Get)
}

// base.Dialog has no popup ref. Bind its card inside the modal so the frame,
// header and both media stages resize together, including on OS resize.
func withLightboxDialogRef(node core.Node, ref *core.Ref, closing func() bool) core.Node {
	switch n := node.(type) {
	case base.Dialog:
		return core.Func(func(cx *core.Scope) core.Node {
			return withLightboxDialogRef(n.Render(cx), ref, closing)
		})
	case core.Modal:
		dialogClosing := n.Closing
		n.Closing = func() bool { return closing() || dialogClosing != nil && dialogClosing() }
		for i, child := range n.Children {
			if view, ok := child.(core.View); ok && view.Role == core.RoleDialog {
				view.Ref = ref
				view.InertFunc = closing
				n.Children[i] = view
				break
			}
		}
		return n
	}
	wrapped, _ := core.WrapRegion(node, func(_ *core.Scope, child core.Node) core.Node {
		return withLightboxDialogRef(child, ref, closing)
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
