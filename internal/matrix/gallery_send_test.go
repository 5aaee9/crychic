// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"crychic/internal/matrix/media"

	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"

	"crychic/internal/mxrich"
	"crychic/internal/state"
)

func galleryUploads() []*media.UploadedMedia {
	return []*media.UploadedMedia{
		{Content: &event.MessageEventContent{MsgType: event.MsgImage, Body: "one.gif", URL: "mxc://example.org/one", Info: &event.FileInfo{MimeType: "image/gif", Width: 80, Height: 50}},
			Extra: map[string]any{"info": map[string]any{"is_animated": false}}},
		{Content: &event.MessageEventContent{MsgType: event.MsgVideo, Body: "two.mp4", File: &event.EncryptedFileInfo{URL: "mxc://example.org/two"}, Info: &event.FileInfo{Duration: 2345, ThumbnailFile: &event.EncryptedFileInfo{URL: "mxc://example.org/thumb"}}}},
		{Content: &event.MessageEventContent{MsgType: event.MsgAudio, Body: "three.ogg", URL: "mxc://example.org/three"}},
		{Content: &event.MessageEventContent{MsgType: event.MsgFile, Body: "four.pdf", URL: "mxc://example.org/four"}},
	}
}

func TestGallerySendRoundTrip(t *testing.T) {
	t.Parallel()
	const roomID id.RoomID = "!r:example.org"
	svc := &Service{roomState: testRoomState(nil), store: state.NewStore()}
	gallery := Gallery{Items: galleryUploads(), Caption: mxrich.MarkdownDraft("**trip**"), Formatted: true,
		Relation: Relation{Thread: "$root", ReplyTo: &state.ReplyRef{EventID: "$reply", Sender: "@alice:x"}},
		Previews: []*event.BeeperLinkPreview{{MatchedURL: "https://example.org"}},
	}
	raw, err := svc.galleryContent(t.Context(), roomID, gallery, "@me:x")
	if err != nil {
		t.Fatal(err)
	}
	content := gjson.ParseBytes(raw)
	if content.Get("msgtype").Str != "dm.filament.gallery" || content.Get("body").Str != "trip" || !strings.Contains(content.Get("formatted_body").Str, "<strong>trip</strong>") || content.Get("format").Str != string(event.FormatHTML) {
		t.Fatal("missing gallery or formatted caption")
	}
	if content.Get("items").Exists() || len(content.Get("itemtypes.#.msgtype").Array()) != 0 || content.Get("itemtypes.0.info.is_animated").Type != gjson.False {
		t.Fatal("incorrect item metadata")
	}
	if content.Get("m\\.relates_to.event_id").Str != "$root" || content.Get("m\\.relates_to.m\\.in_reply_to.event_id").Str != "$reply" || content.Get("m\\.mentions.user_ids.0").Str != "@alice:x" || !content.Get("com\\.beeper\\.linkpreviews.0").Exists() {
		t.Fatal("thread, reply, mentions or preview lost")
	}
	msg := svc.convertEvent(&database.Event{ID: "$g", Type: event.EventMessage.Type, RoomID: roomID, Content: raw})
	if len(msg.Gallery) != 4 {
		t.Fatalf("got %d items", len(msg.Gallery))
	}
	for index, kind := range []event.MessageType{event.MsgImage, event.MsgVideo, event.MsgAudio, event.MsgFile} {
		if msg.Gallery[index].Type != kind || gallery.Items[index].Content.MsgType != kind || gallery.Items[index].Content.UnstableGalleryItemType != "" {
			t.Errorf("item %d changed order or modified the pending upload", index)
		}
	}
	if image := msg.Gallery[0]; image.Width != 80 || image.MIME != "image/gif" || image.Animated == nil || *image.Animated {
		t.Error("image dimensions or animation state lost")
	}
	if video := msg.Gallery[1]; video.File == nil || video.ThumbFile == nil || video.ThumbMXC != "mxc://example.org/thumb" || video.MXC != "mxc://example.org/two" {
		t.Error("encrypted video or thumbnail lost")
	}
}

func TestSendGalleryRetryKeepsOneEvent(t *testing.T) {
	t.Parallel()
	const roomID id.RoomID = "!r:example.org"
	type request struct {
		path string
		body string
	}
	requests := make(chan request, 2)
	responses := make(chan int, 1)
	svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/send/m.room.message/") {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
			}
			requests <- request{r.URL.Path, string(body)}
			if status, open := <-responses; open && status != http.StatusOK {
				w.WriteHeader(status)
				_, _ = io.WriteString(w, `{"errcode":"M_FORBIDDEN","error":"not allowed"}`)
				return
			}
			_, _ = io.WriteString(w, `{"event_id":"$sent"}`)
			return
		}
		_, _ = io.WriteString(w, "{}")
	}))
	defer close(responses)
	if err := svc.client.DB.Room.CreateRow(t.Context(), roomID); err != nil {
		t.Fatal(err)
	}
	svc.store.WithLock(func(st *state.Store) { st.Account.UserID = inviteSelf; st.Rooms[roomID] = &state.Room{ID: roomID} })
	complete := make(chan error, 1)
	handle := svc.client.EventHandler
	svc.client.EventHandler = func(evt any) {
		handle(evt)
		if sent, ok := evt.(*jsoncmd.SendComplete); ok {
			complete <- sent.Error
		}
	}
	gallery := Gallery{Items: galleryUploads(), Caption: mxrich.MarkdownDraft(strings.Repeat("x", maxPDUSize))}
	if err := svc.SendGallery(t.Context(), roomID, gallery); !errors.Is(err, ErrGalleryTooLarge) {
		t.Fatalf("oversize send: %v", err)
	}
	gallery.Caption = mxrich.MarkdownDraft("one caption")
	if err := svc.SendGallery(t.Context(), roomID, gallery); err != nil {
		t.Fatal(err)
	}
	readRequest := func() request {
		t.Helper()
		select {
		case sent := <-requests:
			return sent
		case <-time.After(3 * time.Second):
			t.Fatal("no gallery request")
			return request{}
		}
	}
	respond := func(status int) error {
		t.Helper()
		responses <- status
		select {
		case err := <-complete:
			return err
		case <-time.After(3 * time.Second):
			t.Fatal("no send result")
			return nil
		}
	}
	echo := func() state.Message {
		t.Helper()
		var msg state.Message
		svc.store.WithRLock(func(st *state.Store) {
			messages := st.Timelines[roomID]
			if len(messages) != 1 {
				t.Errorf("got %d messages instead of one", len(messages))
				return
			}
			msg = *messages[0]
		})
		return msg
	}
	first := readRequest()
	content := gjson.Parse(first.body)
	if content.Get("body").Str != "one caption" || content.Get("itemtypes.#").Int() != 4 || content.Get("itemtypes.0.info.is_animated").Type != gjson.False {
		t.Fatal("wrong gallery sent")
	}
	pending := echo()
	if !pending.IsPending || len(pending.Gallery) != 4 {
		t.Fatal("no pending gallery")
	}
	if err := respond(http.StatusForbidden); err == nil || echo().SendError == "" {
		t.Fatal("failed gallery not marked for retry")
	}
	if err := svc.ResendMessage(t.Context(), roomID, pending.TransactionID); err != nil {
		t.Fatal(err)
	}
	if retry := readRequest(); retry != first {
		t.Fatal("retry changed transaction or gallery")
	}
	if err := respond(http.StatusOK); err != nil {
		t.Fatal(err)
	}
	if sent := echo(); sent.IsPending || sent.EventID != "$sent" || sent.SendError != "" || len(sent.Gallery) != 4 {
		t.Fatal("retry did not replace the pending gallery")
	}
}

func TestGallerySendEmptyCaptionAndLimits(t *testing.T) {
	t.Parallel()
	const roomID id.RoomID = "!r:example.org"
	store := state.NewStore()
	svc := NewLocalService(store)
	gallery := Gallery{Items: galleryUploads(), Relation: Relation{Thread: "$root"}}
	raw, err := svc.galleryContent(t.Context(), roomID, gallery, "@me:x")
	if err != nil {
		t.Fatal(err)
	}
	content := gjson.ParseBytes(raw)
	if content.Get("body").Type != gjson.String || content.Get("body").Str != "" || content.Get("format").Exists() || !content.Get("m\\.relates_to.is_falling_back").Bool() {
		t.Fatal("expected explicit empty caption and thread fallback")
	}
	gallery.Items[0].Content.Body = strings.Repeat("x", 46000)
	if _, err := svc.galleryContent(t.Context(), roomID, gallery, "@me:x"); err != nil {
		t.Fatal(err)
	}
	store.WithLock(func(st *state.Store) { st.Rooms[roomID] = &state.Room{ID: roomID, IsEncrypted: true} })
	if _, err := svc.galleryContent(t.Context(), roomID, gallery, "@me:x"); !errors.Is(err, ErrGalleryTooLarge) {
		t.Fatalf("encrypted gallery: %v", err)
	}
	gallery.Items = gallery.Items[:1]
	if _, err := svc.galleryContent(t.Context(), roomID, gallery, "@me:x"); !errors.Is(err, ErrInvalidGallery) {
		t.Fatalf("single upload: %v", err)
	}
}
