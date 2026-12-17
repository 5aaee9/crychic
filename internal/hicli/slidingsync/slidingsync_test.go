package slidingsync

import (
	"context"
	"encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"maunium.net/go/mautrix"
)

func TestRoomResultDecode(t *testing.T) {
	var room RoomResult
	err := json.Unmarshal([]byte(`{
		"avatar": null,
		"initial": true,
		"required_state": [
			{"sender": "@a:x", "type": "m.room.create", "state_key": "", "content": {}},
			{"type": "m.room.topic", "state_key": ""}
		]
	}`), &room)
	if err != nil {
		t.Fatal(err)
	}
	if room.Name.Set {
		t.Error("omitted name decoded as set")
	}
	if !room.Avatar.Set || room.Avatar.Value != nil {
		t.Error("null avatar not decoded as explicit removal")
	}
	if IsStateStub(room.RequiredState[0]) || !IsStateStub(room.RequiredState[1]) {
		t.Error("state stub detection wrong")
	}
}

func TestSyncUnknownPos(t *testing.T) {
	var gotPath, gotPos string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotPos = r.URL.Query().Get("pos")
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &gotBody)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"errcode":"M_UNKNOWN_POS","error":"expired"}`))
	}))
	defer srv.Close()
	cli, err := mautrix.NewClient(srv.URL, "@a:x", "tok")
	if err != nil {
		t.Fatal(err)
	}
	conn := &Conn{Client: cli}
	_, err = conn.Sync(context.Background(), &Request{Pos: "p1", ConnID: "main"})
	if !IsUnknownPos(err) {
		t.Fatalf("expected M_UNKNOWN_POS, got %v", err)
	}
	if gotPath != "/_matrix/client/unstable/org.matrix.simplified_msc3575/sync" {
		t.Errorf("path = %s", gotPath)
	}
	if gotPos != "p1" || gotBody["pos"] != nil || gotBody["conn_id"] != "main" {
		t.Errorf("body = %v", gotBody)
	}
}

func TestSyncStickyEventsExtension(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &gotBody)
		_, _ = w.Write([]byte(`{"pos":"p2","extensions":{"org.matrix.msc4354.sticky_events":{"rooms":{"!r:x":{"events":[
			{"event_id":"$s","sender":"@b:x","type":"m.rtc.member","origin_server_ts":1,"content":{},"msc4354_sticky":{"duration_ms":60000}}
		]}}}}}`))
	}))
	defer srv.Close()
	cli, err := mautrix.NewClient(srv.URL, "@a:x", "tok")
	if err != nil {
		t.Fatal(err)
	}
	resp, err := (&Conn{Client: cli}).Sync(context.Background(), &Request{Extensions: &ExtensionsRequest{StickyEvents: &ExtensionToggle{Enabled: true}}})
	if err != nil {
		t.Fatal(err)
	}
	ext, _ := gotBody["extensions"].(map[string]any)
	if toggle, _ := ext["org.matrix.msc4354.sticky_events"].(map[string]any); toggle["enabled"] != true || len(ext) != 1 {
		t.Fatalf("extensions = %v", ext)
	}
	out, _ := ToRespSync(resp, "")
	if room := out.Rooms.Join["!r:x"]; room == nil || len(room.Sticky.Events) != 1 || room.Sticky.Events[0].ID != "$s" {
		t.Fatalf("sticky events not delivered: %+v", room)
	}
}
