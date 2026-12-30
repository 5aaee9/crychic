// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"container/list"
	"context"
	"os"
	"strings"
	"sync"
	"time"

	"crychic/internal/matrix/media"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/mediacodec"
	"crychic/internal/state"
)

// inlineImageMaxEdge bounds timeline pictures. Attachment tiles and the
// lightbox reuse these pixels while their own size loads.
const inlineImageMaxEdge = media.InlineImageMaxEdge

type mediaRequest struct {
	mgr *media.Manager
	ref media.Ref
}

// A resource keeps its last result across ref and account changes.
type fetchedMedia struct {
	request mediaRequest
	media   *media.Image
}

const (
	maxMediaAutoRetries    = 3
	minMediaAutoRetryDelay = 250 * time.Millisecond
)

// mediaHandle tracks one picture through the shared media cache: the cached
// picture at once on the first frame, else a fetch.
type mediaHandle struct {
	a           *App
	svc         func() *matrix.Service
	ref         func() media.Ref
	fallback    func() media.Ref
	res         *core.Resource[fetchedMedia]
	autoRetries int
	// progress is the running fetch's bytes so far, of total when known.
	progress *core.Signal[mediaProgress]
}

type mediaProgress struct{ done, total int64 }

func (a *App) mediaManager() *media.Manager {
	if a.mediaMgrFn != nil {
		return a.mediaMgrFn()
	}
	if a.matrix != nil {
		return a.matrix.Media()
	}
	return nil
}

func (h *mediaHandle) mediaManager() *media.Manager {
	if h.svc != nil {
		if s := h.svc(); s != nil {
			return s.Media()
		}
		return nil
	}
	_ = h.a.trackedAccountKey()
	return h.a.mediaManager()
}

func (h *mediaHandle) request() mediaRequest {
	return mediaRequest{mgr: h.mediaManager(), ref: h.ref()}
}

// trackMedia tracks the picture ref names. fallback, when set, names an
// already-cached picture good enough to show instead, so ref is not fetched
// while it is cached.
func (a *App) trackMedia(cx *core.Scope, ref, fallback func() media.Ref) *mediaHandle {
	return a.trackMediaFor(cx, nil, ref, fallback)
}

func (a *App) trackMediaFor(cx *core.Scope, svc func() *matrix.Service, ref, fallback func() media.Ref) *mediaHandle {
	h := &mediaHandle{a: a, svc: svc, ref: ref, fallback: fallback, progress: core.NewSignal(cx, mediaProgress{})}
	h.res = core.NewResource(
		cx,
		func() (mediaRequest, bool) {
			r := h.request()
			if r.ref.MXC == "" || r.mgr == nil || a.vectors.ready(h.cached(r)) {
				return mediaRequest{}, false
			}
			return r, true
		},
		func(ctx context.Context, r mediaRequest, _ core.ResourceInfo) (fetchedMedia, error) {
			progress := func(done, total int64) {
				cx.Post(func() {
					if ctx.Err() == nil && h.request() == r {
						h.progress.Set(mediaProgress{done, total})
					}
				})
			}
			progress(0, 0)
			mi, err := r.mgr.FetchWithProgress(ctx, r.ref, progress)
			if err == nil && mi != nil && mi.SVG != nil {
				a.vectors.parse(mi)
			}
			return fetchedMedia{request: r, media: mi}, err
		},
	)
	if a.mediaRetryGen != nil {
		lastGen := a.mediaRetryGen.GetUntracked()
		cx.Effect(func() {
			gen := a.mediaRetryGen.Get()
			if gen == lastGen {
				return
			}
			lastGen = gen
			if h.Failed() {
				h.autoRetries = 0
				h.res.Refetch()
			}
		})
	}
	lastRequest := core.Untracked(cx, h.request)
	cx.Effect(func() {
		cur := h.request()
		if cur != lastRequest {
			lastRequest = cur
			h.autoRetries = 0
		}
	})
	retry := newScopeTimer(cx)
	cx.Effect(func() {
		retry.Cancel()
		if h.res.Err() == nil {
			if !h.Loading() {
				h.autoRetries = 0
			}
			return
		}
		if h.Loading() || h.autoRetries >= maxMediaAutoRetries {
			return
		}
		mgr := h.mediaManager()
		if mgr == nil {
			return
		}
		delay, ok := mgr.RetryAfter(h.ref())
		if !ok {
			return
		}
		if delay < minMediaAutoRetryDelay {
			delay = minMediaAutoRetryDelay
		}
		h.autoRetries++
		retry.After(delay, func() {
			if h.Failed() {
				h.res.Refetch()
			}
		})
	})
	return h
}

func (h *mediaHandle) cached(r mediaRequest) *media.Image {
	if r.mgr == nil {
		return nil
	}
	if mi := r.mgr.Peek(r.ref); mi != nil {
		return mi
	}
	if h.fallback != nil {
		return r.mgr.Peek(h.fallback())
	}
	return nil
}

// Current returns the picture to show, or nil while there is none.
func (h *mediaHandle) Current() *media.Image {
	r := h.request()
	if mi := h.cached(r); h.a.vectors.ready(mi) {
		return mi
	}
	if got, ok := h.res.Get(); ok && got.media != nil && got.request == r {
		return got.media
	}
	return nil
}

// Loading reports whether the picture is being fetched.
func (h *mediaHandle) Loading() bool { return h.res.Loading() }

// mediaFailedIcon marks a picture whose fetch failed.
func (a *App) mediaFailedIcon(size core.Points) func(*core.Scope) core.Node {
	return a.mediaFailedIconFunc(func() core.Points { return size })
}

func (a *App) mediaFailedIconFunc(size func() core.Points) func(*core.Scope) core.Node {
	return func(cx *core.Scope) core.Node {
		return core.Icon{
			SVG:       lucide.ImageOff(),
			LabelFunc: func() string { return locales.ModalImageFailed(cx) },
			StyleFunc: func() core.Style { return core.Style{FontSize: size(), Color: a.roles().TextFaint} },
		}
	}
}

// LoadingRing shows the fetch's progress, spinning until its size is known.
func (h *mediaHandle) LoadingRing(size, lineWidth core.Points, tint func() core.Color) core.Node {
	return h.a.mediaProgressRing(h.progress.Get, size, lineWidth, tint)
}

func (a *App) mediaProgressRing(progress func() mediaProgress, size, lineWidth core.Points, tint func() core.Color) core.Node {
	return nsui.ProgressRing{
		Value: func() float32 {
			p := progress()
			if p.total <= 0 {
				return 0
			}
			return min(100, float32(p.done)*100/float32(p.total))
		},
		Indeterminate: func() bool { return progress().total <= 0 },
		Size:          size,
		LineWidth:     lineWidth,
		Tint:          tint,
	}
}

// mediaViewSpec says how a picture is drawn.
type mediaViewSpec struct {
	Fit   core.ResizeMode
	Style core.Style
	// Backdrop, when it reports true, draws an SVG picture on a light board
	// in dark ink: documents are mostly drawn for white paper and vanish on
	// a dark theme. Without it an SVG draws on what is behind it, and
	// currentColor follows the theme's text.
	Backdrop func() bool
	// Loading shows while the picture is fetched; Placeholder shows when
	// there is no picture and, without Loading, while it is fetched.
	// Failed, when set, replaces Placeholder once the fetch has failed.
	Loading     func(*core.Scope) core.Node
	Placeholder func(*core.Scope) core.Node
	Failed      func(*core.Scope) core.Node
}

const (
	indicatorDelay      = 150 * time.Millisecond
	pictureFadeDuration = 180 * time.Millisecond
)

func delayedIndicator(cx *core.Scope, pending func() bool) func() bool {
	visible := core.NewSignal(cx, false)
	timer := newScopeTimer(cx)
	cx.Effect(func() {
		timer.Cancel()
		visible.Set(false)
		if pending() {
			timer.After(indicatorDelay, func() { visible.Set(true) })
		}
	})
	return visible.Get
}

// Failed reports whether the last fetch failed and none is running.
func (h *mediaHandle) Failed() bool { return h.res.Err() != nil && !h.Loading() }

// Retry clears any negative-cache backoff for the current ref and fetches it
// again immediately.
func (h *mediaHandle) Retry() {
	if h == nil || h.Loading() {
		return
	}
	if mgr := h.mediaManager(); mgr != nil {
		mgr.ClearFailure(h.ref())
	}
	h.autoRetries = 0
	h.res.Refetch()
}

// Shown reports whether View draws a picture, for a placeholder kept
// mounted beside it to hide.
func (h *mediaHandle) Shown() bool {
	raster, vector := h.a.pictureParts(h.Current)
	return raster() != nil || vector() != nil
}

// View draws the tracked picture as spec says.
func (h *mediaHandle) View(spec mediaViewSpec) core.Node {
	empty := spec.Placeholder
	if spec.Failed != nil {
		placeholder := empty
		empty = func(*core.Scope) core.Node {
			return core.Show{When: h.Failed, Then: spec.Failed, Else: placeholder}
		}
	}
	if spec.Loading != nil {
		placeholder := empty
		empty = func(cx *core.Scope) core.Node {
			return core.Show{When: delayedIndicator(cx, h.Loading), Then: spec.Loading, Else: placeholder}
		}
	}
	return h.a.pictureView(h.Current, spec, empty)
}

// pictureView draws the picture current returns, or empty while there is
// none: an SVG drawn to pixels at its box's size (vectorPixelsView), anything
// else as an image. Only the lightbox draws SVG as vectors, for zooming.
//
// The image stays mounted, hidden while there is no bitmap to show, so a
// list cell reused for another picture updates it in place instead of
// building it again.
func (a *App) pictureView(current func() *media.Image, spec mediaViewSpec, empty func(*core.Scope) core.Node) core.Node {
	raster, vector := a.pictureParts(current)
	image := core.Func(func(cx *core.Scope) core.Node {
		// Until the picture decodes, its box shows a faint fill in place,
		// as GTK's pictures do while loading.
		loaded := core.NewSignal(cx, false)
		showFill := delayedIndicator(cx, func() bool { return raster() != nil && !loaded.Get() })

		// Smoothly fade in images that arrive asynchronously (nil -> non-nil),
		// while keeping already-cached images (e.g. recycled list cells) instant.
		// Memoize the boolean presence so replacing a raster (e.g. thumbnail ->
		// animated sticker or link preview update) never re-runs the effect or
		// stops an in-flight fade.
		hasRaster := core.NewMemo(cx, func() bool { return raster() != nil })
		opacity := core.NewAnimatedValue(cx, 1)
		animStyle := &core.AnimatedStyle{Opacity: opacity}
		firstRun := true

		cx.Effect(func() {
			has := hasRaster.Get()
			cx.Untrack(func() {
				if firstRun {
					firstRun = false
					if !has {
						opacity.Set(0)
					}
					return
				}
				if !has {
					opacity.Set(0)
					return
				}
				if cx.Env().ReduceMotion() {
					opacity.Set(1)
					return
				}
				opacity.Set(0)
				cx.StartAnimation(core.Timing(opacity, 1, core.TimingConfig{
					Duration: pictureFadeDuration,
					Easing:   core.BezierEasing(core.EaseOut),
				}), nil)
			})
		})

		return core.Image{
			SourceFunc: func() core.ImageSource { return mediaImageSource(raster()) },
			// A still picture's bytes may hold an animation it does not play.
			StillFunc:  func() bool { mi := raster(); return mi != nil && mi.Still != nil },
			ResizeMode: spec.Fit,
			StyleFunc: func() core.Style {
				st := spec.Style
				if raster() == nil {
					st.Display = core.DisplayNone
				} else {
					if showFill() && st.Background == 0 {
						st.Background = a.roles().Hover
					}
					if st.Animated == nil {
						st.Animated = animStyle
					}
				}
				return st
			},
			OnLoadStart: func() { loaded.Set(false) },
			OnLoad:      func(core.Size) { loaded.Set(true) },
		}
	})
	nodes := core.Group{
		image,
		core.Show{
			When: func() bool { return vector() != nil },
			Then: func(cx *core.Scope) core.Node { return a.vectorPixelsView(cx, current, vector, spec) },
		},
	}
	if empty != nil {
		nodes = append(nodes, core.Show{When: func() bool { return raster() == nil && vector() == nil }, Then: empty})
	}
	return nodes
}

// pictureParts splits the picture current returns into the bitmap an image
// shows and the parsed SVG drawn to pixels; neither while an SVG is unparsed.
func (a *App) pictureParts(current func() *media.Image) (raster func() *media.Image, vector func() *core.SVG) {
	raster = func() *media.Image {
		if mi := current(); mi != nil && mi.SVG == nil {
			return mi
		}
		return nil
	}
	vector = func() *core.SVG {
		mi := current()
		if mi == nil || mi.SVG == nil {
			return nil
		}
		doc, _ := a.vectors.peek(mi)
		return doc
	}
	return raster, vector
}

// Colors of the board SVG pictures with a backdrop draw on: Catppuccin
// Latte's base and text, whichever theme is shown.
var (
	vectorBoard = core.RGB(0xeff1f5)
	vectorInk   = core.RGB(0x4c4f69)
)

// vectorView draws doc fitted to spec.Style's box: within it for Contain,
// covering it for Cover.
func (a *App) vectorView(doc func() *core.SVG, spec mediaViewSpec) core.Node {
	backdrop := func() bool { return spec.Backdrop != nil && spec.Backdrop() }
	ink := func() core.Color {
		if backdrop() {
			return vectorInk
		}
		return a.roles().Text
	}
	style := func() core.Style {
		st := spec.Style
		st.Color = ink()
		if backdrop() {
			st.Background = vectorBoard
		}
		return st
	}
	if spec.Fit != core.Cover {
		return core.SVGView{SVGFunc: doc, StyleFunc: style}
	}
	return core.Canvas{
		StyleFunc: style,
		Draw: func(d *core.Drawing, size core.Size) {
			svg := doc()
			w, h := float32(size.Width), float32(size.Height)
			x, y, dw, dh := float32(0), float32(0), w, h
			if sw, sh := svg.Size(); sw > 0 && sh > 0 {
				scale := max(w/float32(sw), h/float32(sh))
				dw, dh = float32(sw)*scale, float32(sh)*scale
				x, y = (w-dw)/2, (h-dh)/2
			}
			d.Save().BeginPath().Rect(0, 0, w, h).Clip()
			d.SetFillColor(ink()).DrawSVGIn(svg, x, y, dw, dh)
			d.Restore()
		},
	}
}

func mediaImageSource(mi *media.Image) core.ImageSource {
	switch {
	case mi == nil:
		return core.ImageSource{}
	case len(mi.Animated) > 0:
		return core.ImageSource{Data: mi.Animated}
	case len(mi.Still) > 0:
		return core.ImageSource{Data: mi.Still}
	case mi.RGBA != nil:
		return core.ImageSource{Pixels: mi.RGBA, Version: 1, Frozen: true}
	}
	return core.ImageSource{}
}

// fillBox is the style of a picture filling its container.
var fillBox = core.Style{Width: core.Pct(100), Height: core.Pct(100)}

// maxVectorDocs bounds the parsed SVG documents kept for display.
const maxVectorDocs = 128

// mediaState holds what pictures share across views.
type mediaState struct {
	vectors vectorDocs
	rasters vectorRasters
}

func (m *mediaState) clear() {
	m.vectors.clear()
	m.rasters.clear()
}

// vectorDocs keeps the parsed documents of SVG pictures, keyed by the
// picture holding the source, so each parses once and off the UI thread.
type vectorDocs struct {
	mu    sync.Mutex
	order list.List
	docs  map[*media.Image]*list.Element
}

type vectorDoc struct {
	media *media.Image
	svg   *core.SVG // nil when the document does not parse
}

func (v *vectorDocs) clear() {
	v.mu.Lock()
	v.order.Init()
	clear(v.docs)
	v.mu.Unlock()
}

// peek returns mi's parsed document and whether mi was parsed at all.
func (v *vectorDocs) peek(mi *media.Image) (*core.SVG, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	el, ok := v.docs[mi]
	if !ok {
		return nil, false
	}
	v.order.MoveToFront(el)
	doc, ok := el.Value.(*vectorDoc)
	if !ok {
		return nil, false
	}
	return doc.svg, true
}

// ready reports whether mi can be drawn now: a bitmap or animation, or an
// SVG already parsed.
func (v *vectorDocs) ready(mi *media.Image) bool {
	if mi == nil {
		return false
	}
	if mi.SVG == nil {
		return true
	}
	_, ok := v.peek(mi)
	return ok
}

// parse returns mi's parsed document, parsing it unless that was done
// before. It blocks, so callers run it off the UI thread.
func (v *vectorDocs) parse(mi *media.Image) *core.SVG {
	if doc, ok := v.peek(mi); ok {
		return doc
	}
	doc := parseVector(mi.SVG)
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.docs == nil {
		v.docs = make(map[*media.Image]*list.Element)
	}
	if _, ok := v.docs[mi]; !ok {
		v.docs[mi] = v.order.PushFront(&vectorDoc{media: mi, svg: doc})
	}
	for v.order.Len() > maxVectorDocs {
		if old, ok := v.order.Remove(v.order.Back()).(*vectorDoc); ok {
			delete(v.docs, old.media)
		}
	}
	return doc
}

// parseVector parses an SVG document from the network. A document the
// parser cannot handle shows as a missing picture rather than taking the
// app down.
func parseVector(src []byte) (doc *core.SVG) {
	defer func() {
		if recover() != nil {
			doc = nil
		}
	}()
	doc, err := core.ParseSVG(src)
	if err != nil {
		return nil
	}
	return doc
}

// copyImageFromMessage copies a timeline image or sticker message to the
// system clipboard, fetching the original bytes from cache or homeserver
// without saving to the user's Downloads folder.
func (a *App) copyImageFromMessage(cx *core.Scope, m *state.Message) {
	if m == nil || m.MediaMXC == "" {
		return
	}
	a.copyImageToClipboard(cx, "", m.MediaMXC, m.MediaFile, m.MediaMime, nil, nil)
}

// copyImageToClipboard puts either a local file or a Matrix MXC image onto
// the system clipboard. PNG/JPEG bytes are copied directly; other raster
// formats (e.g. WebP, GIF) are encoded to PNG for universal clipboard support.
func (a *App) copyImageToClipboard(
	cx *core.Scope,
	localPath string,
	mxc id.ContentURIString,
	encFile *event.EncryptedFileInfo,
	mimeHint string,
	onStart func(),
	acceptResult func() bool,
) {
	if localPath == "" && (mxc == "" || a.matrix == nil) {
		return
	}
	if onStart != nil {
		onStart()
	}
	svc := a.matrix
	go func() {
		var (
			raw  []byte
			mime string
			err  error
		)
		if localPath != "" {
			raw, err = os.ReadFile(localPath)
			mime = mimeHint
		} else {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			raw, mime, err = svc.Media().FetchOriginalBytes(ctx, mxc, encFile)
			if mime == "" {
				mime = mimeHint
			}
		}

		var (
			imgBytes []byte
			isSVG    bool
		)
		if err == nil {
			imgBytes, isSVG, err = normalizeClipboardImageBytes(raw, mime)
		}

		cx.Post(func() {
			if acceptResult != nil && !acceptResult() {
				return
			}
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
		})
	}()
}

func normalizeClipboardImageBytes(raw []byte, mime string) (data []byte, isSVG bool, err error) {
	if len(raw) == 0 {
		return nil, false, os.ErrInvalid
	}
	// PNG and JPEG are supported natively by all desktop clipboards.
	switch mediacodec.SniffMIME(raw[:min(len(raw), mediacodec.SniffBytes)]) {
	case "image/png", "image/jpeg":
		return raw, false, nil
	case mediacodec.SVGMIME:
		return raw, true, nil
	}
	if strings.Contains(strings.ToLower(mime), "svg") {
		return raw, true, nil
	}
	rgba, decErr := mediacodec.Decode(context.Background(), raw, 0)
	if decErr != nil {
		return nil, false, decErr
	}
	data, _, encErr := mediacodec.Encode(rgba, mediacodec.PurposeClipboard)
	if encErr != nil {
		return nil, false, encErr
	}
	return data, false, nil
}
