// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/rs/zerolog/log"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/rtc"
	"crychic/internal/state"
)

const (
	// defaultPushToTalkKey is the push to talk key until the user picks one.
	defaultPushToTalkKey = "f9"
	callAvatarSize       = 26
	callBannerAvatars    = 6

	defaultAudioStageHeight core.Points = 188
	defaultVideoStageHeight core.Points = 320
	minCallStageHeight      core.Points = 148
	maxCallStageHeight      core.Points = 560
)

// callStageMode controls how the active call's stage appears inside its room.
type callStageMode uint8

const (
	callStageCollapsed callStageMode = iota
	callStageDocked
	callStageExpanded
)

// callLayoutMode chooses between automatic, grid, and spotlight stage layouts.
type callLayoutMode uint8

const (
	callLayoutAuto callLayoutMode = iota
	callLayoutGrid
	callLayoutSpotlight
)

// callUIState is the UI's side of calls: one controller shared by every window.
type callUIState struct {
	calls      *rtc.Controller
	activeCall *core.Signal[state.ActiveCall]
	callTick   *core.Signal[time.Time]
	callPrefs  *core.Signal[config.CallPrefs]
	callPeers  *core.Signal[map[string]config.PeerAudio]
	// callSwitch is the room the user wants to join while a call runs elsewhere.
	callSwitch      *core.Signal[id.RoomID]
	callSwitchRoute *core.Signal[matrix.CallRoute]
	// callStage controls collapsed, docked split, or expanded full-pane stage.
	callStage             *core.Signal[callStageMode]
	callLayout            *core.Signal[callLayoutMode]
	callPinnedTile        *core.Signal[string]
	callStageHeight       *core.Signal[core.Points]
	callStageHeightCustom *core.Signal[bool]
	// callMutedInvites silences ringtones for specific invites without declining them.
	callMutedInvites *core.Signal[map[id.EventID]bool]
	// callStatsOverride replaces calls.Stats() in UI tests.
	callStatsOverride func() rtc.CallStats
	ringer            *audio.Output
}

func (a *App) initCalls(cx *core.Scope) {
	a.calls = rtc.NewController(log.With().Str("component", "calls").Logger())
	a.activeCall = core.NewSignalFunc(cx, state.ActiveCall{}, activeCallEqual)
	a.callTick = core.NewSignal(cx, time.Now())
	a.callSwitch = core.NewSignal[id.RoomID](cx, "")
	a.callSwitchRoute = core.NewSignal(cx, matrix.CallRouteDefault)
	a.callStage = core.NewSignal(cx, callStageDocked)
	a.callLayout = core.NewSignal(cx, callLayoutAuto)
	a.callPinnedTile = core.NewSignal(cx, "")
	a.callStageHeight = core.NewSignal(cx, uiPt(defaultAudioStageHeight))
	a.callStageHeightCustom = core.NewSignal(cx, false)
	a.callMutedInvites = core.NewSignalFunc(cx, map[id.EventID]bool(nil), maps.Equal[map[id.EventID]bool, map[id.EventID]bool])
	var prefs config.CallPrefs
	if a.prefsStore != nil {
		prefs = a.prefsStore.Get().Calls
	}
	a.callPrefs = core.NewSignal(cx, prefs)
	a.calls.SetCues(!prefs.SilentCallCues)
	a.initPeerAudio(cx)
	a.calls.OnChange(func(st state.ActiveCall) {
		cx.Post(func() { a.activeCall.Set(st) })
	})
	var prevRoom id.RoomID
	var prevActive bool
	cx.Effect(func() {
		st := a.activeCall.Get()
		active := st.Active()
		if active && (!prevActive || st.RoomID != prevRoom) {
			a.yieldVoiceToCall()
			a.callStage.Set(callStageDocked)
			a.callLayout.Set(callLayoutAuto)
			a.callPinnedTile.Set("")
			a.callStageHeightCustom.Set(false)
		} else if !active && prevActive {
			a.callPinnedTile.Set("")
			a.callLayout.Set(callLayoutAuto)
			a.callStageHeightCustom.Set(false)
			if a.callStatsOpen != nil {
				a.callStatsOpen.Set(false)
			}
		}
		prevRoom = st.RoomID
		prevActive = active
	})
	cx.Effect(func() {
		if !a.activeCall.Get().Active() {
			return
		}
		stop := make(chan struct{})
		go func() {
			t := time.NewTicker(time.Second)
			defer t.Stop()
			for {
				select {
				case <-stop:
					return
				case now := <-t.C:
					cx.Post(func() { a.callTick.Set(now) })
				}
			}
		}()
		cx.Cleanup(func() { close(stop) })
	})
	// Push to talk follows the key while the window has it.
	cx.Effect(func() {
		st := a.activeCall.Get()
		if !st.Active() || !st.PushToTalk {
			return
		}
		held := core.KeyHeld(cx, a.pushToTalkKey())
		if held != st.Talking {
			go a.calls.SetTalking(held)
		}
	})
	cx.Effect(func() { a.syncRinger(cx, a.shouldRing()) })
	cx.Effect(func() { a.calls.SetPeerAutoLevel(!a.callPrefs.Get().NoPeerLevelling) })
}

// activeCallEqual ignores the mic level, which changes too often to redraw on.
func activeCallEqual(x, y state.ActiveCall) bool {
	return x.AccountKey == y.AccountKey && x.RoomID == y.RoomID && x.RoomName == y.RoomName &&
		x.LocalMemberID == y.LocalMemberID && x.Phase == y.Phase && x.Failure == y.Failure &&
		slices.Equal(x.Missing, y.Missing) && x.StartedAt.Equal(y.StartedAt) &&
		x.Encrypted == y.Encrypted && x.Capabilities == y.Capabilities &&
		x.Muted == y.Muted && x.PushToTalk == y.PushToTalk && x.Talking == y.Talking &&
		x.CameraPending == y.CameraPending && x.ScreenPending == y.ScreenPending && x.CameraOn == y.CameraOn && x.ScreenSharing == y.ScreenSharing &&
		x.InputDevice == y.InputDevice && x.OutputDevice == y.OutputDevice &&
		x.EchoCancellation == y.EchoCancellation && x.NoiseSuppression == y.NoiseSuppression &&
		maps.Equal(x.Speaking, y.Speaking) && slices.Equal(x.Streams, y.Streams) &&
		x.Quality == y.Quality && x.UnknownStreams == y.UnknownStreams && x.DirectCall == y.DirectCall &&
		maps.Equal(x.ReceiveHealth, y.ReceiveHealth) && x.SendHealth == y.SendHealth
}

func (a *App) pushToTalkKey() string {
	if k := a.callPrefs.Get().PushToTalkKey; k != "" {
		return k
	}
	return defaultPushToTalkKey
}

func (a *App) setCallPrefs(fn func(p *config.CallPrefs)) {
	next := a.callPrefs.GetUntracked()
	fn(&next)
	if a.prefsStore != nil {
		next = a.prefsStore.Save(func(p *config.Preferences) { p.Calls = next }).Calls
	}
	a.applyCallPrefs(next)
}

func (a *App) applyCallPrefs(next config.CallPrefs) {
	previous := a.callPrefs.GetUntracked()
	a.callPrefs.Set(next)
	a.calls.SetCues(!next.SilentCallCues)
	if previous.PushToTalk != next.PushToTalk && a.activeCall.GetUntracked().Active() {
		go a.calls.SetPushToTalk(next.PushToTalk)
	}
}

func (a *App) audioPrefs() rtc.AudioPrefs {
	p := a.callPrefs.Get()
	return rtc.AudioPrefs{
		InputDevice:             p.InputDevice,
		OutputDevice:            p.OutputDevice,
		DisableEchoCancellation: p.NoEchoCancellation,
		DisableNoiseSuppression: p.NoNoiseSuppression,
		DisableAutoGainControl:  p.NoAutoGain,
		PushToTalk:              p.PushToTalk,
	}
}

// roomCall is the call state of roomID on the active account.
func (a *App) roomCall(roomID id.RoomID) state.RoomCall {
	_ = a.rev.Get()
	var c state.RoomCall
	if a.store != nil {
		a.store.WithRLock(func(st *state.Store) { c = st.Calls[roomID] })
	}
	return c
}

// inCallHere reports whether this device is in roomID's call on the active account.
func (a *App) inCallHere(roomID id.RoomID) bool {
	st := a.activeCall.Get()
	return st.Active() && st.RoomID == roomID && st.AccountKey == a.activeAccountKey()
}

// callsSupported reports whether the homeserver advertises what calls need.
func (a *App) callsSupported() bool {
	_ = a.rev.Get()
	if a.rtcSupportFn != nil {
		return a.rtcSupportFn().Available()
	}
	return a.matrix != nil && a.matrix.Calls().RTCSupport().Available()
}

// callStageVisible reports whether the active call's stage is open for roomID.
func (a *App) callStageVisible(roomID id.RoomID) bool {
	return a.inCallHere(roomID) && a.callStage != nil && a.callStage.Get() != callStageCollapsed
}

// callStageExpandedInRoom reports whether roomID's stage fills the main chat pane.
func (a *App) callStageExpandedInRoom(roomID id.RoomID) bool {
	return a.inCallHere(roomID) && a.callStage != nil && a.callStage.Get() == callStageExpanded
}

// toggleCallStage collapses an open stage or restores a collapsed one to docked.
func (a *App) toggleCallStage() {
	if a.callStage == nil {
		return
	}
	if a.callStage.Get() == callStageCollapsed {
		a.callStage.Set(callStageDocked)
		return
	}
	a.callStage.Set(callStageCollapsed)
}

// toggleExpandCallStage switches between docked split stage and full-pane expanded stage.
func (a *App) toggleExpandCallStage() {
	if a.callStage == nil {
		return
	}
	if a.callStage.Get() == callStageExpanded {
		a.callStage.Set(callStageDocked)
		return
	}
	a.callStage.Set(callStageExpanded)
}

// toggleCallLayout switches between Spotlight and Grid stage layouts.
func (a *App) toggleCallLayout(tiles []callTile) {
	if a.callLayout == nil || a.callPinnedTile == nil {
		return
	}
	if resolveCallSpotlight(tiles, a.callLayout.Get(), a.callPinnedTile.Get(), "") != nil {
		a.callPinnedTile.Set("")
		a.callLayout.Set(callLayoutGrid)
		return
	}
	a.callLayout.Set(callLayoutSpotlight)
}

// togglePinCallTile pins tileID to spotlight, or unpins it when already pinned.
func (a *App) togglePinCallTile(tileID string) {
	if a.callPinnedTile == nil || tileID == "" {
		return
	}
	if a.callPinnedTile.Get() == tileID {
		a.callPinnedTile.Set("")
		return
	}
	a.callPinnedTile.Set(tileID)
}

func (a *App) defaultStageHeightForActiveCall() core.Points {
	if a.activeCall.Get().HasVideoStreams() {
		return uiPt(defaultVideoStageHeight)
	}
	return uiPt(defaultAudioStageHeight)
}

func (a *App) clampedCallStageHeight(cx *core.Scope) core.Points {
	h := a.defaultStageHeightForActiveCall()
	if a.callStageHeightCustom != nil && a.callStageHeightCustom.Get() && a.callStageHeight != nil {
		h = a.callStageHeight.Get()
	}
	maxH := uiPt(maxCallStageHeight)
	if winH := cx.Env().Window().Height; winH > 0 {
		if limit := winH * 0.68; limit >= uiPt(minCallStageHeight) && limit < maxH {
			maxH = limit
		}
	}
	if h < uiPt(minCallStageHeight) {
		return uiPt(minCallStageHeight)
	}
	if h > maxH {
		return maxH
	}
	return h
}

func (a *App) setCallStageHeight(cx *core.Scope, next core.Points) {
	if a.callStageHeight == nil {
		return
	}
	maxH := uiPt(maxCallStageHeight)
	if winH := cx.Env().Window().Height; winH > 0 {
		if limit := winH * 0.68; limit >= uiPt(minCallStageHeight) && limit < maxH {
			maxH = limit
		}
	}
	if next < uiPt(minCallStageHeight) {
		next = uiPt(minCallStageHeight)
	}
	if next > maxH {
		next = maxH
	}
	a.callStageHeight.Set(next)
	if a.callStageHeightCustom != nil {
		a.callStageHeightCustom.Set(true)
	}
}

func (a *App) resetCallStageHeight() {
	if a.callStageHeightCustom != nil {
		a.callStageHeightCustom.Set(false)
	}
	if a.callStageHeight != nil {
		a.callStageHeight.Set(a.defaultStageHeightForActiveCall())
	}
}

func (a *App) roomName(roomID id.RoomID) string {
	var name string
	if a.store != nil {
		a.store.WithRLock(func(st *state.Store) {
			if r := st.Rooms[roomID]; r != nil {
				name = r.Name
			}
		})
	}
	if name == "" {
		return string(roomID)
	}
	return name
}

// callActionLabel names what the room header's call button does.
func (a *App) callActionLabel(cx *core.Scope) string {
	roomID := a.selectedRoom.Get()
	switch {
	case a.inCallHere(roomID):
		if a.callStageVisible(roomID) {
			return locales.CallHideStage(cx)
		}
		return locales.CallShowStage(cx)
	case a.roomCall(roomID).Ongoing():
		return locales.CallJoin(cx)
	default:
		return locales.CallStart(cx)
	}
}

// handleHeaderCallAction toggles the stage when already in roomID's call,
// otherwise starts or joins the call.
func (a *App) handleHeaderCallAction(cx *core.Scope, roomID id.RoomID) {
	if roomID == "" {
		return
	}
	if a.inCallHere(roomID) {
		a.toggleCallStage()
		return
	}
	a.startCall(cx, roomID)
}

// startCall joins or starts roomID's call, asking first when another call is running.
func (a *App) startCall(cx *core.Scope, roomID id.RoomID) {
	a.startCallWithRoute(cx, roomID, matrix.CallRouteDefault)
}

// startCallWithRoute joins or starts roomID's call using an explicit transport route.
func (a *App) startCallWithRoute(cx *core.Scope, roomID id.RoomID, route matrix.CallRoute) {
	if roomID == "" || a.matrix == nil || a.inCallHere(roomID) {
		return
	}
	if a.activeCall.Get().Active() {
		a.callSwitchRoute.Set(route)
		a.callSwitch.Set(roomID)
		return
	}
	a.joinCallWithRoute(cx, roomID, route)
}

// switchCallNow leaves the current call and joins target without prompting.
func (a *App) switchCallNow(cx *core.Scope, target id.RoomID) {
	a.switchCallWithRouteNow(cx, target, matrix.CallRouteDefault)
}

func (a *App) switchCallWithRouteNow(cx *core.Scope, target id.RoomID, route matrix.CallRoute) {
	if target == "" {
		return
	}
	root := a.callScope(cx)
	go func() {
		a.calls.Leave()
		root.Post(func() { a.joinCallWithRoute(root, target, route) })
	}()
}

// callScope returns the window's root scope so a call's audio session outlives
// transient buttons, banners, and incoming-call cards.
func (a *App) callScope(fallback *core.Scope) *core.Scope {
	a.scopeMu.RLock()
	root := a.rootCx
	a.scopeMu.RUnlock()
	if root != nil {
		return root
	}
	return fallback
}

func (a *App) joinCall(cx *core.Scope, roomID id.RoomID) {
	a.joinCallWithRoute(cx, roomID, matrix.CallRouteDefault)
}

func (a *App) joinCallWithRoute(cx *core.Scope, roomID id.RoomID, route matrix.CallRoute) {
	root := a.callScope(cx)
	calls := a.matrix.Calls()
	if failure, missing := rtc.Availability(root, calls); failure != state.CallFailureNone {
		a.showToast(a.callFailureText(locales.For(root), state.ActiveCall{Failure: failure, Missing: featureNames(missing)}))
		return
	}
	a.calls.Dismiss()
	account, name, prefs := a.activeAccountKey(), a.roomName(roomID), a.audioPrefs()
	prefs.Route = route
	go func() {
		if err := a.calls.Join(root, calls, account, roomID, name, prefs); err != nil && !errors.Is(err, context.Canceled) {
			log.Warn().Err(err).Stringer("room_id", roomID).Msg("Failed to join call")
		}
	}()
}

func (a *App) leaveCall() { go a.calls.Leave() }

func featureNames(missing []matrix.RTCFeature) []string {
	var out []string
	for _, f := range missing {
		out = append(out, rtc.FeatureKey(f))
	}
	return out
}

func (a *App) callFailureText(msgs locales.Messages, st state.ActiveCall) string {
	switch st.Failure {
	case state.CallFailureServer:
		var names []string
		for _, m := range st.Missing {
			switch m {
			case "sticky":
				names = append(names, msgs.CallFeatureSticky())
			case "delayed":
				names = append(names, msgs.CallFeatureDelayed())
			default:
				names = append(names, msgs.CallFeatureRTC())
			}
		}
		return msgs.CallFailedServer(strings.Join(slices.Compact(names), ", "))
	case state.CallFailureNoSFU:
		return msgs.CallFailedNoSFU()
	case state.CallFailureNotEnabled:
		return msgs.CallFailedNotEnabled()
	case state.CallFailureAudio:
		return msgs.CallFailedAudio()
	case state.CallFailureDirectDisabled:
		return msgs.CallFailedDirectDisabled()
	case state.CallFailureNoRelay:
		return msgs.CallFailedNoRelay()
	case state.CallFailureJoin:
		return withCallCause(msgs, msgs.CallFailedJoin(), st.FailureCause)
	case state.CallFailureHomeserver:
		return withCallCause(msgs, msgs.CallFailedHomeserver(), st.FailureCause)
	case state.CallFailureToken:
		return withCallCause(msgs, msgs.CallFailedToken(st.FailureHost), st.FailureCause)
	case state.CallFailureCallServer:
		return withCallCause(msgs, msgs.CallFailedCallServer(st.FailureHost), st.FailureCause)
	case state.CallFailureMedia:
		return msgs.CallFailedMedia(st.FailureHost)
	case state.CallFailureAnnounce:
		return withCallCause(msgs, msgs.CallFailedAnnounce(), st.FailureCause)
	case state.CallFailureAudioBusy:
		return msgs.CallFailedAudioBusy()
	case state.CallFailureAudioDevice:
		return msgs.CallFailedAudioDevice()
	default:
		return msgs.CallFailedConnection()
	}
}

// withCallCause appends the network cause of a failure when one is known.
func withCallCause(msgs locales.Messages, failure string, c state.CallCause) string {
	var cause string
	switch c {
	case state.CallCauseUnreachable:
		cause = msgs.CallCauseUnreachable()
	case state.CallCauseTimeout:
		cause = msgs.CallCauseTimeout()
	case state.CallCauseCertificate:
		cause = msgs.CallCauseCertificate()
	case state.CallCauseProxy:
		cause = msgs.CallCauseProxy()
	case state.CallCauseRefused:
		cause = msgs.CallCauseRefused()
	case state.CallCauseRateLimited:
		cause = msgs.CallCauseRateLimited()
	case state.CallCauseServerError:
		cause = msgs.CallCauseServerError()
	default:
		return failure
	}
	return msgs.CallFailedBecause(failure, cause)
}

// openCallRoom shows the room of the active call, switching accounts when needed,
// and ensures the stage is visible.
func (a *App) openCallRoom() {
	st := a.activeCall.Get()
	if st.RoomID == "" {
		return
	}
	if st.AccountKey != "" && st.AccountKey != a.activeAccountKey() && !a.switchAccount(st.AccountKey) {
		return
	}
	a.selectRoom(st.RoomID)
	if a.callStage != nil && a.callStage.Get() == callStageCollapsed {
		a.callStage.Set(callStageDocked)
	}
}

func formatCallDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	d = d.Round(time.Second)
	h, m, s := int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}

// callStatusText is the active call's status line.
func (a *App) callStatusText(msgs locales.Messages) string {
	st := a.activeCall.Get()
	switch st.Phase {
	case state.CallConnecting:
		return msgs.CallConnecting()
	case state.CallReconnecting:
		return msgs.CallReconnecting()
	case state.CallFailed:
		return a.callFailureText(msgs, st)
	}
	if st.AccountKey == a.activeAccountKey() {
		rc := a.roomCall(st.RoomID)
		if rc.Ringing {
			return msgs.CallRinging()
		}
		if len(rc.DeclinedBy) > 0 && len(rc.Participants) <= 1 {
			return msgs.CallDeclinedBy(a.memberName(st.RoomID, rc.DeclinedBy[0]))
		}
	}
	if st.StartedAt.IsZero() {
		return formatCallDuration(0)
	}
	return formatCallDuration(a.callTick.Get().Sub(st.StartedAt))
}

func (a *App) memberName(roomID id.RoomID, userID id.UserID) string {
	if a.matrix != nil {
		if name := a.matrix.Calls().MemberDisplayName(roomID, userID); name != "" {
			return name
		}
	}
	return string(userID)
}

func (a *App) callQualityIcon() *core.SVG {
	switch a.activeCall.Get().Quality {
	case state.CallQualityFair:
		return lucide.SignalMedium()
	case state.CallQualityPoor:
		return lucide.SignalLow()
	default:
		return lucide.SignalHigh()
	}
}

func (a *App) callQualityText(msgs locales.Messages) string {
	switch a.activeCall.Get().Quality {
	case state.CallQualityFair:
		return msgs.CallQualityFair()
	case state.CallQualityPoor:
		return msgs.CallQualityPoor()
	default:
		return msgs.CallQualityGood()
	}
}

func keyLabel(key string) string { return strings.ToUpper(key) }

func (a *App) muteIncomingInvite(inviteID id.EventID) {
	if a.callMutedInvites == nil || inviteID == "" {
		return
	}
	next := maps.Clone(a.callMutedInvites.Get())
	if next == nil {
		next = map[id.EventID]bool{}
	}
	next[inviteID] = true
	a.callMutedInvites.Set(next)
}

func (a *App) isIncomingInviteMuted(inviteID id.EventID) bool {
	if a.callMutedInvites == nil {
		return false
	}
	return a.callMutedInvites.Get()[inviteID]
}

// shouldRing reports whether an incoming call should ring now.
func (a *App) shouldRing() bool {
	if a.callPrefs.Get().SilentRingtone || a.activeCall.Get().Active() {
		return false
	}
	muted := map[id.EventID]bool(nil)
	if a.callMutedInvites != nil {
		muted = a.callMutedInvites.Get()
	}
	return slices.ContainsFunc(a.incomingCalls(), func(c state.IncomingCall) bool {
		return c.Ring && !muted[c.InviteID]
	})
}

// syncRinger starts or stops the ringtone.
func (a *App) syncRinger(cx *core.Scope, ring bool) {
	switch {
	case ring && a.ringer == nil:
		tone := &rtc.Ringtone{}
		out, err := audio.NewOutput(cx, audio.OutputConfig{
			SampleRate: rtc.RingtoneRate,
			Channels:   1,
			Device:     a.callPrefs.Get().OutputDevice,
			Render:     tone.Render,
		})
		if err != nil {
			log.Debug().Err(err).Msg("Cannot play the ringtone")
			return
		}
		if err := out.Start(); err != nil {
			out.Close()
			return
		}
		a.ringer = out
	case !ring && a.ringer != nil:
		a.ringer.Close()
		a.ringer = nil
	}
}
