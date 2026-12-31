// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/mxrich"
	"crychic/internal/state"
)

// composerBarFixture is a composer bar filling the window around a plain input.
type composerBarFixture struct {
	a       *App
	app     *nsgotest.App
	cx      *core.Scope
	stacked *core.Signal[bool]
	// inputWidths holds the input's width after each layout that changed it.
	inputWidths []core.Points
}

const composerBarTestText = "MMMMMMMMMMMMMMMMMMMMMMMMMMMMMMMMMMMMMMMMMMMMMMMMMMMMMMMMMMMM"

func newComposerBarFixture(t *testing.T, width core.Points) *composerBarFixture {
	t.Helper()
	f := &composerBarFixture{a: NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), state.NewStore())}
	f.app = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		f.cx = cx
		button := func() core.Node { return core.View{Style: composerRoundButton(cx)} }
		f.stacked = core.NewSignal(cx, false)
		f.a.translationPrefs = core.NewSignalFunc(cx, config.TranslationPrefs{}, nil)
		cs := newComposerState(cx)
		cs.setText(composerBarTestText)
		input := core.View{
			OnLayout: func(b core.Bounds) { f.inputWidths = append(f.inputWidths, b.Size.Width) },
			Style:    core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Height: core.Pt(20)},
		}
		translate := core.Show{When: f.a.composerTranslateShown, Then: func(*core.Scope) core.Node { return button() }}
		return core.View{
			Style:    core.Style{Width: core.Pct(100)},
			Children: []core.Node{f.a.composerBar(cs, nil, nil, nil, f.stacked, button(), input, translate, button(), button())},
		}
	}, nsgotest.Size(width, 200), nsgotest.Idiom(core.IdiomDesktop))
	f.app.Settle()
	return f
}

// compactFit is a window width that just fits the text beside two actions.
func (f *composerBarFixture) compactFit() core.Points {
	fontSize, _, _, _ := composerMetrics(f.a.chatTextScaleFactor())
	font := core.Font{Family: f.a.effectiveChatFontFamily(), Size: fontSize}
	text := core.Points(f.cx.MeasureText(composerBarTestText, font).Width)
	chrome := 3*uiPt(composerButtonSize) + uiPt(composerButtonGap) + 2*(uiPt(8)+uiPt(composerButtonGap)+uiPt(composerInputPadX))
	return core.Points(math.Ceil(float64(text+chrome))) + 4
}

// checkInput expects one layout of the input since the last check.
func (f *composerBarFixture) checkInput(t *testing.T, step string, wantStacked bool, want core.Points) {
	t.Helper()
	if got := f.stacked.Get(); got != wantStacked {
		t.Fatalf("%s: stacked = %v, want %v", step, got, wantStacked)
	}
	if !slices.Equal(f.inputWidths, []core.Points{want}) {
		t.Fatalf("%s: input widths = %v, want only %v", step, f.inputWidths, want)
	}
	f.inputWidths = nil
}

func TestComposerBarAdaptsInOneLayout(t *testing.T) {
	const narrow = core.Points(300)
	f := newComposerBarFixture(t, narrow)
	stackedWidth := func(window core.Points) core.Points { return window - 2*uiPt(8) }
	f.checkInput(t, "mount", true, stackedWidth(narrow))

	wide := f.compactFit()
	f.app.Resize(wide, 200)
	f.checkInput(t, "widen", false, stackedWidth(wide)-3*uiPt(composerButtonSize)-3*uiPt(composerButtonGap))

	f.app.Resize(narrow, 200)
	f.checkInput(t, "narrow", true, stackedWidth(narrow))
}

func TestComposerBarTranslateButtonNarrowsCompactRow(t *testing.T) {
	f := newComposerBarFixture(t, 300)
	window := f.compactFit()
	f.app.Resize(window, 200)
	f.inputWidths = nil

	f.a.translationPrefs.Set(config.TranslationPrefs{Enabled: true})
	f.app.Settle()
	f.checkInput(t, "translation on", true, window-2*uiPt(8))

	f.a.translationPrefs.Set(config.TranslationPrefs{})
	f.app.Settle()
	f.checkInput(t, "translation off", false, window-2*uiPt(8)-3*uiPt(composerButtonSize)-3*uiPt(composerButtonGap))
}

func TestComposerActionsWidthMatchesButtons(t *testing.T) {
	a, app, _, _ := newDraftTranslationTestApp(t, "!bar-actions:example.org", config.TranslationPrefs{Enabled: true})
	a.composer.setText("hi")
	app.Settle()
	check := func(first string) {
		t.Helper()
		left, send := app.Find(first).Bounds(), app.Find("label:Send message").Bounds()
		got := send.Origin.X + send.Size.Width - left.Origin.X
		_, _, gap := composerBarSpacing(a.rootCx, composerButtonGap)
		if want := a.composerActionsWidth(touchTargetSize(a.rootCx, composerButtonSize), gap); math.Abs(float64(got-want)) > 0.5 {
			t.Fatalf("buttons from %s span %v, composerActionsWidth = %v", first, got, want)
		}
	}
	check("id:composer-translate-button")

	prefs := a.translationPrefs.Get()
	prefs.Enabled = false
	a.translationPrefs.Set(prefs)
	app.Settle()
	check("id:composer-emoji-button")
}

func newComposerScopeTestApp(t *testing.T) (a *App, app *nsgotest.App, other id.RoomID) {
	t.Helper()
	first, other := id.RoomID("!composer-scope:example.org"), id.RoomID("!composer-scope-2:example.org")
	st := loggedInStoreForI18nTest()
	st.WithLock(func(s *state.Store) {
		for _, rid := range []id.RoomID{first, other} {
			s.Rooms[rid] = &state.Room{ID: rid, Name: "General", HistoryStart: state.HistoryReached}
			s.Timelines[rid] = openTestMessages(rid, 3)
		}
	})
	a = NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(first)
	app = nsgotest.Start(t, a.Root, nsgotest.Size(1024, 720), nsgotest.ManualFrames())
	app.Advance(time.Second)
	return a, app, other
}

func TestComposerAnimationScopedToChatColumn(t *testing.T) {
	a, app, _ := newComposerScopeTestApp(t)
	spaceID := id.RoomID("!space:example.org")
	a.store.WithLock(func(s *state.Store) {
		s.Spaces = []state.Space{{ID: spaceID, Kind: state.SpaceMatrix, Name: "Work"}}
	})
	a.NotifyStateChanged()
	app.Advance(time.Second)

	composerH := app.Find("id:chat-composer").Frame.Size.Height
	timelineH := app.Find("id:chat-timeline-scroll").Frame.Size.Height
	searchX := app.Find("id:sidebar-search").Frame.Origin.X

	// Under upstream Ref.AnimateLayout (553f14bcc), views that physically push
	// each other share one curve, while unrelated layout changes in another
	// fixed-size pane must not inherit the composer's layout animation.
	app.Post(func() {
		a.selectSpace(spaceID)
		a.composer.replyTo.Set(&state.ReplyRef{EventID: "$r1", Sender: "@alice:example.org", SenderName: "Alice", Snippet: "hello"})
	})
	app.Advance(40 * time.Millisecond)

	composer := app.Find("id:chat-composer")
	if shown := composer.ShownFrame.Size.Height; shown <= composerH || shown >= composer.Frame.Size.Height {
		t.Fatalf("composer height did not animate: before=%v shown=%v final=%v", composerH, shown, composer.Frame.Size.Height)
	}
	timeline := app.Find("id:chat-timeline-scroll")
	if shown := timeline.ShownFrame.Size.Height; shown >= timelineH || shown <= timeline.Frame.Size.Height {
		t.Fatalf("timeline height did not animate with composer: before=%v shown=%v final=%v", timelineH, shown, timeline.Frame.Size.Height)
	}
	search := app.Find("id:sidebar-search")
	if search.Frame.Origin.X == searchX {
		t.Fatalf("sidebar search button did not move: %v", searchX)
	}
	if search.ShownFrame != search.Frame {
		t.Fatalf("composer animation leaked to sidebar: shown=%v frame=%v", search.ShownFrame, search.Frame)
	}
}

func TestComposerRoomSwitchResetsLayoutMotion(t *testing.T) {
	a, app, other := newComposerScopeTestApp(t)
	before := app.Find("id:chat-composer")
	beforeID, beforeH := before.ID, before.Frame.Size.Height
	a.saveComposerDraft(composerTarget{Room: other}, mxrich.MarkdownDraft(strings.Repeat("line\n", 2)+"end"))

	// Switching rooms must snap the restored draft without animating.
	a.selectRoom(other)
	app.Advance(0)
	composer := app.Find("id:chat-composer")
	if composer.ID != beforeID {
		t.Fatal("switching rooms remounted the composer")
	}
	if composer.Frame.Size.Height <= beforeH || composer.ShownFrame != composer.Frame {
		t.Fatalf("restored draft did not snap: before=%v shown=%v frame=%v", beforeH, composer.ShownFrame, composer.Frame)
	}

	app.Advance(time.Second)
	draftH := app.Find("id:chat-composer").Frame.Size.Height
	a.composer.setText("")
	app.Advance(40 * time.Millisecond)
	composer = app.Find("id:chat-composer")
	if shown := composer.ShownFrame.Size.Height; shown >= draftH || shown <= composer.Frame.Size.Height {
		t.Fatalf("clearing the draft did not animate: before=%v shown=%v final=%v", draftH, shown, composer.Frame.Size.Height)
	}
}
