// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func newReadReceiptsLayoutApp(t *testing.T, width core.Points, msgs ...*state.Message) (*App, *nsgotest.App) {
	t.Helper()
	rid := id.RoomID("!receipts-layout:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Receipts"}
		s.Members[rid] = []state.Member{
			{UserID: "@alice:example.org", DisplayName: "Alice", Abbr: "A"},
			{UserID: "@bob:example.org", DisplayName: "Bob", Abbr: "B"},
		}
		for _, m := range msgs {
			m.RoomID = rid
		}
		s.Timelines[rid] = msgs
		s.TimelineRev[rid] = 1
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(width, 760))
	app.Advance(0)
	return a, app
}

func boundsBottom(b core.Bounds) core.Points { return b.Origin.Y + b.Size.Height }

func requireReceiptsAtContentBottom(t *testing.T, contentName string, content, receipts core.Bounds) {
	t.Helper()
	if receipts.Origin.Y >= boundsBottom(content) {
		t.Fatalf("%s bottom = %v, receipts start at %v (receipts wrapped below)", contentName, boundsBottom(content), receipts.Origin.Y)
	}
	if diff := boundsBottom(receipts) - boundsBottom(content); diff < -2 || diff > 3 {
		t.Fatalf("receipts bottom = %v, %s bottom = %v (diff %v)", boundsBottom(receipts), contentName, boundsBottom(content), diff)
	}
	if receipts.Origin.X < content.Origin.X+content.Size.Width-1 {
		t.Fatalf("receipts X = %v overlaps %s right edge = %v", receipts.Origin.X, contentName, content.Origin.X+content.Size.Width)
	}
}

func TestReadReceiptsStackOpensList(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	msg := &state.Message{
		EventID: "$m", Sender: "@alice:example.org", SenderName: "Alice", Body: "hi", MsgType: "m.text", Timestamp: t0,
		Receipts: []state.Receipt{
			{UserID: "@alice:example.org", EventID: "$m", Display: "Alice", Abbr: "A", Timestamp: t0},
			{UserID: "@bob:example.org", EventID: "$m", Display: "Bob", Abbr: "B", Timestamp: t0},
		},
	}
	a, app := newUserPillTimelineApp(t, msg)

	app.Press("id:read-receipts")
	app.Advance(0)
	requireTexts(t, app, "Read by · 2", "Alice", "Bob")

	app.Press("id:read-receipt-@bob:example.org")
	app.Advance(0)
	if got := a.userDetailsID.Get(); got != "@bob:example.org" {
		t.Fatalf("receipt row opened details for %q", got)
	}
}

func TestReadReceiptsListClosesOnlyOnceStackScrollsAway(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	var msgs []*state.Message
	for i := range 60 {
		msgs = append(msgs, &state.Message{
			EventID: id.EventID(fmt.Sprintf("$m%d", i)), Sender: "@alice:example.org", SenderName: "Alice",
			Body: fmt.Sprintf("message %d", i), MsgType: "m.text", Timestamp: t0.Add(time.Duration(i) * time.Minute),
		})
	}
	last := msgs[len(msgs)-1]
	last.Receipts = []state.Receipt{{UserID: "@bob:example.org", EventID: last.EventID, Display: "Bob", Abbr: "B", Timestamp: t0}}
	_, app := newUserPillTimelineApp(t, msgs...)

	app.Press("id:read-receipts")
	app.Advance(0)
	requireTexts(t, app, "Read by · 1")

	app.Scroll("id:chat-timeline-scroll", -20)
	app.Advance(0)
	if !slices.Contains(app.Texts(), "Read by · 1") {
		t.Fatal("list closed on a small scroll that kept the stack in sight")
	}

	// Out of sight but still mounted: without closing, the list would pin
	// to the viewport edge until the row is recycled.
	app.Scroll("id:chat-timeline-scroll", -60)
	app.Advance(0)
	if len(app.Query("id:read-receipts")) != 1 {
		t.Fatal("receipt stack unmounted; the test no longer covers an out-of-sight anchor")
	}
	if slices.Contains(app.Texts(), "Read by · 1") {
		t.Fatal("list stayed open after the stack scrolled out of sight")
	}
}

func TestReadReceiptsAlignWithLinkPreview(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	msg := &state.Message{
		EventID: "$preview", Sender: "@alice:example.org", SenderName: "Alice", MsgType: "m.text",
		Body: "see https://example.org/post", Timestamp: t0,
		LinkPreview: &state.LinkPreview{URL: "https://example.org/post", Title: "A post", Description: "About things"},
		Receipts:    []state.Receipt{{UserID: "@bob:example.org", EventID: "$preview", Display: "Bob", Abbr: "B", Timestamp: t0}},
	}
	_, app := newReadReceiptsLayoutApp(t, 900, msg)

	body := app.Find("id:message-body").Bounds()
	preview := app.Find("id:link-preview").Bounds()
	receipts := app.Find("id:read-receipts").Bounds()
	if preview.Origin.Y < boundsBottom(body) {
		t.Fatalf("link preview Y = %v, body bottom = %v (preview not below body)", preview.Origin.Y, boundsBottom(body))
	}
	requireReceiptsAtContentBottom(t, "link preview", preview, receipts)
}

func TestReadReceiptsAlignWithImageOnlyMessage(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	msg := &state.Message{
		EventID: "$image", Sender: "@alice:example.org", SenderName: "Alice", Timestamp: t0,
		MsgType: string(event.MsgImage), MediaMXC: "mxc://example.org/image", MediaWidth: 800, MediaHeight: 600,
		Body: "photo.jpg", MediaFilename: "photo.jpg",
		Receipts: []state.Receipt{{UserID: "@bob:example.org", EventID: "$image", Display: "Bob", Abbr: "B", Timestamp: t0}},
	}
	_, app := newReadReceiptsLayoutApp(t, 900, msg)

	media := app.Find("id:message-media").Bounds()
	receipts := app.Find("id:read-receipts").Bounds()
	requireReceiptsAtContentBottom(t, "image", media, receipts)
	if got, want := media.Size.Height, media.Size.Width*0.75; math.Abs(float64(got-want)) > 1 {
		t.Fatalf("image height = %v, want %v (4:3 aspect ratio)", got, want)
	}
}

func TestReadReceiptsShrinkImageAndStayBesideIt(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	msg := &state.Message{
		EventID: "$narrow-image", Sender: "@alice:example.org", SenderName: "Alice", Timestamp: t0,
		MsgType: string(event.MsgImage), MediaMXC: "mxc://example.org/image", MediaWidth: 800, MediaHeight: 600,
		Body: "photo.jpg", MediaFilename: "photo.jpg",
		Receipts: []state.Receipt{{UserID: "@bob:example.org", EventID: "$narrow-image", Display: "Bob", Abbr: "B", Timestamp: t0}},
	}
	_, app := newReadReceiptsLayoutApp(t, 420, msg)

	media := app.Find("id:message-media").Bounds()
	receipts := app.Find("id:read-receipts").Bounds()
	if media.Size.Width >= 360 {
		t.Fatalf("image width = %v, want below its 360pt preferred width", media.Size.Width)
	}
	requireReceiptsAtContentBottom(t, "image", media, receipts)
	if got, want := media.Size.Height, media.Size.Width*0.75; math.Abs(float64(got-want)) > 1 {
		t.Fatalf("image height = %v, want %v (4:3 aspect ratio)", got, want)
	}
}

func TestReadReceiptsStayWithCompactBadges(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	first := &state.Message{
		EventID: "$first", Sender: "@alice:example.org", SenderName: "Alice", Body: "first", MsgType: "m.text", Timestamp: t0,
	}
	second := &state.Message{
		EventID: "$second", Sender: "@alice:example.org", SenderName: "Alice", Body: "second", MsgType: "m.text",
		Timestamp: t0.Add(time.Minute), IsEdited: true,
		Receipts: []state.Receipt{{UserID: "@bob:example.org", EventID: "$second", Display: "Bob", Abbr: "B", Timestamp: t0}},
	}
	_, app := newReadReceiptsLayoutApp(t, 900, first, second)

	edited := app.Find("label:Edited").Bounds()
	receipts := app.Find("id:read-receipts").Bounds()
	if receipts.Origin.X < edited.Origin.X+edited.Size.Width-1 {
		t.Fatalf("receipts X = %v overlaps edited badge right edge = %v", receipts.Origin.X, edited.Origin.X+edited.Size.Width)
	}
	if diff := boundsBottom(receipts) - boundsBottom(edited); diff < -3 || diff > 3 {
		t.Fatalf("edited badge bottom = %v, receipts bottom = %v", boundsBottom(edited), boundsBottom(receipts))
	}
}

func TestReadReceiptsStayVisibleOnSelection(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	msg := &state.Message{
		EventID: "$select", Sender: "@alice:example.org", SenderName: "Alice", Body: "hi", MsgType: "m.text", Timestamp: t0,
		Receipts: []state.Receipt{{UserID: "@bob:example.org", EventID: "$select", Display: "Bob", Abbr: "B", Timestamp: t0}},
	}
	a, app := newReadReceiptsLayoutApp(t, 900, msg)
	before := app.Find("id:read-receipts").Bounds()

	a.toggleMessageSelection("$select")
	app.Advance(0)
	after := app.Find("id:read-receipts").Bounds()
	if after.Origin.X != before.Origin.X || after.Size.Width != before.Size.Width {
		t.Fatalf("read receipts shifted on selection: before=%+v after=%+v", before, after)
	}
}
