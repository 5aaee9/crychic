// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"maps"
	"math"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/state"
)

const maxPeerVolume = 2

// initPeerAudio keeps the call controller playing each user at their saved volume.
func (a *App) initPeerAudio(cx *core.Scope) {
	var peers map[string]config.PeerAudio
	if a.prefsStore != nil {
		peers = a.prefsStore.CallPeers()
	}
	a.callPeers = core.NewSignalFunc(cx, peers, maps.Equal[map[string]config.PeerAudio, map[string]config.PeerAudio])
	if a.prefsStore != nil {
		cx.Cleanup(a.prefsStore.SubscribeEntry(func(key string) {
			if key == config.SettingCallPeers {
				a.postToRoot(func(*core.Scope) {
					a.callPeers.Set(a.prefsStore.CallPeers())
				})
			}
		}))
	}
	var applied map[string]config.PeerAudio
	cx.Effect(func() {
		next := a.callPeers.Get()
		for user := range applied {
			if _, ok := next[user]; !ok {
				a.calls.SetPeerVolume(id.UserID(user), 1)
			}
		}
		for user, p := range next {
			a.calls.SetPeerVolume(id.UserID(user), p.Gain())
		}
		applied = next
	})
}

func (a *App) peerAudio(user id.UserID) config.PeerAudio {
	if p, ok := a.callPeers.Get()[string(user)]; ok {
		return p
	}
	return config.DefaultPeerAudio
}

func (a *App) setPeerAudio(user id.UserID, fn func(p *config.PeerAudio)) {
	p := a.peerAudio(user)
	fn(&p)
	next := maps.Clone(a.callPeers.Get())
	if p == config.DefaultPeerAudio {
		delete(next, string(user))
	} else {
		if next == nil {
			next = map[string]config.PeerAudio{}
		}
		next[string(user)] = p
	}
	a.callPeers.Set(next)
	if a.prefsStore != nil {
		a.prefsStore.SetCallPeer(string(user), p)
	}
}

// callPeerAudioMenu opens, on a right click on trigger, the menu that mutes or
// sets the volume of user on this device. It is off for this device's own user.
func (a *App) callPeerAudioMenu(cx *core.Scope, user func() id.UserID, own bool, style func() core.Style, trigger core.Node) core.Node {
	audio := func() config.PeerAudio { return a.peerAudio(user()) }
	percent := func(v float64) string { return fmt.Sprintf("%d%%", int(math.Round(v))) }
	menu := a.adwContextMenu(core.Style{}, nil, trigger,
		a.adwContextMenuCheckItemFunc(func() string { return locales.CallPeerMute(cx) },
			func() bool { return audio().Muted },
			func() { a.setPeerAudio(user(), func(p *config.PeerAudio) { p.Muted = !p.Muted }) }),
		a.adwContextMenuSeparator(),
		core.View{
			Style: core.Style{Padding: edgesXY(uiPt(10), uiPt(6)), Gap: uiPt(4), MinWidth: core.Pt(uiPt(220))},
			Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter}, Children: []core.Node{
					core.Text{ContentFunc: func() string { return locales.CallPeerVolume(cx) }, StyleFunc: func() core.Style {
						return core.Style{FlexGrow: 1, FontSize: uiPt(13), Color: a.roles().Text}
					}},
					core.Text{ContentFunc: func() string { return percent(float64(audio().Volume) * 100) }, StyleFunc: func() core.Style {
						return core.Style{FontSize: uiPt(13), FontVariant: core.FontTabularNums, Color: a.roles().TextSecondary}
					}},
				}},
				nsui.Slider{
					TestID:    "call-peer-volume",
					Min:       0,
					Max:       maxPeerVolume * 100,
					Step:      5,
					LabelFunc: func() string { return locales.CallPeerVolume(cx) },
					ValueText: percent,
					Value:     func() float64 { return float64(audio().Volume) * 100 },
					OnChange: func(v float64) {
						a.setPeerAudio(user(), func(p *config.PeerAudio) { p.Volume, p.Muted = float32(v/100), false })
					},
				},
			},
		},
	)
	menu.Disabled = own
	if style != nil {
		menu.StyleFunc = style
	}
	return menu
}

// callPeerMutedIcon marks a user this device has muted.
func (a *App) callPeerMutedIcon(cx *core.Scope, user func() id.UserID, size core.Points) core.Node {
	return core.Show{
		When: func() bool { return a.peerAudio(user()).Muted },
		Then: func(*core.Scope) core.Node {
			return core.Icon{
				SVG:       lucide.VolumeX(),
				LabelFunc: func() string { return locales.CallPeerMuted(cx) },
				StyleFunc: func() core.Style {
					return core.Style{FontSize: size, Color: a.roles().TextSecondary, FlexShrink: core.NoShrink}
				},
			}
		},
	}
}

// callReceiveHealthText says why a member's audio does not reach this device,
// or "" when it does.
func callReceiveHealthText(cx *core.Scope, h state.CallReceiveHealth) string {
	switch h {
	case state.CallReceiveNoTrack:
		return locales.CallReceiveNoTrack(cx)
	case state.CallReceiveNoPackets:
		return locales.CallReceiveNoPackets(cx)
	case state.CallReceiveNoKey:
		return locales.CallReceiveNoKey(cx)
	case state.CallReceiveDecryptFailing:
		return locales.CallReceiveDecryptFailing(cx)
	}
	return ""
}

// callReceiveHealthIcon marks a member whose audio does not reach this device.
func (a *App) callReceiveHealthIcon(cx *core.Scope, memberID func() string, size core.Points) core.Node {
	text := func() string { return callReceiveHealthText(cx, a.activeCall.Get().ReceiveHealth[memberID()]) }
	return core.Show{
		When: func() bool { return a.activeCall.Get().ReceiveHealth[memberID()] != state.CallReceiveOK },
		Then: func(*core.Scope) core.Node {
			return core.View{
				Tooltip: a.tooltipFunc(text),
				Style:   core.Style{FlexShrink: core.NoShrink},
				Children: []core.Node{
					core.Icon{
						SVG:       lucide.TriangleAlert(),
						LabelFunc: text,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: size, Color: a.roles().Warning}
						},
					},
				},
			}
		},
	}
}
