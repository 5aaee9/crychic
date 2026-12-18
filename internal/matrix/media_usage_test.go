// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"encoding/json/jsontext"
	"fmt"
	"net/http"
	"testing"

	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
)

func TestMXCFromCacheKey(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		key    string
		mxc    id.ContentURIString
		avatar bool
	}{
		{"avatar:96:mxc://a/b", "mxc://a/b", true},
		{"img:720:mxc://a/b", "mxc://a/b", false},
		{"img:enc:mxc://a/b", "mxc://a/b", false},
		{"img:orig:mxc://a/b", "mxc://a/b", false},
		{"file:mxc://a/b", "mxc://a/b", false},
		{"play:file:mxc://a/b", "mxc://a/b", false},
		{"ext:https://example.org/a.png", "", false},
		{"img:720:https://example.org/a.png", "", false},
		{"garbage", "", false},
	} {
		mxc, avatar := mxcFromCacheKey(tc.key)
		if mxc != tc.mxc || avatar != tc.avatar {
			t.Errorf("mxcFromCacheKey(%q) = %q, %v; want %q, %v", tc.key, mxc, avatar, tc.mxc, tc.avatar)
		}
	}
}

func TestMediaCacheUsageSortsByKindAndRoom(t *testing.T) {
	t.Parallel()
	svc := newHicliTestService(t, http.NotFoundHandler())
	ctx := t.Context()
	db := svc.client.DB
	roomA, roomB := id.RoomID("!a:example.org"), id.RoomID("!b:example.org")
	for _, rid := range []id.RoomID{roomA, roomB} {
		if err := db.Room.Exec(ctx, "INSERT INTO room (room_id) VALUES ($1)", rid); err != nil {
			t.Fatal(err)
		}
	}
	var next int
	addEvent := func(rid id.RoomID, typ event.Type, stateKey *string, content string, mxcs ...id.ContentURIString) {
		t.Helper()
		next++
		row, err := db.Event.Upsert(ctx, &database.Event{RoomID: rid, ID: id.EventID(fmt.Sprintf("$e%d", next)), Sender: inviteSelf, Type: typ.Type, StateKey: stateKey, Timestamp: jsontime.UnixMilliNow(), Content: jsontext.Value(content), Unsigned: jsontext.Value("{}")})
		if err != nil {
			t.Fatal(err)
		}
		for _, mxc := range mxcs {
			parsed := mxc.ParseOrIgnore()
			if err := db.Media.Put(ctx, &database.Media{MXC: parsed}); err != nil {
				t.Fatal(err)
			}
			if err := db.Media.AddReference(ctx, row, parsed); err != nil {
				t.Fatal(err)
			}
		}
		if stateKey != nil {
			if err := db.CurrentState.Set(ctx, rid, typ, *stateKey, row, ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	member := string(inviteSelf)
	packKey := ""
	addEvent(roomA, event.EventMessage, nil, `{"msgtype":"m.image","body":"a.png","url":"mxc://x/photo"}`, "mxc://x/photo")
	addEvent(roomB, event.EventMessage, nil, `{"msgtype":"m.image","body":"a.png","url":"mxc://x/photo"}`, "mxc://x/photo")
	addEvent(roomA, event.EventMessage, nil, `{"msgtype":"m.video","body":"v.mp4","url":"mxc://x/video","info":{"thumbnail_url":"mxc://x/thumb"}}`, "mxc://x/video", "mxc://x/thumb")
	addEvent(roomB, event.EventSticker, nil, `{"body":"s","url":"mxc://x/sticker"}`, "mxc://x/sticker")
	addEvent(roomB, event.EventMessage, nil, `{"msgtype":"dm.filament.gallery","body":"g"}`, "mxc://x/gallery")
	addEvent(roomA, event.StateMember, &member, `{"membership":"join","avatar_url":"mxc://x/face"}`, "mxc://x/face")
	addEvent(roomA, stateImagePack, &packKey, `{"images":{"wave":{"url":"mxc://x/emoji"}}}`)

	put := func(key, mimeType string, n int) {
		t.Helper()
		if err := svc.cache.PutMedia(ctx, key, mimeType, bytes.Repeat([]byte("x"), n)); err != nil {
			t.Fatal(err)
		}
	}
	put("img:720:mxc://x/photo", "image/jpeg", 100)
	put("img:orig:mxc://x/photo", "image/jpeg", 400)
	put("img:720:mxc://x/thumb", "image/jpeg", 20)
	put("img:orig:mxc://x/sticker", "image/webp", 30)
	put("img:720:mxc://x/gallery", "video/mp4", 7)
	put("img:orig:mxc://x/face", "image/png", 9)
	put("avatar:96:mxc://x/face", "image/webp", 5)
	put("img:orig:mxc://x/emoji", "image/png", 3)
	put("ext:https://example.org/a.png", "image/png", 11)
	put("img:720:mxc://x/unknown", "image/png", 13)
	f, err := svc.cache.CreateMediaFile()
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.Write(bytes.Repeat([]byte("v"), 1000))
	_ = f.Close()
	if _, err := svc.cache.PutMediaFile(ctx, "file:mxc://x/video", ".mp4", f.Name()); err != nil {
		t.Fatal(err)
	}

	usage, err := svc.MediaCacheUsage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := [CachedMediaKinds]MediaUsage{
		CachedPhotos:   {2, 500},
		CachedVideos:   {3, 1027},
		CachedStickers: {2, 33},
		CachedAvatars:  {2, 14},
		CachedOther:    {2, 24},
	}
	if usage.Kinds != want {
		t.Fatalf("kinds = %+v\nwant  %+v", usage.Kinds, want)
	}
	if usage.Total != (MediaUsage{11, 1598}) || usage.Limit != svc.cache.MaxBytes() {
		t.Fatalf("total = %+v, limit %d", usage.Total, usage.Limit)
	}
	wantRooms := []RoomMediaUsage{
		{roomA, MediaUsage{4, 1520}},
		{roomB, MediaUsage{4, 537}},
	}
	if fmt.Sprint(usage.Rooms) != fmt.Sprint(wantRooms) {
		t.Fatalf("rooms = %+v\nwant  %+v", usage.Rooms, wantRooms)
	}

	freed, err := svc.ClearRoomCachedMedia(ctx, roomA)
	if err != nil || freed != 1520 {
		t.Fatalf("ClearRoomCachedMedia = %d, %v; want 1520", freed, err)
	}
	if _, ok, _ := svc.cache.MediaFile(ctx, "file:mxc://x/video"); ok {
		t.Fatal("video file survived clearing its room")
	}
	freed, err = svc.ClearCachedMediaKind(ctx, CachedAvatars)
	if err != nil || freed != 14 {
		t.Fatalf("ClearCachedMediaKind(avatars) = %d, %v; want 14", freed, err)
	}
	usage, err = svc.MediaCacheUsage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if usage.Total != (MediaUsage{5, 64}) || len(usage.Rooms) != 1 || usage.Rooms[0].RoomID != roomB {
		t.Fatalf("after clearing: total %+v, rooms %+v", usage.Total, usage.Rooms)
	}
}
