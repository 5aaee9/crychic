// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nsgo-dev/nsgo/camera"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/calls"
	"crychic/internal/state"
)

func newCallTestApp(t *testing.T, setup func(st *state.Store)) (*App, *nsgotest.App) {
	t.Helper()
	rid := id.RoomID("!call:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{Initialized: true, LoggedIn: true, Verified: true, UserID: "@me:example.org", DisplayName: "Me"}
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Standup"}
		if setup != nil {
			setup(s)
		}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.rtcSupportFn = func() calls.RTCSupport { return calls.RTCSupport{API: calls.RTCStable} }
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root,
		nsgotest.Size(1200, 700),
		nsgotest.Environment(core.Environment{Locale: "en-US", OS: core.OSLinux}),
		nsgotest.MicrophoneInput(&nsgotest.Microphone{}),
	)
	app.Settle()
	return a, app
}

func TestRoomCallBannerAndIndicator(t *testing.T) {
	_, app := newCallTestApp(t, func(s *state.Store) {
		s.Calls["!call:example.org"] = state.RoomCall{Slot: state.CallSlotOpen, Participants: []state.CallParticipant{
			{UserID: "@a:example.org", MemberID: "a1", Name: "Alice", JoinedAt: time.Now()},
			{UserID: "@b:example.org", MemberID: "b1", Name: "Bob", JoinedAt: time.Now()},
		}}
	})
	if !app.Exists("room-call-banner") {
		t.Fatal("no call banner")
	}
	if !app.Exists("text:2 in call") {
		t.Fatal("banner does not count the members")
	}
	if !app.Exists("label:Join call") {
		t.Fatal("no way to join")
	}
}

func TestNoCallBannerWithoutMembers(t *testing.T) {
	_, app := newCallTestApp(t, func(s *state.Store) {
		s.Calls["!call:example.org"] = state.RoomCall{Slot: state.CallSlotOpen}
	})
	if app.Exists("room-call-banner") {
		t.Fatal("banner for an empty call")
	}
}

func TestIncomingCallCard(t *testing.T) {
	_, app := newCallTestApp(t, func(s *state.Store) {
		s.IncomingCalls["!call:example.org"] = state.IncomingCall{
			RoomID: "!call:example.org", InviteID: "$i", Sender: "@a:example.org", Name: "Alice",
			RoomName: "Standup", Until: time.Now().Add(time.Minute),
		}
	})
	if !app.Exists("incoming-call") || !app.Exists("text:Alice started a call") {
		t.Fatal("no incoming call card")
	}
	if !app.Exists("label:Answer") || !app.Exists("label:Decline") {
		t.Fatal("card lacks its actions")
	}
}

// The card is placed in the whole window, which on a phone reaches under the
// status bar and, held sideways, the camera.
func TestIncomingCallCardClearsSafeArea(t *testing.T) {
	_, app := newCallTestApp(t, func(s *state.Store) {
		s.IncomingCalls["!call:example.org"] = state.IncomingCall{
			RoomID: "!call:example.org", InviteID: "$i", Sender: "@a:example.org", Name: "Alice",
			RoomName: "Standup", Until: time.Now().Add(time.Minute),
		}
	})
	before := app.Find("id:incoming-call").WindowFrame()
	app.SetEnvironment(core.Environment{Locale: "en-US", OS: core.OSAndroid, SafeArea: core.Edges{Top: 62, Right: 59, Left: 59}})
	app.Settle()
	after := app.Find("id:incoming-call").WindowFrame()
	if dx, dy := after.Origin.X-before.Origin.X, after.Origin.Y-before.Origin.Y; dx != -59 || dy != 62 {
		t.Fatalf("card moved by (%v, %v), want it to clear the safe area by (-59, 62)", dx, dy)
	}
	if after.Size != before.Size {
		t.Fatalf("card size = %v, want %v as without a safe area", after.Size, before.Size)
	}
}

func TestCallBarShowsFailure(t *testing.T) {
	a, app := newCallTestApp(t, nil)
	app.Post(func() {
		a.activeCall.Set(state.ActiveCall{RoomID: "!call:example.org", RoomName: "Standup", Phase: state.CallFailed, Failure: state.CallFailureServer, Missing: []string{"sticky"}})
	})
	app.Settle()
	if !app.Exists("call-bar") {
		t.Fatal("no call bar")
	}
	want := locales.In("en").CallFailedServer(locales.In("en").CallFeatureSticky())
	if !app.Exists("text:" + want) {
		t.Fatalf("failure not shown, want %q", want)
	}
}

func TestCallBarRunningAndNoticesPopover(t *testing.T) {
	a, app := newCallTestApp(t, nil)
	app.Post(func() {
		a.activeCall.Set(state.ActiveCall{
			RoomID:           "!call:example.org",
			RoomName:         "Standup",
			Phase:            state.CallConnected,
			StartedAt:        time.Now(),
			EchoCancellation: false,
			UnknownStreams:   1,
			Capabilities:     state.CallCapabilities{Audio: true},
		})
	})
	app.Settle()
	// While the stage is open in the active call room, controls live only in the stage (no duplicate sidebar call-bar).
	if app.Exists("id:call-bar") {
		t.Fatal("sidebar call-bar should hide while the room call stage is open")
	}
	for _, sel := range []string{"id:call-stage >> label:Mute", "id:call-stage-leave", "id:call-stage-devices", "id:call-stage-notices", "id:chat-header-call"} {
		if !app.Exists(sel) {
			t.Fatalf("running call stage lacks %s", sel)
		}
	}
	// Warnings live inside the notices popover so the stage and dock do not shift vertically.
	if app.Exists("text:No echo cancellation, use headphones") {
		t.Fatal("call notices should stay collapsed inside the notices popover until opened")
	}
	app.Press("id:call-stage-notices")
	app.Settle()
	if !app.Exists("text:No echo cancellation, use headphones") {
		t.Fatal("notices popover did not show missing echo cancellation warning")
	}
	if !app.Exists("text:Someone in this call is not a room member") {
		t.Fatal("notices popover did not show unknown stream warning")
	}

	// Collapsing the stage brings back the sidebar call dock with its single set of controls.
	app.Press("id:call-stage-collapse")
	app.Settle()
	for _, sel := range []string{"id:call-bar >> label:Mute", "id:call-dock-leave", "id:call-devices", "id:call-dock-notices"} {
		if !app.Exists(sel) {
			t.Fatalf("collapsed sidebar call dock lacks %s", sel)
		}
	}
}

func TestCallScope(t *testing.T) {
	a, _ := newCallTestApp(t, nil)
	if a.rootCx == nil {
		t.Fatal("rootCx not set")
	}
	transient := &core.Scope{}
	if got := a.callScope(transient); got != a.rootCx {
		t.Fatal("callScope did not return rootCx")
	}
	if got := a.callScope(nil); got != a.rootCx {
		t.Fatal("callScope(nil) did not return rootCx")
	}
	if got := (&App{}).callScope(transient); got != transient {
		t.Fatal("callScope without a root did not return the fallback")
	}
}

func TestFormatCallDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{-time.Second: "0:00", 5 * time.Second: "0:05", 75 * time.Second: "1:15", time.Hour + 2*time.Second: "1:00:02"} {
		if got := formatCallDuration(d); got != want {
			t.Errorf("%v: %s", d, got)
		}
	}
}

func TestHeaderCallButtonTogglesStageAndBanner(t *testing.T) {
	a, app := newCallTestApp(t, func(s *state.Store) {
		s.Calls["!call:example.org"] = state.RoomCall{Slot: state.CallSlotOpen, Participants: []state.CallParticipant{
			{UserID: "@me:example.org", MemberID: "me1", Name: "Me", Own: true, JoinedAt: time.Now()},
		}}
	})
	app.Post(func() {
		a.activeCall.Set(state.ActiveCall{
			RoomID:        "!call:example.org",
			RoomName:      "Standup",
			LocalMemberID: "me1",
			Phase:         state.CallConnected,
			StartedAt:     time.Now(),
		})
	})
	app.Settle()
	if !app.Exists("id:call-stage") {
		t.Fatal("stage should be open by default when joining a call")
	}
	if app.Exists("id:room-call-banner") {
		t.Fatal("room-call-banner should hide while stage is open")
	}

	// Pressing header button collapses stage and reveals banner with Show call.
	app.Press("id:chat-header-call")
	app.Settle()
	if a.callStage.GetUntracked() != callStageCollapsed {
		t.Fatalf("stage = %v, want collapsed", a.callStage.GetUntracked())
	}
	if app.Exists("id:call-stage") {
		t.Fatal("stage should hide when collapsed")
	}
	if !app.Exists("id:room-call-banner") {
		t.Fatal("room-call-banner should show when stage is collapsed")
	}

	// Pressing header button again reopens the docked stage.
	app.Press("id:chat-header-call")
	app.Settle()
	if a.callStage.GetUntracked() != callStageDocked || !app.Exists("id:call-stage") {
		t.Fatal("stage did not reopen when pressing header call button")
	}
}

func TestHeaderCallButtonHiddenWithoutServerSupport(t *testing.T) {
	rid := id.RoomID("!call:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{Initialized: true, LoggedIn: true, Verified: true, UserID: "@me:example.org", DisplayName: "Me"}
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Standup"}
	})
	prefs := config.DefaultPreferences()
	prefs.RoomHeaderActions = []string{"call", "jump_date", "search", "translate", "threads", "members", "attachments"}
	support := calls.RTCSupport{Missing: []calls.RTCFeature{
		calls.RTCFeatureMatrixRTC,
		calls.RTCFeatureStickyEvents,
	}}
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, prefs), st)
	a.rtcSupportFn = func() calls.RTCSupport { return support }
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(500, 700), nsgotest.Environment(core.Environment{Locale: "en-US", OS: core.OSLinux}))
	a.activePane.Set(paneChat)
	app.Settle()

	if app.Exists("id:chat-header-call") {
		t.Fatal("call action shown without call support")
	}
	if !slices.Contains(a.headerActions.Get(), headerCall) {
		t.Fatal("call action dropped from saved header order")
	}
	if !app.Exists("chat-header-more") {
		t.Fatal("header lacks overflow menu at this width")
	}
	app.Press("chat-header-more")
	app.Settle()
	if app.Exists("role:menu >> text:Start call") {
		t.Fatal("overflow menu offers a call without call support")
	}
	app.Press("chat-header-more")
	app.Settle()

	app.Post(func() {
		support = calls.RTCSupport{API: calls.RTCStable}
		a.rev.Update(func(n uint64) uint64 { return n + 1 })
	})
	app.Settle()
	if !app.Exists("id:chat-header-call") {
		t.Fatal("call action did not appear after call support loaded")
	}
}

func TestCompactCallHidesDuplicateRoomBannerAndBar(t *testing.T) {
	rid := id.RoomID("!call:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{Initialized: true, LoggedIn: true, Verified: true, UserID: "@me:example.org"}
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Standup"}
		s.Calls[rid] = state.RoomCall{Slot: state.CallSlotOpen, Participants: []state.CallParticipant{
			{UserID: "@a:example.org", MemberID: "a1", Name: "Alice", JoinedAt: time.Now()},
		}}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(500, 700), nsgotest.Environment(core.Environment{Locale: "en-US", OS: core.OSLinux}))
	app.Post(func() { a.selectRoom(rid) })
	app.Settle()
	if !app.Exists("room-call-banner") {
		t.Fatal("compact room should show room-call-banner before joining")
	}
	app.Post(func() {
		a.activeCall.Set(state.ActiveCall{RoomID: rid, RoomName: "Standup", Phase: state.CallConnected, StartedAt: time.Now()})
	})
	app.Settle()
	// Stage is visible in compact room: neither duplicate call-bar nor room-call-banner should stack above it.
	if !app.Exists("id:call-stage") {
		t.Fatal("compact room should show call-stage when joined")
	}
	if app.Exists("id:room-call-banner") {
		t.Fatal("compact room should not show room-call-banner while stage is open")
	}
	if app.Exists("id:call-bar") {
		t.Fatal("compact room should not stack call-bar above an already visible call-stage")
	}
	// Collapsing the stage in compact mode surfaces the single-row compact call strip.
	app.Press("id:call-stage-collapse")
	app.Settle()
	if !app.Exists("id:call-bar") {
		t.Fatal("collapsing stage in compact mode should show compact call-bar")
	}
	if app.Exists("id:room-call-banner") {
		t.Fatal("compact mode should not stack room-call-banner under compact call-bar")
	}
}

func TestCallDevicesMenuRefreshesOnOpen(t *testing.T) {
	mic := &nsgotest.Microphone{
		Devices: []nsgotest.MicrophoneDevice{{ID: "mic-1", Name: "Built-in Mic"}},
	}
	rid := id.RoomID("!call:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{Initialized: true, LoggedIn: true, Verified: true, UserID: "@me:example.org"}
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Standup"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root,
		nsgotest.Size(1200, 700),
		nsgotest.Environment(core.Environment{Locale: "en-US", OS: core.OSLinux}),
		nsgotest.MicrophoneInput(mic),
	)
	app.Post(func() {
		a.activeCall.Set(state.ActiveCall{RoomID: rid, RoomName: "Standup", Phase: state.CallConnected, StartedAt: time.Now()})
	})
	app.Settle()

	mic.SetDevices([]nsgotest.MicrophoneDevice{
		{ID: "mic-1", Name: "Built-in Mic"},
		{ID: "mic-2", Name: "USB Headset"},
	})
	app.Press("id:call-stage-devices")
	app.Settle()
	if !app.Exists("text:USB Headset") {
		t.Fatal("audio devices menu did not refresh newly plugged microphone on open")
	}
}

func TestCallDevicesMenuListsCameras(t *testing.T) {
	a, app := newCallTestApp(t, nil)
	app.SetCameraDevices(camera.Device{ID: "front", Name: "Front", Default: true}, camera.Device{ID: "usb", Name: "USB Cam"})
	app.Post(func() {
		a.activeCall.Set(state.ActiveCall{
			RoomID:       "!call:example.org",
			RoomName:     "Standup",
			Phase:        state.CallConnected,
			StartedAt:    time.Now(),
			Capabilities: state.CallCapabilities{Audio: true, Video: true},
		})
	})
	app.Settle()

	app.Press("id:call-stage-devices")
	app.Settle()
	app.Press("role:menu >> text:USB Cam")
	app.Settle()
	if got := a.callPrefs.GetUntracked().CameraDevice; got != "usb" {
		t.Fatalf("camera device = %q, want usb", got)
	}
}

func TestConnectingCallTileFollowsAccountProfile(t *testing.T) {
	const roomID = id.RoomID("!call:example.org")
	a := &App{store: state.NewStore()}
	a.store.Account.UserID = "@alice:example.org"
	var tiles []callTile
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.callsRev = core.NewSignal(cx, uint64(0))
		a.accountStateRev = core.NewSignal(cx, uint64(0))
		a.activeCall = core.NewSignalFunc(cx, state.ActiveCall{RoomID: roomID, Phase: state.CallConnecting}, activeCallEqual)
		cx.Effect(func() { tiles = a.activeRoomCallTiles(roomID) })
		return core.View{}
	})
	ui.Settle()
	if len(tiles) != 1 || !tiles[0].Own || tiles[0].Name != "@alice:example.org" {
		t.Fatalf("connecting tiles = %+v", tiles)
	}
	a.store.WithDomainLock(state.DomainAccount, func(st *state.Store) {
		st.Account.DisplayName = "Alice"
		st.Account.AvatarMXC = "mxc://example.org/alice"
	})
	a.accountStateRev.Set(1)
	ui.Settle()
	if len(tiles) != 1 || tiles[0].Name != "Alice" || tiles[0].AvatarMXC != "mxc://example.org/alice" {
		t.Fatalf("tiles after profile change = %+v", tiles)
	}
}

func TestCallStageGridSpotlightPinAndExpand(t *testing.T) {
	a, app := newCallTestApp(t, func(s *state.Store) {
		s.Calls["!call:example.org"] = state.RoomCall{Slot: state.CallSlotOpen, Participants: []state.CallParticipant{
			{UserID: "@me:example.org", MemberID: "me1", Name: "Me", Own: true, JoinedAt: time.Now()},
			{UserID: "@a:example.org", MemberID: "a1", Name: "Alice", JoinedAt: time.Now()},
			{UserID: "@b:example.org", MemberID: "b1", Name: "Bob", JoinedAt: time.Now()},
		}}
	})
	app.Post(func() {
		a.activeCall.Set(state.ActiveCall{
			RoomID:        "!call:example.org",
			RoomName:      "Standup",
			LocalMemberID: "me1",
			Phase:         state.CallConnected,
			StartedAt:     time.Now(),
		})
	})
	app.Settle()

	if !app.Exists("id:call-stage-grid") {
		t.Fatal("multi-participant voice call should start in grid view")
	}
	if !app.Exists("id:call-stage-resize") {
		t.Fatal("docked call stage should expose vertical resize handle")
	}

	gridHeight := app.Find("id:call-stage").WindowFrame().Size.Height
	// Clicking a participant tile pins it into spotlight + filmstrip.
	app.Press("id:call-tile-member:a1")
	app.Settle()
	if !app.Exists("id:call-stage-spotlight") || !app.Exists("id:call-stage-filmstrip") {
		t.Fatal("pinning a tile should switch to spotlight with filmstrip")
	}

	if h := app.Find("id:call-tile-member:a1").WindowFrame().Size.Height; h < uiPt(callMinTileH) {
		t.Fatalf("pinned participant squeezed by filmstrip: height %v", h)
	}

	// Layout toggle switches back to grid and clears pin.
	app.Press("id:call-stage-layout-toggle")
	app.Settle()
	if !app.Exists("id:call-stage-grid") {
		t.Fatal("layout toggle should return to grid view")
	}

	if h := app.Find("id:call-stage").WindowFrame().Size.Height; h != gridHeight {
		t.Fatalf("voice grid height changed from %v to %v after unpinning", gridHeight, h)
	}

	// Expanding stage hides resize handle while keeping composer mounted.
	app.Press("id:call-stage-expand")
	app.Settle()
	if a.callStage.GetUntracked() != callStageExpanded {
		t.Fatal("expand button did not expand call stage")
	}
	if app.Exists("id:call-stage-resize") {
		t.Fatal("expanded stage should hide the split resize handle")
	}
	app.Press("id:call-stage-expand")
	app.Settle()
	if a.callStage.GetUntracked() != callStageDocked || !app.Exists("id:call-stage-resize") {
		t.Fatal("pressing expand again did not restore docked split view")
	}
}

func TestCallSpotlightRebindsStreamWhenSwitchingScreens(t *testing.T) {
	a, app := newCallTestApp(t, func(s *state.Store) {
		s.Calls["!call:example.org"] = state.RoomCall{Slot: state.CallSlotOpen, Participants: []state.CallParticipant{
			{UserID: "@me:example.org", MemberID: "me1", Name: "Me", Own: true, JoinedAt: time.Now()},
			{UserID: "@a:example.org", MemberID: "a1", Name: "Alice", JoinedAt: time.Now()},
		}}
	})
	app.Post(func() {
		a.activeCall.Set(state.ActiveCall{
			RoomID:        "!call:example.org",
			RoomName:      "Standup",
			LocalMemberID: "me1",
			Phase:         state.CallConnected,
			StartedAt:     time.Now(),
			Capabilities:  state.CallCapabilities{Audio: true, Video: true, ScreenShare: true},
			Streams: []state.CallStream{
				{ID: "scr-a", MemberID: "a1", Kind: state.CallStreamScreen, Width: 1920, Height: 1080},
				{ID: "scr-me", MemberID: "me1", Kind: state.CallStreamScreen, Width: 1920, Height: 1080},
			},
		})
		a.callStage.Set(callStageExpanded)
	})
	app.Settle()

	for _, pin := range []string{"scr-me", "scr-a", "scr-me"} {
		app.Press("id:call-stage-filmstrip >> id:call-tile-stream:" + pin)
		app.Settle()
		if !app.Exists("id:call-stage-spotlight >> id:call-tile-stream:" + pin + " >> id:call-stream-surface-" + pin) {
			t.Fatalf("spotlight should show stream %s after pinning it", pin)
		}
		if app.Exists("id:call-stage-filmstrip >> id:call-stream-surface-" + pin) {
			t.Fatalf("stream %s should not also render in the filmstrip", pin)
		}
	}
}

func TestCallScreenShareAutoSpotlightAndDockPreview(t *testing.T) {
	otherRoom := id.RoomID("!other:example.org")
	a, app := newCallTestApp(t, func(s *state.Store) {
		s.Rooms[otherRoom] = &state.Room{ID: otherRoom, Name: "General"}
		s.Calls["!call:example.org"] = state.RoomCall{Slot: state.CallSlotOpen, Participants: []state.CallParticipant{
			{UserID: "@me:example.org", MemberID: "me1", Name: "Me", Own: true, JoinedAt: time.Now()},
			{UserID: "@a:example.org", MemberID: "a1", Name: "Alice", JoinedAt: time.Now()},
		}}
	})
	app.Post(func() {
		a.activeCall.Set(state.ActiveCall{
			RoomID:        "!call:example.org",
			RoomName:      "Standup",
			LocalMemberID: "me1",
			Phase:         state.CallConnected,
			StartedAt:     time.Now(),
			Capabilities:  state.CallCapabilities{Audio: true, Video: true, ScreenShare: true},
			Streams: []state.CallStream{
				{ID: "scr-1", MemberID: "a1", Kind: state.CallStreamScreen, Width: 1920, Height: 1080, Encrypted: true},
			},
		})
	})
	app.Settle()

	if !app.Exists("id:call-stage-spotlight") {
		t.Fatal("active screen share should automatically spotlight")
	}
	if !app.Exists("id:call-tile-stream:scr-1") {
		t.Fatal("screen share should create a dedicated stream tile")
	}
	if !app.Exists("id:call-stage-controls >> id:call-camera-toggle") || !app.Exists("id:call-stage-controls >> id:call-screenshare-toggle") {
		t.Fatal("video and screen-share controls should appear when capabilities advertise them")
	}
	if app.Exists("id:call-stage-controls >> id:call-screenaudio-toggle") {
		t.Fatal("screen audio toggle should stay hidden when ScreenAudio capability is false")
	}
	app.Post(func() {
		cur := a.activeCall.Get()
		cur.Capabilities.ScreenAudio = true
		a.activeCall.Set(cur)
	})
	app.Settle()
	app.Press("id:call-stage-controls >> id:call-screenaudio-toggle")
	app.Settle()
	if !a.callPrefs.Get().ScreenAudio || !a.screenVideoOptions().Audio {
		t.Fatal("call-screenaudio-toggle did not enable screen audio")
	}
	app.Post(func() {
		cur := a.activeCall.Get()
		cur.ScreenSharing = true
		a.activeCall.Set(cur)
	})
	app.Settle()
	if !app.Find("id:call-stage-controls >> id:call-screenaudio-toggle").Props.Disabled {
		t.Fatal("call-screenaudio-toggle should be disabled while screen sharing is active")
	}
	if app.Exists("id:call-dock-preview") {
		t.Fatal("dock preview should stay hidden while already viewing the room stage")
	}

	// Switch to another room: dock preview appears, and pressing it jumps back to the call room.
	app.Post(func() { a.selectRoom(otherRoom) })
	app.Settle()
	if !app.Exists("id:call-dock-preview") {
		t.Fatal("sidebar dock should show mini stream preview when browsing another room")
	}
	app.Press("id:call-dock-preview")
	app.Settle()
	if got := a.selectedRoom.GetUntracked(); got != "!call:example.org" {
		t.Fatalf("pressing dock preview selected %q, want call room", got)
	}
	if !app.Exists("id:call-stage") {
		t.Fatal("pressing dock preview should show call stage")
	}
}

func TestActiveCallEqualAndVideoStreams(t *testing.T) {
	base := state.ActiveCall{
		RoomID:       "!call:example.org",
		Phase:        state.CallConnected,
		Capabilities: state.CallCapabilities{Audio: true},
	}
	withMutedStream := base
	withMutedStream.Streams = []state.CallStream{{ID: "s1", MemberID: "a1", Kind: state.CallStreamCamera, Muted: true}}
	if activeCallEqual(base, withMutedStream) {
		t.Fatal("activeCallEqual ignored Streams change")
	}
	if withMutedStream.HasVideoStreams() {
		t.Fatal("muted stream should not count as active video stream")
	}
	withLiveScreen := base
	withLiveScreen.Streams = []state.CallStream{{ID: "s2", MemberID: "a1", Kind: state.CallStreamScreen}}
	if !withLiveScreen.HasVideoStreams() {
		t.Fatal("live screen stream should report HasVideoStreams")
	}
}

func TestRoomCallBannerOverflowAndParticipantsPopover(t *testing.T) {
	_, app := newCallTestApp(t, func(s *state.Store) {
		participants := make([]state.CallParticipant, 8)
		for i := range participants {
			name := []string{"Alice", "Bob", "Carol", "Dave", "Eve", "Frank", "Grace", "Heidi"}[i]
			participants[i] = state.CallParticipant{
				UserID:   id.UserID("@" + name + ":example.org"),
				MemberID: name,
				Name:     name,
				JoinedAt: time.Now(),
			}
		}
		s.Calls["!call:example.org"] = state.RoomCall{Slot: state.CallSlotOpen, Participants: participants}
	})
	if !app.Exists("id:call-banner-overflow") || !app.Exists("text:+2") {
		t.Fatal("banner should show +2 overflow pill when more than 6 members are in call")
	}
	app.Press("id:call-banner-summary")
	app.Settle()
	if !app.Exists("text:Grace") || !app.Exists("text:Heidi") {
		t.Fatal("participants popover did not list overflow members")
	}
}

func TestIncomingCallVideoMuteAndSwitchAnswer(t *testing.T) {
	otherRoom := id.RoomID("!other:example.org")
	a, app := newCallTestApp(t, func(s *state.Store) {
		s.Rooms[otherRoom] = &state.Room{ID: otherRoom, Name: "Design"}
		s.IncomingCalls[otherRoom] = state.IncomingCall{
			RoomID:   otherRoom,
			InviteID: "$vid",
			Sender:   "@a:example.org",
			Name:     "Alice",
			RoomName: "Design",
			HasVideo: true,
			Ring:     true,
			Until:    time.Now().Add(time.Minute),
		}
	})
	if !app.Exists("text:Alice started a video call") {
		t.Fatal("video incoming call card did not show video copy")
	}
	if !a.shouldRing() {
		t.Fatal("ringing incoming call should trigger shouldRing")
	}
	app.Press("id:incoming-call-mute")
	app.Settle()
	if a.shouldRing() {
		t.Fatal("silencing incoming invite did not stop shouldRing")
	}

	// While another call is active, the incoming card offers Switch and answer directly.
	app.Post(func() {
		a.activeCall.Set(state.ActiveCall{RoomID: "!call:example.org", RoomName: "Standup", Phase: state.CallConnected, StartedAt: time.Now()})
	})
	app.Settle()
	if !app.Exists("label:Switch and answer") {
		t.Fatal("incoming call card while in another call should show Switch and answer")
	}
}

func TestSwitchCallDoesNotFollowAccountChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const target = id.RoomID("!other:example.org")
		a, app := newCallTestApp(t, func(s *state.Store) {
			s.Account.UserID = "@alice:example.org"
			s.Rooms[target] = &state.Room{ID: target, Name: "Design"}
		})
		a.bindSession(&matrix.AccountSession{
			ID: "alice", Store: a.store, Service: matrix.NewLocalService(a.store), Prefs: a.accountPrefs(),
		}, false)
		a.activeCall.Set(state.ActiveCall{AccountKey: "alice", RoomID: "!call:example.org", Phase: state.CallConnected})
		app.Settle()

		bob := state.NewStore()
		bob.Account = state.AccountState{Initialized: true, LoggedIn: true, Verified: true, UserID: "@bob:example.org"}
		bob.Rooms[target] = &state.Room{ID: target, Name: "Design"}

		a.switchCallNow(a.rootCx, target)
		a.bindSession(&matrix.AccountSession{
			ID: "bob", Store: bob, Service: matrix.NewLocalService(bob),
		}, false)
		synctest.Wait()
		app.Settle()

		// The local service has no RTC support. An attempted join on Bob's
		// account is visible as a server capability error, even before media opens.
		msgs := locales.In("en")
		failure := "text:" + msgs.CallFailedServer(msgs.CallFeatureRTC()+", "+msgs.CallFeatureSticky())
		if app.Exists(failure) {
			t.Error("Alice's pending call switch attempted to join as Bob")
		}
		a.startCall(a.rootCx, target)
		app.Settle()
		if !app.Exists(failure) {
			t.Fatal("an explicit join as Bob did not report missing server support")
		}
	})
}

func TestComputeCallGridBounds(t *testing.T) {
	for _, tc := range []struct {
		count       int
		w, h        core.Points
		hasVideo    bool
		wantMinCols int
	}{
		{1, 640, 260, false, 1},
		{2, 640, 260, false, 2},
		{4, 640, 320, false, 2},
		{6, 800, 400, true, 3},
		{12, 360, 240, false, 1},
	} {
		cols, tileW, tileH := computeCallGrid(tc.count, tc.w, tc.h, tc.hasVideo)
		if cols < tc.wantMinCols {
			t.Errorf("count=%d (%vx%v): cols=%d < %d", tc.count, tc.w, tc.h, cols, tc.wantMinCols)
		}
		if tileW < callMinTileW || tileH < callMinTileH {
			t.Errorf("count=%d: tile %vx%v below min %vx%v", tc.count, tileW, tileH, callMinTileW, callMinTileH)
		}
		totalW := core.Points(cols)*tileW + core.Points(cols-1)*callGridGap
		availW := tc.w - 2*callStagePadX
		if availW >= callMinTileW && totalW > availW+1 {
			t.Errorf("count=%d: total row width %v exceeds avail %v", tc.count, totalW, availW)
		}
	}
}

func TestDirectCallNoticesAndFailures(t *testing.T) {
	a, app := newCallTestApp(t, nil)
	en := locales.In("en")

	app.Post(func() {
		a.activeCall.Set(state.ActiveCall{
			RoomID:           "!call:example.org",
			RoomName:         "Standup",
			Phase:            state.CallConnected,
			StartedAt:        time.Now(),
			EchoCancellation: true,
			DirectCall:       state.DirectCallDirect,
		})
	})
	app.Settle()
	app.Press("id:call-stage-notices")
	app.Settle()
	if !app.Exists("text:" + en.CallDirectNotice()) {
		t.Fatalf("notices popover missing direct call notice %q", en.CallDirectNotice())
	}

	app.Post(func() {
		a.activeCall.Set(state.ActiveCall{
			RoomID:           "!call:example.org",
			RoomName:         "Standup",
			Phase:            state.CallConnected,
			StartedAt:        time.Now(),
			EchoCancellation: true,
			DirectCall:       state.DirectCallRelayed,
		})
	})
	app.Settle()
	if !app.Exists("text:" + en.CallRelayedNotice()) {
		t.Fatalf("notices popover missing relayed call notice %q", en.CallRelayedNotice())
	}

	for _, tc := range []struct {
		failure state.CallFailure
		cause   state.CallCause
		host    string
		want    string
	}{
		{state.CallFailureDirectDisabled, state.CallCauseUnknown, "", en.CallFailedDirectDisabled()},
		{state.CallFailureNoRelay, state.CallCauseUnknown, "", en.CallFailedNoRelay()},
		{state.CallFailureToken, state.CallCauseRefused, "jwt.example.org", en.CallFailedBecause(en.CallFailedToken("jwt.example.org"), en.CallCauseRefused())},
		{state.CallFailureCallServer, state.CallCauseUnknown, "sfu.example.org", en.CallFailedCallServer("sfu.example.org")},
		{state.CallFailureMedia, state.CallCauseTimeout, "sfu.example.org", en.CallFailedMedia("sfu.example.org")},
	} {
		app.Post(func() {
			a.activeCall.Set(state.ActiveCall{RoomID: "!call:example.org", RoomName: "Standup", Phase: state.CallFailed, Failure: tc.failure, FailureCause: tc.cause, FailureHost: tc.host})
		})
		app.Settle()
		if !app.Exists("text:" + tc.want) {
			t.Fatalf("failure %v not shown, want %q", tc.failure, tc.want)
		}
	}
}

func TestCallClockRunsWhileSpeakersChange(t *testing.T) {
	a, app := startFeedbackApp(t)
	speak := func(member string) {
		app.Post(func() {
			a.activeCall.Set(state.ActiveCall{
				RoomID: "!call:example.org", Phase: state.CallConnected, StartedAt: time.Now(),
				Speaking: map[string]bool{member: true},
			})
		})
	}
	speak("alice")
	app.Settle()
	start := a.callTick.GetUntracked()
	for _, member := range []string{"bob", "alice", "bob"} {
		app.Advance(400 * time.Millisecond)
		speak(member)
		app.Settle()
	}
	if !a.callTick.GetUntracked().After(start) {
		t.Fatal("the call clock stopped while speakers changed")
	}
}
