// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestChatRowStructuralPools(t *testing.T) {
	decode, play := canDecodeImage, canPlay
	canDecodeImage = func(string) core.MediaSupport { return core.MediaProbably }
	canPlay = func(string) core.MediaSupport { return core.MediaProbably }
	t.Cleanup(func() { canDecodeImage, canPlay = decode, play })

	const mxc = "mxc://example.org/media"
	bodies := []state.Message{
		{Body: "hello"},
		{Body: "hello", FormattedBody: "<b>hello</b>"},
		{MsgType: string(event.MsgImage), MediaMXC: mxc},
		{Gallery: []state.MediaItem{{Type: event.MsgImage}}},
		{MsgType: string(event.MsgFile), MediaMXC: mxc},
		{MsgType: string(event.MsgAudio), IsVoice: true, MediaMXC: mxc},
		{Location: &state.Location{}},
		{Poll: &state.Poll{}},
		{MsgType: string(event.MsgNotice)},
	}
	seen := make(map[chatRowPool]bool)
	check := func(r chatRow) {
		t.Helper()
		pool := chatRowPoolType(r)
		if seen[pool] {
			t.Fatalf("duplicate structural pool %+v for %+v", pool, r)
		}
		seen[pool] = true
	}
	for _, m := range bodies {
		for _, compact := range []bool{false, true} {
			r := chatRow{Kind: chatRowMessage, Msg: &m, Compact: compact}
			check(r)
			before := chatRowPoolType(r)
			m.EventID = id.EventID(fmt.Sprintf("$other-%t", compact))
			m.Reactions = []state.Reaction{{Key: "ok", Count: 2}}
			if chatRowPoolType(r) != before {
				t.Fatal("event identity or reactions changed the pool")
			}
		}
	}
	check(chatRow{Kind: chatRowStatus, Msg: &state.Message{StatusKind: state.StatusDisplayNameChanged}})
	check(chatRow{Kind: chatRowStatus, Msg: &state.Message{StatusKind: state.StatusCallStarted}})
	check(chatRow{Kind: chatRowStatus, Msg: &state.Message{StatusKind: state.StatusVerificationRequest}})
	for _, kind := range []chatRowKind{chatRowStatusGroup, chatRowIgnored, chatRowUnreadDivider, chatRowDayDivider} {
		check(chatRow{Kind: kind})
	}
	if len(seen) != 9*2+7 {
		t.Fatalf("got %d structural pools, want 25", len(seen))
	}
}

func TestMessageRowRecyclePlainText(t *testing.T) {
	for _, compact := range []bool{false, true} {
		t.Run(fmt.Sprintf("compact=%t", compact), func(t *testing.T) {
			a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), state.NewStore())
			rows := make([]chatRow, 128)
			for i := range rows {
				key := fmt.Sprintf("$event-%d", i)
				rows[i] = chatRow{Kind: chatRowMessage, Key: key, Compact: compact, Msg: &state.Message{
					EventID: id.EventID(key), RoomID: "!test:example.org", Sender: "@alice:example.org", SenderName: "Alice",
					Body: fmt.Sprintf("Line %d", i),
				}}
			}
			const height = 80
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				root := a.Root(cx).(core.View)
				root.Children = []core.Node{core.List{
					TestID:        "recycle",
					EstimatedSize: height,
					MaxCells:      chatSpareCells,
					Style:         core.Style{Width: core.Pt(600), Height: core.Pt(4 * height)},
					Count:         func() int { return len(rows) },
					Key:           func(i int) any { return rows[i].Key },
					RowType:       func(i int) any { return chatRowPoolType(rows[i]) },
					Row: func(cx *core.Scope, r core.ListRow) core.Node {
						slot := &chatRowSlot{memo: core.NewMemoFunc(cx, func() chatRowSnapshot {
							return snapshotChatRow(rows[r.Index()])
						}, chatRowSnapshotEqual)}
						return core.View{Style: core.Style{Height: core.Pt(height)}, Children: []core.Node{
							a.messageRowForPool(cx, slot, r.Type().(chatRowPool), nil, nil),
						}}
					},
				}}
				return root
			}, nsgotest.Size(640, 360))

			// Offset by half a row so the warm window includes both partial rows.
			seen := make(map[int64]bool)
			var visit func(*nsgotest.View, bool)
			visit = func(v *nsgotest.View, warm bool) {
				if !warm && !seen[int64(v.ID)] {
					t.Fatalf("new view %v in a recycled plain-text cell", v.ID)
				}
				seen[int64(v.ID)] = true
				for _, child := range v.Children {
					visit(child, warm)
				}
			}
			for i := 12; i < 64; i++ {
				app.ScrollTo("id:recycle", core.Point{Y: core.Points(i*height + height/2)})
				app.Advance(0)
				if !app.Exists(fmt.Sprintf("text:Line %d", i+1)) {
					t.Fatalf("list did not bind row %d", i+1)
				}
				for _, v := range app.QueryMounted("id:message-row") {
					visit(v, i < 24)
				}
			}
			if len(seen) == 0 {
				t.Fatal("no message views mounted")
			}
		})
	}
}

func TestMessageDisplayRowLeavesLiveOperationsAlone(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), state.NewStore())
	m := &state.Message{EventID: "$text", RoomID: "!test:example.org", Sender: "@alice:example.org", SenderName: "Alice", Body: "Original"}
	voice := &state.Message{EventID: "$voice", RoomID: m.RoomID, Sender: m.Sender, IsVoice: true, MediaMXC: "mxc://example.org/voice", MsgType: string(event.MsgAudio)}
	play := canPlay
	canPlay = func(string) core.MediaSupport { return core.MediaProbably }
	t.Cleanup(func() { canPlay = play })
	var mounted *core.Signal[bool]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		root := a.Root(cx).(core.View)
		mounted = core.NewSignal(cx, true)
		a.translationFor(m).Set(messageTranslation{Loading: true})
		a.transcriptionFor(voice).Set(messageTranscription{Loading: true})
		root.Children = []core.Node{core.Show{When: mounted.Get, Then: func(cx *core.Scope) core.Node {
			return core.Group{
				a.messageDisplayRow(cx, chatRowSnapshot{Key: "text", Msg: m}, nil, nil, nil),
				a.messageDisplayRow(cx, chatRowSnapshot{Key: "voice", Msg: voice, Compact: true}, nil, nil, nil),
			}
		}}}
		return root
	}, nsgotest.Size(640, 360))
	if !app.Exists("text:Original") || len(app.QueryMounted("id:message-row")) != 2 {
		t.Fatal("display rows were not mounted")
	}
	for _, v := range app.QueryMounted("id:message-row") {
		if v.Events != 0 || len(v.ContextMenu) != 0 {
			t.Fatal("display row registered interactive events")
		}
	}
	app.Post(func() { mounted.Set(false) })
	app.Advance(0)
	if len(app.QueryMounted("id:message-row")) != 0 {
		t.Fatal("display rows did not unmount")
	}
	if !a.translationFor(m).GetUntracked().Loading || !a.transcriptionFor(voice).GetUntracked().Loading {
		t.Fatal("unmounting a display row cancelled work owned by the timeline")
	}
}
