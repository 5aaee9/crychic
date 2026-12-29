// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic/internal/locales"
	"crychic/internal/state"
)

// The audio dock keeps the playing voice or audio message in reach once
// none of its cards is on screen: after leaving its room, scrolling it away,
// or switching accounts. It drives the same player as the cards, so playing,
// pausing, seeking and speed stay in step between them.

// audioDockVisible reports whether the playing message needs the dock: it
// plays or is paused, and no card of it can be seen. A room left behind can
// keep its timeline mounted out of sight, so its cards count only while it
// is the open room of the playing message's account.
func (a *App) audioDockVisible() bool {
	p := a.voicePlayback()
	s := p.state.Get()
	if s.key == "" || s.ended || s.src.msg == nil {
		return false
	}
	if s.src.account != a.trackedAccountKey() || s.src.msg.RoomID != a.selectedRoom.Get() {
		return true
	}
	return !p.cardShown(s.key) || !a.chatOnScreen()
}

// trackedAccountKey is activeAccountKey, waking its reader on a switch.
func (a *App) trackedAccountKey() string {
	if a.activeAccountID != nil {
		return a.activeAccountID.Get()
	}
	return a.activeAccountKey()
}

// chatOnScreen reports whether the chat timeline can be seen; its rows can
// stay mounted behind the room list or an expanded call stage.
func (a *App) chatOnScreen() bool {
	if a.isSinglePane() && a.activePane.Get() != paneChat {
		return false
	}
	return !a.callStageExpandedInRoom(a.selectedRoom.Get())
}

type dockLayoutGuard struct {
	single bool
	pane   singlePane
}

func (a *App) dockLayoutGuard() dockLayoutGuard {
	var pane singlePane
	if a.activePane != nil {
		pane = a.activePane.Get()
	}
	return dockLayoutGuard{single: a.isSinglePane(), pane: pane}
}

// audioBar is the audio dock in leftShell, above the Call Dock. Showing or
// hiding it animates the layout within layoutScope.
func (a *App) audioBar(cx *core.Scope, layoutScope *core.Ref) core.Node {
	visible := func() bool {
		if a.isSinglePane() && a.activePane.Get() == paneChat {
			return false
		}
		return a.audioDockVisible()
	}
	animateLayoutOnToggle(cx, layoutScope, visible, a.dockLayoutGuard, motionSurfaceLayoutAnim)
	return core.Show{
		When: visible,
		Then: func(cx *core.Scope) core.Node {
			return core.Show{
				When: a.isSinglePane,
				Then: func(cx *core.Scope) core.Node { return a.compactAudioStrip(cx, core.Edges{Top: 1}) },
				Else: a.sidebarAudioDock,
			}
		},
	}
}

// compactChatAudioBar is the audio dock under the chat header on phones.
// Showing or hiding it animates the layout within layoutScope.
func (a *App) compactChatAudioBar(cx *core.Scope, layoutScope *core.Ref) core.Node {
	visible := func() bool {
		return a.isSinglePane() && a.activePane.Get() == paneChat && a.audioDockVisible()
	}
	animateLayoutOnToggle(cx, layoutScope, visible, a.dockLayoutGuard, motionSurfaceLayoutAnim)
	return core.Show{
		When: visible,
		Then: func(cx *core.Scope) core.Node { return a.compactAudioStrip(cx, core.Edges{Bottom: 1}) },
	}
}

// audioDockMessage is the playing message, as it was when it started.
func (a *App) audioDockMessage() *state.Message {
	return a.voicePlayback().state.Get().src.msg
}

func (a *App) audioDockParts(cx *core.Scope) inlineAudioBindings {
	isVoice := func() bool {
		m := a.audioDockMessage()
		return m != nil && m.IsVoice
	}
	return a.buildInlineAudioParts(cx, a.audioDockMessage, inlineAudioCardSpec{
		playTestID:     "audio-dock-play",
		scrubberTestID: "audio-dock-scrubber",
		timeTestID:     "audio-dock-time",
		durationTestID: "audio-dock-duration",
		speedTestID:    "audio-dock-speed",
		playLabel: func(cx *core.Scope) string {
			if isVoice() {
				return locales.MsgVoicePlay(cx)
			}
			return locales.MsgAudioPlay(cx)
		},
		pauseLabel: func(cx *core.Scope) string {
			if isVoice() {
				return locales.MsgVoicePause(cx)
			}
			return locales.MsgAudioPause(cx)
		},
		scrubberHeight: 20,
	})
}

// audioDockTitle names a voice message by its sender and an audio file by
// its title, as their cards do.
func audioDockTitle(msgs locales.Messages, m *state.Message) string {
	if m == nil {
		return ""
	}
	if !m.IsVoice {
		return attachmentTitle(msgs, m)
	}
	if m.SenderName != "" {
		return m.SenderName
	}
	return string(m.Sender)
}

// openPlayingAudio shows the playing message in its room, switching back to
// its account when needed.
func (a *App) openPlayingAudio() {
	src := a.voicePlayback().state.GetUntracked().src
	m := src.msg
	if m == nil || m.RoomID == "" {
		return
	}
	if src.account != "" && src.account != a.activeAccountKey() && !a.switchAccount(src.account) {
		return
	}
	a.navigateRoom(m.RoomID)
	if m.EventID != "" {
		a.jumpToMessage(m.RoomID, m.EventID)
	}
}

// audioDockInfo is the dock's title and room, which open the message.
func (a *App) audioDockInfo(cx *core.Scope, titleSize, roomSize core.Points) core.Node {
	label := func() string { return locales.ChatJumpToMessage(cx) }
	return core.View{
		TestID:    "audio-dock-open",
		Role:      core.RoleButton,
		LabelFunc: label,
		Tooltip:   a.tooltipFunc(label),
		OnPress:   func(core.PressEvent) { a.openPlayingAudio() },
		StyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				FlexGrow: 1, MinWidth: core.Pt(0), Gap: 1,
				Padding: edgesXY(uiPt(6), uiPt(4)), CornerRadius: uiPt(7), Cursor: core.CursorPointer,
				Hover: &core.Style{Background: p.Hover}, Active: &core.Style{Background: p.Active},
			}
		},
		Children: []core.Node{
			core.Text{
				TestID:        "audio-dock-title",
				ContentFunc:   func() string { return audioDockTitle(locales.For(cx), a.audioDockMessage()) },
				MaxLines:      1,
				EllipsizeMode: core.EllipsizeTail,
				StyleFunc: func() core.Style {
					return core.Style{FontSize: uiPt(titleSize), FontWeight: core.FontWeightSemibold, Color: a.roles().Text}
				},
			},
			core.Text{
				TestID:        "audio-dock-room",
				ContentFunc:   func() string { return a.voicePlayback().state.Get().src.roomName },
				MaxLines:      1,
				EllipsizeMode: core.EllipsizeTail,
				StyleFunc: func() core.Style {
					return core.Style{FontSize: uiPt(roomSize), Color: a.roles().TextMuted}
				},
			},
		},
	}
}

func (a *App) audioDockStopButton(cx *core.Scope) core.Node {
	btn := a.adwIconButtonFunc(cx,
		func() *core.SVG { return lucide.X() },
		func() string { return locales.AudioDockStop(cx) },
		nil,
		func() { a.voicePlayback().stop() },
	)
	btn.TestID = "audio-dock-stop"
	return btn
}

// sidebarAudioDock lays the dock out like an audio card: controls and title
// above a scrubber with time and speed.
func (a *App) sidebarAudioDock(cx *core.Scope) core.Node {
	parts := a.audioDockParts(cx)
	return core.View{
		TestID: "audio-dock",
		StyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				FlexShrink:  core.NoShrink,
				Padding:     edgesXY(uiPt(12), uiPt(10)),
				Gap:         uiPt(6),
				Borders:     core.Edges{Top: 1},
				BorderColor: p.Hairline,
				Background:  p.Sidebar,
			}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(4)},
				Children: []core.Node{
					parts.playButton,
					a.audioDockInfo(cx, 13.5, 12),
					a.audioDockStopButton(cx),
				},
			},
			core.View{
				Style:    core.Style{Direction: core.Column, Gap: uiPt(2)},
				Children: []core.Node{parts.scrubber, parts.timeAndSpeed},
			},
		},
	}
}

// compactAudioStrip is the one-row dock for narrow windows; border is the
// edge it shares with the content beside it.
func (a *App) compactAudioStrip(cx *core.Scope, border core.Edges) core.Node {
	parts := a.audioDockParts(cx)
	return core.View{
		TestID: "audio-dock",
		StyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				FlexShrink:  core.NoShrink,
				Direction:   core.Row,
				AlignItems:  core.AlignCenter,
				Gap:         uiPt(4),
				Padding:     edgesXY(uiPt(12), uiPt(8)),
				Borders:     border,
				BorderColor: p.Hairline,
				Background:  p.Sidebar,
			}
		},
		Children: []core.Node{
			parts.playButton,
			a.audioDockInfo(cx, 13, 11.5),
			a.audioDockStopButton(cx),
		},
	}
}
