// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"errors"
	"testing"
	"time"

	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestDecryptedGallery(t *testing.T) {
	t.Parallel()
	msg := (&Service{}).convertEvent(&database.Event{
		ID: "$gallery", RoomID: "!r:example.org", Sender: "@alice:example.org",
		Type: event.EventEncrypted.Type, DecryptedType: event.EventMessage.Type,
		Decrypted: []byte(`{"msgtype":"dm.filament.gallery","body":"trip","format":"org.matrix.custom.html","formatted_body":"<b>trip</b>",
			"itemtypes":[
				{"itemtype":"m.image","body":"view","filename":"a.gif","file":{"url":"mxc://ex/a","v":"v2"},
				 "info":{"w":800,"h":600,"mimetype":"image/gif","is_animated":false}},
				{"itemtype":"m.file","body":"map.pdf","url":"mxc://ex/map","info":{"size":900}},
				{"itemtype":"m.video","body":"walk.mp4","file":{"url":"mxc://ex/v","v":"v2"},
				 "info":{"duration":12500,"thumbnail_file":{"url":"mxc://ex/t","v":"v2"},"thumbnail_info":{"mimetype":"image/jpeg"}}},
				{"itemtype":"m.audio","body":"sound.ogg","url":"mxc://ex/s"}
			]}`),
	})
	if msg.Body != "trip" || msg.FormattedBody != "<b>trip</b>" || msg.MediaMXC != "" || len(msg.Gallery) != 4 {
		t.Fatalf("caption %q (%q), single media %q, %d gallery items", msg.Body, msg.FormattedBody, msg.MediaMXC, len(msg.Gallery))
	}
	image, file, video, audio := msg.Gallery[0], msg.Gallery[1], msg.Gallery[2], msg.Gallery[3]
	if image.Type != event.MsgImage || image.Body != "view" || image.Filename != "a.gif" || image.File == nil || image.MXC != "mxc://ex/a" ||
		image.Width != 800 || image.Height != 600 || image.MIME != "image/gif" || image.Animated == nil || *image.Animated {
		t.Errorf("unexpected image metadata: %+v", image)
	}
	if file.Type != event.MsgFile || file.Size != 900 || file.File != nil || file.MXC != "mxc://ex/map" || audio.Type != event.MsgAudio || audio.MXC != "mxc://ex/s" {
		t.Errorf("unexpected file or audio: %+v, %+v", file, audio)
	}
	if video.Type != event.MsgVideo || video.Duration != 12500*time.Millisecond || video.ThumbFile == nil || video.ThumbMXC != "mxc://ex/t" || video.ThumbMIME != "image/jpeg" {
		t.Errorf("unexpected video metadata: %+v", video)
	}
}

func TestGallerySkipsInvalidItemsButDoesNotForwardThem(t *testing.T) {
	t.Parallel()
	const content = `{"msgtype":"m.gallery","body":"","itemtypes":[
		{"itemtype":"m.image","body":"first","url":"mxc://ex/a"},
		{"itemtype":"m.gallery","body":"nested","url":"mxc://ex/b"},
		{"msgtype":"m.file","body":"wrong key","url":"mxc://ex/c"},
		{"itemtype":"m.video","body":"external","url":"https://example.org/video"},
		{"itemtype":"m.file","body":"missing","file":{}},
		{"itemtype":"m.image","body":"second","url":"mxc://ex/a"}
	]}`
	msg := (&Service{}).convertEvent(&database.Event{Type: event.EventMessage.Type, Content: []byte(content)})
	if len(msg.Gallery) != 2 || msg.Gallery[0].Body != "first" || msg.Gallery[1].Body != "second" {
		t.Fatalf("gallery = %+v, want both occurrences in order", msg.Gallery)
	}
	if _, err := buildForward(newTestForwardSource(event.EventMessage.Type, content)); !errors.Is(err, ErrCannotForward) {
		t.Fatalf("forwarding undisplayed items: %v", err)
	}
}

func TestForwardedGallery(t *testing.T) {
	t.Parallel()
	msg := (&Service{}).convertEvent(&database.Event{Type: event.EventMessage.Type,
		Content: []byte(`{"msgtype":"m.text","body":"fallback","m.forwarded":{"content":{
			"msgtype":"m.gallery","body":"","itemtypes":[{"itemtype":"m.image","body":"photo","url":"mxc://ex/photo"}]
		}}}`),
	})
	if msg.Forward == nil || msg.Body != "" || len(msg.Gallery) != 1 || msg.Gallery[0].MXC != "mxc://ex/photo" {
		t.Fatalf("forward caption %q, gallery %+v", msg.Body, msg.Gallery)
	}
}

func TestGallerySyncEditAndRedaction(t *testing.T) {
	t.Parallel()
	const room id.RoomID = "!r:example.org"
	svc := &Service{
		store: state.NewStore(), eventCache: newEventLRU(8), roomLRU: newRoomLRU(8),
		memberNames:  make(map[id.RoomID]map[id.UserID]memberMeta),
		powerLevels:  make(map[id.RoomID]*event.PowerLevelsEventContent),
		createEvents: make(map[id.RoomID]*event.Event), loadedRooms: make(map[id.RoomID]bool),
	}
	original := &database.Event{RowID: 1, ID: "$original", RoomID: room, Sender: "@a:example.org", Type: event.EventMessage.Type,
		Content: []byte(`{"msgtype":"dm.filament.gallery","body":"before","itemtypes":[{"itemtype":"m.file","body":"a","url":"mxc://ex/a"}]}`)}
	svc.store.WithLock(func(store *state.Store) {
		store.Rooms[room] = &state.Room{ID: room}
		store.UpsertMessageLocked(room, svc.convertEvent(original))
	})
	syncEvent := func(update *database.Event) state.Message {
		svc.applySyncComplete(&jsoncmd.SyncComplete{Rooms: map[id.RoomID]*jsoncmd.SyncRoom{room: {Events: []*database.Event{update}}}})
		var msg state.Message
		svc.store.WithRLock(func(store *state.Store) { msg = *store.Timelines[room][0] })
		return msg
	}
	live := syncEvent(&database.Event{RowID: 2, ID: "$edit", RoomID: room, Sender: original.Sender, Type: event.EventMessage.Type,
		RelationType: event.RelReplace, RelatesTo: original.ID,
		Content: []byte(`{"m.new_content":{"msgtype":"dm.filament.gallery","body":"after","itemtypes":[{"itemtype":"m.file","body":"b","url":"mxc://ex/b"}]}}`)})
	original.LastEditRowID = 2
	for _, msg := range []*state.Message{&live, svc.convertEvent(original)} {
		if !msg.IsEdited || msg.Body != "after" || len(msg.Gallery) != 1 || msg.Gallery[0].MXC != "mxc://ex/b" {
			t.Fatalf("after edit: %q, items %+v", msg.Body, msg.Gallery)
		}
	}
	redacted := syncEvent(&database.Event{RowID: 3, ID: "$redact", RoomID: room, Sender: original.Sender, Type: event.EventRedaction.Type, RelatesTo: original.ID})
	if !redacted.IsRedacted || redacted.Gallery != nil || redacted.Body != "" {
		t.Fatalf("after redaction: %q, items %+v", redacted.Body, redacted.Gallery)
	}
}

func TestEncryptedFileWinsOverStrayURL(t *testing.T) {
	t.Parallel()
	msg := (&Service{}).convertEvent(&database.Event{
		ID: "$img", RoomID: "!r:example.org", Sender: "@alice:example.org",
		Type: event.EventEncrypted.Type, DecryptedType: event.EventMessage.Type,
		Decrypted: []byte(`{"msgtype":"m.image","body":"a.jpg",
			"url":"file:///home/alice/.cache/KDE/neochat/optimized/a.jpg",
			"file":{"url":"mxc://ex/a","v":"v2"},"info":{"mimetype":"image/jpeg"}}`),
	})
	if msg.MediaMXC != "mxc://ex/a" {
		t.Fatalf("media MXC = %q, want the encrypted file's URL", msg.MediaMXC)
	}
}
