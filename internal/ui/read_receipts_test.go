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

func testReceipts(evID id.EventID, t0 time.Time, n int) []state.Receipt {
	out := make([]state.Receipt, n)
	for i := range n {
		out[i] = state.Receipt{
			UserID:    id.UserID(fmt.Sprintf("@b%d:example.org", i+1)),
			EventID:   evID,
			Display:   fmt.Sprintf("B%d", i+1),
			Abbr:      fmt.Sprintf("%d", i+1),
			Timestamp: t0,
		}
	}
	return out
}

func TestTrailingMetaFitsBeside(t *testing.T) {
	if !trailingMetaFitsBeside(540, 360, 100) {
		t.Fatal("expected 0% shrink (360+100 <= 540) to fit beside")
	}
	if !trailingMetaFitsBeside(348, 348, 52) {
		t.Fatal("expected ~14.9% shrink to fit beside")
	}
	if trailingMetaFitsBeside(348, 348, 60) {
		t.Fatal("expected ~17.2% shrink to drop below")
	}
}

func TestReadReceiptsDoNotNarrowMultiLineText(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	bodyText := "This is a longer multi-line message that wraps across multiple lines on a narrow screen and ends short."
	without := &state.Message{
		EventID: "$no-rcpt", Sender: "@alice:example.org", SenderName: "Alice", Body: bodyText, MsgType: "m.text", Timestamp: t0,
	}
	with := &state.Message{
		EventID: "$with-rcpt", Sender: "@alice:example.org", SenderName: "Alice", Body: bodyText, MsgType: "m.text", Timestamp: t0.Add(5 * time.Minute),
		Receipts: testReceipts("$with-rcpt", t0, 4),
	}
	_, app := newReadReceiptsLayoutApp(t, 420, without, with)
	bodies := app.Query("id:message-body")
	if len(bodies) != 2 {
		t.Fatalf("message-body count = %d, want 2", len(bodies))
	}
	b0, b1 := bodies[0].Bounds(), bodies[1].Bounds()
	if b1.Size.Width != b0.Size.Width {
		t.Fatalf("multi-line text width narrowed by receipts: without=%v with=%v", b0.Size.Width, b1.Size.Width)
	}
	receipts := app.Find("id:read-receipts").Bounds()
	if diff := boundsBottom(receipts) - boundsBottom(b1); diff < -4 || diff > 4 {
		t.Fatalf("receipts bottom = %v, body bottom = %v", boundsBottom(receipts), boundsBottom(b1))
	}
}

func TestReadReceiptsDropBelowImageWhenShrinkExceedsRatio(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	msg := &state.Message{
		EventID: "$narrow-many", Sender: "@alice:example.org", SenderName: "Alice", Timestamp: t0,
		MsgType: string(event.MsgImage), MediaMXC: "mxc://example.org/image", MediaWidth: 800, MediaHeight: 600,
		Body: "photo.jpg", MediaFilename: "photo.jpg",
		Receipts: testReceipts("$narrow-many", t0, 4),
	}
	_, app := newReadReceiptsLayoutApp(t, 420, msg)
	media := app.Find("id:message-media").Bounds()
	receipts := app.Find("id:read-receipts").Bounds()
	if receipts.Origin.Y < boundsBottom(media) {
		t.Fatalf("expected many receipts to drop below narrow image: media bottom=%v, receipts Y=%v", boundsBottom(media), receipts.Origin.Y)
	}
}

func TestReadReceiptsWrapToNextLineWhenLastLineIsFull(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	bodyText := "Send /help <command> for detailed usage of a command"
	plain := &state.Message{
		EventID: "$full-line", Sender: "@alice:example.org", SenderName: "Alice", Body: bodyText, MsgType: "m.text", Timestamp: t0,
		Receipts: testReceipts("$full-line", t0, 4),
	}
	noRcpt := &state.Message{
		EventID: "$no-rcpt-full", Sender: "@alice:example.org", SenderName: "Alice", Body: bodyText, MsgType: "m.text", Timestamp: t0.Add(5 * time.Minute),
	}
	_, app := newReadReceiptsLayoutApp(t, 520, plain, noRcpt)
	bodies := app.Query("id:message-body")
	if len(bodies) != 2 {
		t.Fatalf("message-body count = %d, want 2", len(bodies))
	}
	if bWith, bWithout := bodies[0].Bounds(), bodies[1].Bounds(); bWith.Size.Height <= bWithout.Size.Height {
		t.Fatalf("expected full last line with receipts to grow taller than without receipts: with=%v without=%v", bWith.Size.Height, bWithout.Size.Height)
	}

	htmlMsg := &state.Message{
		EventID: "$full-html", Sender: "@alice:example.org", SenderName: "Alice",
		Body:          bodyText,
		FormattedBody: "<p>Send /help &lt;command&gt; for detailed usage of a command</p>",
		MsgType:       "m.text", Timestamp: t0,
		Receipts: testReceipts("$full-html", t0, 4),
	}
	htmlNoRcpt := &state.Message{
		EventID: "$full-html-no", Sender: "@alice:example.org", SenderName: "Alice",
		Body:          bodyText,
		FormattedBody: "<p>Send /help &lt;command&gt; for detailed usage of a command</p>",
		MsgType:       "m.text", Timestamp: t0.Add(5 * time.Minute),
	}
	_, htmlApp := newReadReceiptsLayoutApp(t, 520, htmlMsg, htmlNoRcpt)
	hb := htmlApp.Query("id:message-body")
	if len(hb) != 2 {
		t.Fatalf("html message-body count = %d, want 2", len(hb))
	}
	if hb[0].Bounds().Size.Height <= hb[1].Bounds().Size.Height {
		t.Fatalf("expected full HTML last line with receipts to grow taller: with=%v without=%v", hb[0].Bounds().Size.Height, hb[1].Bounds().Size.Height)
	}
}

func requireReceiptsClearOfCard(t *testing.T, name string, card, receipts core.Bounds) {
	t.Helper()
	rightOfCard := receipts.Origin.X >= card.Origin.X+card.Size.Width-1
	belowCard := receipts.Origin.Y >= boundsBottom(card)-1
	if !rightOfCard && !belowCard {
		t.Fatalf("receipts %+v overlap %s %+v", receipts, name, card)
	}
}

func TestReadReceiptsDoNotOverlapCards(t *testing.T) {
	savedPlay := canPlay
	canPlay = func(string) core.MediaSupport { return core.MediaProbably }
	t.Cleanup(func() { canPlay = savedPlay })
	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name   string
		testID string
		msg    *state.Message
	}{
		{
			name:   "link preview",
			testID: "id:link-preview",
			msg: &state.Message{
				EventID: "$lp", Sender: "@alice:example.org", SenderName: "Alice", MsgType: "m.text",
				Body: "see https://example.org/post", Timestamp: t0,
				LinkPreview: &state.LinkPreview{URL: "https://example.org/post", Title: "A post", Description: "About things"},
				Receipts:    testReceipts("$lp", t0, 4),
			},
		},
		{
			name:   "file attachment",
			testID: "id:message-attachment",
			msg: &state.Message{
				EventID: "$file", Sender: "@alice:example.org", SenderName: "Alice", Timestamp: t0,
				MsgType: string(event.MsgFile), MediaMXC: "mxc://example.org/doc", MediaFilename: "report.pdf",
				Body: "report.pdf", MediaSize: 4096, MediaMime: "application/pdf",
				Receipts: testReceipts("$file", t0, 4),
			},
		},
		{
			name:   "voice message",
			testID: "id:voice-message",
			msg: &state.Message{
				EventID: "$voice", Sender: "@alice:example.org", SenderName: "Alice", Timestamp: t0,
				MsgType: string(event.MsgAudio), IsVoice: true, MediaMXC: "mxc://example.org/voice",
				MediaFilename: "voice.ogg", Body: "voice.ogg", MediaMime: "audio/ogg", MediaDuration: 12 * time.Second,
				Receipts: testReceipts("$voice", t0, 4),
			},
		},
		{
			name:   "poll",
			testID: "id:poll-card",
			msg: &state.Message{
				EventID: "$poll", Sender: "@alice:example.org", SenderName: "Alice", Timestamp: t0,
				Poll: &state.Poll{
					Question: "Lunch?",
					Answers:  []state.PollAnswer{{ID: "a", Text: "Ramen"}, {ID: "b", Text: "Sushi"}},
				},
				Receipts: testReceipts("$poll", t0, 4),
			},
		},
	}

	for _, tc := range cases {
		for _, width := range []core.Points{900, 420} {
			t.Run(fmt.Sprintf("%s/%v", tc.name, width), func(t *testing.T) {
				_, app := newReadReceiptsLayoutApp(t, width, tc.msg)
				card := app.Find(tc.testID).Bounds()
				receipts := app.Find("id:read-receipts").Bounds()
				requireReceiptsClearOfCard(t, tc.name, card, receipts)
				if width == 900 {
					requireReceiptsAtContentBottom(t, tc.name, card, receipts)
				} else if receipts.Origin.Y < boundsBottom(card) {
					t.Fatalf("expected receipts to drop below %s on narrow width: card bottom=%v, receipts Y=%v", tc.name, boundsBottom(card), receipts.Origin.Y)
				}
			})
		}
	}
}

func TestReadReceiptsShareLineWithReactionsAndWrapWhenFull(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	// Case 1: Few reactions + read receipts fit on the same line with breathing
	// room between them, aligned to the right edge of the reactions row.
	few := &state.Message{
		EventID: "$few", Sender: "@alice:example.org", SenderName: "Alice", MsgType: "m.text",
		Body: "hello world", Timestamp: t0,
		Reactions: []state.Reaction{
			{Key: "👍", Count: 2},
			{Key: "❤️", Count: 1},
		},
		Receipts: testReceipts("$few", t0, 2),
	}
	_, app := newReadReceiptsLayoutApp(t, 520, few)
	row := app.Find("id:message-reactions-row").Bounds()
	lastPill := app.Find("id:message-reactions-row >> text:❤️").Bounds()
	receipts := app.Find("id:read-receipts").Bounds()

	// Same line: vertical ranges overlap and receipts stay within the single-line reaction row.
	if receipts.Origin.Y >= boundsBottom(lastPill) || boundsBottom(receipts) <= lastPill.Origin.Y {
		t.Fatalf("expected receipts (%+v) on same line as reaction pill (%+v)", receipts, lastPill)
	}
	// Clear gap between last reaction pill and receipts (no collision).
	gap := receipts.Origin.X - (lastPill.Origin.X + lastPill.Size.Width)
	if gap < uiPt(trailingMetaGap) {
		t.Fatalf("gap between reaction and receipts = %v, want >= %v", gap, uiPt(trailingMetaGap))
	}
	// Right-aligned inside the reactions row.
	if rightDiff := math.Abs(float64((row.Origin.X + row.Size.Width) - (receipts.Origin.X + receipts.Size.Width))); rightDiff > 2 {
		t.Fatalf("receipts right = %v, reactions row right = %v", receipts.Origin.X+receipts.Size.Width, row.Origin.X+row.Size.Width)
	}

	// Case 2: Many reactions fill the line so reactions + gap + receipts do not
	// fit together -> receipts wrap cleanly onto the next line below without collision.
	var manyReactions []state.Reaction
	for i, key := range []string{"👍", "❤️", "😂", "🔥", "🎉", "👀", "🙏", "💯", "✨", "🚀"} {
		manyReactions = append(manyReactions, state.Reaction{Key: key, Count: i + 1})
	}
	crowded := &state.Message{
		EventID: "$crowded", Sender: "@alice:example.org", SenderName: "Alice", MsgType: "m.text",
		Body: "hello world", Timestamp: t0,
		Reactions: manyReactions,
		Receipts:  testReceipts("$crowded", t0, 4),
	}
	// Narrow width where the last reaction row leaves less room than receipts + gap.
	_, narrowApp := newReadReceiptsLayoutApp(t, 420, crowded)
	narrowRow := narrowApp.Find("id:message-reactions-row").Bounds()
	narrowReceipts := narrowApp.Find("id:read-receipts").Bounds()
	for _, r := range manyReactions {
		pill := narrowApp.Find("id:message-reactions-row >> text:" + r.Key).Bounds()
		overlapsY := narrowReceipts.Origin.Y < boundsBottom(pill) && boundsBottom(narrowReceipts) > pill.Origin.Y
		if overlapsY {
			gap := narrowReceipts.Origin.X - (pill.Origin.X + pill.Size.Width)
			if gap < uiPt(trailingMetaGap) {
				t.Fatalf("receipts (%+v) collided with reaction %s (%+v), gap=%v", narrowReceipts, r.Key, pill, gap)
			}
		}
	}
	// Also test exact overflow: pick a width that fits N reactions on 1 line with
	// < receipts width remaining, forcing receipts onto line 2.
	exactFill := &state.Message{
		EventID: "$fill", Sender: "@alice:example.org", SenderName: "Alice", MsgType: "m.text",
		Body: "hello world", Timestamp: t0,
		Reactions: []state.Reaction{
			{Key: "👍", Count: 10},
			{Key: "❤️", Count: 10},
			{Key: "😂", Count: 10},
			{Key: "🔥", Count: 10},
			{Key: "🎉", Count: 10},
			{Key: "👀", Count: 10},
		},
		Receipts: testReceipts("$fill", t0, 4),
	}
	_, fillApp := newReadReceiptsLayoutApp(t, 380, exactFill)
	fillReceipts := fillApp.Find("id:read-receipts").Bounds()
	firstPill := fillApp.Find("id:message-reactions-row >> text:👍").Bounds()
	if fillReceipts.Origin.Y < boundsBottom(firstPill) {
		t.Fatalf("expected receipts (%+v) to wrap to a new line below first reaction row (%+v)", fillReceipts, firstPill)
	}
	if rightDiff := math.Abs(float64((narrowRow.Origin.X + narrowRow.Size.Width) - (narrowReceipts.Origin.X + narrowReceipts.Size.Width))); rightDiff > 2 {
		t.Fatalf("wrapped receipts right = %v, row right = %v", narrowReceipts.Origin.X+narrowReceipts.Size.Width, narrowRow.Origin.X+narrowRow.Size.Width)
	}
}

func TestReadReceiptsBesideLinkPreviewDoNotNarrowMessageText(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	bodyText := "Check out this longer message describing https://example.org/post across multiple words so it fills the row."
	lp := &state.LinkPreview{URL: "https://example.org/post", Title: "A post", Description: "About things"}
	without := &state.Message{
		EventID: "$lp-no-rcpt", Sender: "@alice:example.org", SenderName: "Alice", MsgType: "m.text",
		Body: bodyText, Timestamp: t0, LinkPreview: lp,
	}
	with := &state.Message{
		EventID: "$lp-with-rcpt", Sender: "@alice:example.org", SenderName: "Alice", MsgType: "m.text",
		Body: bodyText, Timestamp: t0.Add(time.Minute), LinkPreview: lp,
		Receipts: testReceipts("$lp-with-rcpt", t0, 2),
	}
	_, app := newReadReceiptsLayoutApp(t, 520, without, with)
	bodies := app.Query("id:message-body")
	if len(bodies) != 2 {
		t.Fatalf("message-body count = %d, want 2", len(bodies))
	}
	b0, b1 := bodies[0].Bounds(), bodies[1].Bounds()
	if b1.Size.Width != b0.Size.Width {
		t.Fatalf("message text width narrowed by receipts beside link preview: without=%v with=%v", b0.Size.Width, b1.Size.Width)
	}
	previews := app.Query("id:link-preview")
	if len(previews) != 2 {
		t.Fatalf("link-preview count = %d, want 2", len(previews))
	}
	receipts := app.Find("id:read-receipts").Bounds()
	requireReceiptsAtContentBottom(t, "link preview", previews[1].Bounds(), receipts)
}

func TestReadReceiptsWithImageDescriptionDoNotNarrowImage(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	// Plain-text caption: receipts sit inline on the caption, image stays full width.
	imgNoRcpt := &state.Message{
		EventID: "$img-cap-0", Sender: "@alice:example.org", SenderName: "Alice", Timestamp: t0,
		MsgType: string(event.MsgImage), MediaMXC: "mxc://example.org/image", MediaWidth: 800, MediaHeight: 600,
		Body: "A caption describing the photo", MediaFilename: "photo.jpg",
	}
	imgWithRcpt := &state.Message{
		EventID: "$img-cap-1", Sender: "@alice:example.org", SenderName: "Alice", Timestamp: t0.Add(time.Minute),
		MsgType: string(event.MsgImage), MediaMXC: "mxc://example.org/image", MediaWidth: 800, MediaHeight: 600,
		Body: "A caption describing the photo", MediaFilename: "photo.jpg",
		Receipts: testReceipts("$img-cap-1", t0, 2),
	}
	_, app := newReadReceiptsLayoutApp(t, 420, imgNoRcpt, imgWithRcpt)
	media := app.Query("id:message-media")
	if len(media) != 2 {
		t.Fatalf("message-media count = %d, want 2", len(media))
	}
	if media[1].Bounds().Size.Width != media[0].Bounds().Size.Width {
		t.Fatalf("image with caption narrowed by receipts: without=%v with=%v", media[0].Bounds().Size.Width, media[1].Bounds().Size.Width)
	}

	// Non-paragraph rich caption (code block): receipts drop below instead of
	// squeezing the image and caption.
	codeNoRcpt := &state.Message{
		EventID: "$img-code-0", Sender: "@alice:example.org", SenderName: "Alice", Timestamp: t0,
		MsgType: string(event.MsgImage), MediaMXC: "mxc://example.org/image", MediaWidth: 800, MediaHeight: 600,
		Body: "fmt.Println()", FormattedBody: "<pre><code>fmt.Println()</code></pre>",
		MediaFilename: "photo.jpg",
	}
	codeWithRcpt := &state.Message{
		EventID: "$img-code-1", Sender: "@alice:example.org", SenderName: "Alice", Timestamp: t0.Add(time.Minute),
		MsgType: string(event.MsgImage), MediaMXC: "mxc://example.org/image", MediaWidth: 800, MediaHeight: 600,
		Body: "fmt.Println()", FormattedBody: "<pre><code>fmt.Println()</code></pre>",
		MediaFilename: "photo.jpg",
		Receipts:      testReceipts("$img-code-1", t0, 2),
	}
	_, codeApp := newReadReceiptsLayoutApp(t, 520, codeNoRcpt, codeWithRcpt)
	codeMedia := codeApp.Query("id:message-media")
	if len(codeMedia) != 2 {
		t.Fatalf("code caption message-media count = %d, want 2", len(codeMedia))
	}
	if codeMedia[1].Bounds().Size.Width != codeMedia[0].Bounds().Size.Width {
		t.Fatalf("image with code-block caption narrowed by receipts: without=%v with=%v", codeMedia[0].Bounds().Size.Width, codeMedia[1].Bounds().Size.Width)
	}
}
