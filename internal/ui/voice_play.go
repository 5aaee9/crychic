// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"slices"
	"time"

	"crychic/internal/matrix/media"

	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"github.com/rs/zerolog/log"
	"maunium.net/go/mautrix/event"

	"crychic/internal/locales"
	"crychic/internal/state"
	"crychic/internal/theme"
	"crychic/internal/voicemsg"
)

// voicePlayState is the voice message the app plays. One plays at a time,
// so starting another stops it.
type voicePlayState struct {
	// key names the message, by voicePlayKey.
	key      string
	loading  bool
	playing  bool
	position time.Duration
	duration time.Duration
	// waveform is measured from the audio when the message carries none.
	waveform []int
}

func (s voicePlayState) equal(o voicePlayState) bool {
	return s.key == o.key && s.loading == o.loading && s.playing == o.playing &&
		s.position == o.position && s.duration == o.duration && slices.Equal(s.waveform, o.waveform)
}

// voicePlayer is the app's one voice message player.
type voicePlayer struct {
	state  *core.Signal[voicePlayState]
	player *audio.Player
	cancel context.CancelFunc
}

// voicePlayKey names m while it plays; a message being sent has no event ID
// yet.
func voicePlayKey(m *state.Message) string {
	if m.EventID != "" {
		return string(m.EventID)
	}
	return "txn:" + m.TransactionID
}

// isVoiceMessage reports whether m is a voice message this machine may
// play; one it cannot shows as a file card.
func isVoiceMessage(m *state.Message) bool {
	return m != nil && !m.IsRedacted && m.IsVoice && m.MediaMXC != "" && m.MsgType == string(event.MsgAudio) && playsMedia(m)
}

func (a *App) voicePlayback() *voicePlayer {
	if a.voicePlay == nil {
		a.voicePlay = &voicePlayer{state: core.NewSignalFunc(a.rootCx, voicePlayState{}, voicePlayState.equal)}
	}
	return a.voicePlay
}

// stop stops and forgets the playing voice message.
func (p *voicePlayer) stop() {
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
	if p.player != nil {
		p.player.Close()
		p.player = nil
	}
	p.state.Set(voicePlayState{})
}

func (p *voicePlayer) update(key string, fn func(*voicePlayState)) {
	s := p.state.GetUntracked()
	if s.key != key {
		return
	}
	fn(&s)
	p.state.Set(s)
}

// toggleVoice plays or pauses m; at, when not negative, is where to play
// from.
func (a *App) toggleVoice(m *state.Message, at time.Duration) {
	a.controlVoice(m, at, true)
}

// seekVoice moves m to at; play controls whether a paused player resumes.
// A message not yet loaded starts playing from at so scrubbing an idle card
// has an immediate effect.
func (a *App) seekVoice(m *state.Message, at time.Duration, play bool) {
	a.controlVoice(m, max(at, 0), play)
}

func (a *App) controlVoice(m *state.Message, at time.Duration, play bool) {
	fetch := a.voiceFileFn
	if fetch == nil && a.matrix != nil {
		manager := a.matrix.Media()
		fetch = func(ctx context.Context, ref media.FileRef) (media.PlayableAudio, error) {
			return manager.PlayableAudioFile(ctx, ref, nil)
		}
	}
	if !isVoiceMessage(m) || fetch == nil {
		return
	}
	p := a.voicePlayback()
	key := voicePlayKey(m)
	s := p.state.GetUntracked()
	if s.key == key && p.player != nil {
		resume := func() {
			player := p.player
			player.Play(func(err error) {
				if p.player != player {
					return
				}
				if err != nil {
					log.Warn().Err(err).Msg("Failed to play voice message")
					p.stop()
					a.showToast(locales.MsgVoicePlayFailed(a.rootCx))
					return
				}
				p.update(key, func(st *voicePlayState) { st.loading, st.playing = false, true })
			})
		}
		switch {
		case at >= 0:
			p.player.Seek(at)
			p.update(key, func(st *voicePlayState) { st.position = at })
			if play && !s.playing {
				resume()
			}
		case s.playing:
			p.player.Pause()
		default:
			resume()
		}
		return
	}
	if s.key == key && s.loading {
		return
	}
	p.stop()
	initialPos := time.Duration(0)
	if at > 0 {
		initialPos = at
	}
	p.state.Set(voicePlayState{key: key, loading: true, position: initialPos, duration: m.MediaDuration})
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	ref := media.FileRef{MXC: m.MediaMXC, File: m.MediaFile, Name: m.MediaFilename, MIME: m.MediaMime, Size: m.MediaSize}
	needWaveform := len(m.MediaWaveform) == 0
	cx := a.rootCx
	go func() {
		playable, err := fetch(ctx, ref)
		path, waveform := playable.Path, playable.Waveform
		if err == nil && needWaveform && waveform == nil && filepath.Ext(path) == ".wav" {
			if f, ferr := os.Open(path); ferr == nil {
				if res, werr := voicemsg.WAVWaveform(f); werr == nil {
					waveform = res.Waveform
				}
				_ = f.Close()
			}
		}
		cx.Post(func() {
			if ctx.Err() != nil || p.state.GetUntracked().key != key {
				return
			}
			p.cancel = nil
			if err != nil {
				log.Warn().Err(err).Msg("Failed to play voice message")
				p.stop()
				a.showErrorToast(err, locales.MsgVoicePlayFailed(cx))
				return
			}
			p.update(key, func(s *voicePlayState) { s.waveform = waveform })
			a.openVoicePlayer(p, key, path, at)
		})
	}()
}

func (a *App) openVoicePlayer(p *voicePlayer, key, path string, at time.Duration) {
	cx := a.rootCx
	var player *audio.Player
	failed := func(err error) {
		if p.player == player {
			log.Warn().Err(err).Msg("Failed to play voice message")
			p.stop()
			a.showToast(locales.MsgVoicePlayFailed(cx))
		}
	}
	player = audio.NewPlayer(cx, audio.Source{URI: path}, audio.PlayerOptions{
		ProgressInterval: 50 * time.Millisecond,
		OnLoad: func(d time.Duration) {
			p.update(key, func(s *voicePlayState) {
				if d > 0 {
					s.duration = d
				}
			})
		},
		OnProgress: func(pos, d time.Duration) {
			p.update(key, func(s *voicePlayState) {
				s.position = pos
				if d > 0 {
					s.duration = d
				}
			})
		},
		OnPause: func(audio.PauseReason) {
			p.update(key, func(s *voicePlayState) { s.playing = false })
		},
		OnEnd: func() {
			p.update(key, func(s *voicePlayState) { s.playing, s.position = false, 0 })
		},
		OnError: failed,
	})
	p.player = player
	if at > 0 {
		player.Seek(at)
	}
	player.Play(func(err error) {
		if err != nil {
			failed(err)
			return
		}
		p.update(key, func(s *voicePlayState) { s.loading, s.playing = false, true })
	})
}

const (
	voiceRailHeight float32 = 4
	voicePlayheadW  float32 = 2
	// voiceScrubDragThreshold distinguishes a click-to-seek from a drag scrub.
	voiceScrubDragThreshold float32 = 3
)

// voiceBarLevels folds a waveform into n perceptually compressed bars from 0 to 1.
// Returns nil when points carry no waveform so callers can fall back to a rail.
func voiceBarLevels(points []int, n int) []float32 {
	norm := voicemsg.NormalizeWaveform(points)
	if len(norm) == 0 || n <= 0 {
		return nil
	}
	out := make([]float32, n)
	if len(norm) < n {
		// Interpolate short waveforms smoothly instead of repeating stepped pairs.
		last := float64(len(norm) - 1)
		denom := float64(max(n-1, 1))
		for i := range out {
			pos := float64(i) * last / denom
			lo := int(pos)
			hi := min(lo+1, len(norm)-1)
			t := float32(pos - float64(lo))
			v := norm[lo]*(1-t) + norm[hi]*t
			out[i] = shapeVoiceLevel(v)
		}
		return out
	}
	for i := range out {
		lo := i * len(norm) / n
		hi := max((i+1)*len(norm)/n, lo+1)
		out[i] = shapeVoiceLevel(slices.Max(norm[lo:min(hi, len(norm))]))
	}
	return out
}

// shapeVoiceLevel applies gentle power compression so speech reads calmly
// without loud peaks crushing softer syllables to the floor.
func shapeVoiceLevel(v float32) float32 {
	if v <= 0 {
		return 0
	}
	return float32(math.Pow(float64(min(v, 1)), 0.72))
}

// drawVoiceBarPath appends all waveform bar capsules to d's current path.
func drawVoiceBarPath(d *core.Drawing, w, h float32, levels []float32, step float32) {
	maxH := max(h-2*voiceWavePad, voiceBarMinH)
	d.BeginPath()
	for i, lvl := range levels {
		bh := voiceBarMinH + lvl*(maxH-voiceBarMinH)
		x := float32(i) * step
		if len(levels) == 1 {
			x = (w - voiceBarWidth) / 2
		}
		d.RoundRect(x, (h-bh)/2, voiceBarWidth, bh, voiceBarRadius)
	}
}

// drawVoiceProgress renders either the clipped waveform or the clean rail
// fallback, with optional hover preview and playhead indicator.
func drawVoiceProgress(d *core.Drawing, w, h float32, levels []float32, playedFrac, hoverFrac float32, showPlayhead, scrubbing bool, pr theme.Roles) {
	if w <= 0 || h <= 0 {
		return
	}
	playedFrac = min(max(playedFrac, 0), 1)
	playedX := playedFrac * w
	hovering := hoverFrac >= 0 && !scrubbing
	var hoverX float32
	if hovering {
		hoverX = min(max(hoverFrac, 0), 1) * w
	}

	hasWave := len(levels) > 0
	unplayed := pr.FillStrong
	if hasWave {
		unplayed = pr.FillStronger
	}
	played := pr.Accent

	var step float32
	if hasWave {
		_, step = voiceBarLayout(w)
	}
	fillShape := func(color core.Color) {
		d.SetFillColor(color)
		if hasWave {
			drawVoiceBarPath(d, w, h, levels, step)
		} else {
			d.BeginPath().RoundRect(0, (h-voiceRailHeight)/2, w, voiceRailHeight, voiceRailHeight/2)
		}
		d.Fill()
	}
	fillClipped := func(x0, x1 float32, color core.Color) {
		if x1 <= x0 {
			return
		}
		d.Save()
		d.BeginPath().Rect(x0, 0, x1-x0, h).Clip()
		fillShape(color)
		d.Restore()
	}

	// Base unplayed shape.
	fillShape(unplayed)

	// Played & hover-preview ranges via sub-pixel horizontal clipping.
	switch {
	case hovering && hoverX < playedX:
		fillClipped(0, hoverX, played)
		fillClipped(hoverX, playedX, nsui.Mix(unplayed, played, 0.52))
	case hovering && hoverX > playedX:
		fillClipped(0, playedX, played)
		fillClipped(playedX, hoverX, nsui.Mix(unplayed, played, 0.36))
	default:
		fillClipped(0, playedX, played)
	}

	// Subtle hover cursor cue before pointer press.
	if hovering {
		const cursorW float32 = 1.5
		cx := min(max(hoverX-cursorW/2, 0), max(w-cursorW, 0))
		ch := max(h-4, voiceRailHeight+4)
		d.SetFillColor(nsui.Mix(pr.TextMuted, played, 0.45)).BeginPath().
			RoundRect(cx, (h-ch)/2, cursorW, ch, cursorW/2).Fill()
	}

	// Active playhead indicator.
	if showPlayhead || scrubbing || (!hasWave && hovering) {
		if hasWave {
			pw := voicePlayheadW
			ph := max(h-2, voiceBarMinH)
			if scrubbing {
				pw = 2.5
				ph = h
			}
			px := min(max(playedX-pw/2, 0), max(w-pw, 0))
			d.SetFillColor(played).BeginPath().RoundRect(px, (h-ph)/2, pw, ph, pw/2).Fill()
		} else {
			r := float32(5)
			if scrubbing {
				r = 6
			}
			cx := min(max(playedX, r), max(w-r, r))
			cy := h / 2
			d.SetFillColor(pr.Card).BeginPath().Arc(cx, cy, r+1.5, 0, 2*math.Pi, false).Fill()
			d.SetFillColor(played).BeginPath().Arc(cx, cy, r, 0, 2*math.Pi, false).Fill()
		}
	}
}

type voiceScrubState struct {
	key    string
	active bool
	frac   float64
}

// voiceMessageCard plays a voice message in the timeline: a circular play
// button on the left and a two-row stack on the right (scrubbable waveform
// progress bar above tabular current/total timestamps).
func (a *App) voiceMessageCard(cx *core.Scope, msgAt func() *state.Message) core.Node {
	p := a.voicePlayback()
	scrub := core.NewSignal(cx, voiceScrubState{})
	hover := core.NewSignal(cx, voiceScrubState{})

	rowKey := func() string {
		if m := msgAt(); m != nil {
			return voicePlayKey(m)
		}
		return ""
	}
	// current is the player's state when it holds this row's message.
	current := func() (voicePlayState, bool) {
		k := rowKey()
		s := p.state.Get()
		if k == "" || s.key == "" || s.key != k {
			return voicePlayState{}, false
		}
		return s, true
	}
	duration := func() time.Duration {
		if s, ok := current(); ok && s.duration > 0 {
			return s.duration
		}
		if m := msgAt(); m != nil {
			return m.MediaDuration
		}
		return 0
	}
	scrubForRow := func() (float64, bool) {
		st := scrub.Get()
		if !st.active || st.key == "" || st.key != rowKey() {
			return 0, false
		}
		return st.frac, true
	}
	hoverForRow := func() (float64, bool) {
		st := hover.Get()
		if !st.active || st.key == "" || st.key != rowKey() {
			return 0, false
		}
		return st.frac, true
	}

	var waveWidth float32
	var dragStartX float32
	var dragKey string
	var dragMoved bool
	var dragWasPlaying bool

	fracAtX := func(x float32) float64 {
		if waveWidth <= 0 {
			return 0
		}
		return min(max(float64(x)/float64(waveWidth), 0), 1)
	}
	clearScrub := func() {
		dragKey = ""
		dragMoved = false
		scrub.Set(voiceScrubState{})
	}
	commitScrub := func(frac float64, moved bool) {
		m := msgAt()
		if m == nil {
			return
		}
		d := duration()
		if waveWidth <= 0 || d <= 0 {
			a.toggleVoice(m, -1)
			return
		}
		target := time.Duration(float64(d) * frac)
		// Clicking a paused or idle card plays from the clicked spot; dragging
		// on a loaded paused card scrubs silently without forcing playback.
		s, isCur := current()
		play := !moved || dragWasPlaying || !isCur || p.player == nil
		if isCur && s.playing {
			play = true
		}
		a.seekVoice(m, target, play)
	}

	scrubber := core.View{
		TestID: "voice-message-scrubber",
		OnLayout: func(b core.Bounds) {
			waveWidth = float32(b.Size.Width)
		},
		OnMouseMove: func(e core.MouseEvent) {
			k := rowKey()
			if k == "" || waveWidth <= 0 {
				return
			}
			hover.Set(voiceScrubState{key: k, active: true, frac: fracAtX(float32(e.Position.X))})
		},
		OnMouseLeave: func(core.MouseEvent) {
			hover.Set(voiceScrubState{})
		},
		Responder: &core.Responder{
			Keep: true,
			Claims: []core.TouchClaim{{Ask: func(core.ResponderEvent) bool {
				return msgAt() != nil
			}}},
			OnGrant: func(e core.ResponderEvent) {
				k := rowKey()
				if k == "" {
					return
				}
				s, isCur := current()
				dragKey = k
				dragStartX = float32(e.Position.X)
				dragMoved = false
				dragWasPlaying = isCur && s.playing
				scrub.Set(voiceScrubState{key: k, active: true, frac: fracAtX(dragStartX)})
			},
			OnMove: func(e core.ResponderEvent) {
				if dragKey == "" || dragKey != rowKey() {
					return
				}
				dx := float32(e.Gesture.Delta.X)
				if !dragMoved && float32(math.Abs(float64(dx))) >= voiceScrubDragThreshold {
					dragMoved = true
				}
				scrub.Set(voiceScrubState{key: dragKey, active: true, frac: fracAtX(dragStartX + dx)})
			},
			OnRelease: func(e core.ResponderEvent) {
				if dragKey == "" || dragKey != rowKey() {
					clearScrub()
					return
				}
				dx := float32(e.Gesture.Delta.X)
				frac := fracAtX(dragStartX + dx)
				moved := dragMoved || float32(math.Abs(float64(dx))) >= voiceScrubDragThreshold
				clearScrub()
				commitScrub(frac, moved)
			},
			OnTerminate: func(core.ResponderEvent) {
				clearScrub()
			},
		},
		StyleFunc: func() core.Style {
			return core.Style{
				Width:  core.Pct(100),
				Height: core.Pt(uiPt(voiceWaveHeight)),
				Cursor: core.CursorPointer,
			}
		},
		Children: []core.Node{
			core.Canvas{
				Style: core.Style{Width: core.Pct(100), Height: core.Pct(100)},
				Draw: func(d *core.Drawing, size core.Size) {
					m := msgAt()
					if m == nil {
						return
					}
					s, isCurrent := current()
					points := m.MediaWaveform
					if len(points) == 0 && isCurrent {
						points = s.waveform
					}
					w, h := float32(size.Width), float32(size.Height)
					n, _ := voiceBarLayout(w)
					levels := voiceBarLevels(points, n)

					var playedFrac float32
					showPlayhead := false
					if sf, scrubbing := scrubForRow(); scrubbing {
						playedFrac = float32(sf)
						showPlayhead = true
						drawVoiceProgress(d, w, h, levels, playedFrac, -1, showPlayhead, true, a.roles())
						return
					}
					if isCurrent && s.duration > 0 {
						playedFrac = float32(float64(s.position) / float64(s.duration))
						showPlayhead = s.playing || s.position > 0
					}
					hoverFrac := float32(-1)
					if hf, ok := hoverForRow(); ok && duration() > 0 {
						hoverFrac = float32(hf)
					}
					drawVoiceProgress(d, w, h, levels, playedFrac, hoverFrac, showPlayhead, false, a.roles())
				},
			},
		},
	}

	return core.View{
		TestID: "voice-message",
		StyleFunc: func() core.Style {
			pr := a.roles()
			return core.Style{
				AlignSelf:     core.AlignStart,
				Width:         core.Pct(100),
				MaxWidth:      core.Pt(uiPt(360)),
				Margin:        core.Edges{Top: uiPt(4), Bottom: uiPt(2)},
				Direction:     core.Row,
				AlignItems:    core.AlignCenter,
				Gap:           uiPt(10),
				Padding:       edgesXY(uiPt(11), uiPt(9)),
				CornerRadius:  uiPt(10),
				Background:    pr.Fill,
				PointerEvents: a.messageContentPointerEvents(),
			}
		},
		Children: []core.Node{
			core.View{
				TestID: "voice-message-play",
				LabelFunc: func() string {
					if s, ok := current(); ok && s.playing {
						return locales.MsgVoicePause(cx)
					}
					return locales.MsgVoicePlay(cx)
				},
				OnPress: func(core.PressEvent) { a.toggleVoice(msgAt(), -1) },
				StyleFunc: func() core.Style {
					pr := a.roles()
					return core.Style{
						Width:          core.Pt(uiPt(36)),
						Height:         core.Pt(uiPt(36)),
						FlexShrink:     core.NoShrink,
						CornerRadius:   uiPt(999),
						Background:     pr.Hover,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						Cursor:         core.CursorPointer,
						Hover:          &core.Style{Background: pr.Active},
					}
				},
				Children: []core.Node{
					core.Show{
						When: func() bool { s, ok := current(); return ok && s.loading },
						Then: func(*core.Scope) core.Node {
							return nsui.Spinner{Size: uiPt(16), LineWidth: uiPt(2), Tint: func() core.Color { return a.roles().TextSecondary }}
						},
						Else: func(*core.Scope) core.Node {
							return core.Icon{
								SVGFunc: func() *core.SVG {
									if s, ok := current(); ok && s.playing {
										return lucide.Pause()
									}
									return lucide.Play()
								},
								StyleFunc: func() core.Style {
									st := core.Style{FontSize: uiPt(16), Color: a.roles().Text}
									if s, ok := current(); !ok || !s.playing {
										// Optical centering for the right-pointing play triangle.
										st.Margin = core.Edges{Left: uiPt(2)}
									}
									return st
								},
							}
						},
					},
				},
			},
			core.View{
				Style: core.Style{
					FlexGrow:  1,
					MinWidth:  core.Pt(0),
					Direction: core.Column,
					Gap:       uiPt(4),
				},
				Children: []core.Node{
					scrubber,
					core.View{
						StyleFunc: func() core.Style {
							return core.Style{
								Direction:      core.Row,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifySpaceBetween,
								Height:         core.Pt(a.chatTextPt(uiPt(15))),
							}
						},
						Children: []core.Node{
							core.Text{
								TestID: "voice-message-time",
								ContentFunc: func() string {
									d := duration()
									if sf, ok := scrubForRow(); ok && d > 0 {
										return formatMediaDuration(time.Duration(float64(d) * sf))
									}
									if hf, ok := hoverForRow(); ok && d > 0 {
										return formatMediaDuration(time.Duration(float64(d) * hf))
									}
									if s, ok := current(); ok && (s.playing || s.position > 0) {
										return formatMediaDuration(s.position)
									}
									return formatMediaDuration(0)
								},
								StyleFunc: func() core.Style {
									pr := a.roles()
									c := pr.TextMuted
									if _, ok := scrubForRow(); ok {
										c = pr.Accent
									} else if _, ok := hoverForRow(); ok && duration() > 0 {
										c = pr.TextSecondary
									} else if s, ok := current(); ok && (s.playing || s.position > 0) {
										c = pr.TextSecondary
									}
									return core.Style{
										FlexShrink:  core.NoShrink,
										FontSize:    a.chatTextPt(uiPt(11.5)),
										FontVariant: core.FontTabularNums,
										Color:       c,
									}
								},
							},
							core.Text{
								TestID: "voice-message-duration",
								ContentFunc: func() string {
									if d := duration(); d > 0 {
										return formatMediaDuration(d)
									}
									return ""
								},
								StyleFunc: func() core.Style {
									return core.Style{
										FlexShrink:  core.NoShrink,
										FontSize:    a.chatTextPt(uiPt(11.5)),
										FontVariant: core.FontTabularNums,
										Color:       a.roles().TextMuted,
									}
								},
							},
						},
					},
				},
			},
		},
	}
}
