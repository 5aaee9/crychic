// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"maunium.net/go/mautrix/crypto/attachment"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func TestExportRoomImagePackZIP(t *testing.T) {
	t.Parallel()
	gif, err := base64.StdEncoding.DecodeString("R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7")
	if err != nil {
		t.Fatal(err)
	}
	const payload = `{"pack":{"display_name":"MyGO!!!!! 表情包","avatar_url":"mxc://example.org/avatar","usage":["sticker","emoticon"],"attribution":"source","custom":true},"images":{"tomori":{"url":"mxc://example.org/image","body":"高松灯哭泣","info":{"w":512,"h":512,"is_animated":true,"thumbnail_url":"mxc://example.org/thumb","opaque":9007199254740993},"fi.mau.msc4389.order":2},"alias":{"url":"mxc://example.org/image"}},"com.example.pack":{"flag":1}}`
	requests := make(map[string]int)
	svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("unexpected write: %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected method", 405)
			return
		}
		requests[r.URL.Path]++
		switch r.URL.Path {
		case "/_matrix/client/v3/rooms/!room:example.org/state/m.room.image_pack/cats":
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, payload)
		case "/_matrix/client/v1/media/download/example.org/image", "/_matrix/client/v1/media/download/example.org/avatar", "/_matrix/client/v1/media/download/example.org/thumb":
			w.Header().Set("Content-Type", "image/gif")
			w.Write(gif)
		default:
			t.Errorf("unexpected path: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	dir := t.TempDir()
	name := "MyGO!!!!! 猫.zip"
	if err := os.WriteFile(filepath.Join(dir, name), []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	var progress [][2]int64
	filename, err := svc.DownloadRoomImagePack(t.Context(), "!room:example.org", "cats", name, dir, func(done, total int64) {
		progress = append(progress, [2]int64{done, total})
	})
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(filename) != "MyGO!!!!! 猫 (1).zip" || !slices.Equal(progress, [][2]int64{{0, 4}, {1, 4}, {2, 4}, {3, 4}}) {
		t.Fatalf("export path and progress: %q, %v", filename, progress)
	}
	data, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	if len(requests) != 4 || requests["/_matrix/client/v1/media/download/example.org/image"] != 1 {
		t.Fatalf("expected one state and three media requests, got %+v", requests)
	}
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	read := func(name string) []byte {
		t.Helper()
		b, err := fs.ReadFile(archive, name)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	var out struct {
		Pack struct {
			DisplayName string `json:"display_name"`
			AvatarURL   string `json:"avatar_url"`
			Attribution string `json:"attribution"`
			Custom      bool   `json:"custom"`
		} `json:"pack"`
		Images map[string]struct {
			URL   string `json:"url"`
			Body  string `json:"body"`
			Order int    `json:"fi.mau.msc4389.order"`
			Info  struct {
				Width     int    `json:"w"`
				Animated  bool   `json:"is_animated"`
				Thumbnail string `json:"thumbnail_url"`
				Opaque    int64  `json:"opaque"`
			} `json:"info"`
		} `json:"images"`
		Custom jsontext.Value `json:"com.example.pack"`
	}
	if err := json.Unmarshal(read(imagePackManifestPath), &out); err != nil {
		t.Fatal(err)
	}
	tomori := out.Images["tomori"]
	if out.Pack.DisplayName != "MyGO!!!!! 表情包" || out.Pack.Attribution != "source" || !out.Pack.Custom || len(out.Custom) == 0 || tomori.URL != out.Images["alias"].URL || tomori.Body != "高松灯哭泣" || tomori.Order != 2 || !tomori.Info.Animated || tomori.Info.Width != 512 || tomori.Info.Opaque != 9007199254740993 {
		t.Fatalf("manifest lost metadata: %+v", out)
	}
	for _, name := range []string{out.Pack.AvatarURL, tomori.URL, tomori.Info.Thumbnail} {
		if !strings.HasSuffix(name, ".gif") || !bytes.Equal(read(name), gif) {
			t.Fatalf("media bytes changed: %s", name)
		}
	}
}

func TestExportImagePackEncryptedThumbnail(t *testing.T) {
	t.Parallel()
	file := event.EncryptedFileInfo{EncryptedFile: *attachment.NewEncryptedFile(), URL: "mxc://example.org/thumb"}
	file.EncryptInPlace([]byte("test payload"))
	enc, err := json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	raw := jsontext.Value(`{"images":{"wave":{"url":"mxc://example.org/original","info":{"thumbnail_file":` + string(enc) + `}}}}`)
	data, err := exportImagePackZIP(t.Context(), raw, func(_ context.Context, uri id.ContentURIString, enc *event.EncryptedFileInfo) ([]byte, string, error) {
		if (uri == file.URL) != (enc != nil) {
			t.Fatalf("incorrect decryption request for %s", uri)
		}
		return []byte("GIF89a"), "image/gif", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := fs.ReadFile(archive, imagePackManifestPath)
	if err != nil || bytes.Contains(manifest, []byte("thumbnail_file")) || !bytes.Contains(manifest, []byte("thumbnail_url")) {
		t.Fatalf("thumbnail manifest: %s, %v", manifest, err)
	}
}

func TestExportImagePackInvalidBeforeMediaFetch(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{
		`{"images":null}`,
		`{"images":{"bad:key":{"url":"mxc://example.org/image"}}}`,
		`{"images":{"valid":{"url":"https://example.org/image"}}}`,
	} {
		data, err := exportImagePackZIP(t.Context(), jsontext.Value(raw), func(context.Context, id.ContentURIString, *event.EncryptedFileInfo) ([]byte, string, error) {
			t.Fatal("invalid event reached media fetch")
			return nil, "", nil
		})
		if data != nil || !errors.Is(err, ErrImagePackInvalid) {
			t.Fatalf("%s: archive=%d bytes error=%v", raw, len(data), err)
		}
	}
}

func TestExportImagePackMissingMediaReturnsNoZIP(t *testing.T) {
	t.Parallel()
	missing := errors.New("missing media")
	data, err := exportImagePackZIP(t.Context(), jsontext.Value(`{"images":{"a":{"url":"mxc://example.org/a"},"b":{"url":"mxc://example.org/b"}}}`), func(_ context.Context, uri id.ContentURIString, _ *event.EncryptedFileInfo) ([]byte, string, error) {
		if uri == "mxc://example.org/b" {
			return nil, "", missing
		}
		return []byte("GIF89a"), "image/gif", nil
	})
	if data != nil || !errors.Is(err, missing) {
		t.Fatalf("archive=%d bytes error=%v", len(data), err)
	}
}
