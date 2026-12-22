// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"archive/zip"
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"crychic/internal/matrix/media"

	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"

	"crychic/internal/state"
)

const packImportRoom id.RoomID = "!room:example.org"
const importManifest = `{"$schema":"schema/image-pack-v1.schema.json","pack":{"display_name":"New Cats","avatar_url":"media/a.gif"},"images":{"new":{"url":"media/a.gif"},"wave":{"url":"media/b.gif","info":{"thumbnail_url":"media/a.gif","is_animated":true},"x-meta":{"precise":9007199254740993}}}}`
const unicodeManifest = `{"images":{"🥺":{"url":"media/a.gif"},"可爱":{"url":"media/b.gif"}}}`
const previousPack = `{"pack":{"display_name":"Old Cats"},"images":{"wave":{"url":"mxc://example.org/old"},"gone":{"url":"mxc://example.org/removed"}}}`

func writePackTestZIP(t *testing.T, manifest string, files map[string]string) string {
	t.Helper()
	filename := filepath.Join(t.TempDir(), "pack.zip")
	file, err := os.Create(filename)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	writer := zip.NewWriter(file)
	add := func(name, data string) {
		t.Helper()
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = io.WriteString(entry, data); err != nil {
			t.Fatal(err)
		}
	}
	add(imagePackManifestPath, manifest)
	for name, data := range files {
		add(name, data)
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	return filename
}

func allowImagePackImport(t *testing.T, svc *Service) {
	t.Helper()
	svc.store.WithLock(func(st *state.Store) {
		st.Account.UserID = inviteSelf
		st.Rooms[packImportRoom] = &state.Room{ID: packImportRoom, IsSpace: true}
	})
	svc.roomState.SetPowerLevels(packImportRoom, &event.PowerLevelsEventContent{Users: map[id.UserID]int{inviteSelf: 60}, Events: map[string]int{stateImagePack.Type: 60}}, false)
}

func TestImagePackImportPublishesAfterUpload(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name    string
		replace bool
		mode    string
	}{
		{"new", false, "ok"}, {"replace empty state key", true, "ok"}, {"upload failure", true, "failure"},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := writePackTestZIP(t, importManifest, map[string]string{"media/a.gif": "GIF89aA", "media/b.gif": "GIF89aB"})
			var mu sync.Mutex
			var uploads, puts int
			var written []byte
			var writtenPath string
			svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/state/"):
					if test.replace && strings.Contains(r.URL.Path, "/state/m.room.image_pack") {
						io.WriteString(w, previousPack)
						return
					}
					w.WriteHeader(http.StatusNotFound)
					io.WriteString(w, `{"errcode":"M_NOT_FOUND"}`)
				case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/upload"):
					// Images upload side by side, so each answers by its
					// content, not by its turn.
					data, err := io.ReadAll(r.Body)
					mu.Lock()
					uploads++
					mu.Unlock()
					if err != nil && test.mode == "failure" {
						// The failed upload cancelled this one mid-body.
						return
					}
					if err != nil || r.Header.Get("Content-Type") != "image/gif" || (string(data) != "GIF89aA" && string(data) != "GIF89aB") {
						t.Errorf("upload: %q %v", data, err)
					}
					if test.mode == "failure" && string(data) == "GIF89aB" {
						w.WriteHeader(http.StatusForbidden)
						io.WriteString(w, `{"errcode":"M_FORBIDDEN"}`)
						return
					}
					fmt.Fprintf(w, `{"content_uri":"mxc://example.org/import-%s"}`, strings.TrimPrefix(string(data), "GIF89a"))
				case r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/state/m.room.image_pack"):
					mu.Lock()
					puts++
					done := uploads
					mu.Unlock()
					writtenPath = r.URL.Path
					var err error
					written, err = io.ReadAll(r.Body)
					if err != nil || done != 2 {
						t.Errorf("state published before media: %d, %v", done, err)
					}

					io.WriteString(w, `{"event_id":"$published"}`)
				default:
					t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			allowImagePackImport(t, svc)
			target := ImagePackImportTarget{RoomID: packImportRoom}
			if test.replace {
				empty := ""
				target.ReplaceKey = &empty
			}
			plan, err := svc.PrepareImagePackImport(t.Context(), path, target)
			if err != nil {
				t.Fatal(err)
			}
			counts := func() (int, int) {
				mu.Lock()
				defer mu.Unlock()
				return uploads, puts
			}
			if sent, published := counts(); sent != 0 || published != 0 {
				t.Fatal("preview made a write")
			}
			preview := plan.Preview()
			if preview.Name != "New Cats" || preview.Replace != test.replace {
				t.Fatalf("preview %+v", preview)
			}
			if test.replace && (preview.PreviousName != "Old Cats" || !slices.Equal(preview.Replaced, []string{"wave"}) || !slices.Equal(preview.Added, []string{"new"}) || !slices.Equal(preview.Removed, []string{"gone"})) {
				t.Fatalf("diff %+v", preview)
			}
			var progress []ImagePackUploadProgress
			result, err := svc.ImportImagePackWithProgress(t.Context(), plan, func(next ImagePackUploadProgress) { progress = append(progress, next) })
			if test.mode == "failure" {
				if _, published := counts(); !errors.Is(err, mautrix.MForbidden) || published != 0 {
					t.Fatalf("failed upload: %v (%d puts)", err, published)
				}
				return
			}
			_, published := counts()
			if err != nil || published != 1 || result.EventID != "$published" || (result.StateKey == "") != test.replace {
				t.Fatalf("write result %+v %v (%d puts)", result, err, published)
			}
			if len(progress) < 3 || !progress[len(progress)-1].Publishing || !slices.Contains(progress, ImagePackUploadProgress{Sent: 14, Total: 14}) {
				t.Fatalf("upload progress: %+v", progress)
			}
			if strings.TrimSuffix(writtenPath, "/") != strings.TrimSuffix("/_matrix/client/v3/rooms/!room:example.org/state/m.room.image_pack/"+result.StateKey, "/") {
				t.Fatal(writtenPath)
			}
			doc, err := decodeImagePackDocument(written)
			if err != nil {
				t.Fatal(err)
			}
			images := doc["images"].(map[string]any)
			wave := images["wave"].(map[string]any)
			info := wave["info"].(map[string]any)
			if len(images) != 2 || doc["$schema"] != nil || wave["url"] != "mxc://example.org/import-B" || info["thumbnail_url"] != "mxc://example.org/import-A" || string(wave["x-meta"].(map[string]any)["precise"].(jsontext.Value)) != "9007199254740993" {
				t.Fatalf("written state: %s", written)
			}
			if err := svc.client.DB.Room.Exec(t.Context(), "INSERT INTO room (room_id) VALUES ($1)", packImportRoom); err != nil {
				t.Fatal(err)
			}
			row, err := svc.client.DB.Event.Upsert(t.Context(), &database.Event{RoomID: packImportRoom, ID: result.EventID, Type: stateImagePack.Type, StateKey: &result.StateKey, Sender: inviteSelf, Timestamp: jsontime.UnixMilliNow(), Content: written, Unsigned: jsontext.Value("{}")})
			if err != nil {
				t.Fatal(err)
			}
			if err := svc.client.DB.CurrentState.Set(t.Context(), packImportRoom, stateImagePack, result.StateKey, row, ""); err != nil {
				t.Fatal(err)
			}
			if packs := svc.GetRoomEmotePacks(t.Context(), packImportRoom); len(packs) != 1 || packs[0].StateKey != result.StateKey || packs[0].Name != "New Cats" {
				t.Fatalf("synced packs: %+v", packs)
			}
		})
	}
}

func TestImagePackExportCanBeImported(t *testing.T) {
	t.Parallel()
	original := jsontext.Value(`{"images":{"wave":{"url":"mxc://example.org/wave","info":{"is_animated":true}}}}`)
	data, err := exportImagePackZIP(t.Context(), original, func(context.Context, id.ContentURIString, *event.EncryptedFileInfo) ([]byte, string, error) {
		return []byte("GIF89a"), "image/gif", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "export.zip")
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	staged, _, err := readImagePackZIP(t.Context(), file)
	if err != nil {
		t.Fatal(err)
	}
	published, err := staged.publishContent(map[string]string{"media/0001.gif": "mxc://example.org/uploaded"})
	if err == nil {
		err = published.Canonicalize()
	}
	if err != nil || string(published) != `{"images":{"wave":{"info":{"is_animated":true},"url":"mxc://example.org/uploaded"}}}` {
		t.Fatalf("round trip %s: %v", published, err)
	}

	unicodeStaged, _, err := readImagePackZIP(t.Context(), writePackTestZIP(t, unicodeManifest, map[string]string{"media/a.gif": "GIF89aA", "media/b.gif": "GIF89aB"}))
	if err != nil {
		t.Fatalf("unicode shortcode import: %v", err)
	}
	unicodePublished, err := unicodeStaged.publishContent(map[string]string{"media/a.gif": "mxc://example.org/a", "media/b.gif": "mxc://example.org/b"})
	if err != nil || !strings.Contains(string(unicodePublished), `"🥺"`) || !strings.Contains(string(unicodePublished), `"可爱"`) {
		t.Fatalf("unicode publish %s: %v", unicodePublished, err)
	}
}

func TestImagePackImportChecksStateEventPermission(t *testing.T) {
	t.Parallel()
	svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Errorf("unexpected %s %s", r.Method, r.URL.Path) }))
	allowImagePackImport(t, svc)
	svc.roomState.PowerLevels(t.Context(), packImportRoom).SetUserLevel(inviteSelf, 59)
	if _, err := svc.PrepareImagePackImport(t.Context(), "unused.zip", ImagePackImportTarget{RoomID: packImportRoom}); !errors.Is(err, mautrix.MForbidden) {
		t.Fatalf("expected state permission denial, got %v", err)
	}
}

func TestImagePackImportRejectsInvalidZIP(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, manifest string
		files          map[string]string
		err            error
	}{
		{"missing image", importManifest, map[string]string{"media/a.gif": "GIF89aA"}, ErrImagePackInvalid},
		{"traversal", importManifest, map[string]string{"../outside": "file"}, ErrImagePackInvalid},
		{"not an image", importManifest, map[string]string{"media/a.gif": "text", "media/b.gif": "GIF89aB"}, ErrImagePackInvalid},
		{"too large", importManifest, map[string]string{"media/a.gif": strings.Repeat("x", media.MaxImageDownloadBytes+1)}, ErrImagePackTooLarge},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			staged, _, err := readImagePackZIP(t.Context(), writePackTestZIP(t, tc.manifest, tc.files))
			if staged != nil || !errors.Is(err, tc.err) {
				t.Fatalf("expected %v, got %v", tc.err, err)
			}
		})
	}
}

func TestImagePackImportUploadsConcurrently(t *testing.T) {
	t.Parallel()
	const count = 3 * imagePackTransferConcurrency
	files := make(map[string]string, count)
	var manifest strings.Builder
	manifest.WriteString(`{"images":{`)
	for i := range count {
		if i > 0 {
			manifest.WriteString(",")
		}
		fmt.Fprintf(&manifest, `"s%02d":{"url":"media/%02d.gif"}`, i, i)
		files[fmt.Sprintf("media/%02d.gif", i)] = fmt.Sprintf("GIF89a%02d", i)
	}
	manifest.WriteString(`}}`)
	path := writePackTestZIP(t, manifest.String(), files)
	gate := newTransferGate()
	var written []byte
	svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/upload"):
			data, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
			}
			gate.enter(t)
			defer gate.leave()
			fmt.Fprintf(w, `{"content_uri":"mxc://example.org/up%s"}`, strings.TrimPrefix(string(data), "GIF89a"))
		case r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/state/m.room.image_pack"):
			written, _ = io.ReadAll(r.Body)
			io.WriteString(w, `{"event_id":"$published"}`)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	allowImagePackImport(t, svc)
	svc.SetKeepSentMedia(true)
	plan, err := svc.PrepareImagePackImport(t.Context(), path, ImagePackImportTarget{RoomID: packImportRoom})
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var last ImagePackUploadProgress
	if _, err := svc.ImportImagePackWithProgress(t.Context(), plan, func(p ImagePackUploadProgress) {
		mu.Lock()
		defer mu.Unlock()
		if !p.Publishing && p.Sent < last.Sent {
			t.Errorf("progress went back from %d to %d", last.Sent, p.Sent)
		}
		if !p.Publishing {
			last = p
		}
	}); err != nil {
		t.Fatal(err)
	}
	if peak := gate.peak(); peak != imagePackTransferConcurrency {
		t.Fatalf("at most %d images uploaded at once, want %d", peak, imagePackTransferConcurrency)
	}
	if last.Total != int64(8*count) || last.Sent != last.Total {
		t.Fatalf("final progress %+v", last)
	}
	doc, err := decodeImagePackDocument(written)
	if err != nil {
		t.Fatal(err)
	}
	images := doc["images"].(map[string]any)
	for i := range count {
		uri := fmt.Sprintf("mxc://example.org/up%02d", i)
		if got := images[fmt.Sprintf("s%02d", i)].(map[string]any)["url"]; got != uri {
			t.Fatalf("s%02d published as %v, want %s", i, got, uri)
		}
		// The picker reads the uploaded image from the local copy.
		local, ok := svc.Media().CachedMediaFile(t.Context(), media.FileRef{MXC: id.ContentURIString(uri)})
		if !ok {
			t.Fatalf("no local copy of %s", uri)
		}
		if data, err := os.ReadFile(local); err != nil || string(data) != fmt.Sprintf("GIF89a%02d", i) {
			t.Fatalf("local copy of %s: %q %v", uri, data, err)
		}
	}
}
