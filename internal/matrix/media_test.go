// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json/v2"
	"errors"
	"fmt"
	"hash/crc32"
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

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/cache"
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

func TestIsAnimatedImage(t *testing.T) {
	t.Parallel()
	if !isAnimatedImage(makeTestGIF(t, 2)) {
		t.Fatal("expected 2-frame GIF to be detected as animated")
	}
	if isAnimatedImage(makeTestGIF(t, 1)) {
		t.Fatal("expected 1-frame GIF not to be detected as animated")
	}

	// Minimal WebP VP8X header with animation flag (bit 0x02) set vs unset.
	animWebP := make([]byte, 30)
	copy(animWebP[0:4], "RIFF")
	copy(animWebP[8:12], "WEBP")
	copy(animWebP[12:16], "VP8X")
	animWebP[20] = 0x02
	if !isAnimatedImage(animWebP) {
		t.Fatal("expected VP8X animated WebP to be detected as animated")
	}
	animWebP[20] = 0x00
	if isAnimatedImage(animWebP) {
		t.Fatal("expected VP8X static WebP not to be detected as animated")
	}

	makePNG := func(numFrames uint32, withACTL bool) []byte {
		var buf bytes.Buffer
		buf.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
		writeChunk := func(typ string, payload []byte) {
			var hdr [8]byte
			binary.BigEndian.PutUint32(hdr[:4], uint32(len(payload)))
			copy(hdr[4:8], typ)
			buf.Write(hdr[:])
			buf.Write(payload)
			buf.Write([]byte{0, 0, 0, 0})
		}
		writeChunk("IHDR", make([]byte, 13))
		if withACTL {
			var actl [8]byte
			binary.BigEndian.PutUint32(actl[0:4], numFrames)
			writeChunk("acTL", actl[:])
		}
		writeChunk("IDAT", []byte{0})
		writeChunk("IEND", nil)
		return buf.Bytes()
	}
	if !isAnimatedImage(makePNG(2, true)) {
		t.Fatal("expected 2-frame APNG to be detected as animated")
	}
	if isAnimatedImage(makePNG(1, true)) {
		t.Fatal("expected 1-frame APNG not to be detected as animated")
	}
	if isAnimatedImage(makePNG(0, false)) {
		t.Fatal("expected static PNG not to be detected as animated")
	}
}

func TestMediaManagerPeekAnimatedAndStatic(t *testing.T) {
	t.Parallel()
	mm := NewMediaManager(nil, nil)
	mxc := id.ContentURIString("mxc://example.org/anim1")
	raw := makeTestGIF(t, 2)
	mm.storeMem(mediaMemKey(mxc, 64), &MediaImage{Animated: raw})

	got := mm.Peek(MediaRef{MXC: mxc, Use: MediaEmoji, Size: 64})
	if got == nil || !bytes.Equal(got.Animated, raw) || got.RGBA != nil {
		t.Fatalf("Peek = %+v, want animated bytes", got)
	}
}

// newServedMediaManager returns a logged-in MediaManager whose homeserver is
// handler.
// fakeMediaSession is a mediaSession backed by a plain mautrix client,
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

func newServedMediaManager(t *testing.T, handler http.HandlerFunc) *MediaManager {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	cli, err := mautrix.NewClient(srv.URL, "@me:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}
	return newMediaManager(&fakeMediaSession{cli: cli}, nil, testProxyRouter())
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

	avatar := MediaRef{MXC: "mxc://example.org/a", Use: MediaAvatar, Size: 96}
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
	gone := MediaRef{MXC: "mxc://example.org/gone", Use: MediaInline, Size: 720}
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
	if _, err := mm.Fetch(context.Background(), MediaRef{MXC: "mxc://down.example/x", Use: MediaAvatar, Size: 96}); err == nil {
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

	anim := MediaRef{MXC: "mxc://example.org/anim", MIME: "image/gif", Use: MediaInline, Size: 64}
	const callers = 4
	results := make(chan *MediaImage, callers)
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
	ref := MediaRef{MXC: "mxc://example.org/p", Use: MediaOriginal}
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
		ref      MediaRef
		source   mediaSource
		animated bool
		keep     bool
	}{
		{"static inline", MediaRef{MXC: mxc, MIME: "image/png", Use: MediaInline, Size: 720}, sourceThumbnailScale, false, true},
		{"animated inline", MediaRef{MXC: mxc, MIME: "image/gif", Use: MediaInline, Size: 720}, sourceOriginal, true, true},
		{"static gif per is_animated", MediaRef{MXC: mxc, MIME: "image/gif", Animated: new(false), Use: MediaInline, Size: 720}, sourceThumbnailScale, false, true},
		{"apng per is_animated", MediaRef{MXC: mxc, MIME: "image/png", Animated: new(true), Use: MediaInline, Size: 720}, sourceOriginal, true, true},
		{"encrypted inline", MediaRef{MXC: mxc, File: &event.EncryptedFileInfo{}, Use: MediaInline, Size: 720}, sourceOriginal, false, true},
		{"emoji", MediaRef{MXC: mxc, MIME: "image/png", Use: MediaEmoji, Size: 64}, sourceOriginal, true, true},
		{"avatar", MediaRef{MXC: mxc, Use: MediaAvatar, Size: 96}, sourceThumbnailCrop, false, true},
		{"preview", MediaRef{MXC: mxc, Use: MediaPreview, Size: 1600}, sourceThumbnailScale, false, false},
		{"original", MediaRef{MXC: mxc, Use: MediaOriginal}, sourceOriginal, false, false},
	}
	for _, tc := range tests {
		req := tc.ref.request()
		if req.source != tc.source || req.animated != tc.animated || req.keep != tc.keep {
			t.Errorf("%s: source=%d animated=%v keep=%v, want %d %v %v", tc.name, req.source, req.animated, req.keep, tc.source, tc.animated, tc.keep)
		}
	}

	const thumb = id.ContentURIString("mxc://example.org/t")
	enc := &event.EncryptedFileInfo{}
	withThumb := MediaRef{MXC: mxc, File: enc, MIME: "image/jpeg", Use: MediaInline, Size: 720, ThumbMXC: thumb, ThumbFile: enc}
	if req := withThumb.request(); req.mxc != thumb {
		t.Errorf("encrypted inline with a thumbnail fetches %q, want the thumbnail", req.mxc)
	}
	animated := withThumb
	animated.MIME = "image/gif"
	if req := animated.request(); req.mxc != mxc {
		t.Errorf("animated encrypted inline fetches %q, want the upload, as thumbnails drop animation", req.mxc)
	}
	preview := withThumb
	preview.Use = MediaPreview
	if req := preview.request(); req.mxc != mxc {
		t.Errorf("encrypted preview fetches %q, want the upload", req.mxc)
	}
}

func TestDecodeRefusesPicturesOverTheAreaLimit(t *testing.T) {
	t.Parallel()
	// A PNG header declares its size, so a huge one costs a few bytes.
	huge := encodeTestPNG(t, 1, 1)
	binary.BigEndian.PutUint32(huge[16:], 20000)
	binary.BigEndian.PutUint32(huge[20:], 20000)
	binary.BigEndian.PutUint32(huge[29:], crc32.ChecksumIEEE(huge[12:29]))
	if _, err := decodeAndScaleToRGBA(huge, 720); !errors.Is(err, ErrImageTooLarge) {
		t.Fatalf("decode of a 20000x20000 header err = %v, want ErrImageTooLarge", err)
	}
	if _, err := decodeAndScaleToRGBA(encodeTestPNG(t, 64, 32), 720); err != nil {
		t.Fatalf("decode of a small picture: %v", err)
	}
}

func TestDecodeScalesDownKeepingColorAndAspect(t *testing.T) {
	t.Parallel()
	src := image.NewRGBA(image.Rect(0, 0, 3000, 1500))
	for i := range src.Pix {
		src.Pix[i] = [4]byte{0x20, 0x80, 0xc0, 0xff}[i%4]
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatal(err)
	}
	got, err := decodeAndScaleToRGBA(buf.Bytes(), 720)
	if err != nil {
		t.Fatal(err)
	}
	if got.Rect.Dx() != 720 || got.Rect.Dy() != 360 {
		t.Fatalf("scaled to %v, want 720x360", got.Rect)
	}
	if c := got.RGBAAt(400, 200); c != (color.RGBA{0x20, 0x80, 0xc0, 0xff}) {
		t.Fatalf("pixel = %v, want the source color", c)
	}
}

func TestAreaScaleAveragesFineDetail(t *testing.T) {
	t.Parallel()
	// One-pixel black and white columns at a ratio between 1 and 2, where
	// point-sampling scalers alias into stripes.
	src := image.NewRGBA(image.Rect(0, 0, 1401, 3))
	for y := range 3 {
		for x := range 1401 {
			if x%2 == 0 {
				src.SetRGBA(x, y, color.RGBA{0xff, 0xff, 0xff, 0xff})
			} else {
				src.SetRGBA(x, y, color.RGBA{0, 0, 0, 0xff})
			}
		}
	}
	got := areaScale(src, 720, 2)
	for x := range 720 {
		if v := got.RGBAAt(x, 1).R; v < 0x60 || v > 0xa0 {
			t.Fatalf("column %d = %d, want mid gray", x, v)
		}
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
	thumb := makeThumbnail(buf.Bytes())
	if thumb == nil || thumb.mime != "image/jpeg" || thumb.width != 800 || thumb.height != 600 {
		t.Fatalf("thumbnail of an opaque 1600x1200 photo = %+v, want an 800x600 JPEG", thumb)
	}
	if cfg, format, err := image.DecodeConfig(bytes.NewReader(thumb.data)); err != nil || format != "jpeg" || cfg.Width != 800 {
		t.Fatalf("thumbnail decodes as %v %q %v", cfg, format, err)
	}
	if makeThumbnail(encodeTestPNG(t, 640, 480)) != nil {
		t.Fatal("thumbnail made for a picture that fits the thumbnail size")
	}
	if makeThumbnail(makeTestGIF(t, 2)) != nil {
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
	thumb := &pictureThumbnail{data: []byte("jpeg"), mime: "image/jpeg", width: 8, height: 6}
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
	got, err := decodeAndScaleToRGBA(raw, 400)
	if err != nil {
		t.Fatalf("decodeAndScaleToRGBA(bmp32): %v", err)
	}
	if got.Rect.Dx() != 400 || got.Rect.Dy() != 200 {
		t.Fatalf("scaled BMP = %v, want 400x200", got.Rect)
	}
	if px := got.RGBAAt(200, 100); px != (color.RGBA{0x12, 0x34, 0x56, 0xff}) {
		t.Fatalf("pixel = %v, want opaque {18 52 86 255}", px)
	}
	if thumb := makeThumbnail(raw); thumb == nil || thumb.width != 800 || thumb.height != 400 {
		t.Fatalf("makeThumbnail(bmp32) = %+v, want 800x400 thumbnail", thumb)
	}

	mm := newServedMediaManager(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/bmp")
		_, _ = w.Write(raw)
	})
	mi, err := mm.Fetch(context.Background(), MediaRef{
		MXC:  "mxc://example.org/pasted.bmp",
		MIME: "image/bmp",
		Use:  MediaPreview,
		Size: 500,
	})
	if err != nil || mi == nil || mi.RGBA == nil {
		t.Fatalf("Fetch(MediaPreview BMP) = %+v, %v; want decoded RGBA", mi, err)
	}
	if mi.RGBA.Rect.Dx() != 500 || mi.RGBA.Rect.Dy() != 250 {
		t.Fatalf("Fetch(MediaPreview BMP) size = %v, want 500x250", mi.RGBA.Rect)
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
	ref := MediaRef{MXC: "mxc://example.org/unknown", Use: MediaOriginal}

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

	// When undecodable bytes are already in the disk cache (e.g. stored by MediaInline),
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
	if _, err := mmCached.Fetch(context.Background(), MediaRef{MXC: mxc, Use: MediaOriginal}); !errors.Is(err, image.ErrFormat) {
		t.Fatalf("cached Fetch err = %v, want image.ErrFormat", err)
	}
	if cachedHits.Load() != 0 {
		t.Fatalf("cached server hits = %d, want 0", cachedHits.Load())
	}

	// HTTP fetch failures still surface ErrMediaBackoff during backoff.
	mm404 := newServedMediaManager(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	ref404 := MediaRef{MXC: "mxc://example.org/missing", Use: MediaOriginal}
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
	mm := NewMediaManager(&fakeMediaSession{cli: cli}, store)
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
	_, err := mm.UploadMedia(context.Background(), path, "blob.bin", "application/octet-stream", true, func(sent, total int64) {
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
		sender := NewMediaManager(&fakeMediaSession{cli: cli}, store)
		sender.SetKeepSentMedia(true)
		up, err := sender.UploadMedia(context.Background(), path, "photo.png", "", encrypt, nil)
		if err != nil {
			t.Fatal(err)
		}
		// A fresh manager has nothing in memory, as after a restart.
		mm := NewMediaManager(&fakeMediaSession{cli: cli}, store)
		info := up.Content.Info
		inline := MediaRef{MXC: up.MXC, File: up.Content.File, MIME: info.MimeType, Use: MediaInline, Size: InlineImageMaxEdge}
		if info.ThumbnailFile != nil {
			inline.ThumbMXC, inline.ThumbFile = info.ThumbnailFile.URL, info.ThumbnailFile
		}
		for _, tc := range []struct {
			ref        MediaRef
			maxW, maxH int
		}{
			{inline, 800, 800},
			{MediaRef{MXC: up.MXC, File: up.Content.File, MIME: info.MimeType, Use: MediaAvatar, Size: 96}, 96, 96},
			{MediaRef{MXC: up.MXC, File: up.Content.File, MIME: info.MimeType, Use: MediaOriginal}, 1600, 900},
		} {
			if encrypt && tc.ref.Use == MediaAvatar {
				continue // Avatars are never encrypted.
			}
			mi, err := mm.Fetch(context.Background(), tc.ref)
			if err != nil {
				t.Fatalf("encrypt=%v use=%d: %v", encrypt, tc.ref.Use, err)
			}
			w, h := mi.size(t)
			if w > tc.maxW || h > tc.maxH || (tc.ref.Use == MediaAvatar && w != h) {
				t.Fatalf("encrypt=%v use=%d: %dx%d, want within %dx%d", encrypt, tc.ref.Use, w, h, tc.maxW, tc.maxH)
			}
		}
	}
}

func (mi *MediaImage) size(t *testing.T) (int, int) {
	t.Helper()
	if mi.RGBA != nil {
		return mi.RGBA.Bounds().Dx(), mi.RGBA.Bounds().Dy()
	}
	w, h, err := probeImageBytes(context.Background(), mi.Still)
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
	mm := NewMediaManager(&fakeMediaSession{cli: cli}, store)

	mxc := id.ContentURIString("mxc://example.org/retry-orig")
	ref := MediaRef{MXC: mxc, Use: MediaOriginal}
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
	mm := NewMediaManager(&fakeMediaSession{cli: cli}, store)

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
