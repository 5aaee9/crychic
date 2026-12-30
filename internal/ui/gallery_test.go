// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func galleryTestApp(t *testing.T, hidden bool) (*App, *nsgotest.App, *state.Message) {
	t.Helper()
	msg := &state.Message{
		EventID: "$gallery", RoomID: "!g:example.org", Sender: "@me:example.org", SenderName: "Alice",
		MsgType: string(event.MsgUnstableGallery), Body: "A joint caption",
		Gallery: []state.MediaItem{
			{Type: event.MsgImage, Body: "one.png", MXC: "mxc://ex/same"},
			{Type: event.MsgVideo, Body: "movie.mp4", MXC: "mxc://ex/video", ThumbMXC: "mxc://ex/poster"},
			{Type: event.MsgFile, Body: "map.pdf", MXC: "mxc://ex/map"},
			{Type: event.MsgImage, Body: "again.png", MXC: "mxc://ex/same"},
			{Type: event.MsgAudio, Body: "audio.ogg", MXC: "mxc://ex/audio"},
		},
	}
	store := state.NewStore()
	store.WithLock(func(s *state.Store) {
		s.Account.LoggedIn, s.Account.Verified = true, true
		s.Account.UserID = msg.Sender
		s.Rooms[msg.RoomID] = &state.Room{ID: msg.RoomID, Name: "Test room", HistoryStart: state.HistoryReached}
		s.UpsertMessageLocked(msg.RoomID, msg)
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), store)
	if hidden {
		a.mediaPreviewHook = &fakeMediaPreview{notify: a.NotifyStateChanged}
	}
	a.SetInitialRoom(msg.RoomID)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 800))
	app.Settle()
	return a, app, msg
}

func TestGalleryMixedLayoutAndReveal(t *testing.T) {
	a, app, _ := galleryTestApp(t, true)
	app.Resize(380, 800)
	a.activePane.Set(paneChat)
	app.Settle()
	before := app.QueryMounted("label:Show media")
	if len(before) != 3 {
		t.Fatalf("hidden tiles: %d", len(before))
	}
	first, video, last := before[0].WindowFrame(), before[1].WindowFrame(), before[2].WindowFrame()
	file, audio := app.Find("text:map.pdf").WindowFrame(), app.Find("text:audio.ogg").WindowFrame()
	caption := app.Find("text:A joint caption").WindowFrame()
	if first.Size.Width <= 0 || first.Origin.Y != video.Origin.Y || first.Origin.X+first.Size.Width > video.Origin.X ||
		video.Origin.X+video.Size.Width > 380 || video.Origin.Y >= file.Origin.Y || file.Origin.Y >= last.Origin.Y ||
		last.Origin.Y >= audio.Origin.Y || audio.Origin.Y >= caption.Origin.Y {
		t.Fatalf("mixed gallery order or width: %+v %+v %+v %+v %+v", first, video, file, last, audio)
	}
	app.Press("label:Show media >> nth=1")
	waitUntil(t, app, "reveal all items", func() bool {
		return len(app.QueryMounted("label:View image")) == 2 && len(app.QueryMounted("label:Play video")) == 1
	})
	if a.lightbox.Get() != nil || app.Find("label:Play video").WindowFrame() != video || app.Find("text:map.pdf").WindowFrame() != file {
		t.Fatal("reveal opened the viewer or moved gallery items")
	}
	app.Press("label:View image >> nth=1")
	if cur := a.lightbox.Get(); cur == nil || cur.GalleryIndex != 2 || cur.Caption != "again.png" {
		t.Fatal("clicking a repeated MXC must open that occurrence")
	}
}

func TestGalleryViewerKeepsOrderAndRepeatedMedia(t *testing.T) {
	a, app, msg := galleryTestApp(t, false)
	app.Press("label:Play video")
	cur := a.lightbox.Get()
	if cur == nil || !cur.IsVideo || cur.EventID != msg.EventID || cur.Thumb.MXC != "mxc://ex/poster" || cur.GalleryIndex != 1 || len(cur.Gallery) != 3 {
		t.Fatal("viewer did not open on the selected video within the gallery")
	}
	app.Press("label:Next")
	if cur := a.lightbox.Get(); cur.Caption != "again.png" || cur.GalleryIndex != 2 || cur.MXC != "mxc://ex/same" {
		t.Fatalf("next = %q at %d", cur.Caption, cur.GalleryIndex)
	}
	app.Press("label:Previous")
	app.Press("label:Previous")
	if cur := a.lightbox.Get(); cur.Caption != "one.png" || cur.GalleryIndex != 0 {
		t.Fatalf("first = %q at %d", cur.Caption, cur.GalleryIndex)
	}
}

func TestGalleryViewerKeepsEditsByPosition(t *testing.T) {
	a, app, msg := galleryTestApp(t, false)
	first := attachment{msg, 0}.lightboxTarget()
	last := first.Gallery[2]
	first.Data = zoomTestPNG(t, 40, 20)
	last.Data = first.Data
	a.lightbox.Set(first)

	rotate := func() *lightboxTarget {
		t.Helper()
		waitUntil(t, app, "edit button visible", func() bool { return app.Exists("label:Edit image") })
		app.Press("label:Edit image")
		app.Press("label:Rotate right")
		app.Press("text:Done")
		edited := a.lightbox.Get()
		if edited == nil || edited.Width != 20 || edited.Height != 40 || len(edited.Data) == 0 {
			t.Fatal("expected the rotated image after Done")
		}
		return edited
	}
	editedFirst := rotate()
	app.Press("label:Next")
	app.Press("label:Next")
	if a.lightbox.Get() != last {
		t.Fatal("editing the first image changed a later occurrence of the same MXC")
	}
	editedLast := rotate()
	app.Press("label:Previous")
	app.Press("label:Previous")
	if a.lightbox.Get() != editedFirst {
		t.Error("returning to the first image lost its edit")
	}
	app.Press("label:Next")
	app.Press("label:Next")
	if a.lightbox.Get() != editedLast {
		t.Error("returning to the last image lost its edit")
	}
}

func TestGalleryAttachmentPaneAndReplacement(t *testing.T) {
	a, app, msg := galleryTestApp(t, false)
	a.toggleRightPane("attachments")
	app.Settle()
	app.Find("text:Media (3)")
	app.Press("text:Files (2)")
	if len(app.QueryMounted("text:audio.ogg")) != 2 {
		t.Fatal("audio not shown in both panels")
	}
	a.store.WithLock(func(s *state.Store) {
		msg.Gallery = []state.MediaItem{{Type: event.MsgFile, Body: "new.pdf", MXC: "mxc://ex/new"}}
		s.TimelineRev[msg.RoomID]++
	})
	a.NotifyStateChanged()
	app.Settle()
	if len(app.QueryMounted("text:new.pdf")) != 2 || len(app.QueryMounted("label:View image")) != 0 || len(app.QueryMounted("text:audio.ogg")) != 0 {
		t.Fatal("items stayed stale after a gallery-only edit")
	}
}

func TestGalleryRepeatedTilesInAttachmentPane(t *testing.T) {
	a, app, msg := galleryTestApp(t, false)
	a.store.WithLock(func(s *state.Store) {
		msg.Gallery = []state.MediaItem{msg.Gallery[0], msg.Gallery[0], msg.Gallery[0], msg.Gallery[3]}
		s.TimelineRev[msg.RoomID]++
	})
	a.NotifyStateChanged()
	a.toggleRightPane("attachments")
	app.Settle()
	tiles := app.QueryMounted("label:View image")
	if len(tiles) != 8 {
		t.Fatalf("expected four tiles per panel, got %d total", len(tiles))
	}
	app.Press("label:View image >> nth=7")
	if cur := a.lightbox.Get(); cur == nil || cur.Caption != "again.png" || cur.GalleryIndex != 3 {
		t.Fatal("wrong attachment selected in the second row")
	}
}

func TestGalleryRemountAfterScrolling(t *testing.T) {
	a, app, msg := galleryTestApp(t, false)
	a.store.WithLock(func(store *state.Store) {
		for i := range 120 {
			store.UpsertMessageLocked(msg.RoomID, &state.Message{
				RoomID: msg.RoomID, EventID: id.EventID(fmt.Sprintf("$later%d", i)),
				Sender: msg.Sender, Body: "later", Timestamp: time.Unix(int64(i+1), 0),
			})
		}
	})
	a.NotifyStateChanged()
	app.Settle()
	app.ScrollTo("id:chat-timeline-scroll", core.Point{Y: 10000})
	app.Settle()
	if len(app.Query("label:Play video")) != 0 {
		t.Fatal("gallery still visible outside overscan")
	}
	app.ScrollTo("id:chat-timeline-scroll", core.Point{})
	app.Settle()
	app.Press("label:Play video")
	if cur := a.lightbox.Get(); cur == nil || cur.EventID != msg.EventID || cur.GalleryIndex != 1 {
		t.Fatal("remounted tile lost its gallery")
	}
}

func TestGalleryCaptionAndEmptyPreview(t *testing.T) {
	for _, kind := range []string{"m.gallery", "dm.filament.gallery"} {
		msg := &state.Message{MsgType: kind, Sender: "@me:ex", EventID: "$g"}
		if messageEditableBy(msg, msg.Sender) {
			t.Fatal("text-only editing would discard the gallery")
		}
		for _, caption := range []string{"", "trip"} {
			msg.Body = caption
			msgs := locales.In("zh-Hans")
			_, preview := formatMessagePreview(msgs, matrix.BuildMessagePreview(msg, "", false))
			reply := formatReplyRefSnippet(msgs, state.ReplyRefFromMessage(msg))
			want := caption
			if want == "" {
				want = "图库"
			}
			if preview != want || reply != want {
				t.Fatalf("preview %q, reply %q, want %q", preview, reply, want)
			}
		}
	}
}
