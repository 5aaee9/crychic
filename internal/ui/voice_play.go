// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"crychic/internal/matrix/media"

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

var audioPlaybackRates = []float64{1, 1.5, 2}

func nextAudioPlaybackRate(cur float64) float64 {
	for i, r := range audioPlaybackRates {
		if math.Abs(cur-r) < 0.01 {
			return audioPlaybackRates[(i+1)%len(audioPlaybackRates)]
		}
	}
	return audioPlaybackRates[0]
}

func formatPlaybackRate(r float64) string {
	if r <= 0 {
		r = 1
	}
	return strconv.FormatFloat(r, 'f', -1, 64) + "x"
}

// voicePlayState is the inline voice or audio message the app plays. One plays
// at a time, so starting another stops it.
type voicePlayState struct {
	// key names the message, by voicePlayKey.
	key      string
	loading  bool
	playing  bool
	position time.Duration
	duration time.Duration
	rate     float64
	// ended is true once the message played to its end, until it plays or
	// seeks again.
	ended bool
	// waveform is measured from the audio when a voice message carries none.
	waveform []int
	// src is where the message came from, for controls shown away from it.
	src voicePlaySource
}

// voicePlaySource is the playing message as it was when playback started,
// so it can still be shown and reopened once its room or account is left.
type voicePlaySource struct {
	msg      *state.Message
	account  string
	roomName string
}

func (s voicePlayState) equal(o voicePlayState) bool {
	return s.key == o.key && s.loading == o.loading && s.playing == o.playing &&
		s.position == o.position && s.duration == o.duration &&
		s.rate == o.rate && s.ended == o.ended && s.src == o.src &&
		slices.Equal(s.waveform, o.waveform)
}

// voicePlayer is the app's one inline audio/voice message player.
type voicePlayer struct {
	state     *core.Signal[voicePlayState]
	voiceRate *core.Signal[float64]
	player    *audioPlayer
	cancel    context.CancelFunc

	// cards counts the inline cards mounted for each message key; cardsRev
	// changes when the playing message gains its first card or loses its last.
	cards    map[string]int
	cardsRev *core.Signal[uint64]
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

func hasVoiceCaption(m *state.Message) bool {
	return isVoiceMessage(m) && m.MediaFilename != "" && strings.TrimSpace(m.Body) != "" && m.Body != m.MediaFilename
}

// isAudioFileMessage reports whether m is a non-voice audio attachment this
// machine may play inline; unplayable audio falls back to a file card.
func isAudioFileMessage(m *state.Message) bool {
	return m != nil && !m.IsRedacted && !m.IsVoice && m.MediaMXC != "" && m.MsgType == string(event.MsgAudio) && playsMedia(m)
}

// isInlineAudioMessage reports whether m renders as an inline audio player
// (either a voice message card or an audio file card).
func isInlineAudioMessage(m *state.Message) bool {
	return isVoiceMessage(m) || isAudioFileMessage(m)
}

func (a *App) voicePlayback() *voicePlayer {
	if a.voicePlay == nil {
		p := &voicePlayer{
			state:     core.NewSignalFunc(a.rootCx, voicePlayState{}, voicePlayState.equal),
			voiceRate: core.NewSignal(a.rootCx, 1.0),
			cards:     map[string]int{},
			cardsRev:  core.NewSignal(a.rootCx, uint64(0)),
		}
		if a.rootCx != nil {
			a.rootCx.Cleanup(p.stop)
		}
		a.voicePlay = p
	}
	return a.voicePlay
}

// stop stops and forgets the playing audio message.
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

// showCard counts an inline card for key as mounted until the returned func
// runs.
func (p *voicePlayer) showCard(key string) (hide func()) {
	p.cards[key]++
	if p.cards[key] == 1 {
		p.cardsChanged(key)
	}
	return func() {
		if p.cards[key]--; p.cards[key] <= 0 {
			delete(p.cards, key)
			p.cardsChanged(key)
		}
	}
}

// cardsChanged wakes readers of cardShown when key is the playing message;
// cards of other messages come and go while scrolling without waking them.
func (p *voicePlayer) cardsChanged(key string) {
	if p.state.GetUntracked().key == key {
		p.cardsRev.Set(p.cardsRev.GetUntracked() + 1)
	}
}

// cardShown reports whether an inline card for key is mounted.
func (p *voicePlayer) cardShown(key string) bool {
	p.cardsRev.Get()
	return p.cards[key] > 0
}

// trackAudioCard counts the card showing msgAt as mounted, following the
// message a recycled row shows.
func (a *App) trackAudioCard(cx *core.Scope, msgAt func() *state.Message) {
	p := a.voicePlayback()
	cx.Effect(func() {
		if m := msgAt(); m != nil {
			cx.Cleanup(p.showCard(voicePlayKey(m)))
		}
	})
}

func (p *voicePlayer) update(key string, fn func(*voicePlayState)) {
	s := p.state.GetUntracked()
	if s.key != key {
		return
	}
	fn(&s)
	p.state.Set(s)
}

// cycleAudioRate advances playback speed for m across 1x, 1.5x, and 2x.
// Voice messages remember the chosen speed across clips during the session.
func (a *App) cycleAudioRate(m *state.Message) {
	if !isInlineAudioMessage(m) {
		return
	}
	p := a.voicePlayback()
	key := voicePlayKey(m)
	s := p.state.GetUntracked()
	cur := 1.0
	if s.key == key && s.rate > 0 {
		cur = s.rate
	} else if m.IsVoice {
		cur = p.voiceRate.GetUntracked()
	}
	next := nextAudioPlaybackRate(cur)
	if m.IsVoice {
		p.voiceRate.Set(next)
	}
	if s.key == key {
		if p.player != nil {
			p.player.SetRate(next)
		}
		p.update(key, func(st *voicePlayState) { st.rate = next })
	}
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

func audioPlayFailedText(cx *core.Scope, isVoice bool) string {
	if isVoice {
		return locales.MsgVoicePlayFailed(cx)
	}
	return locales.MsgAudioPlayFailed(cx)
}

func (a *App) controlVoice(m *state.Message, at time.Duration, play bool) {
	fetch := a.voiceFileFn
	if fetch == nil && a.matrix != nil {
		manager := a.matrix.Media()
		fetch = func(ctx context.Context, ref media.FileRef) (string, error) {
			return manager.MediaFile(ctx, ref, nil)
		}
	}
	if !isInlineAudioMessage(m) || fetch == nil {
		return
	}
	p := a.voicePlayback()
	key := voicePlayKey(m)
	isVoice := m.IsVoice
	s := p.state.GetUntracked()
	if s.key == key && p.player != nil {
		resume := func() {
			if err := p.player.Play(); err != nil {
				log.Warn().Err(err).Msg("Failed to play audio message")
				p.stop()
				a.showToast(audioPlayFailedText(a.rootCx, isVoice))
				return
			}
			p.update(key, func(st *voicePlayState) { st.loading, st.playing, st.ended = false, true, false })
		}
		switch {
		case at >= 0:
			p.player.Seek(at)
			p.update(key, func(st *voicePlayState) { st.position, st.ended = at, false })
			if play && !s.playing {
				resume()
			}
		case s.playing:
			p.player.Pause()
			p.update(key, func(st *voicePlayState) { st.playing = false })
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
	initialRate := 1.0
	if isVoice {
		if r := p.voiceRate.GetUntracked(); r > 0 {
			initialRate = r
		}
	}
	p.state.Set(voicePlayState{
		key:      key,
		loading:  true,
		position: initialPos,
		duration: m.MediaDuration,
		rate:     initialRate,
		src:      a.voicePlaySourceOf(m),
	})
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	ref := media.FileRef{MXC: m.MediaMXC, File: m.MediaFile, Name: m.MediaFilename, MIME: m.MediaMime, Size: m.MediaSize}
	needWaveform := isVoice && len(m.MediaWaveform) == 0
	cx := a.rootCx
	go func() {
		path, err := fetch(ctx, ref)
		var waveform []int
		if err == nil && needWaveform {
			if res, werr := voicemsg.MeasureFile(path); werr == nil {
				waveform = res.Waveform
			}
		}
		cx.Post(func() {
			if ctx.Err() != nil || p.state.GetUntracked().key != key {
				return
			}
			p.cancel = nil
			if err != nil {
				log.Warn().Err(err).Msg("Failed to play audio message")
				p.stop()
				a.showErrorToast(err, audioPlayFailedText(cx, isVoice))
				return
			}
			p.update(key, func(s *voicePlayState) { s.waveform = waveform })
			a.openVoicePlayer(p, key, path, at, isVoice)
		})
	}()
}

// voicePlaySourceOf copies m with where it was found, so the copy stays
// what was played while the store moves on.
func (a *App) voicePlaySourceOf(m *state.Message) voicePlaySource {
	msg := *m
	return voicePlaySource{msg: &msg, account: a.activeAccountKey(), roomName: a.roomName(m.RoomID)}
}

func (a *App) openVoicePlayer(p *voicePlayer, key, path string, at time.Duration, isVoice bool) {
	cx := a.rootCx
	var device string
	if a.callPrefs != nil {
		device = a.callPrefs.GetUntracked().OutputDevice
	}
	var ap *audioPlayer
	failed := func(err error) {
		log.Warn().Err(err).Msg("Failed to play audio message")
		p.stop()
		a.showToast(audioPlayFailedText(cx, isVoice))
	}
	ap, err := openAudioPlayer(cx, path, audioPlayerOptions{
		Device:     device,
		OpenOutput: a.audioOutputFn,
		OnState: func(st playbackState) {
			if p.player != ap {
				return
			}
			if st.Err != nil {
				failed(st.Err)
				return
			}
			p.update(key, func(s *voicePlayState) {
				if st.Duration > 0 {
					s.duration = st.Duration
				}
				if st.Ended {
					s.loading, s.playing, s.position, s.ended = false, false, 0, true
					return
				}
				s.playing = st.Playing
				s.position = st.Position
			})
		},
		OnInterrupt: func(error) {
			if p.player == ap {
				p.update(key, func(s *voicePlayState) { s.playing = false })
			}
		},
	})
	if err != nil {
		failed(err)
		return
	}
	p.player = ap
	if cur := p.state.GetUntracked(); cur.key == key && cur.rate > 0 && cur.rate != 1 {
		ap.SetRate(cur.rate)
	}
	if at > 0 {
		ap.Seek(at)
	}
	if err := ap.Play(); err != nil {
		failed(err)
		return
	}
	p.update(key, func(s *voicePlayState) { s.loading, s.playing = false, true })
}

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

// drawVoiceProgress renders either the clipped waveform or the shared linear
// rail fallback, with hover preview and playhead indicator.
func drawVoiceProgress(d *core.Drawing, w, h float32, levels []float32, playedFrac, hoverFrac float32, showPlayhead, scrubbing bool, pr theme.Roles) {
	if w <= 0 || h <= 0 {
		return
	}
	if len(levels) == 0 {
		drawMediaScrubRail(d, w, h, mediaScrubRailSpec{
			PlayedFrac: playedFrac,
			HoverFrac:  hoverFrac,
			Scrubbing:  scrubbing,
			ShowThumb:  showPlayhead,
			SurfaceBG:  pr.Card,
			Roles:      pr,
		})
		return
	}

	playedFrac = clampFrac(playedFrac)
	playedX := playedFrac * w
	hovering := hoverFrac >= 0 && !scrubbing
	var hoverX float32
	if hovering {
		hoverX = clampFrac(hoverFrac) * w
	}

	unplayed := pr.FillStronger
	played := pr.Accent
	_, step := voiceBarLayout(w)

	fillShape := func(color core.Color) {
		d.SetFillColor(color)
		drawVoiceBarPath(d, w, h, levels, step)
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

	// Base unplayed waveform.
	fillShape(unplayed)

	// Played & hover-preview ranges via sub-pixel horizontal clipping.
	switch {
	case hovering && hoverX < playedX:
		fillClipped(0, hoverX, played)
		fillClipped(hoverX, playedX, nsui.Mix(unplayed, played, 0.54))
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
		ch := max(h-4, mediaRailRestHeight+4)
		d.SetFillColor(nsui.Mix(pr.TextMuted, played, 0.45)).BeginPath().
			RoundRect(cx, (h-ch)/2, cursorW, ch, cursorW/2).Fill()
	}

	// Active playhead bar.
	if showPlayhead || scrubbing {
		pw := mediaPlayheadWidth
		ph := max(h-2, voiceBarMinH)
		if scrubbing {
			pw = 2.5
			ph = h
		}
		px := min(max(playedX-pw/2, 0), max(w-pw, 0))
		d.SetFillColor(played).BeginPath().RoundRect(px, (h-ph)/2, pw, ph, pw/2).Fill()
	}
}

type voiceScrubState struct {
	key    string
	active bool
	frac   float64
}

type inlineAudioCardSpec struct {
	cardTestID     string
	playTestID     string
	scrubberTestID string
	timeTestID     string
	durationTestID string
	speedTestID    string
	playLabel      func(*core.Scope) string
	pauseLabel     func(*core.Scope) string
	withWaveform   bool
	scrubberHeight core.Points
}

type inlineAudioBindings struct {
	current      func() (voicePlayState, bool)
	duration     func() time.Duration
	rate         func() float64
	scrubForRow  func() (float64, bool)
	hoverForRow  func() (float64, bool)
	playButton   core.Node
	scrubber     core.Node
	timeAndSpeed core.Node
}

func (a *App) buildInlineAudioParts(cx *core.Scope, msgAt func() *state.Message, spec inlineAudioCardSpec) inlineAudioBindings {
	p := a.voicePlayback()
	scrub := core.NewSignal(cx, voiceScrubState{})
	hover := core.NewSignal(cx, voiceScrubState{})

	rowKey := func() string {
		if m := msgAt(); m != nil {
			return voicePlayKey(m)
		}
		return ""
	}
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
	rate := func() float64 {
		if s, ok := current(); ok && s.rate > 0 {
			return s.rate
		}
		if spec.withWaveform {
			if r := p.voiceRate.Get(); r > 0 {
				return r
			}
		}
		return 1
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

	scrubberRef := new(core.Ref)
	var dragStartX float32
	var dragKey string
	var dragMoved bool
	var dragWasPlaying bool

	fracAtX := func(x float32) (float64, bool) {
		frame, ok := scrubberRef.Frame()
		if !ok || frame.Size.Width <= 0 {
			return 0, false
		}
		return min(max(float64(x)/float64(frame.Size.Width), 0), 1), true
	}
	previewScrub := func(x float32) {
		frac, _ := fracAtX(x)
		scrub.Set(voiceScrubState{key: dragKey, active: true, frac: frac})
	}
	clearScrub := func() {
		dragKey = ""
		dragMoved = false
		scrub.Set(voiceScrubState{})
	}
	commitScrub := func(x float32, moved bool) {
		m := msgAt()
		if m == nil {
			return
		}
		frac, ok := fracAtX(x)
		d := duration()
		if !ok || d <= 0 {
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
		TestID: spec.scrubberTestID,
		Ref:    scrubberRef,
		OnMouseMove: func(e core.MouseEvent) {
			k := rowKey()
			frac, ok := fracAtX(float32(e.Position.X))
			if k == "" || !ok {
				return
			}
			hover.Set(voiceScrubState{key: k, active: true, frac: frac})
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
				previewScrub(dragStartX)
			},
			OnMove: func(e core.ResponderEvent) {
				if dragKey == "" || dragKey != rowKey() {
					return
				}
				dx := float32(e.Gesture.Delta.X)
				if !dragMoved && float32(math.Abs(float64(dx))) >= mediaScrubDragThreshold {
					dragMoved = true
				}
				previewScrub(dragStartX + dx)
			},
			OnRelease: func(e core.ResponderEvent) {
				if dragKey == "" || dragKey != rowKey() {
					clearScrub()
					return
				}
				dx := float32(e.Gesture.Delta.X)
				moved := dragMoved || float32(math.Abs(float64(dx))) >= mediaScrubDragThreshold
				clearScrub()
				commitScrub(dragStartX+dx, moved)
			},
			OnTerminate: func(core.ResponderEvent) {
				clearScrub()
			},
		},
		StyleFunc: func() core.Style {
			return core.Style{
				Width:  core.Pct(100),
				Height: core.Pt(uiPt(spec.scrubberHeight)),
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
					w, h := float32(size.Width), float32(size.Height)
					var levels []float32
					if spec.withWaveform {
						points := m.MediaWaveform
						if len(points) == 0 && isCurrent {
							points = s.waveform
						}
						n, _ := voiceBarLayout(w)
						levels = voiceBarLevels(points, n)
					}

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

	playButton := core.View{
		TestID: spec.playTestID,
		Role:   core.RoleButton,
		LabelFunc: func() string {
			if s, ok := current(); ok && s.playing {
				return spec.pauseLabel(cx)
			}
			return spec.playLabel(cx)
		},
		OnPress: func(core.PressEvent) { a.toggleVoice(msgAt(), -1) },
		StyleFunc: func() core.Style {
			pr := a.roles()
			return core.Style{
				Width:          core.Pt(uiPt(36)),
				Height:         core.Pt(uiPt(36)),
				FlexShrink:     core.NoShrink,
				CornerRadius:   uiPt(999),
				Background:     pr.Fill,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Cursor:         core.CursorPointer,
				Hover:          &core.Style{Background: pr.FillStrong},
				Active:         &core.Style{Background: pr.Active},
				Transition:     motionTransitionBg(),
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
	}

	speedPill := core.View{
		TestID:    spec.speedTestID,
		Role:      core.RoleButton,
		LabelFunc: func() string { return locales.MediaPlaybackSpeed(cx) },
		Tooltip:   a.tooltipFunc(func() string { return locales.MediaPlaybackSpeed(cx) }),
		OnPress:   func(core.PressEvent) { a.cycleAudioRate(msgAt()) },
		StyleFunc: func() core.Style {
			pr := a.roles()
			bg := core.Transparent
			if math.Abs(rate()-1) >= 0.01 {
				bg = pr.Fill
			}
			return core.Style{
				Height:         core.Pt(uiPt(20)),
				MinWidth:       core.Pt(uiPt(28)),
				Padding:        edgesXY(uiPt(6), 0),
				FlexShrink:     core.NoShrink,
				CornerRadius:   uiPt(999),
				Background:     bg,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Cursor:         core.CursorPointer,
				Hover:          &core.Style{Background: pr.Hover},
				Active:         &core.Style{Background: pr.Active},
				Transition:     motionTransitionBg(),
			}
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: func() string { return formatPlaybackRate(rate()) },
				StyleFunc: func() core.Style {
					pr := a.roles()
					c := pr.TextMuted
					if math.Abs(rate()-1) >= 0.01 {
						c = pr.Text
					}
					return core.Style{
						FontSize:    a.chatTextPt(uiPt(11)),
						FontWeight:  core.FontWeightMedium,
						FontVariant: core.FontTabularNums,
						Color:       c,
					}
				},
			},
		},
	}

	timeAndSpeed := core.View{
		StyleFunc: func() core.Style {
			return core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				MinHeight:      core.Pt(max(uiPt(20), a.chatTextPt(uiPt(15)))),
				Gap:            uiPt(8),
			}
		},
		Children: []core.Node{
			core.Text{
				TestID: spec.timeTestID,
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
			core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        uiPt(6),
					FlexShrink: core.NoShrink,
				},
				Children: []core.Node{
					core.Text{
						TestID: spec.durationTestID,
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
					speedPill,
				},
			},
		},
	}

	return inlineAudioBindings{
		current:      current,
		duration:     duration,
		rate:         rate,
		scrubForRow:  scrubForRow,
		hoverForRow:  hoverForRow,
		playButton:   playButton,
		scrubber:     scrubber,
		timeAndSpeed: timeAndSpeed,
	}
}

func (a *App) inlineAudioCardStyle() core.Style {
	pr := a.roles()
	return core.Style{
		AlignSelf:     core.AlignStart,
		Width:         core.Pct(100),
		MaxWidth:      core.Pt(uiPt(360)),
		Margin:        core.Edges{Top: uiPt(4), Bottom: uiPt(2)},
		CornerRadius:  uiPt(10),
		Background:    pr.Card,
		BorderWidth:   1,
		BorderColor:   pr.Border,
		PointerEvents: a.messageContentPointerEvents(),
	}
}

// voiceMessageCard plays a voice message in the timeline: a circular play
// button on the left, a two-row waveform and timestamp stack in the middle,
// and an optional on-device transcription button on the right.
func (a *App) voiceMessageCard(cx *core.Scope, msgAt func() *state.Message, transcribeVal func() messageTranscription) core.Node {
	a.trackAudioCard(cx, msgAt)
	parts := a.buildInlineAudioParts(cx, msgAt, inlineAudioCardSpec{
		cardTestID:     "voice-message",
		playTestID:     "voice-message-play",
		scrubberTestID: "voice-message-scrubber",
		timeTestID:     "voice-message-time",
		durationTestID: "voice-message-duration",
		speedTestID:    "voice-message-speed",
		playLabel:      locales.MsgVoicePlay,
		pauseLabel:     locales.MsgVoicePause,
		withWaveform:   true,
		scrubberHeight: voiceWaveHeight,
	})
	transcribeBtn := core.Show{
		When: func() bool {
			if !a.transcriptionEnabled() {
				return false
			}
			if !hasVoiceCaption(msgAt()) {
				return true
			}
			if transcribeVal != nil {
				cur := transcribeVal()
				if cur.Loading || cur.Err != nil || cur.Text != "" {
					return true
				}
			}
			return false
		},
		Then: func(btnCx *core.Scope) core.Node {
			label := func() string {
				if transcribeVal != nil {
					cur := transcribeVal()
					if cur.Loading {
						return locales.TranscriptionCancel(btnCx)
					}
					if !cur.Hidden && cur.Text != "" && cur.Err == nil {
						return locales.TranscriptionHide(btnCx)
					}
					if cur.Hidden && cur.Text != "" && cur.Err == nil {
						return locales.TranscriptionShow(btnCx)
					}
				}
				return locales.TranscriptionAction(btnCx)
			}
			isShown := func() bool {
				if transcribeVal == nil {
					return false
				}
				cur := transcribeVal()
				return !cur.Hidden && cur.Text != "" && cur.Err == nil
			}
			return core.View{
				TestID:    "voice-message-transcribe",
				Role:      core.RoleButton,
				LabelFunc: label,
				Tooltip:   a.tooltipFunc(label),
				OnPress:   func(core.PressEvent) { a.toggleMessageTranscription(btnCx, msgAt()) },
				StyleFunc: func() core.Style {
					pr := a.roles()
					bg := core.Transparent
					if isShown() {
						bg = pr.Fill
					}
					return core.Style{
						Width:          core.Pt(uiPt(28)),
						Height:         core.Pt(uiPt(28)),
						FlexShrink:     core.NoShrink,
						CornerRadius:   uiPt(7),
						Background:     bg,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						Cursor:         core.CursorPointer,
						Hover:          &core.Style{Background: pr.Hover},
						Active:         &core.Style{Background: pr.Active},
						Transition:     motionTransitionBg(),
					}
				},
				Children: []core.Node{
					core.Show{
						When: func() bool { return transcribeVal != nil && transcribeVal().Loading },
						Then: func(*core.Scope) core.Node {
							return nsui.Spinner{Size: uiPt(13), LineWidth: uiPt(1.75), Tint: func() core.Color { return a.roles().TextSecondary }}
						},
						Else: func(*core.Scope) core.Node {
							return core.Icon{
								SVG: lucide.FileText(),
								StyleFunc: func() core.Style {
									pr := a.roles()
									c := pr.TextSecondary
									if isShown() {
										c = pr.Accent
									}
									return core.Style{FontSize: uiPt(14), Color: c}
								},
							}
						},
					},
				},
			}
		},
	}
	return core.View{
		TestID: "voice-message",
		StyleFunc: func() core.Style {
			st := a.inlineAudioCardStyle()
			st.Direction = core.Row
			st.AlignItems = core.AlignCenter
			st.Gap = uiPt(10)
			st.Padding = edgesXY(uiPt(11), uiPt(9))
			return st
		},
		Children: []core.Node{
			parts.playButton,
			core.View{
				Style: core.Style{
					FlexGrow:  1,
					MinWidth:  core.Pt(0),
					Direction: core.Column,
					Gap:       uiPt(2),
				},
				Children: []core.Node{
					parts.scrubber,
					parts.timeAndSpeed,
				},
			},
			transcribeBtn,
		},
	}
}

// audioMessageCard plays a non-voice audio file inline in the timeline while
// keeping its title, file metadata, and direct download/reveal action.
func (a *App) audioMessageCard(cx *core.Scope, msgAt func() *state.Message) core.Node {
	a.trackAudioCard(cx, msgAt)
	parts := a.buildInlineAudioParts(cx, msgAt, inlineAudioCardSpec{
		cardTestID:     "audio-message",
		playTestID:     "audio-message-play",
		scrubberTestID: "audio-message-scrubber",
		timeTestID:     "audio-message-time",
		durationTestID: "audio-message-duration",
		speedTestID:    "audio-message-speed",
		playLabel:      locales.MsgAudioPlay,
		pauseLabel:     locales.MsgAudioPause,
		withWaveform:   false,
		scrubberHeight: 20,
	})

	dlState := func() (downloadItem, bool) {
		m := msgAt()
		if m == nil {
			return downloadItem{}, false
		}
		return a.downloadForMXC(m.MediaMXC)
	}
	isDownloading := func() bool {
		dl, ok := dlState()
		return ok && dl.Status == downloadActive
	}
	isSaved := func() bool {
		dl, ok := dlState()
		return ok && dl.Status == downloadDone && dl.Path != ""
	}
	savedLabel := func() string {
		dl, _ := dlState()
		return a.savedDownloadLabel(cx, dl)
	}

	downloadBtn := core.View{
		TestID: "audio-message-download",
		Role:   core.RoleButton,
		LabelFunc: func() string {
			if isSaved() {
				return savedLabel()
			}
			if isDownloading() {
				return locales.AttachDownloadingLabel(cx)
			}
			return locales.AttachDownloadLabel(cx)
		},
		Tooltip: a.tooltipFunc(func() string {
			if isSaved() {
				return savedLabel()
			}
			if isDownloading() {
				return locales.AttachDownloading(cx)
			}
			return locales.AttachDownload(cx)
		}),
		OnPress: func(core.PressEvent) { a.downloadOrRevealAttachment(cx, msgAt()) },
		StyleFunc: func() core.Style {
			pr := a.roles()
			return core.Style{
				Width:          core.Pt(uiPt(28)),
				Height:         core.Pt(uiPt(28)),
				FlexShrink:     core.NoShrink,
				CornerRadius:   uiPt(7),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Cursor:         core.CursorPointer,
				Hover:          &core.Style{Background: pr.Hover},
				Active:         &core.Style{Background: pr.Active},
				Transition:     motionTransitionBg(),
			}
		},
		Children: []core.Node{
			core.Show{
				When: isDownloading,
				Then: func(*core.Scope) core.Node {
					return nsui.ProgressRing{
						Value: func() float32 {
							dl, _ := dlState()
							return dl.progressPct()
						},
						Indeterminate: func() bool {
							dl, _ := dlState()
							return dl.Total <= 0
						},
						Size:      uiPt(17),
						LineWidth: uiPt(2.2),
						Tint:      func() core.Color { return a.roles().Accent },
					}
				},
				Else: func(*core.Scope) core.Node {
					return core.Show{
						When: isSaved,
						Then: func(*core.Scope) core.Node {
							return core.Icon{
								SVGFunc: func() *core.SVG {
									dl, _ := dlState()
									return a.savedDownloadIcon(cx, dl)
								},
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(15), Color: a.roles().Text}
								},
							}
						},
						Else: func(*core.Scope) core.Node {
							return core.Icon{
								SVG: lucide.Download(),
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(15), Color: a.roles().TextSecondary}
								},
							}
						},
					}
				},
			},
		},
	}

	return core.View{
		TestID: "audio-message",
		StyleFunc: func() core.Style {
			st := a.inlineAudioCardStyle()
			st.Direction = core.Column
			st.Gap = uiPt(6)
			st.Padding = edgesXY(uiPt(11), uiPt(10))
			return st
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        uiPt(10),
				},
				Children: []core.Node{
					parts.playButton,
					core.View{
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: uiPt(2)},
						Children: []core.Node{
							core.Text{
								ContentFunc:   func() string { return attachmentTitle(locales.For(cx), msgAt()) },
								MaxLines:      1,
								EllipsizeMode: core.EllipsizeTail,
								StyleFunc: func() core.Style {
									return core.Style{
										FontSize:   a.chatTextPt(uiPt(13.5)),
										FontWeight: core.FontWeightSemibold,
										Color:      a.roles().Text,
									}
								},
							},
							core.Text{
								ContentFunc: func() string {
									if dl, ok := dlState(); ok {
										switch dl.Status {
										case downloadActive:
											if dl.Total > 0 {
												return locales.AttachDownloadingProgress(cx, formatByteSize(dl.Downloaded), formatByteSize(dl.Total), fmt.Sprintf("%.0f", dl.progressPct()))
											}
											return locales.AttachDownloading(cx)
										case downloadDone:
											if meta := attachmentMeta(locales.For(cx), msgAt()); meta != "" {
												return locales.AttachSavedWithMeta(cx, meta)
											}
											return locales.AttachSaved(cx)
										}
									}
									return attachmentMeta(locales.For(cx), msgAt())
								},
								MaxLines:      1,
								EllipsizeMode: core.EllipsizeTail,
								StyleFunc: func() core.Style {
									pr := a.roles()
									c := pr.TextMuted
									if isDownloading() {
										c = pr.Accent
									}
									return core.Style{
										FontSize: a.chatTextPt(uiPt(11.5)),
										Color:    c,
									}
								},
							},
						},
					},
					downloadBtn,
				},
			},
			core.View{
				Style: core.Style{Direction: core.Column, Gap: uiPt(2)},
				Children: []core.Node{
					parts.scrubber,
					parts.timeAndSpeed,
				},
			},
		},
	}
}
