// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPersonalImageCollectionWritesOnlyTheSharedType(t *testing.T) {
	t.Parallel()
	// The spec defines no account data for a user's own pack, so Crychic
	// writes im.ponies.user_emotes and moves a pack it kept in m.image_pack.
	const typ = "im.ponies.user_emotes"
	for _, profile := range []string{"shared", "legacy", "new"} {
		t.Run(profile, func(t *testing.T) {
			data := map[string]string{}
			switch profile {
			case "shared":
				data[typ] = `{"images":{},"extension":123}`
				data["m.image_pack"] = `{"images":{"old":{"url":"mxc://example.org/old"}}}`
			case "legacy":
				data["m.image_pack"] = `{"images":{},"extension":123}`
			}
			puts := 0
			service := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				key := path.Base(r.URL.Path)
				if key != accountDataLegacyPack.Type && key != accountDataUserEmotes.Type {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					w.WriteHeader(400)
					return
				}
				switch r.Method {
				case http.MethodGet:
					if value, ok := data[key]; ok {
						io.WriteString(w, value)
						return
					}
					w.WriteHeader(404)
					io.WriteString(w, `{"errcode":"M_NOT_FOUND"}`)
				case http.MethodPut:
					if key != typ {
						t.Errorf("wrote %s; want %s", key, typ)
					}
					body, err := io.ReadAll(r.Body)
					if err != nil {
						t.Error(err)
					}
					puts++
					data[key] = string(body)
					io.WriteString(w, `{}`)
				default:
					t.Errorf("unexpected method %s", r.Method)
					w.WriteHeader(400)
				}
			}))
			ctx := t.Context()
			if err := service.SavePersonalImage(ctx, "cat", "mxc://example.org/cat", []string{ImagePackUsageSticker}, map[string]any{"is_animated": true}, "Cat"); err != nil {
				t.Fatal(err)
			}
			if err := service.SavePersonalImage(ctx, "cat", "mxc://example.org/other", []string{ImagePackUsageSticker}, nil, ""); !errors.Is(err, ErrImagePackShortcodeTaken) {
				t.Fatalf("duplicate: %v", err)
			}
			if err := service.SavePersonalImage(ctx, "pleading", "mxc://example.org/pleading", []string{ImagePackUsageSticker, ImagePackUsageEmoticon}, nil, "🥺"); err != nil {
				t.Fatalf("emoji description failed: %v", err)
			}
			if err := service.RemovePersonalImage(ctx, "cat"); err != nil {
				t.Fatal(err)
			}
			if err := service.RemovePersonalImage(ctx, "pleading"); err != nil {
				t.Fatal(err)
			}
			if puts != 4 {
				t.Fatalf("writes=%d", puts)
			}
			var saved map[string]jsontext.Value
			if err := json.Unmarshal([]byte(data[typ]), &saved); err != nil {
				t.Fatal(err)
			}
			if string(saved["images"]) != "{}" || (profile != "new" && string(saved["extension"]) != "123") {
				t.Fatal(data[typ])
			}
		})
	}
}

func TestPersonalImageShortcodeValidation(t *testing.T) {
	t.Parallel()
	svc := newHicliTestService(t, http.NotFoundHandler())
	for _, good := range []string{"blob-cat_01", "A", strings.Repeat("a", 100)} {
		if !ValidImagePackShortcode(good) {
			t.Fatalf("expected valid shortcode %q", good)
		}
	}
	for _, bad := range []string{"", "🥺", "可爱_cat", "+1", "a/b", "a.b", "a b", "bad:key", "a`b", "<a>", "a\nb", strings.Repeat("a", 101)} {
		if ValidImagePackShortcode(bad) {
			t.Fatalf("expected invalid shortcode %q", bad)
		}
		err := svc.SavePersonalImage(t.Context(), bad, "mxc://example.org/cat", []string{ImagePackUsageSticker}, nil, "")
		if !errors.Is(err, ErrImagePackShortcodeInvalid) || errors.Is(err, ErrImagePackInvalid) {
			t.Fatalf("shortcode %q: got %v, want ErrImagePackShortcodeInvalid only", bad, err)
		}
	}
}

func TestSuggestImagePackShortcode(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]string{
		"Blob Cat (1).png": "Blob_Cat_1_png",
		"可爱 cat":           "cat",
		"可爱":               "",
		"__a--b__":         "a--b",
		"blob_cat":         "blob_cat",
	} {
		if got := SuggestImagePackShortcode(raw); got != want {
			t.Errorf("SuggestImagePackShortcode(%q) = %q, want %q", raw, got, want)
		}
	}
	if got := SuggestImagePackShortcode(strings.Repeat("ab ", 60)); len(got) > 100 || !ValidImagePackShortcode(got) {
		t.Errorf("long suggestion %q is not a valid shortcode", got)
	}
}

func TestSavePersonalImageFile(t *testing.T) {
	t.Parallel()
	gifData, err := base64.StdEncoding.DecodeString("R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7")
	if err != nil {
		t.Fatal(err)
	}

	t.Run("uploads valid image with emoji shortcode", func(t *testing.T) {
		var uploads, puts int
		var uploadedType string
		accountData := map[string]string{}
		svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch {
			case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/upload"):
				uploads++
				uploadedType = r.Header.Get("Content-Type")
				_, _ = io.ReadAll(r.Body)
				io.WriteString(w, `{"content_uri":"mxc://example.org/uploaded1"}`)
			case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/account_data/"):
				key := path.Base(r.URL.Path)
				if v, ok := accountData[key]; ok {
					io.WriteString(w, v)
					return
				}
				w.WriteHeader(http.StatusNotFound)
				io.WriteString(w, `{"errcode":"M_NOT_FOUND"}`)
			case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/im.ponies.user_emotes"):
				puts++
				b, _ := io.ReadAll(r.Body)
				accountData["im.ponies.user_emotes"] = string(b)
				io.WriteString(w, `{}`)
			default:
				t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
				w.WriteHeader(http.StatusBadRequest)
			}
		}))

		imgPath := filepath.Join(t.TempDir(), "🥺")
		if err := os.WriteFile(imgPath, gifData, 0o600); err != nil {
			t.Fatal(err)
		}
		err := svc.SavePersonalImageFile(t.Context(), "pleading", imgPath, "🥺", "", []string{ImagePackUsageSticker, ImagePackUsageEmoticon}, "🥺")
		if err != nil {
			t.Fatal(err)
		}
		if uploads != 1 || puts != 1 || uploadedType != "image/gif" {
			t.Fatalf("uploads=%d puts=%d mime=%q", uploads, puts, uploadedType)
		}
		pack := ParseImagePackForUsage([]byte(accountData["im.ponies.user_emotes"]), "user", "Personal", ImagePackUsageSticker)
		if pack == nil || len(pack.Emojis) != 1 || pack.Emojis[0].Shortcode != "pleading" || pack.Emojis[0].URL != "mxc://example.org/uploaded1" {
			t.Fatalf("saved pack=%+v", pack)
		}
		// Duplicate shortcode fails before uploading again.
		err = svc.SavePersonalImageFile(t.Context(), "pleading", imgPath, "🥺", "", []string{ImagePackUsageSticker}, "")
		if !errors.Is(err, ErrImagePackShortcodeTaken) || uploads != 1 {
			t.Fatalf("duplicate err=%v uploads=%d", err, uploads)
		}
	})

	t.Run("rejects non-image before upload", func(t *testing.T) {
		svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t.Fatalf("unexpected network call: %s %s", r.Method, r.URL.Path)
		}))
		fakePNG := filepath.Join(t.TempDir(), "not-image.png")
		if err := os.WriteFile(fakePNG, []byte("plain text"), 0o600); err != nil {
			t.Fatal(err)
		}
		err := svc.SavePersonalImageFile(t.Context(), "cat", fakePNG, "not-image.png", "image/png", []string{ImagePackUsageSticker}, "")
		if !errors.Is(err, ErrImagePackNotImage) {
			t.Fatalf("expected ErrImagePackNotImage, got %v", err)
		}
	})
}

func TestNormalizeImagePackUsages(t *testing.T) {
	t.Parallel()
	if got := normalizeImagePackUsages([]string{"sticker", "sticker", "other", "emoticon"}); !slices.Equal(got, []string{"sticker", "emoticon"}) {
		t.Fatalf("normalized=%v", got)
	}
}
