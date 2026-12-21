// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/mediacodec"
)

const testSVG = `<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20"><text x="2" y="15">Hi</text></svg>`

func gzipBytes(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestDecodeMediaKeepsSVGDocuments(t *testing.T) {
	t.Parallel()
	for name, data := range map[string][]byte{"svg": []byte(testSVG), "svgz": gzipBytes(t, []byte(testSVG))} {
		mi, err := decodeMedia(context.Background(), data, 64, true, true)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if string(mi.SVG) != testSVG || mi.RGBA != nil || mi.Animated != nil {
			t.Fatalf("%s: decodeMedia = %+v, want the SVG document", name, mi)
		}
	}
}

func TestDecodeMediaRefusesInflatedSVGBomb(t *testing.T) {
	t.Parallel()
	doc := append([]byte("<svg>"), bytes.Repeat([]byte(" "), mediacodec.MaxSVGBytes)...)
	if _, err := decodeMedia(context.Background(), gzipBytes(t, doc), 0, false, true); !errors.Is(err, mediacodec.ErrSVGTooLarge) {
		t.Fatalf("decodeMedia(bomb) err = %v, want mediacodec.ErrSVGTooLarge", err)
	}
}

func TestLocalSVGPreviewAndUploadMIME(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "drawing")
	if err := os.WriteFile(path, []byte(testSVG), 0o600); err != nil {
		t.Fatal(err)
	}
	mi, err := DecodeLocalMedia(path, 88)
	if err != nil || string(mi.SVG) != testSVG {
		t.Fatalf("DecodeLocalMedia = %+v, %v; want the SVG document", mi, err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if got := detectUploadMIME(f, "drawing", "text/plain"); got != mediacodec.SVGMIME {
		t.Fatalf("detectUploadMIME = %q, want %q", got, mediacodec.SVGMIME)
	}
}

func TestSVGMediaRefsFetchTheUpload(t *testing.T) {
	t.Parallel()
	const mxc = id.ContentURIString("mxc://example.org/v")
	inline := MediaRef{MXC: mxc, MIME: "image/svg+xml", Use: MediaInline, Size: 720}.request()
	if inline.source != sourceOriginal || !inline.keep {
		t.Fatalf("inline SVG request = %+v, want the kept upload", inline)
	}
	preview := MediaRef{MXC: mxc, MIME: "image/svg+xml", Use: MediaPreview, Size: 1600}.request()
	if preview.source != sourceOriginal || preview.keep {
		t.Fatalf("preview SVG request = %+v, want the upload, not kept", preview)
	}
}

func TestFetchSVGWithoutMIMEFallsBackToDownload(t *testing.T) {
	t.Parallel()
	mm := newServedMediaManager(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/thumbnail/") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", mediacodec.SVGMIME)
		_, _ = w.Write([]byte(testSVG))
	})
	mi, err := mm.Fetch(context.Background(), MediaRef{MXC: "mxc://example.org/v", Use: MediaInline, Size: 720})
	if err != nil {
		t.Fatal(err)
	}
	if string(mi.SVG) != testSVG {
		t.Fatalf("Fetch = %+v, want the SVG document", mi)
	}
}

func TestUploadSVGRecordsSizeAndPrefillsTimeline(t *testing.T) {
	t.Parallel()
	mm := newServedMediaManager(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/upload") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"content_uri":"mxc://example.org/up"}`))
	})
	path := filepath.Join(t.TempDir(), "badge.svg")
	if err := os.WriteFile(path, []byte(testSVG), 0o600); err != nil {
		t.Fatal(err)
	}
	up, err := mm.UploadMedia(context.Background(), path, "badge.svg", "", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	info := up.Content.Info
	if up.Content.MsgType != event.MsgImage || info.MimeType != mediacodec.SVGMIME || info.Width != 40 || info.Height != 20 {
		t.Fatalf("content = %s %s %dx%d, want m.image image/svg+xml 40x20", up.Content.MsgType, info.MimeType, info.Width, info.Height)
	}
	ref := MediaRef{MXC: up.MXC, MIME: info.MimeType, Use: MediaInline, Size: InlineImageMaxEdge}
	if mi := mm.Peek(ref); mi == nil || string(mi.SVG) != testSVG {
		t.Fatalf("timeline cache = %+v, want the uploaded SVG", mi)
	}
}
