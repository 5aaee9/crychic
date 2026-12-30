// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"crychic/internal/cache"
	"crychic/internal/config"
	"crychic/internal/matrix/media"
	"crychic/internal/state"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"
)

const testVectorSVG = `<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20"><rect width="40" height="20"/><text x="2" y="15">Hi</text></svg>`

func TestPictureViewDrawsSVGAsPixels(t *testing.T) {
	a := &App{}
	doc := &media.Image{SVG: []byte(testVectorSVG)}
	if a.vectors.parse(doc) == nil {
		t.Fatal("parse of a valid SVG failed")
	}
	bitmap := &media.Image{RGBA: image.NewRGBA(image.Rect(0, 0, 4, 4))}
	broken := &media.Image{SVG: []byte("<svg><path d=")}
	a.vectors.parse(broken)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.initPrefs(cx)
		a.initThemeSignals(cx)
		slot := func(label string, mi *media.Image, fit core.ResizeMode, backdrop bool) core.Node {
			spec := mediaViewSpec{
				Fit:      fit,
				Style:    core.Style{Width: core.Pt(80), Height: core.Pt(40)},
				Backdrop: func() bool { return backdrop },
			}
			placeholder := func(*core.Scope) core.Node { return core.Text{Content: "missing " + label} }
			return core.View{Label: label, Children: []core.Node{
				a.pictureView(func() *media.Image { return mi }, spec, placeholder),
			}}
		}
		return core.View{Children: []core.Node{
			slot("contain", doc, core.Contain, true),
			slot("cover", doc, core.Cover, false),
			slot("bitmap", bitmap, core.Contain, true),
			slot("broken", broken, core.Contain, true),
		}}
	}, nsgotest.Size(400, 300))

	only := func(label string) *nsgotest.View {
		var shown []*nsgotest.View
		for _, c := range app.Find("label:" + label).Children {
			if c.Frame.Size.Width > 0 {
				shown = append(shown, c)
			}
		}
		if len(shown) != 1 {
			t.Fatalf("%s shows %d children, want 1", label, len(shown))
		}
		return shown[0]
	}
	// An SVG shows as pixels drawn for its box: an image in a box that
	// carries the board when the picture has a backdrop, never a canvas.
	svgImage := func(label string, board bool) {
		t.Helper()
		v := only(label)
		if v.Kind == nsgotest.KindCanvas || (v.Style.Background == vectorBoard) != board {
			t.Fatalf("%s SVG = kind %v background %v, want a box (board %v)", label, v.Kind, v.Style.Background, board)
		}
		if len(v.Children) != 1 || v.Children[0].Kind != nsgotest.KindImage {
			t.Fatalf("%s SVG box should hold one image", label)
		}
	}
	svgImage("contain", true)
	svgImage("cover", false)
	if v := only("bitmap"); v.Kind != nsgotest.KindImage {
		t.Fatalf("bitmap = kind %v, want an image", v.Kind)
	}
	if len(app.Query("text:missing broken")) != 1 {
		t.Fatal("an SVG that does not parse did not show the placeholder")
	}
}

func TestPictureViewKeepsItsImageAcrossPictures(t *testing.T) {
	a := &App{}
	first := &media.Image{RGBA: image.NewRGBA(image.Rect(0, 0, 4, 4))}
	second := &media.Image{Still: []byte("still")}
	var current *core.Signal[*media.Image]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.initPrefs(cx)
		a.initThemeSignals(cx)
		current = core.NewSignal(cx, first)
		spec := mediaViewSpec{Style: core.Style{Width: core.Pt(40), Height: core.Pt(40)}}
		placeholder := func(*core.Scope) core.Node { return core.Text{Content: "placeholder"} }
		return core.View{Label: "cell", Children: []core.Node{a.pictureView(current.Get, spec, placeholder)}}
	}, nsgotest.Size(200, 200))

	imageView := func() *nsgotest.View {
		t.Helper()
		for _, c := range app.Find("label:cell").Children {
			if c.Kind == nsgotest.KindImage {
				return c
			}
		}
		t.Fatal("the cell has no image")
		return nil
	}
	want := imageView().ID
	current.Set(nil)
	app.Settle()
	if !app.Exists("text:placeholder") || imageView().ID != want {
		t.Fatal("a cell waiting for its picture rebuilt its image")
	}
	current.Set(second)
	app.Settle()
	if app.Exists("text:placeholder") || imageView().ID != want {
		t.Fatal("a cell given another picture rebuilt its image")
	}
	if !imageView().Image.Still {
		t.Fatal("a still picture plays its animation")
	}
}

func TestVectorDocsParseOnceAndStayBounded(t *testing.T) {
	var v vectorDocs
	broken := &media.Image{SVG: []byte("not svg")}
	if v.ready(broken) {
		t.Fatal("unparsed SVG reported ready")
	}
	if v.parse(broken) != nil || !v.ready(broken) {
		t.Fatal("a document that does not parse should be remembered as missing")
	}
	first := &media.Image{SVG: []byte(testVectorSVG)}
	v.parse(first)
	for range maxVectorDocs {
		v.parse(&media.Image{SVG: []byte(testVectorSVG)})
	}
	if _, ok := v.peek(first); ok {
		t.Fatal("the least recently used document was not evicted")
	}
	if !v.ready(&media.Image{RGBA: image.NewRGBA(image.Rect(0, 0, 1, 1))}) {
		t.Fatal("a bitmap is always ready")
	}
}

func TestVectorRasterSizes(t *testing.T) {
	if got := vectorRasterTarget(54, 54, 1.5); got != 128 {
		t.Errorf("54pt box at 1.5x = %d px, want 128 (81 rounded up to 64s)", got)
	}
	if got := vectorRasterTarget(5000, 10, 2); got != vectorRasterMaxSide {
		t.Errorf("huge box = %d px, want the %d cap", got, vectorRasterMaxSide)
	}
	if got := vectorRasterTarget(0, 0, 2); got != 0 {
		t.Errorf("empty box = %d px, want 0", got)
	}
	doc := core.MustParseSVG([]byte(testVectorSVG)) // 40 × 20
	if w, h := vectorRasterSize(doc, vectorRasterKey{target: 128}); w != 128 || h != 64 {
		t.Errorf("contain = %d×%d, want 128×64", w, h)
	}
	if w, h := vectorRasterSize(doc, vectorRasterKey{target: 128, cover: true}); w != 256 || h != 128 {
		t.Errorf("cover = %d×%d, want 256×128", w, h)
	}

	var r vectorRasters
	k := vectorRasterKey{media: &media.Image{}, target: 64}
	img, err := r.rasterize(doc, k)
	if err != nil || img.Rect.Dx() != 64 || img.Rect.Dy() != 32 {
		t.Fatalf("rasterize = %v, %v; want a 64×32 bitmap", img, err)
	}
	if again, _ := r.rasterize(doc, k); again != img {
		t.Fatal("the same picture and size should reuse its bitmap")
	}
}

func TestDelayedIndicatorRestartsOnRoomSwitch(t *testing.T) {
	var room *core.Signal[string]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		room = core.NewSignal(cx, "first")
		visible := delayedIndicator(cx, func() bool { return room.Get() != "" })
		return core.Show{When: visible, Then: func(*core.Scope) core.Node { return core.Text{Content: "loading"} }}
	})
	app.Advance(100 * time.Millisecond)
	room.Set("second")
	app.Advance(100 * time.Millisecond)
	if app.Exists("text:loading") {
		t.Fatal("previous room timer survived switch")
	}
	app.Advance(50 * time.Millisecond)
	if !app.Exists("text:loading") {
		t.Fatal("slow load has no indicator")
	}
	room.Set("")
	app.Advance(indicatorDelay)
	if app.Exists("text:loading") {
		t.Fatal("indicator survived completion")
	}
}

func testMediaSession(baseURL string) media.Session {
	return media.ReadOnlySession(baseURL, "token")
}

func encodeUITestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, color.RGBA{R: 0x33, G: 0x66, B: 0x99, A: 0xff})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func waitUntilUI(t *testing.T, app *nsgotest.App, step time.Duration, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		app.Settle()
		if cond() {
			return
		}
		app.Advance(step)
		time.Sleep(5 * time.Millisecond)
	}
	app.Settle()
	if !cond() {
		t.Fatal("condition not met before timeout")
	}
}

func TestFailedInlineMediaPressRetriesInPlaceInsteadOfLightbox(t *testing.T) {
	pngBytes := encodeUITestPNG(t, 8, 8)
	var status atomic.Int32
	status.Store(http.StatusNotFound)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if code := int(status.Load()); code != http.StatusOK {
			w.WriteHeader(code)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}))
	defer srv.Close()

	mm := media.New(testMediaSession(srv.URL), nil)
	rid := id.RoomID("!media-retry:example.org")
	msg := &state.Message{
		EventID:    "$img-retry",
		RoomID:     rid,
		MsgType:    "m.image",
		MediaMXC:   "mxc://example.org/click-retry",
		MediaMime:  "image/png",
		MediaWidth: 80, MediaHeight: 80,
		Body:       "photo.png",
		Sender:     "@alice:example.org",
		SenderName: "Alice",
		Timestamp:  time.Now(),
	}
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Room"}
		s.Timelines[rid] = []*state.Message{msg}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.mediaMgrFn = func() *media.Manager { return mm }
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))

	waitUntilUI(t, app, 20*time.Millisecond, 3*time.Second, func() bool {
		return len(app.Query("label:Retry")) == 1
	})
	if a.lightbox.GetUntracked() != nil {
		t.Fatal("lightbox should stay closed before pressing")
	}

	// Pressing failed inline media retries in place instead of opening lightbox.
	status.Store(http.StatusOK)
	app.Press("id:message-media")
	app.Settle()
	if a.lightbox.GetUntracked() != nil {
		t.Fatal("pressing failed media opened lightbox instead of retrying thumbnail")
	}
	waitUntilUI(t, app, 20*time.Millisecond, 3*time.Second, func() bool {
		return mm.Peek(media.MessageMediaRef(msg, inlineImageMaxEdge)) != nil && len(app.Query("label:Retry")) == 0
	})

	// Once loaded, pressing the image opens the lightbox normally.
	app.Press("id:message-media")
	app.Settle()
	if a.lightbox.GetUntracked() == nil {
		t.Fatal("pressing loaded media did not open lightbox")
	}
}

func TestMediaHandleSwitchAccountDuringDownload(t *testing.T) {
	data := encodeUITestPNG(t, 8, 8)
	aliceDone, finishAlice := context.WithCancel(t.Context())
	aliceServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		_, _ = w.Write(data[:len(data)/2])
		_ = http.NewResponseController(w).Flush()
		<-aliceDone.Done()
		_, _ = w.Write(data[len(data)/2:])
	}))
	defer aliceServer.Close()
	defer finishAlice()

	bobDone, finishBob := context.WithCancel(t.Context())
	var requested atomic.Bool
	bobServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requested.Store(true)
		<-bobDone.Done()
		w.WriteHeader(http.StatusForbidden)
	}))
	defer bobServer.Close()
	defer finishBob()

	ref := media.Ref{MXC: "mxc://example.org/photo", MIME: "image/png", Use: media.Inline, Size: inlineImageMaxEdge}
	alice := media.New(testMediaSession(aliceServer.URL), nil)
	bob := media.New(testMediaSession(bobServer.URL), nil)
	var active *core.Signal[*media.Manager]
	var handle *mediaHandle
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		active = core.NewSignal(cx, alice)
		a := &App{}
		a.initPrefs(cx)
		a.initThemeSignals(cx)
		a.mediaMgrFn = active.Get
		handle = a.trackMedia(cx, func() media.Ref { return ref }, nil)
		return handle.View(mediaViewSpec{
			Style:   core.Style{Width: core.Pt(40), Height: core.Pt(40)},
			Loading: func(*core.Scope) core.Node { return handle.LoadingRing(24, 2, nil) },
		})
	})
	waitUntilUI(t, app, 20*time.Millisecond, 3*time.Second, func() bool {
		bars := app.Query("role:progressbar")
		return len(bars) == 1 && bars[0].Props.Value.Now > 0
	})

	// Both accounts see the same MXC, but only Alice can download it.
	active.Set(bob)
	app.Settle()
	finishAlice()
	waitUntilUI(t, app, 20*time.Millisecond, 3*time.Second, func() bool {
		return requested.Load() || !handle.Loading()
	})
	if !requested.Load() || handle.Current() != nil {
		t.Fatal("Alice's download satisfied Bob's request for the same image")
	}
	app.Advance(time.Second)
	if bar := app.Find("role:progressbar"); bar.Props.Value.Now != 0 {
		t.Fatalf("Bob has received no bytes, but progress is %v%%", bar.Props.Value.Now)
	}
	finishBob()
	waitUntilUI(t, app, 20*time.Millisecond, 3*time.Second, func() bool { return !handle.Loading() })
	if !handle.Failed() || handle.Current() != nil {
		t.Fatal("Bob's denied request showed Alice's image")
	}
}

func TestMediaHandleAutoRetriesTransientFailure(t *testing.T) {
	pngBytes := encodeUITestPNG(t, 8, 8)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}))
	defer srv.Close()

	mm := media.New(testMediaSession(srv.URL), nil)
	ref := media.Ref{MXC: "mxc://example.org/auto-retry", MIME: "image/png", Use: media.Inline, Size: inlineImageMaxEdge}

	a := &App{}
	a.mediaMgrFn = func() *media.Manager { return mm }
	var handle *mediaHandle
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.initPrefs(cx)
		a.initThemeSignals(cx)
		handle = a.trackMedia(cx, func() media.Ref { return ref }, nil)
		return handle.View(mediaViewSpec{
			Style:  core.Style{Width: core.Pt(40), Height: core.Pt(40)},
			Failed: func(*core.Scope) core.Node { return core.Text{Content: "failed"} },
		})
	}, nsgotest.Size(200, 200))

	waitUntilUI(t, app, 20*time.Millisecond, 3*time.Second, func() bool {
		return handle.Failed()
	})
	// Advance real and virtual clocks together past the 2s transient backoff.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && handle.Current() == nil {
		time.Sleep(250 * time.Millisecond)
		app.Advance(250 * time.Millisecond)
		app.Settle()
	}
	if handle.Current() == nil {
		t.Fatalf("media did not auto-retry after transient 502 (hits=%d)", hits.Load())
	}
}

func TestMediaHandleHealsWhenOriginalCachesLocally(t *testing.T) {
	store, err := cache.Open(filepath.Join(t.TempDir(), "cache.db"), 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	pngBytes := encodeUITestPNG(t, 12, 12)
	var thumbHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/thumbnail/") {
			thumbHits.Add(1)
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}))
	defer srv.Close()

	mm := media.New(testMediaSession(srv.URL), store)
	mxc := id.ContentURIString("mxc://example.org/heal-ui")
	inlineRef := media.Ref{MXC: mxc, MIME: "image/png", Use: media.Inline, Size: inlineImageMaxEdge}

	st := state.NewStore()
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.mediaMgrFn = func() *media.Manager { return mm }
	mm.SetOnRetryAvailable(a.NotifyStateChanged)
	var handle *mediaHandle
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.scopeMu.Lock()
		a.rootCx = cx
		a.scopeMu.Unlock()
		a.initPrefs(cx)
		a.initThemeSignals(cx)
		a.mediaRetryGen = core.NewSignal(cx, uint64(0))
		a.rev = core.NewSignal(cx, uint64(1))
		handle = a.trackMedia(cx, func() media.Ref { return inlineRef }, nil)
		return handle.View(mediaViewSpec{
			Style:  core.Style{Width: core.Pt(40), Height: core.Pt(40)},
			Failed: func(*core.Scope) core.Node { return core.Text{Content: "failed"} },
		})
	}, nsgotest.Size(200, 200))

	waitUntilUI(t, app, 20*time.Millisecond, 3*time.Second, func() bool {
		return handle.Failed()
	})
	if _, err := mm.Fetch(context.Background(), media.Ref{MXC: mxc, MIME: "image/png", Use: media.Original}); err != nil {
		t.Fatalf("Original fetch failed: %v", err)
	}
	waitUntilUI(t, app, 20*time.Millisecond, 3*time.Second, func() bool {
		return handle.Current() != nil
	})
	if thumbHits.Load() != 1 {
		t.Fatalf("thumbHits = %d, want 1 (healed from local original cache)", thumbHits.Load())
	}
}
