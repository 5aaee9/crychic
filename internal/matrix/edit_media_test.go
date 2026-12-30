// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/mxrich"
	"crychic/internal/state"
)

func newCaptionEditTestService(t *testing.T, requests chan<- string, status int) *Service {
	t.Helper()
	var count atomic.Int32
	return newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/send/m.room.message/") {
			body, _ := io.ReadAll(r.Body)
			requests <- string(body)
			w.WriteHeader(status)
			if status == http.StatusOK {
				_, _ = fmt.Fprintf(w, `{"event_id":"$edit%d"}`, count.Add(1))
			} else {
				_, _ = io.WriteString(w, `{"errcode":"M_FORBIDDEN","error":"not allowed"}`)
			}
			return
		}
		_, _ = io.WriteString(w, "{}")
	}))
}

func nextCaptionEditRequest(t *testing.T, requests <-chan string) gjson.Result {
	t.Helper()
	select {
	case raw := <-requests:
		return gjson.Parse(raw)
	case <-time.After(3 * time.Second):
		t.Fatal("no edit request")
		return gjson.Result{}
	}
}

func putCaptionTestEvent(t *testing.T, svc *Service, roomID id.RoomID, ev *database.Event, msg *state.Message) {
	t.Helper()
	if err := svc.client.DB.Room.CreateRow(context.Background(), roomID); err != nil {
		t.Fatal(err)
	}
	cacheTestEvent(svc, ev.RowID, ev)
	svc.store.WithLock(func(st *state.Store) {
		st.Account.UserID = inviteSelf
		st.Rooms[roomID] = &state.Room{ID: roomID}
		st.UpsertMessageLocked(roomID, msg)
	})
}

func TestEditMediaCaptionPreservesMedia(t *testing.T) {
	t.Parallel()
	const roomID id.RoomID = "!caption:example.org"
	requests := make(chan string, 1)
	svc := newCaptionEditTestService(t, requests, http.StatusOK)
	putCaptionTestEvent(t, svc, roomID, &database.Event{
		RowID: 1, ID: "$img", RoomID: roomID, Sender: inviteSelf, Type: event.EventMessage.Type,
		Content: []byte(`{"msgtype":"m.image","body":"old caption","filename":"photo.png","url":"mxc://example.org/img","info":{"mimetype":"image/png","w":640,"h":480,"size":42},"com.example.extra":{"a":1}}`),
	}, &state.Message{
		EventID: "$img", RoomID: roomID, Sender: inviteSelf, SenderName: "Me",
		MsgType: string(event.MsgImage), Body: "old caption", MediaMXC: "mxc://example.org/img",
		MediaFilename: "photo.png", MediaWidth: 640, MediaHeight: 480, Timestamp: time.Now(),
	})

	if err := svc.EditMediaCaption(context.Background(), roomID, "$img", mxrich.MarkdownDraft("new **caption**"), true, nil); err != nil {
		t.Fatal(err)
	}
	got := nextCaptionEditRequest(t, requests)
	if got.Get("m\\.relates_to.rel_type").Str != string(event.RelReplace) || got.Get("m\\.relates_to.event_id").Str != "$img" {
		t.Fatalf("relation = %s", got.Get("m\\.relates_to").Raw)
	}
	nc := got.Get("m\\.new_content")
	if nc.Get("msgtype").Str != string(event.MsgImage) || nc.Get("url").Str != "mxc://example.org/img" || nc.Get("filename").Str != "photo.png" ||
		nc.Get("info.w").Int() != 640 || nc.Get("info.h").Int() != 480 || nc.Get("com\\.example\\.extra.a").Int() != 1 {
		t.Fatalf("media fields lost: %s", nc.Raw)
	}
	if nc.Get("body").Str != "new caption" || nc.Get("format").Str != string(event.FormatHTML) || !strings.Contains(nc.Get("formatted_body").Str, "<strong>caption</strong>") {
		t.Fatalf("caption fields = %s", nc.Raw)
	}
	svc.store.WithRLock(func(st *state.Store) {
		msg := st.Timelines[roomID][0]
		if msg.Body != "new caption" || !strings.Contains(msg.FormattedBody, "<strong>caption</strong>") || !msg.IsEdited {
			t.Fatalf("local message after edit: %+v", msg)
		}
		if msg.MediaMXC != "mxc://example.org/img" || msg.MediaFilename != "photo.png" || msg.MediaWidth != 640 {
			t.Fatalf("media fields after edit: %+v", msg)
		}
	})
}

func TestEditMediaCaptionGalleryKeepsItems(t *testing.T) {
	t.Parallel()
	const roomID id.RoomID = "!gallerycaption:example.org"
	requests := make(chan string, 2)
	svc := newCaptionEditTestService(t, requests, http.StatusOK)
	putCaptionTestEvent(t, svc, roomID, &database.Event{
		RowID: 1, ID: "$gallery", RoomID: roomID, Sender: inviteSelf, Type: event.EventMessage.Type,
		Content: []byte(`{"msgtype":"dm.filament.gallery","body":"before","filename":"gallery","itemtypes":[{"itemtype":"m.file","body":"a.pdf","url":"mxc://example.org/a","info":{"mimetype":"application/pdf"}},{"itemtype":"m.image","body":"b.png","url":"mxc://example.org/b","info":{"w":10,"h":20}}]}`),
	}, &state.Message{
		EventID: "$gallery", RoomID: roomID, Sender: inviteSelf, SenderName: "Me",
		MsgType: string(event.MsgUnstableGallery), Body: "before",
		Gallery: []state.MediaItem{
			{Type: event.MsgFile, Body: "a.pdf", MXC: "mxc://example.org/a", Filename: "a.pdf"},
			{Type: event.MsgImage, Body: "b.png", MXC: "mxc://example.org/b", Filename: "b.png"},
		},
		Timestamp: time.Now(),
	})

	if err := svc.EditMediaCaption(context.Background(), roomID, "$gallery", mxrich.MarkdownDraft("after"), false, nil); err != nil {
		t.Fatal(err)
	}
	nc := nextCaptionEditRequest(t, requests).Get("m\\.new_content")
	if nc.Get("msgtype").Str != string(event.MsgUnstableGallery) || nc.Get("body").Str != "after" || nc.Get("itemtypes.#").Int() != 2 {
		t.Fatalf("gallery edit content = %s", nc.Raw)
	}
	if nc.Get("itemtypes.0.info.mimetype").Str != "application/pdf" || nc.Get("itemtypes.1.info.h").Int() != 20 {
		t.Fatalf("gallery items lost: %s", nc.Get("itemtypes").Raw)
	}
	svc.store.WithRLock(func(st *state.Store) {
		msg := st.Timelines[roomID][0]
		if msg.Body != "after" || len(msg.Gallery) != 2 || msg.Gallery[0].MXC != "mxc://example.org/a" || msg.Gallery[1].MXC != "mxc://example.org/b" {
			t.Fatalf("local gallery after edit: %+v", msg)
		}
	})

	if err := svc.EditMediaCaption(context.Background(), roomID, "$gallery", mxrich.Draft{}, false, nil); err != nil {
		t.Fatal(err)
	}
	nc = nextCaptionEditRequest(t, requests).Get("m\\.new_content")
	if nc.Get("body").Str != "" || nc.Get("formatted_body").Exists() || nc.Get("itemtypes.#").Int() != 2 {
		t.Fatalf("cleared gallery caption = %s", nc.Raw)
	}
}

func TestEditMediaCaptionClearsCaption(t *testing.T) {
	t.Parallel()
	const roomID id.RoomID = "!clearcaption:example.org"
	requests := make(chan string, 1)
	svc := newCaptionEditTestService(t, requests, http.StatusOK)
	putCaptionTestEvent(t, svc, roomID, &database.Event{
		RowID: 1, ID: "$img", RoomID: roomID, Sender: inviteSelf, Type: event.EventMessage.Type,
		Content: []byte(`{"msgtype":"m.file","body":"report **notes**","filename":"report.pdf","url":"mxc://example.org/report","info":{"mimetype":"application/pdf"}}`),
	}, &state.Message{
		EventID: "$img", RoomID: roomID, Sender: inviteSelf, SenderName: "Me",
		MsgType: string(event.MsgFile), Body: "report **notes**", FormattedBody: "<strong>notes</strong>",
		MediaMXC: "mxc://example.org/report", MediaFilename: "report.pdf", Timestamp: time.Now(),
	})

	if err := svc.EditMediaCaption(context.Background(), roomID, "$img", mxrich.MarkdownDraft("  "), false, nil); err != nil {
		t.Fatal(err)
	}
	nc := nextCaptionEditRequest(t, requests).Get("m\\.new_content")
	if nc.Get("body").Str != "report.pdf" || nc.Get("formatted_body").Exists() || nc.Get("format").Exists() || nc.Get("filename").Str != "report.pdf" || nc.Get("url").Str != "mxc://example.org/report" {
		t.Fatalf("cleared caption content = %s", nc.Raw)
	}
	svc.store.WithRLock(func(st *state.Store) {
		msg := st.Timelines[roomID][0]
		if msg.Body != "report.pdf" || msg.FormattedBody != "" || !msg.IsEdited || msg.MediaFilename != "report.pdf" {
			t.Fatalf("local message after clearing caption: %+v", msg)
		}
	})
}

func TestEditMediaCaptionRejectedKeepsOriginal(t *testing.T) {
	t.Parallel()
	const roomID id.RoomID = "!rejectcaption:example.org"
	requests := make(chan string, 1)
	svc := newCaptionEditTestService(t, requests, http.StatusForbidden)
	putCaptionTestEvent(t, svc, roomID, &database.Event{
		RowID: 1, ID: "$img", RoomID: roomID, Sender: inviteSelf, Type: event.EventMessage.Type,
		Content: []byte(`{"msgtype":"m.image","body":"old caption","filename":"photo.png","url":"mxc://example.org/img"}`),
	}, &state.Message{
		EventID: "$img", RoomID: roomID, Sender: inviteSelf, SenderName: "Me",
		MsgType: string(event.MsgImage), Body: "old caption", MediaMXC: "mxc://example.org/img",
		MediaFilename: "photo.png", Timestamp: time.Now(),
	})

	if err := svc.EditMediaCaption(context.Background(), roomID, "$img", mxrich.MarkdownDraft("new caption"), false, nil); err == nil {
		t.Fatal("rejected caption edit returned nil")
	}
	nextCaptionEditRequest(t, requests)
	svc.store.WithRLock(func(st *state.Store) {
		msg := st.Timelines[roomID][0]
		if msg.Body != "old caption" || msg.IsEdited {
			t.Fatalf("rejected edit changed local message: %+v", msg)
		}
	})
}

func TestEditMediaCaptionRequiresOriginal(t *testing.T) {
	t.Parallel()
	const roomID id.RoomID = "!missingcaption:example.org"
	requests := make(chan string, 1)
	svc := newCaptionEditTestService(t, requests, http.StatusOK)
	if err := svc.client.DB.Room.CreateRow(context.Background(), roomID); err != nil {
		t.Fatal(err)
	}
	if err := svc.EditMediaCaption(context.Background(), roomID, "$missing", mxrich.MarkdownDraft("caption"), false, nil); err == nil {
		t.Fatal("missing original returned nil")
	}
	select {
	case body := <-requests:
		t.Fatalf("missing original still sent: %s", body)
	default:
	}
}

func TestConvertEventEditedMediaCaptionKeepsMedia(t *testing.T) {
	t.Parallel()
	const roomID id.RoomID = "!receivedcaption:example.org"
	svc := &Service{roomState: testRoomState(nil)}
	original := &database.Event{
		RowID: 1, ID: "$img", RoomID: roomID, Sender: "@a:example.org", Type: event.EventMessage.Type,
		Content: []byte(`{"msgtype":"m.image","body":"old","filename":"photo.png","url":"mxc://example.org/img","info":{"mimetype":"image/png","w":10,"h":20}}`),
	}
	cacheTestEvent(svc, original.RowID, original)
	original.LastEditRowID = 2
	cacheTestEvent(svc, 2, &database.Event{
		RowID: 2, ID: "$edit", RoomID: roomID, Type: event.EventMessage.Type,
		Content: []byte(`{"m.new_content":{"msgtype":"m.image","body":"new","filename":"photo.png","url":"mxc://example.org/img","info":{"mimetype":"image/png","w":10,"h":20},"format":"org.matrix.custom.html","formatted_body":"<em>new</em>"}}`),
	})
	msg := svc.convertEvent(original)
	if msg == nil || !msg.IsEdited || msg.Body != "new" || msg.FormattedBody != "<em>new</em>" || msg.MsgType != string(event.MsgImage) ||
		msg.MediaMXC != "mxc://example.org/img" || msg.MediaFilename != "photo.png" || msg.MediaWidth != 10 {
		t.Fatalf("edited media message = %+v", msg)
	}
}

func TestEditMediaCaptionAddsCaption(t *testing.T) {
	t.Parallel()
	for _, legacy := range []bool{false, true} {
		name := "modern"
		if legacy {
			name = "legacy"
		}
		t.Run(name, func(t *testing.T) {
			const roomID id.RoomID = "!addcaption:example.org"
			requests := make(chan string, 1)
			svc := newCaptionEditTestService(t, requests, http.StatusOK)
			content := `{"msgtype":"m.image","body":"photo.png","filename":"photo.png","url":"mxc://example.org/img"}`
			mediaFilename := "photo.png"
			if legacy {
				content = `{"msgtype":"m.image","body":"photo.png","url":"mxc://example.org/img"}`
				mediaFilename = ""
			}
			putCaptionTestEvent(t, svc, roomID, &database.Event{
				RowID: 1, ID: "$img", RoomID: roomID, Sender: inviteSelf, Type: event.EventMessage.Type,
				Content: []byte(content),
			}, &state.Message{
				EventID: "$img", RoomID: roomID, Sender: inviteSelf, SenderName: "Me",
				MsgType: string(event.MsgImage), Body: "photo.png", MediaMXC: "mxc://example.org/img",
				MediaFilename: mediaFilename,
				Timestamp:     time.Now(),
			})
			if err := svc.EditMediaCaption(context.Background(), roomID, "$img", mxrich.MarkdownDraft("look"), false, nil); err != nil {
				t.Fatal(err)
			}
			nc := nextCaptionEditRequest(t, requests).Get("m\\.new_content")
			if nc.Get("body").Str != "look" || nc.Get("filename").Str != "photo.png" || nc.Get("url").Str != "mxc://example.org/img" {
				t.Fatalf("added caption content = %s", nc.Raw)
			}
			svc.store.WithRLock(func(st *state.Store) {
				msg := st.Timelines[roomID][0]
				if msg.Body != "look" || msg.MediaFilename != "photo.png" || !msg.IsEdited {
					t.Fatalf("local message after adding caption: %+v", msg)
				}
			})
		})
	}
}
