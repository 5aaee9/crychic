// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/matrix/mxerr"

	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/msc"
	"crychic/internal/state"
)

const (
	ignoreRoom     id.RoomID = "!ignore:example.org"
	ignoreListPath string    = "/_matrix/client/v3/user/@me:example.org/account_data/m.ignored_user_list"
)

func TestBuildIgnoredUserList(t *testing.T) {
	t.Parallel()
	existing := []byte(`{"ignored_users":{"@spam:example.org":{"note":"x"}},"extra":1}`)

	content, users, changed, err := buildIgnoredUserList(existing, "@bob:example.org", true)
	if err != nil || !changed {
		t.Fatalf("ignore: changed=%v err=%v", changed, err)
	}
	if !slices.Equal(users, []id.UserID{"@bob:example.org", "@spam:example.org"}) {
		t.Fatalf("users = %v", users)
	}
	encoded, _ := json.Marshal(content)
	var got map[string]any
	_ = json.Unmarshal(encoded, &got)
	if got["extra"] != float64(1) {
		t.Fatalf("unknown key dropped: %s", encoded)
	}
	list := got["ignored_users"].(map[string]any)
	if note := list["@spam:example.org"].(map[string]any)["note"]; note != "x" {
		t.Fatalf("per-user object lost: %s", encoded)
	}

	_, users, changed, err = buildIgnoredUserList(encoded, "@bob:example.org", true)
	if err != nil || changed || len(users) != 2 {
		t.Fatalf("repeat ignore: users=%v changed=%v err=%v", users, changed, err)
	}

	content, users, changed, err = buildIgnoredUserList(encoded, "@bob:example.org", false)
	if err != nil || !changed || !slices.Equal(users, []id.UserID{"@spam:example.org"}) {
		t.Fatalf("unignore: users=%v changed=%v err=%v", users, changed, err)
	}
	if _, ok := content["extra"]; !ok {
		t.Fatal("unknown key dropped on unignore")
	}

	_, users, changed, err = buildIgnoredUserList(nil, "@bob:example.org", false)
	if err != nil || changed || len(users) != 0 {
		t.Fatalf("unignore on empty: users=%v changed=%v err=%v", users, changed, err)
	}

	if _, _, _, err := buildIgnoredUserList([]byte(`{"ignored_users":[]}`), "@bob:example.org", true); err == nil {
		t.Fatal("expected error for malformed ignored_users instead of overwriting it")
	}
}

func TestParseIgnoredUsers(t *testing.T) {
	t.Parallel()
	if got := parseIgnoredUsers([]byte(`{"ignored_users":{"@b:x":{},"@a:x":{}}}`)); !slices.Equal(got, []id.UserID{"@a:x", "@b:x"}) {
		t.Fatalf("parse = %v", got)
	}
	if got := parseIgnoredUsers([]byte(`not json`)); got != nil {
		t.Fatalf("malformed parse = %v", got)
	}
}

type ignoreHomeserver struct {
	mu       sync.Mutex
	list     string
	requests []string
	put      []byte
}

func (h *ignoreHomeserver) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	h.mu.Lock()
	defer h.mu.Unlock()
	key := r.Method + " " + r.URL.Path
	h.requests = append(h.requests, key)
	w.Header().Set("Content-Type", "application/json")
	switch key {
	case "GET " + ignoreListPath:
		if h.list == "" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"errcode":"M_NOT_FOUND","error":"not found"}`))
			return
		}
		_, _ = w.Write([]byte(h.list))
	case "PUT " + ignoreListPath:
		h.put = body
		h.list = string(body)
		_, _ = w.Write([]byte(`{}`))
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"errcode":"M_UNRECOGNIZED","error":"unexpected"}`))
	}
}

// newIgnoreService loads a room whose local timeline holds a message from
// @carol, a message from @bob, a state event from @bob, and another message
// from @carol.
func newIgnoreService(t *testing.T, hs http.Handler) *Service {
	t.Helper()
	svc := newHicliTestService(t, hs)
	ctx := context.Background()
	db := svc.client.DB
	if err := db.Room.CreateRow(ctx, ignoreRoom); err != nil {
		t.Fatalf("create room: %v", err)
	}
	empty := ""
	evts := []*database.Event{
		{ID: "$carolfirst", Sender: "@carol:example.org", Type: "m.room.message", Content: jsontext.Value(`{"msgtype":"m.text","body":"first"}`)},
		{ID: "$bobmsg", Sender: "@bob:example.org", Type: "m.room.message", Content: jsontext.Value(`{"msgtype":"m.text","body":"hi"}`)},
		{ID: "$bobtopic", Sender: "@bob:example.org", Type: "m.room.topic", StateKey: &empty, Content: jsontext.Value(`{"topic":"t"}`)},
		{ID: "$carolmsg", Sender: "@carol:example.org", Type: "m.room.message", Content: jsontext.Value(`{"msgtype":"m.text","body":"yo"}`)},
	}
	var rowIDs []database.EventRowID
	for i, ev := range evts {
		ev.RoomID = ignoreRoom
		ev.Timestamp = jsontime.UM(time.UnixMilli(1700000000000 + int64(i)))
		ev.Unsigned = jsontext.Value(`{}`)
		ev.Reactions = map[string]int{}
		rowID, err := db.Event.Upsert(ctx, ev)
		if err != nil {
			t.Fatalf("store event: %v", err)
		}
		rowIDs = append(rowIDs, rowID)
	}
	if _, err := db.Timeline.Append(ctx, ignoreRoom, rowIDs); err != nil {
		t.Fatalf("append timeline: %v", err)
	}
	svc.store.WithLock(func(st *state.Store) {
		st.Account.UserID = inviteSelf
		st.Rooms[ignoreRoom] = &state.Room{ID: ignoreRoom}
	})
	resp, err := svc.client.Paginate(ctx, ignoreRoom, database.TimelinePos{}, 50, false)
	if err != nil {
		t.Fatalf("paginate: %v", err)
	}
	svc.ingestPagination(ignoreRoom, resp)
	return svc
}

func visibleTimelineEventIDs(svc *Service) []id.EventID {
	var out []id.EventID
	svc.store.WithRLock(func(st *state.Store) {
		for _, m := range st.Timelines[ignoreRoom] {
			if !m.IsIgnored {
				out = append(out, m.EventID)
			}
		}
	})
	return out
}

func TestIgnoreUserHidesMessagesAndUnignoreRestoresThem(t *testing.T) {
	t.Parallel()
	hs := &ignoreHomeserver{list: `{"ignored_users":{"@spam:example.org":{"k":1}},"extra":true}`}
	svc := newIgnoreService(t, hs)
	all := []id.EventID{"$carolfirst", "$bobmsg", "$bobtopic", "$carolmsg"}
	if got := visibleTimelineEventIDs(svc); !slices.Equal(got, all) {
		t.Fatalf("initial timeline = %v", got)
	}

	svc.store.WithLock(func(st *state.Store) {
		bob := st.Timelines[ignoreRoom][1]
		reply := &state.Message{EventID: "$reply", ReplyTo: state.ReplyRefFromMessage(bob)}
		st.FocusedTimelines[ignoreRoom] = &state.FocusedTimeline{Messages: []*state.Message{bob, reply}}
		st.ThreadTimelines[ignoreRoom] = &state.ThreadTimeline{RootID: bob.EventID, Messages: []*state.Message{bob}}
	})
	if err := svc.IgnoreUser(context.Background(), "@bob:example.org"); err != nil {
		t.Fatalf("ignore: %v", err)
	}
	if got := visibleTimelineEventIDs(svc); !slices.Equal(got, []id.EventID{"$carolfirst", "$bobtopic", "$carolmsg"}) {
		t.Fatalf("timeline after ignore = %v, want state event and other users kept", got)
	}
	var put map[string]jsontext.Value
	if err := json.Unmarshal(hs.put, &put); err != nil {
		t.Fatalf("bad PUT body %s: %v", hs.put, err)
	}
	if string(put["extra"]) != "true" {
		t.Fatalf("unknown key lost: %s", hs.put)
	}
	svc.store.WithRLock(func(st *state.Store) {
		if !slices.Equal(st.Account.IgnoredUsers, []id.UserID{"@bob:example.org", "@spam:example.org"}) {
			t.Fatalf("store ignored = %v", st.Account.IgnoredUsers)
		}
		for _, m := range []*state.Message{st.Timelines[ignoreRoom][1], st.FocusedTimelines[ignoreRoom].Messages[0], st.ThreadTimelines[ignoreRoom].Messages[0]} {
			if !m.IsIgnored || m.Body != "" || m.EventID != "$bobmsg" || m.SenderName == "" || m.SenderAbbr == "" {
				t.Fatalf("not masked: %+v", m)
			}
		}
		if ref := st.FocusedTimelines[ignoreRoom].Messages[1].ReplyTo; !ref.IsIgnored || ref.Snippet != "" {
			t.Fatalf("reply leaked: %+v", ref)
		}
	})

	// New events from an ignored user arriving through pagination stay hidden.
	resp, err := svc.client.Paginate(context.Background(), ignoreRoom, database.TimelinePos{}, 50, false)
	if err != nil {
		t.Fatalf("paginate: %v", err)
	}
	svc.ingestPagination(ignoreRoom, resp)
	if slices.Contains(visibleTimelineEventIDs(svc), "$bobmsg") {
		t.Fatal("ignored message came back through pagination")
	}

	if err := svc.UnignoreUser(context.Background(), "@bob:example.org"); err != nil {
		t.Fatalf("unignore: %v", err)
	}
	if got := visibleTimelineEventIDs(svc); !slices.Equal(got, all) {
		t.Fatalf("timeline after unignore = %v, want %v", got, all)
	}
	svc.store.WithRLock(func(st *state.Store) {
		if st.ThreadTimelines[ignoreRoom].Messages[0].Body != "hi" || st.FocusedTimelines[ignoreRoom].Messages[1].ReplyTo.Snippet != "hi" {
			t.Fatal("detached messages not restored")
		}
	})
	if got := parseIgnoredUsers([]byte(hs.list)); !slices.Equal(got, []id.UserID{"@spam:example.org"}) {
		t.Fatalf("server list after unignore = %v", got)
	}
}

func TestIgnoreUserRejectsSelf(t *testing.T) {
	t.Parallel()
	hs := &ignoreHomeserver{}
	svc := newIgnoreService(t, hs)
	if err := svc.IgnoreUser(context.Background(), inviteSelf); !errors.Is(err, ErrIgnoreSelf) {
		t.Fatalf("err = %v, want ErrIgnoreSelf", err)
	}
	if len(hs.requests) != 0 {
		t.Fatalf("requests = %v, want none", hs.requests)
	}
}

func TestIgnoredUserListSync(t *testing.T) {
	t.Parallel()
	svc := newIgnoreService(t, &ignoreHomeserver{})
	sync := func(content string) {
		svc.applySyncComplete(&jsoncmd.SyncComplete{
			AccountData: map[event.Type]*database.AccountData{
				event.AccountDataIgnoredUserList: {Content: jsontext.Value(content)},
			},
		})
	}
	sync(`{"ignored_users":{"@bob:example.org":{}}}`)
	if got := visibleTimelineEventIDs(svc); slices.Contains(got, "$bobmsg") {
		t.Fatalf("timeline after synced ignore = %v", got)
	}

	sync(`{"ignored_users":{}}`)
	deadline := time.Now().Add(5 * time.Second)
	for !slices.Contains(visibleTimelineEventIDs(svc), "$bobmsg") {
		if time.Now().After(deadline) {
			t.Fatal("message not restored after synced unignore")
		}
		time.Sleep(10 * time.Millisecond)
	}
	svc.store.WithRLock(func(st *state.Store) {
		if len(st.Account.IgnoredUsers) != 0 {
			t.Fatalf("store ignored = %v", st.Account.IgnoredUsers)
		}
	})
}

func TestLoadIgnoredUserListFiltersInitialTimeline(t *testing.T) {
	t.Parallel()
	svc := newHicliTestService(t, &ignoreHomeserver{})
	ctx := context.Background()
	if _, err := svc.client.DB.AccountData.Put(ctx, inviteSelf, event.AccountDataIgnoredUserList, jsontext.Value(`{"ignored_users":{"@bob:example.org":{}}}`)); err != nil {
		t.Fatalf("put account data: %v", err)
	}
	svc.loadIgnoredUserList(ctx)
	if !svc.ignored.has("@bob:example.org") || svc.ignored.has("@carol:example.org") {
		t.Fatal("startup load did not apply the ignored list")
	}
	svc.store.WithRLock(func(st *state.Store) {
		if !slices.Equal(st.Account.IgnoredUsers, []id.UserID{"@bob:example.org"}) {
			t.Fatalf("store ignored = %v", st.Account.IgnoredUsers)
		}
	})
}

func TestIgnoredEventFetch(t *testing.T) {
	t.Parallel()
	for code, sender := range map[string]id.UserID{msc.SenderIgnored.Stable: "@bob:example.org", msc.SenderIgnored.Unstable: ""} {
		t.Run(code, func(t *testing.T) {

			svc := newIgnoreService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusNotFound)
				resp := map[string]string{"errcode": code, "error": "ignored"}
				if sender != "" {
					resp["sender"] = string(sender)
				}
				_ = json.MarshalWrite(w, resp)
			}))
			const target id.EventID = "$missing"
			svc.store.WithLock(func(st *state.Store) {
				st.PinnedMessages[ignoreRoom] = []state.PinnedMessage{{EventID: target, Preview: state.MessagePreview{Kind: state.PreviewLoadingPinned}}}
				st.Timelines[ignoreRoom][0].ReplyTo = &state.ReplyRef{EventID: target, Snippet: "fallback"}
			})
			_, err := svc.FocusMessage(context.Background(), ignoreRoom, target)
			if _, ok := mxerr.IgnoredSender(err); !ok {
				t.Fatalf("focus error: %v", err)
			}
			svc.resolveMissingPinnedEvents(ignoreRoom, []id.EventID{target})
			svc.store.WithRLock(func(st *state.Store) {
				if p := st.PinnedMessages[ignoreRoom][0]; p.Preview.Kind != state.PreviewIgnored || !p.Resolved {
					t.Fatalf("pin: %+v", p)
				}
			})
			svc.resolvePendingRepliesAsync(ignoreRoom, []id.EventID{target})
			deadline := time.Now().Add(3 * time.Second)
			for {
				var ref state.ReplyRef
				svc.store.WithRLock(func(st *state.Store) {
					ref = *st.Timelines[ignoreRoom][0].ReplyTo
				})
				if ref.Resolved && ref.IsIgnored && ref.Sender == sender && ref.Snippet == "" {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("reply: %+v", ref)
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
}
