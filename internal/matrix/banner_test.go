// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestExtractBannerFromProfile(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		extra map[string]any
		want  id.ContentURIString
	}{
		{"none", nil, ""},
		{"stable", map[string]any{"m.banner_url": "mxc://a.org/x"}, "mxc://a.org/x"},
		{"unstable", map[string]any{"chat.commet.profile_banner": "mxc://a.org/y"}, "mxc://a.org/y"},
		{"stable wins", map[string]any{"m.banner_url": "mxc://a.org/x", "chat.commet.profile_banner": "mxc://a.org/y"}, "mxc://a.org/x"},
		{"invalid stable falls back", map[string]any{"m.banner_url": "https://a.org/x.png", "chat.commet.profile_banner": "mxc://a.org/y"}, "mxc://a.org/y"},
		{"not mxc", map[string]any{"m.banner_url": "https://a.org/x.png"}, ""},
		{"not string", map[string]any{"m.banner_url": 5}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := extractBannerFromProfile(&mautrix.RespUserProfile{Extra: c.extra})
			if got != c.want {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
	if got := extractBannerFromProfile(nil); got != "" {
		t.Fatalf("nil profile: got %q", got)
	}
}

func TestRoomBannerFromContent(t *testing.T) {
	t.Parallel()
	cases := []struct {
		raw  string
		want id.ContentURIString
	}{
		{`{"url":"mxc://a.org/b","info":{"mimetype":"image/jpeg"}}`, "mxc://a.org/b"},
		{`{}`, ""},
		{`{"url":"https://a.org/b.png"}`, ""},
		{`not json`, ""},
	}
	for _, c := range cases {
		if got := roomBannerFromContent(jsontext.Value(c.raw)); got != c.want {
			t.Errorf("%s: got %q, want %q", c.raw, got, c.want)
		}
	}
}

func TestClearOwnBannerClearsEveryKey(t *testing.T) {
	t.Parallel()
	var requests []string
	svc, _ := tzTestService(t, func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.Path)
		if strings.HasSuffix(r.URL.Path, "/m.banner_url") {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"errcode":"M_NOT_FOUND","error":"no such field"}`)
			return
		}
		_, _ = io.WriteString(w, "{}")
	}, nil)
	if err := svc.ClearOwnBanner(t.Context()); err != nil {
		t.Fatal(err)
	}
	const prefix = "DELETE /_matrix/client/v3/profile/@alice:example.org/"
	if want := []string{prefix + "chat.commet.profile_banner", prefix + "m.banner_url"}; !slices.Equal(requests, want) {
		t.Fatalf("requests = %q, want %q", requests, want)
	}
}

func TestClearRoomBannerClearsSetTypes(t *testing.T) {
	t.Parallel()
	var cleared []string
	svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			cleared = append(cleared, r.URL.Path)
		}
		_, _ = io.WriteString(w, `{"event_id":"$sent"}`)
	}))
	const room = id.RoomID("!banner:example.org")
	const prefix = "/_matrix/client/v3/rooms/" + string(room) + "/state/"
	if err := svc.ClearRoomBanner(t.Context(), room); err != nil {
		t.Fatal(err)
	}
	if want := []string{prefix + "page.codeberg.everypizza.room.banner/"}; !slices.Equal(cleared, want) {
		t.Fatalf("without a stable banner: cleared %q, want %q", cleared, want)
	}
	cleared = nil
	setRoomState(t, svc, room, roomBannerType("m.room.banner"), "", `{"url":"mxc://example.org/banner"}`)
	if err := svc.ClearRoomBanner(t.Context(), room); err != nil {
		t.Fatal(err)
	}
	if want := []string{prefix + "page.codeberg.everypizza.room.banner/", prefix + "m.room.banner/"}; !slices.Equal(cleared, want) {
		t.Fatalf("with a stable banner: cleared %q, want %q", cleared, want)
	}
}

func TestSendStickerNamesSourcePack(t *testing.T) {
	t.Parallel()
	sent := make(chan []byte, 1)
	svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/send/m.sticker/") {
			body, _ := io.ReadAll(r.Body)
			sent <- body
		}
		_, _ = io.WriteString(w, `{"event_id":"$sent"}`)
	}))
	if err := svc.client.DB.Room.CreateRow(t.Context(), testBotRoom); err != nil {
		t.Fatal(err)
	}
	sticker := state.CustomEmoji{Shortcode: "cat", URL: "mxc://example.org/cat"}
	pack := &ImageSourcePackRef{RoomID: "!packs:example.org", StateKey: "cats"}
	if err := svc.SendSticker(t.Context(), testBotRoom, sticker, pack, Relation{}); err != nil {
		t.Fatal(err)
	}
	var content map[string]jsontext.Value
	select {
	case body := <-sent:
		if err := json.Unmarshal(body, &content); err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("sticker was not sent")
	}
	for _, key := range []string{"m.image_source_packs", "com.beeper.msc4459.image_source_packs"} {
		var refs map[string]ImageSourcePackRef
		if err := json.Unmarshal(content[key], &refs); err != nil {
			t.Fatal(err)
		}
		if ref := refs["mxc://example.org/cat"]; ref.RoomID != pack.RoomID || ref.StateKey != pack.StateKey {
			t.Errorf("%s = %+v", key, content[key])
		}
	}
}
