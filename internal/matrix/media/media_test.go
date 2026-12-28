// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json/v2"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"crychic/internal/netproxy"

	"github.com/nsgo-dev/nsgo-media/mediafile"
	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/cache"
	"crychic/internal/mediacodec"
)

func makeTestGIF(t *testing.T, frames int) []byte {
	t.Helper()
	pal := color.Palette{color.Black, color.White}
	g := &gif.GIF{}
	for i := 0; i < frames; i++ {
		img := image.NewPaletted(image.Rect(0, 0, 2, 2), pal)
		img.SetColorIndex(0, 0, uint8(i%2))
		g.Image = append(g.Image, img)
		g.Delay = append(g.Delay, 10)
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		t.Fatalf("gif.EncodeAll: %v", err)
	}
	return buf.Bytes()
}

func TestMediaManagerPeekAnimatedAndStatic(t *testing.T) {
	t.Parallel()
	mm := New(nil, nil)
	mxc := id.ContentURIString("mxc://example.org/anim1")
	raw := makeTestGIF(t, 2)
	mm.storeMem(mediaMemKey(mxc, 64), &Image{Animated: raw})

	got := mm.Peek(Ref{MXC: mxc, Use: Emoji, Size: 64})
	if got == nil || !bytes.Equal(got.Animated, raw) || got.RGBA != nil {
		t.Fatalf("Peek = %+v, want animated bytes", got)
	}
}

// newServedMediaManager returns a logged-in Manager whose homeserver is
// handler.
// fakeMediaSession is a Session backed by a plain mautrix client,
// standing in for the hicli-backed session in media tests.
type fakeMediaSession struct {
	cli *mautrix.Client
}

func (f *fakeMediaSession) Session() (baseURL, token string, ok bool) {
	if f.cli == nil || f.cli.HomeserverURL == nil || f.cli.AccessToken == "" {
		return "", "", false
	}
	return f.cli.HomeserverURL.String(), f.cli.AccessToken, true
}

func (f *fakeMediaSession) UploadMedia(ctx context.Context, req *mautrix.ReqUploadMedia) (*mautrix.RespMediaUpload, error) {
	return f.cli.UploadMedia(ctx, *req)
}

func newServedMediaManager(t *testing.T, handler http.HandlerFunc) *Manager {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	cli, err := mautrix.NewClient(srv.URL, "@me:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}
	return NewWithRouter(&fakeMediaSession{cli: cli}, nil, netproxy.NewRouter(netproxy.WithGetenv(func(string) string { return "" }), netproxy.WithSystemDetector(func(context.Context) netproxy.SystemProxy { return netproxy.SystemProxy{} })))
}

func TestUploadMediaSerializesIsAnimated(t *testing.T) {
	t.Parallel()
	mm := newServedMediaManager(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = w.Write([]byte(`{"content_uri":"mxc://example.org/u"}`))
	})
	upload := func(name string, data []byte) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		up, err := mm.UploadMedia(context.Background(), path, name, "", false, nil)
		if err != nil {
			t.Fatal(err)
		}
		out, err := json.Marshal(&event.Content{Parsed: up.Content, Raw: up.Extra})
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	if out := upload("still.png", encodeTestPNG(t, 4, 4)); !strings.Contains(out, `"is_animated":false`) || !strings.Contains(out, `"mimetype":"image/png"`) {
		t.Fatalf("static image content = %s, want info with is_animated false", out)
	}
	if out := upload("anim.gif", makeTestGIF(t, 2)); !strings.Contains(out, `"is_animated":true`) {
		t.Fatalf("animated image content = %s, want is_animated true", out)
	}
}

func TestUploadVideoCarriesThumbnail(t *testing.T) {
	t.Parallel()
	mm := newServedMediaManager(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = w.Write([]byte(`{"content_uri":"mxc://example.org/u"}`))
	})
	path := filepath.Join(t.TempDir(), "clip.webm")
	video, err := mediafile.CreateVideo(path, mediafile.VideoConfig{Video: mediafile.VideoStream{
		Width: 640, Height: 1280, RateNum: 10, Encoder: "libvpx-vp9",
	}})
	if err != nil {
		t.Fatal(err)
	}
	frame := image.NewRGBA(image.Rect(0, 0, 640, 1280))
	for i := range frame.Pix {
		frame.Pix[i] = 0xff
	}
	if err := errors.Join(video.WriteVideo(frame), video.WriteVideo(frame), video.Close()); err != nil {
		t.Fatal(err)
	}
	for _, encrypt := range []bool{false, true} {
		up, err := mm.UploadMedia(context.Background(), path, "clip.webm", "", encrypt, nil)
		if err != nil {
			t.Fatal(err)
		}
		info := up.Content.Info
		if info.Width != 640 || info.Height != 1280 || info.Duration != 200 {
			t.Errorf("encrypt=%v: info is %dx%d of %d ms, want 640x1280 of 200 ms", encrypt, info.Width, info.Height, info.Duration)
		}
		if th := info.ThumbnailInfo; th == nil || th.Width != 400 || th.Height != 800 || th.MimeType != "image/jpeg" {
			t.Errorf("encrypt=%v: thumbnail is %+v, want a 400x800 JPEG", encrypt, th)
		}
	}
}

// TestUploadVideoParallelThumbnailAndPhases is not parallel: it replaces extractVideoFrame.
func TestUploadVideoParallelThumbnailAndPhases(t *testing.T) {
	saved := extractVideoFrame
	t.Cleanup(func() { extractVideoFrame = saved })

	makeStubVideo := func(t *testing.T) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "clip.mp4")
		if err := os.WriteFile(path, bytes.Repeat([]byte("v"), 64<<10), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	stubFrame := func() mediacodec.VideoFrame {
		img := image.NewRGBA(image.Rect(0, 0, 320, 180))
		for i := range img.Pix {
			img.Pix[i] = 0xff
		}
		return mediacodec.VideoFrame{Image: img, Width: 1920, Height: 1080, Duration: 3 * time.Second}
	}

	t.Run("slow thumbnail reports thumbnailing after main upload", func(t *testing.T) {
		mainUploaded := make(chan struct{})
		var uploads atomic.Int32
		mm := newServedMediaManager(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			n := uploads.Add(1)
			if n == 1 {
				close(mainUploaded)
			}
			_, _ = fmt.Fprintf(w, `{"content_uri":"mxc://example.org/u%d"}`, n)
		})
		thumbnailingSeen := make(chan struct{})
		var thumbOnce sync.Once
		extractVideoFrame = func(ctx context.Context, _ string, _ int) (mediacodec.VideoFrame, error) {
			select {
			case <-mainUploaded:
			case <-ctx.Done():
				return mediacodec.VideoFrame{}, ctx.Err()
			}
			select {
			case <-thumbnailingSeen:
			case <-ctx.Done():
				return mediacodec.VideoFrame{}, ctx.Err()
			}
			return stubFrame(), nil
		}

		var mu sync.Mutex
		var phases []UploadPhase
		var preview *Image
		up, err := mm.UploadMedia(context.Background(), makeStubVideo(t), "clip.mp4", "video/mp4", false, func(p UploadProgress) {
			mu.Lock()
			if len(phases) == 0 || phases[len(phases)-1] != p.Phase {
				phases = append(phases, p.Phase)
			}
			if p.Thumbnail != nil {
				preview = p.Thumbnail
			}
			mu.Unlock()
			if p.Phase == UploadThumbnailing {
				thumbOnce.Do(func() { close(thumbnailingSeen) })
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		wantPhases := []UploadPhase{UploadPreparing, UploadUploading, UploadThumbnailing, UploadFinishing}
		if len(phases) != len(wantPhases) {
			t.Fatalf("phases = %v, want %v", phases, wantPhases)
		}
		for i := range wantPhases {
			if phases[i] != wantPhases[i] {
				t.Fatalf("phases = %v, want %v", phases, wantPhases)
			}
		}
		if preview == nil || preview.RGBA == nil || max(preview.RGBA.Bounds().Dx(), preview.RGBA.Bounds().Dy()) > uploadPreviewEdge {
			t.Fatalf("preview = %+v, want RGBA fitted within %d", preview, uploadPreviewEdge)
		}
		if up.Content.Info.Width != 1920 || up.Content.Info.Height != 1080 || up.Content.Info.Duration != 3000 || up.Content.Info.ThumbnailInfo == nil {
			t.Fatalf("info = %+v, want dimensions, duration, and thumbnail", up.Content.Info)
		}
	})

	t.Run("fast thumbnail delivers preview during upload", func(t *testing.T) {
		previewSeen := make(chan struct{})
		var previewOnce sync.Once
		var uploads atomic.Int32
		mm := newServedMediaManager(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			n := uploads.Add(1)
			if n == 1 {
				<-previewSeen
			}
			_, _ = fmt.Fprintf(w, `{"content_uri":"mxc://example.org/u%d"}`, n)
		})
		extractVideoFrame = func(context.Context, string, int) (mediacodec.VideoFrame, error) {
			return stubFrame(), nil
		}
		var previewPhase UploadPhase
		up, err := mm.UploadMedia(context.Background(), makeStubVideo(t), "clip.mp4", "video/mp4", false, func(p UploadProgress) {
			if p.Thumbnail != nil {
				previewPhase = p.Phase
				previewOnce.Do(func() { close(previewSeen) })
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		if previewPhase != UploadUploading && previewPhase != UploadPreparing {
			t.Fatalf("preview arrived in phase %v, want preparing or uploading", previewPhase)
		}
		if up.Content.Info.ThumbnailInfo == nil {
			t.Fatal("missing video thumbnail info")
		}
	})

	t.Run("early upload error cancels thumbnail", func(t *testing.T) {
		mm := newServedMediaManager(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		})
		cancelled := make(chan struct{})
		extractVideoFrame = func(ctx context.Context, _ string, _ int) (mediacodec.VideoFrame, error) {
			<-ctx.Done()
			close(cancelled)
			return mediacodec.VideoFrame{}, ctx.Err()
		}
		_, err := mm.UploadMedia(context.Background(), makeStubVideo(t), "clip.mp4", "video/mp4", false, func(UploadProgress) {})
		if err == nil {
			t.Fatal("expected upload error from 500 response")
		}
		select {
		case <-cancelled:
		default:
			t.Fatal("thumbnail extraction was not cancelled before UploadMedia returned")
		}
	})
}

// TestUploadUndecodablePicture is not parallel: it replaces canDecodeImage.
func TestUploadUndecodablePicture(t *testing.T) {
	saved := canDecodeImage
	t.Cleanup(func() { canDecodeImage = saved })
	canDecodeImage = func(mime string) core.MediaSupport {
		if mime == "image/heic" {
			return core.MediaUnsupported
		}
		return core.MediaProbably
	}
	mm := newServedMediaManager(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = w.Write([]byte(`{"content_uri":"mxc://example.org/u"}`))
	})
	path := filepath.Join(t.TempDir(), "photo.heic")
	if err := os.WriteFile(path, bytes.Repeat([]byte{0xab}, 4096), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, encrypt := range []bool{false, true} {
		up, err := mm.UploadMedia(context.Background(), path, "photo.heic", "image/heic", encrypt, nil)
		if err != nil {
			t.Fatal(err)
		}
		out, err := json.Marshal(&event.Content{Parsed: up.Content, Raw: up.Extra})
		if err != nil {
			t.Fatal(err)
		}
		s := string(out)
		if !strings.Contains(s, `"msgtype":"m.image"`) || !strings.Contains(s, `"mimetype":"image/heic"`) {
			t.Errorf("encrypt=%v: content = %s, want an m.image of image/heic", encrypt, s)
		}
		for _, field := range []string{`"w":`, `"h":`, "is_animated", "thumbnail_"} {
			if strings.Contains(s, field) {
				t.Errorf("encrypt=%v: content = %s, has %s", encrypt, s, field)
			}
		}
	}
}

func encodeTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestFetchFallsBackToDownloadWhenThumbnailUnsupported(t *testing.T) {
	t.Parallel()
	raw := encodeTestPNG(t, 200, 100)
	var paths []string
	var mu sync.Mutex
	mm := newServedMediaManager(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if strings.Contains(r.URL.Path, "/thumbnail/") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write(raw)
	})

	avatar := Ref{MXC: "mxc://example.org/a", Use: Avatar, Size: 96}
	mi, err := mm.Fetch(context.Background(), avatar)
	if err != nil {
		t.Fatal(err)
	}
	if mi.Still == nil || mi.RGBA != nil {
		t.Fatalf("avatar = %d still bytes, RGBA %v; want still bytes", len(mi.Still), mi.RGBA != nil)
	}
	want := []string{"/_matrix/client/v1/media/thumbnail/example.org/a", "/_matrix/client/v1/media/download/example.org/a"}
	if strings.Join(paths, ",") != strings.Join(want, ",") {
		t.Fatalf("requests = %v, want %v", paths, want)
	}
	if mm.Peek(avatar) != mi {
		t.Fatal("Fetch did not keep the avatar in L1")
	}
}

func TestFetchMissingMediaDownloadsOnceThenBacksOff(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	mm := newServedMediaManager(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusNotFound)
	})
	ctx := context.Background()
	gone := Ref{MXC: "mxc://example.org/gone", Use: Inline, Size: 720}
	if _, err := mm.Fetch(ctx, gone); err == nil {
		t.Fatal("Fetch of missing media succeeded")
	}
	if n := requests.Load(); n != 2 {
		t.Fatalf("requests = %d, want thumbnail and download", n)
	}
	if _, err := mm.Fetch(ctx, gone); !errors.Is(err, ErrMediaBackoff) {
		t.Fatalf("second Fetch err = %v, want backoff", err)
	}
	if n := requests.Load(); n != 2 {
		t.Fatalf("requests = %d after backoff, want 2", n)
	}
}

func TestFetchUnreachableRemoteSkipsDownload(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	mm := newServedMediaManager(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	})
	if _, err := mm.Fetch(context.Background(), Ref{MXC: "mxc://down.example/x", Use: Avatar, Size: 96}); err == nil {
		t.Fatal("Fetch through an unreachable remote succeeded")
	}
	if n := requests.Load(); n != 1 {
		t.Fatalf("requests = %d, want 1 (no download after a 502 thumbnail)", n)
	}
}

func TestFetchAnimatedInlineImageSharesOneOriginalDownload(t *testing.T) {
	t.Parallel()
	raw := makeTestGIF(t, 2)
	var requests atomic.Int32
	release := make(chan struct{})
	mm := newServedMediaManager(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if !strings.Contains(r.URL.Path, "/download/") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		<-release
		_, _ = w.Write(raw)
	})

	anim := Ref{MXC: "mxc://example.org/anim", MIME: "image/gif", Use: Inline, Size: 64}
	const callers = 4
	results := make(chan *Image, callers)
	for range callers {
		go func() {
			mi, err := mm.Fetch(context.Background(), anim)
			if err != nil {
				t.Error(err)
			}
			results <- mi
		}()
	}
	close(release)
	for range callers {
		if mi := <-results; mi == nil || !bytes.Equal(mi.Animated, raw) {
			t.Fatalf("Fetch = %+v, want the animated bytes", mi)
		}
	}
	if n := requests.Load(); n != 1 {
		t.Fatalf("requests = %d, want 1 shared download", n)
	}
	if mm.Peek(anim) == nil {
		t.Fatal("Fetch did not keep the result in L1")
	}
}

func TestFetchWithProgressReportsToEverySharedCaller(t *testing.T) {
	t.Parallel()
	raw := encodeTestPNG(t, 64, 64)
	release := make(chan struct{})
	mm := newServedMediaManager(t, func(w http.ResponseWriter, r *http.Request) {
		<-release
		_, _ = w.Write(raw)
	})
	ref := Ref{MXC: "mxc://example.org/p", Use: Original}
	const callers = 2
	var last [callers]atomic.Int64
	done := make(chan error, callers)
	for i := range callers {
		go func() {
			_, err := mm.FetchWithProgress(context.Background(), ref, func(n, total int64) {
				if total == int64(len(raw)) {
					last[i].Store(n)
				}
			})
			done <- err
		}()
	}
	for deadline := time.Now().Add(5 * time.Second); ; {
		mm.mu.Lock()
		n := len(mm.watchers[ref.request().memKey])
		mm.mu.Unlock()
		if n == callers {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("watchers = %d, want %d", n, callers)
		}
		time.Sleep(time.Millisecond)
	}
	close(release)
	for range callers {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	for i := range callers {
		if got := last[i].Load(); got != int64(len(raw)) {
			t.Fatalf("caller %d last progress = %d, want %d", i, got, len(raw))
		}
	}
	if len(mm.watchers) != 0 {
		t.Fatalf("watchers left after fetch: %v", mm.watchers)
	}
}

func TestMediaRefChoosesSourceAndRetention(t *testing.T) {
	t.Parallel()
	const mxc = id.ContentURIString("mxc://example.org/p")
	tests := []struct {
		name     string
		ref      Ref
		source   mediaSource
		animated int64
		keep     bool
	}{
		{"static inline", Ref{MXC: mxc, MIME: "image/png", Use: Inline, Size: 720}, sourceThumbnailScale, 0, true},
		{"animated inline", Ref{MXC: mxc, MIME: "image/gif", Use: Inline, Size: 720}, sourceOriginal, maxAnimatedImageBytes, true},
		{"static gif per is_animated", Ref{MXC: mxc, MIME: "image/gif", Animated: new(false), Use: Inline, Size: 720}, sourceThumbnailScale, 0, true},
		{"apng per is_animated", Ref{MXC: mxc, MIME: "image/png", Animated: new(true), Use: Inline, Size: 720}, sourceOriginal, maxAnimatedImageBytes, true},
		{"encrypted inline", Ref{MXC: mxc, File: &event.EncryptedFileInfo{}, Use: Inline, Size: 720}, sourceOriginal, 0, true},
		{"emoji", Ref{MXC: mxc, MIME: "image/png", Use: Emoji, Size: 64}, sourceOriginal, maxAnimatedImageBytes, true},
		{"avatar", Ref{MXC: mxc, Use: Avatar, Size: 96}, sourceThumbnailCrop, 0, true},
		{"preview", Ref{MXC: mxc, Use: Preview, Size: 1600}, sourceThumbnailScale, 0, false},
		{"original", Ref{MXC: mxc, Use: Original}, sourceOriginal, maxViewerAnimatedBytes, false},
	}
	for _, tc := range tests {
		req := tc.ref.request()
		if req.source != tc.source || req.maxAnimated != tc.animated || req.keep != tc.keep {
			t.Errorf("%s: source=%d maxAnimated=%d keep=%v, want %d %d %v", tc.name, req.source, req.maxAnimated, req.keep, tc.source, tc.animated, tc.keep)
		}
	}

	const thumb = id.ContentURIString("mxc://example.org/t")
	enc := &event.EncryptedFileInfo{}
	withThumb := Ref{MXC: mxc, File: enc, MIME: "image/jpeg", Use: Inline, Size: 720, ThumbMXC: thumb, ThumbFile: enc}
	if req := withThumb.request(); req.mxc != thumb {
		t.Errorf("encrypted inline with a thumbnail fetches %q, want the thumbnail", req.mxc)
	}
	animated := withThumb
	animated.MIME = "image/gif"
	if req := animated.request(); req.mxc != mxc {
		t.Errorf("animated encrypted inline fetches %q, want the upload, as thumbnails drop animation", req.mxc)
	}
	preview := withThumb
	preview.Use = Preview
	if req := preview.request(); req.mxc != mxc {
		t.Errorf("encrypted preview fetches %q, want the upload", req.mxc)
	}
}

func TestMakeThumbnail(t *testing.T) {
	t.Parallel()
	// Noise, so the PNG is as large as a photo's.
	photo := image.NewRGBA(image.Rect(0, 0, 1600, 1200))
	rng := rand.New(rand.NewPCG(1, 2))
	for i := range photo.Pix {
		photo.Pix[i] = byte(rng.Uint32())
		if i%4 == 3 {
			photo.Pix[i] = 0xff
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, photo); err != nil {
		t.Fatal(err)
	}
	thumb := MakeThumbnail(buf.Bytes())
	if thumb == nil || thumb.MIME != "image/jpeg" || thumb.Width != 800 || thumb.Height != 600 {
		t.Fatalf("thumbnail of an opaque 1600x1200 photo = %+v, want an 800x600 JPEG", thumb)
	}
	if cfg, format, err := image.DecodeConfig(bytes.NewReader(thumb.Data)); err != nil || format != "jpeg" || cfg.Width != 800 {
		t.Fatalf("thumbnail decodes as %v %q %v", cfg, format, err)
	}
	if MakeThumbnail(encodeTestPNG(t, 640, 480)) != nil {
		t.Fatal("thumbnail made for a picture that fits the thumbnail size")
	}
	if MakeThumbnail(makeTestGIF(t, 2)) != nil {
		t.Fatal("thumbnail made for an animation")
	}
}

func TestUploadThumbnailPlainAndEncrypted(t *testing.T) {
	t.Parallel()
	var types []string
	mm := newServedMediaManager(t, func(w http.ResponseWriter, r *http.Request) {
		types = append(types, r.Header.Get("Content-Type"))
		_, _ = w.Write([]byte(`{"content_uri":"mxc://example.org/thumb"}`))
	})
	thumb := &Thumbnail{Data: []byte("jpeg"), MIME: "image/jpeg", Width: 8, Height: 6}
	var plain, encrypted event.FileInfo
	if err := mm.uploadThumbnail(context.Background(), &plain, thumb, false); err != nil {
		t.Fatal(err)
	}
	if plain.ThumbnailURL != "mxc://example.org/thumb" || plain.ThumbnailFile != nil || plain.ThumbnailInfo.Width != 8 {
		t.Errorf("plain thumbnail info = %+v", plain)
	}
	if err := mm.uploadThumbnail(context.Background(), &encrypted, thumb, true); err != nil {
		t.Fatal(err)
	}
	if encrypted.ThumbnailFile == nil || encrypted.ThumbnailFile.URL != "mxc://example.org/thumb" || encrypted.ThumbnailURL != "" {
		t.Errorf("encrypted thumbnail info = %+v", encrypted)
	}
	if len(types) != 2 || types[0] != "image/jpeg" || types[1] != "application/octet-stream" {
		t.Errorf("uploaded content types %v", types)
	}
}

// encodeTestBMP32 writes a Windows 3.x (40-byte BITMAPINFOHEADER) 32-bit BGRA BMP
// with bits offset 54 and zeroed alpha bytes, matching Windows clipboard DIB captures.
func encodeTestBMP32(w, h int, c color.RGBA) []byte {
	pixelBytes := w * h * 4
	buf := make([]byte, 54+pixelBytes)
	buf[0], buf[1] = 'B', 'M'
	binary.LittleEndian.PutUint32(buf[2:6], uint32(len(buf)))
	binary.LittleEndian.PutUint32(buf[10:14], 54)
	binary.LittleEndian.PutUint32(buf[14:18], 40)
	binary.LittleEndian.PutUint32(buf[18:22], uint32(w))
	binary.LittleEndian.PutUint32(buf[22:26], uint32(h))
	binary.LittleEndian.PutUint16(buf[26:28], 1)
	binary.LittleEndian.PutUint16(buf[28:30], 32)
	binary.LittleEndian.PutUint32(buf[34:38], uint32(pixelBytes))
	for off := 54; off < len(buf); off += 4 {
		buf[off+0] = c.B
		buf[off+1] = c.G
		buf[off+2] = c.R
		buf[off+3] = 0x00
	}
	return buf
}

func TestDecodeBMP32AndLightboxFetch(t *testing.T) {
	t.Parallel()
	raw := encodeTestBMP32(1000, 500, color.RGBA{0x12, 0x34, 0x56, 0xff})
	got, err := mediacodec.Decode(context.Background(), raw, 400)
	if err != nil {
		t.Fatalf("mediacodec.Decode(bmp32): %v", err)
	}
	if got.Rect.Dx() != 400 || got.Rect.Dy() != 200 {
		t.Fatalf("scaled BMP = %v, want 400x200", got.Rect)
	}
	if px := got.RGBAAt(200, 100); px != (color.RGBA{0x12, 0x34, 0x56, 0xff}) {
		t.Fatalf("pixel = %v, want opaque {18 52 86 255}", px)
	}
	if thumb := MakeThumbnail(raw); thumb == nil || thumb.Width != 800 || thumb.Height != 400 {
		t.Fatalf("MakeThumbnail(bmp32) = %+v, want 800x400 thumbnail", thumb)
	}

	mm := newServedMediaManager(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/bmp")
		_, _ = w.Write(raw)
	})
	mi, err := mm.Fetch(context.Background(), Ref{
		MXC:  "mxc://example.org/pasted.bmp",
		MIME: "image/bmp",
		Use:  Preview,
		Size: 500,
	})
	if err != nil || mi == nil || mi.RGBA == nil {
		t.Fatalf("Fetch(Preview BMP) = %+v, %v; want decoded RGBA", mi, err)
	}
	if mi.RGBA.Rect.Dx() != 500 || mi.RGBA.Rect.Dy() != 250 {
		t.Fatalf("Fetch(Preview BMP) size = %v, want 500x250", mi.RGBA.Rect)
	}
}

func TestDecodeFailurePreservesErrorAndAvoidsBackoffMasking(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	mm := newServedMediaManager(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write([]byte("not an image format"))
	})
	ref := Ref{MXC: "mxc://example.org/unknown", Use: Original}

	_, err1 := mm.Fetch(context.Background(), ref)
	if !errors.Is(err1, image.ErrFormat) {
		t.Fatalf("first Fetch err = %v, want image.ErrFormat", err1)
	}
	_, err2 := mm.Fetch(context.Background(), ref)
	if !errors.Is(err2, image.ErrFormat) || errors.Is(err2, ErrMediaBackoff) {
		t.Fatalf("second Fetch err = %v, want image.ErrFormat without ErrMediaBackoff", err2)
	}
	if hits.Load() != 1 {
		t.Fatalf("server hits = %d, want 1 (negative cache should avoid re-downloading)", hits.Load())
	}

	// When undecodable bytes are already in the disk cache (e.g. stored by Inline),
	// a pixel fetch returns the decode error directly without re-downloading.
	store, err := cache.Open(filepath.Join(t.TempDir(), "cache.db"), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	var cachedHits atomic.Int32
	mmCached := newServedMediaManager(t, func(w http.ResponseWriter, r *http.Request) {
		cachedHits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	})
	mmCached.cache = store
	mxc := id.ContentURIString("mxc://example.org/cached-unknown")
	if err := store.PutMedia(context.Background(), mediaOrigDiskKey(mxc, false), "image/avif", []byte("not an image format")); err != nil {
		t.Fatal(err)
	}
	if _, err := mmCached.Fetch(context.Background(), Ref{MXC: mxc, Use: Original}); !errors.Is(err, image.ErrFormat) {
		t.Fatalf("cached Fetch err = %v, want image.ErrFormat", err)
	}
	if cachedHits.Load() != 0 {
		t.Fatalf("cached server hits = %d, want 0", cachedHits.Load())
	}

	// HTTP fetch failures still surface ErrMediaBackoff during backoff.
	mm404 := newServedMediaManager(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	ref404 := Ref{MXC: "mxc://example.org/missing", Use: Original}
	if _, err := mm404.Fetch(context.Background(), ref404); err == nil {
		t.Fatal("first 404 Fetch succeeded, want error")
	}
	if _, err := mm404.Fetch(context.Background(), ref404); !errors.Is(err, ErrMediaBackoff) {
		t.Fatalf("second 404 Fetch err = %v, want ErrMediaBackoff", err)
	}
}

func TestUploadMediaKeepsSentFile(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/upload") {
			t.Errorf("unexpected request %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = w.Write([]byte(`{"content_uri":"mxc://example.org/doc"}`))
	}))
	t.Cleanup(srv.Close)
	cli, err := mautrix.NewClient(srv.URL, "@me:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}
	store, err := cache.Open(filepath.Join(t.TempDir(), "cache.db"), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	mm := New(&fakeMediaSession{cli: cli}, store)
	path := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(path, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	off, err := mm.UploadMedia(context.Background(), path, "notes.txt", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := mm.CachedMediaFile(context.Background(), FileRef{MXC: off.MXC}); ok {
		t.Fatal("an upload kept its file with keeping sent media off")
	}
	mm.SetKeepSentMedia(true)
	if err := os.WriteFile(path, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, encrypt := range []bool{false, true} {
		up, err := mm.UploadMedia(context.Background(), path, "notes.txt", "", encrypt, nil)
		if err != nil {
			t.Fatal(err)
		}
		got, err := mm.MediaFile(context.Background(), FileRef{MXC: up.MXC, File: up.Content.File, Name: "notes.txt"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(got); string(b) != "hello" {
			t.Fatalf("cached file = %q, want the sent plaintext", b)
		}
		if encrypt {
			other := *up.Content.File
			other.Hashes.SHA256 = "AAAA"
			if _, ok := mm.CachedMediaFile(context.Background(), FileRef{MXC: up.MXC, File: &other}); ok {
				t.Fatal("an event with another hash for the same mxc got the sent file")
			}
		}
	}
}

func TestUploadMediaEarlyServerResponseNoRace(t *testing.T) {
	t.Parallel()
	// Reply before reading the body so net/http's writeLoop is still reading
	// the encrypted stream when UploadMedia returns and closes it.
	mm := newServedMediaManager(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		_, _ = w.Write([]byte(`{"errcode":"M_TOO_LARGE","error":"too large"}`))
	})
	path := filepath.Join(t.TempDir(), "blob.bin")
	if err := os.WriteFile(path, bytes.Repeat([]byte("a"), 2<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	var progressCalls atomic.Int32
	_, err := mm.UploadMedia(context.Background(), path, "blob.bin", "application/octet-stream", true, func(UploadProgress) {
		progressCalls.Add(1)
	})
	if err == nil {
		t.Fatal("expected upload error from 413 response")
	}
	if progressCalls.Load() == 0 {
		t.Fatal("expected initial progress callback")
	}
}

func TestSentPictureServesEveryUseLocally(t *testing.T) {
	t.Parallel()
	var uploads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/upload") {
			t.Errorf("unexpected request %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = fmt.Fprintf(w, `{"content_uri":"mxc://example.org/u%d"}`, uploads.Add(1))
	}))
	t.Cleanup(srv.Close)
	cli, err := mautrix.NewClient(srv.URL, "@me:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}
	store, err := cache.Open(filepath.Join(t.TempDir(), "cache.db"), 64<<20)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	pic := image.NewRGBA(image.Rect(0, 0, 1600, 900))
	for i := range pic.Pix {
		pic.Pix[i] = byte(rand.IntN(256))
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, pic); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "photo.png")
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, encrypt := range []bool{false, true} {
		sender := New(&fakeMediaSession{cli: cli}, store)
		sender.SetKeepSentMedia(true)
		up, err := sender.UploadMedia(context.Background(), path, "photo.png", "", encrypt, nil)
		if err != nil {
			t.Fatal(err)
		}
		// A fresh manager has nothing in memory, as after a restart.
		mm := New(&fakeMediaSession{cli: cli}, store)
		info := up.Content.Info
		inline := Ref{MXC: up.MXC, File: up.Content.File, MIME: info.MimeType, Use: Inline, Size: InlineImageMaxEdge}
		if info.ThumbnailFile != nil {
			inline.ThumbMXC, inline.ThumbFile = info.ThumbnailFile.URL, info.ThumbnailFile
		}
		for _, tc := range []struct {
			ref        Ref
			maxW, maxH int
		}{
			{inline, 800, 800},
			{Ref{MXC: up.MXC, File: up.Content.File, MIME: info.MimeType, Use: Avatar, Size: 96}, 96, 96},
			{Ref{MXC: up.MXC, File: up.Content.File, MIME: info.MimeType, Use: Original}, 1600, 900},
		} {
			if encrypt && tc.ref.Use == Avatar {
				continue // Avatars are never encrypted.
			}
			mi, err := mm.Fetch(context.Background(), tc.ref)
			if err != nil {
				t.Fatalf("encrypt=%v use=%d: %v", encrypt, tc.ref.Use, err)
			}
			w, h := mi.size(t)
			if w > tc.maxW || h > tc.maxH || (tc.ref.Use == Avatar && w != h) {
				t.Fatalf("encrypt=%v use=%d: %dx%d, want within %dx%d", encrypt, tc.ref.Use, w, h, tc.maxW, tc.maxH)
			}
		}
	}
}

func (mi *Image) size(t *testing.T) (int, int) {
	t.Helper()
	if mi.RGBA != nil {
		return mi.RGBA.Bounds().Dx(), mi.RGBA.Bounds().Dy()
	}
	w, h, err := mediacodec.Probe(context.Background(), mi.Still)
	if err != nil {
		t.Fatal(err)
	}
	return w, h
}

func TestInvalidateOriginalClearsBackoffAndDiskCache(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := cache.Open(filepath.Join(t.TempDir(), "cache.db"), 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	var hits atomic.Int32
	var serveValid atomic.Bool
	raw := encodeTestPNG(t, 12, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if !serveValid.Load() {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(raw)
	}))
	defer srv.Close()
	cli, err := mautrix.NewClient(srv.URL, "@me:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}
	mm := New(&fakeMediaSession{cli: cli}, store)

	mxc := id.ContentURIString("mxc://example.org/retry-orig")
	ref := Ref{MXC: mxc, Use: Original}
	if _, err := mm.Fetch(ctx, ref); err == nil {
		t.Fatal("initial Fetch succeeded, want error")
	}
	if _, err := mm.Fetch(ctx, ref); !errors.Is(err, ErrMediaBackoff) {
		t.Fatalf("second Fetch err = %v, want ErrMediaBackoff", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("hits before invalidate = %d, want 1", hits.Load())
	}

	// Also seed corrupt disk bytes for the original key to verify InvalidateOriginal clears L2.
	if err := store.PutMedia(ctx, mediaOrigDiskKey(mxc, false), "image/png", []byte("corrupt")); err != nil {
		t.Fatal(err)
	}
	serveValid.Store(true)
	mm.InvalidateOriginal(ctx, mxc, nil)

	mi, err := mm.Fetch(ctx, ref)
	if err != nil || mi == nil || mi.RGBA == nil {
		t.Fatalf("Fetch after InvalidateOriginal = %+v, %v; want decoded RGBA", mi, err)
	}
	if mi.RGBA.Bounds().Dx() != 12 || mi.RGBA.Bounds().Dy() != 8 {
		t.Fatalf("decoded bounds = %v, want 12x8", mi.RGBA.Bounds())
	}
	if hits.Load() != 2 {
		t.Fatalf("hits after InvalidateOriginal = %d, want 2", hits.Load())
	}
}

func TestInvalidateMediaFileRemovesCachedFile(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := cache.Open(filepath.Join(t.TempDir(), "cache.db"), 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write([]byte("video-bytes"))
	}))
	defer srv.Close()
	cli, err := mautrix.NewClient(srv.URL, "@me:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}
	mm := New(&fakeMediaSession{cli: cli}, store)

	ref := FileRef{MXC: "mxc://example.org/vid", Name: "clip.mp4", MIME: "video/mp4"}
	if _, err := mm.MediaFile(ctx, ref, nil); err != nil {
		t.Fatalf("first MediaFile: %v", err)
	}
	if _, ok := mm.CachedMediaFile(ctx, ref); !ok {
		t.Fatal("expected CachedMediaFile hit after download")
	}
	mm.InvalidateMediaFile(ctx, ref.MXC, ref.File)
	if _, ok := mm.CachedMediaFile(ctx, ref); ok {
		t.Fatal("CachedMediaFile still hit after InvalidateMediaFile")
	}
	if _, err := mm.MediaFile(ctx, ref, nil); err != nil {
		t.Fatalf("MediaFile after InvalidateMediaFile: %v", err)
	}
	if hits.Load() != 2 {
		t.Fatalf("hits = %d, want 2", hits.Load())
	}
}

func TestMediaManagerLRUAndByteBound(t *testing.T) {
	t.Parallel()
	mm := New(nil, nil)
	mm.mem = newMemPool(3, 1024)

	img1 := image.NewRGBA(image.Rect(0, 0, 10, 10)) // 400 bytes
	img2 := image.NewRGBA(image.Rect(0, 0, 10, 10)) // 400 bytes
	img3 := image.NewRGBA(image.Rect(0, 0, 10, 10)) // 400 bytes

	u1 := id.ContentURIString("mxc://example.org/1")
	u2 := id.ContentURIString("mxc://example.org/2")
	u3 := id.ContentURIString("mxc://example.org/3")

	mm.storeMem(avatarCacheKey(u1, 96), &Image{RGBA: img1})
	mm.storeMem(avatarCacheKey(u2, 96), &Image{RGBA: img2})
	// Promote u1 so u2 becomes LRU.
	if got := mm.Peek(Ref{MXC: u1, Use: Avatar, Size: 96}).RGBA; got != img1 {
		t.Fatalf("expected img1 hit")
	}
	// Adding u3 pushes total bytes to 1200 > 1024, so LRU (u2) must be evicted while u1 stays.
	mm.storeMem(avatarCacheKey(u3, 96), &Image{RGBA: img3})

	if mm.Peek(Ref{MXC: u2, Use: Avatar, Size: 96}) != nil {
		t.Fatal("expected LRU entry u2 to be evicted")
	}
	if mm.Peek(Ref{MXC: u1, Use: Avatar, Size: 96}).RGBA != img1 {
		t.Fatal("expected recently accessed u1 to remain")
	}
	if mm.Peek(Ref{MXC: u3, Use: Avatar, Size: 96}).RGBA != img3 {
		t.Fatal("expected newest u3 to remain")
	}

	mm.Clear()
	if mm.Peek(Ref{MXC: u1, Use: Avatar, Size: 96}) != nil || mm.Peek(Ref{MXC: u3, Use: Avatar, Size: 96}) != nil {
		t.Fatal("expected Clear() to empty L1 memory cache")
	}
}

func TestFetchAvatarKeepsRequestedSize(t *testing.T) {
	t.Parallel()
	store, err := cache.Open(filepath.Join(t.TempDir(), "cache.db"), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 1200, 600))); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	uri := id.ContentURIString("mxc://example.org/big")
	if err := store.PutMedia(ctx, avatarCacheKey(uri, 96), "image/png", buf.Bytes()); err != nil {
		t.Fatal(err)
	}

	mi, err := New(nil, store).Fetch(ctx, Ref{MXC: uri, Use: Avatar, Size: 96})
	if err != nil {
		t.Fatal(err)
	}
	// The UI decodes an avatar's bytes at the size it shows it.
	if !bytes.Equal(mi.Still, buf.Bytes()) || mi.RGBA != nil {
		t.Fatalf("avatar = %d still bytes, RGBA %v; want the cached bytes", len(mi.Still), mi.RGBA != nil)
	}
}

func TestLightboxImagesStayOutOfMemoryCache(t *testing.T) {
	t.Parallel()
	store, err := cache.Open(filepath.Join(t.TempDir(), "cache.db"), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 5000, 1000))); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	uri := id.ContentURIString("mxc://example.org/photo")
	for _, key := range []string{imageDiskKey(uri, false, 720), imageDiskKey(uri, false, 1600), "img:orig:" + string(uri)} {
		if err := store.PutMedia(ctx, key, "image/png", buf.Bytes()); err != nil {
			t.Fatal(err)
		}
	}
	mm := New(nil, store)

	if mi, err := mm.Fetch(ctx, Ref{MXC: uri, Use: Preview, Size: 1600}); err != nil || mi.RGBA.Bounds().Dx() != 1600 {
		t.Fatalf("preview = %v, %v; want 1600px wide", mi, err)
	}
	if mi, err := mm.Fetch(ctx, Ref{MXC: uri, Use: Original}); err != nil || mi.RGBA.Bounds().Dx() != maxOriginalEdge {
		t.Fatalf("original = %v, %v; want it bounded to %dpx", mi, err, maxOriginalEdge)
	}
	if b := mm.MemoryStats().Bytes; b != 0 {
		t.Fatalf("L1 holds %d bytes after lightbox loads, want 0", b)
	}

	inline := Ref{MXC: uri, MIME: "image/png", Use: Inline, Size: 720}
	if _, err := mm.Fetch(ctx, inline); err != nil {
		t.Fatal(err)
	}
	if mm.Peek(inline) == nil {
		t.Fatal("inline fetch did not keep the timeline image in L1")
	}
}

func TestBackoffForHTTPStatus(t *testing.T) {
	t.Parallel()
	if d := backoffForHTTPStatus(http.StatusNotFound, ""); d != permanentBackoff {
		t.Fatalf("404 backoff = %v, want %v", d, permanentBackoff)
	}
	if d := backoffForHTTPStatus(http.StatusGone, ""); d != permanentBackoff {
		t.Fatalf("410 backoff = %v, want %v", d, permanentBackoff)
	}
	if d := backoffForHTTPStatus(http.StatusTooManyRequests, "30"); d != 30*time.Second {
		t.Fatalf("429 Retry-After=30 backoff = %v, want 30s", d)
	}
	if d := backoffForHTTPStatus(http.StatusTooManyRequests, "9999"); d != 5*time.Minute {
		t.Fatalf("429 clamped backoff = %v, want 5m", d)
	}
	if d := backoffForHTTPStatus(http.StatusBadGateway, ""); d != transientBackoff {
		t.Fatalf("502 backoff = %v, want %v", d, transientBackoff)
	}
	// Retry-After may also be an HTTP-date.
	future := time.Now().Add(2 * time.Minute).UTC().Format(http.TimeFormat)
	if d := backoffForHTTPStatus(http.StatusTooManyRequests, future); d < 90*time.Second || d > 2*time.Minute {
		t.Fatalf("429 date backoff = %v, want about 2m", d)
	}
	past := time.Now().Add(-time.Minute).UTC().Format(http.TimeFormat)
	if d := backoffForHTTPStatus(http.StatusTooManyRequests, past); d != transientBackoff {
		t.Fatalf("429 past date backoff = %v, want %v", d, transientBackoff)
	}
}

func TestSanitizeFilename(t *testing.T) {
	t.Parallel()
	tests := []struct {
		in   string
		want string
	}{
		{"report.pdf", "report.pdf"},
		{"../../etc/passwd", "passwd"},
		{`C:\Users\alice\notes.txt`, "notes.txt"},
		{"   ", "attachment"},
		{"..", "attachment"},
		{"invoice\u202efdp.exe", "invoicefdp.exe"},
		{"a\u200bb\x00.txt", "ab.txt"},
	}
	for _, tc := range tests {
		if got := SanitizeFilename(tc.in); got != tc.want {
			t.Fatalf("SanitizeFilename(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestDecodeLocalMediaAndMIME(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	imgPath := filepath.Join(dir, "sample.png")
	src := image.NewRGBA(image.Rect(0, 0, 200, 100))
	src.SetRGBA(0, 0, color.RGBA{R: 120, G: 180, B: 240, A: 255})
	f, err := os.Create(imgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, src); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()

	thumb, err := DecodeLocalMedia(imgPath, 80)
	if err != nil {
		t.Fatal(err)
	}
	if b := thumb.RGBA.Bounds(); b.Dx() != 80 || b.Dy() != 40 {
		t.Fatalf("thumb size = %dx%d, want 80x40", b.Dx(), b.Dy())
	}

	rf, err := os.Open(imgPath)
	if err != nil {
		t.Fatal(err)
	}
	defer rf.Close()
	if got := detectUploadMIME(rf, "sample.bin", ""); got != "image/png" {
		t.Fatalf("detectUploadMIME = %q, want image/png", got)
	}
}
func TestUploadLimit(t *testing.T) {
	t.Parallel()
	m := &Manager{}
	m.SetUploadSizeLimit(1024)
	if limit := m.UploadLimit(); limit != 1024 {
		t.Fatalf("uploadLimit = %d", limit)
	}
	m.SetUploadSizeLimit(4 * maxUploadBytes)
	if limit := m.UploadLimit(); limit != maxUploadBytes {
		t.Fatalf("server limit above the local cap = %d, want %d", limit, maxUploadBytes)
	}
	m.SetUploadSizeLimit(0)
	if limit := m.UploadLimit(); limit != maxUploadBytes {
		t.Fatalf("unknown server limit = %d, want %d", limit, maxUploadBytes)
	}
}

func TestDecodeMediaKeepsViewerAnimationWithFirstFrame(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	anim := makeTestGIF(t, 3)
	mi, err := decodeMedia(ctx, anim, 0, maxViewerAnimatedBytes, true)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(mi.Animated, anim) || mi.RGBA == nil || mi.RGBA.Bounds().Dx() != 2 {
		t.Fatalf("viewer decode = animated %d bytes, rgba %v; want the bytes and the first frame", len(mi.Animated), mi.RGBA)
	}
	if got, want := mi.memBytes(), int64(len(anim)+len(mi.RGBA.Pix)); got != want {
		t.Fatalf("memBytes = %d, want %d for the bytes and the frame", got, want)
	}
	still, err := decodeMedia(ctx, anim, 0, int64(len(anim)-1), true)
	if err != nil {
		t.Fatal(err)
	}
	if still.Animated != nil || still.RGBA == nil {
		t.Fatalf("animation over the cap = %+v, want its first frame alone", still)
	}
	oneFrame := makeTestGIF(t, 1)
	single, err := decodeMedia(ctx, oneFrame, 0, maxViewerAnimatedBytes, true)
	if err != nil {
		t.Fatal(err)
	}
	if single.Animated != nil || single.RGBA == nil {
		t.Fatalf("one-frame GIF = %+v, want a still bitmap", single)
	}
}

func TestDecodeLocalViewerPlaysAnimations(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	anim := makeTestGIF(t, 3)
	animPath := filepath.Join(dir, "anim.gif")
	if err := os.WriteFile(animPath, anim, 0o600); err != nil {
		t.Fatal(err)
	}
	viewer, err := DecodeLocalViewer(animPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(viewer.Animated, anim) || viewer.RGBA == nil {
		t.Fatalf("DecodeLocalViewer(gif) = animated %d bytes, rgba %v; want both", len(viewer.Animated), viewer.RGBA)
	}
	preview, err := DecodeLocalMedia(animPath, 0)
	if err != nil {
		t.Fatal(err)
	}
	if preview.Animated != nil || preview.RGBA == nil {
		t.Fatalf("DecodeLocalMedia(gif) = %+v, want its first frame alone", preview)
	}
	fromBytes, err := DecodeViewerBytes(anim)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(fromBytes.Animated, anim) || fromBytes.RGBA == nil {
		t.Fatalf("DecodeViewerBytes(gif) = animated %d bytes, rgba %v; want both", len(fromBytes.Animated), fromBytes.RGBA)
	}
}
