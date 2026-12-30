// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"crychic/internal/matrix/media"

	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/mxrich"
	"crychic/internal/state"
)

// A caption is rendered as a text message is, with mention links and the
// mentions they add, while the filename keeps its own field.
func TestSendMediaCaptionRendersLikeText(t *testing.T) {
	t.Parallel()
	const roomID id.RoomID = "!r:example.org"
	bodies := make(chan string, 4)
	svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/send/m.room.message/") {
			body, _ := io.ReadAll(r.Body)
			bodies <- string(body)
			_, _ = io.WriteString(w, `{"event_id":"$sent"}`)
			return
		}
		_, _ = io.WriteString(w, "{}")
	}))
	if err := svc.client.DB.Room.CreateRow(t.Context(), roomID); err != nil {
		t.Fatal(err)
	}
	svc.store.WithLock(func(st *state.Store) { st.Account.UserID = inviteSelf; st.Rooms[roomID] = &state.Room{ID: roomID} })
	media := func() *media.UploadedMedia {
		return &media.UploadedMedia{Content: &event.MessageEventContent{MsgType: event.MsgImage, Body: "a.png", FileName: "a.png", URL: "mxc://example.org/a"}}
	}
	sent := func() gjson.Result {
		t.Helper()
		select {
		case body := <-bodies:
			return gjson.Parse(body)
		case <-time.After(3 * time.Second):
			t.Fatal("no media sent")
			return gjson.Result{}
		}
	}
	const caption = "see https://example.org/x and @alice_b_c:example.org **bold**"
	const plainCaption = "see https://example.org/x and @alice_b_c:example.org bold"

	if err := svc.SendMedia(t.Context(), roomID, media(), mxrich.MarkdownDraft(caption), true, Relation{}); err != nil {
		t.Fatal(err)
	}
	got := sent()
	if got.Get("body").Str != plainCaption || got.Get("filename").Str != "a.png" || got.Get("format").Str != "org.matrix.custom.html" {
		t.Fatalf("formatted caption sent as %s", got.Raw)
	}
	html := got.Get("formatted_body").Str
	if !strings.Contains(html, `<a href="https://matrix.to/#/@alice_b_c:example.org">`) || !strings.Contains(html, "<strong>bold</strong>") {
		t.Fatalf("formatted_body = %q", html)
	}
	if ids := got.Get("m\\.mentions.user_ids").Array(); len(ids) != 1 || ids[0].Str != "@alice_b_c:example.org" {
		t.Fatalf("mentions = %s", got.Get("m\\.mentions").Raw)
	}

	if err := svc.SendMedia(t.Context(), roomID, media(), mxrich.MarkdownDraft(caption), false, Relation{}); err != nil {
		t.Fatal(err)
	}
	if got := sent(); got.Get("body").Str != caption || got.Get("formatted_body").Exists() || got.Get("filename").Str != "a.png" {
		t.Fatalf("unformatted caption sent as %s", got.Raw)
	}

	if err := svc.SendMedia(t.Context(), roomID, media(), mxrich.MarkdownDraft("  "), true, Relation{}); err != nil {
		t.Fatal(err)
	}
	if got := sent(); got.Get("body").Str != "a.png" || got.Get("formatted_body").Exists() {
		t.Fatalf("uncaptioned media sent as %s", got.Raw)
	}
}
