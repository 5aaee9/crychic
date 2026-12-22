// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestImagePackDelete(t *testing.T) {
	t.Parallel()
	const source id.RoomID = "!source:example.org"
	original := previousPack
	var sourceWrites int
	svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		isSource := strings.Contains(r.URL.Path, string(source))
		if !strings.Contains(r.URL.Path, "/state/m.room.image_pack") {
			t.Errorf("unexpected: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(400)
			return
		}
		if r.Method == http.MethodGet && isSource {
			io.WriteString(w, original)
			return
		}
		if r.Method != http.MethodPut {
			t.Errorf("unexpected: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(400)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		if isSource {
			sourceWrites++
			original = string(body)
		} else {
			t.Errorf("unexpected target write: %s", r.URL.Path)
		}
		io.WriteString(w, `{"event_id":"$written"}`)
	}))
	allowImagePackImport(t, svc)
	svc.store.WithLock(func(st *state.Store) { st.Rooms[source] = &state.Room{ID: source} })
	svc.roomState.SetPowerLevels(source, &event.PowerLevelsEventContent{Users: map[id.UserID]int{inviteSelf: 100}}, false)
	ctx := t.Context()
	if err := svc.DeleteRoomImagePack(ctx, source, ""); err != nil {
		t.Fatal(err)
	}
	if sourceWrites != 1 {
		t.Fatalf("source writes=%d", sourceWrites)
	}
	if original != `{"images":{}}` {
		t.Fatalf("deleted: %s", original)
	}
}
