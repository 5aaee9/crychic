// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo-media/player"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
)

const audioPollInterval = 50 * time.Millisecond

// playbackState is a player's playback as the UI shows it.
type playbackState struct {
	// Position is the time being heard, or seen when there is no sound.
	Position, Duration time.Duration
	// Playing is true between Play and Pause or the end.
	Playing bool
	// Buffering is true while the player waits for data.
	Buffering bool
	// Ended is true once playback reached the end.
	Ended bool
	// Err is why the source could not open or play.
	Err error
}

func playbackStateOf(p *player.Player) playbackState {
	st := p.State()
	return playbackState{
		Position:  p.Position(),
		Duration:  p.Duration(),
		Playing:   st == player.Playing || st == player.Buffering,
		Buffering: st == player.Opening || st == player.Buffering,
		Ended:     st == player.Ended,
		Err:       p.Err(),
	}
}

// errNoAudio is a file opened for listening that holds no sound.
var errNoAudio = errors.New("no audio track")

// mediaOutput is one nsgo PCM output a player's pipelines open and close
// as player.AudioDevices: nsgo's output carries the user's device, the
// platform's audio session and its interruptions. It opens on the engine
// goroutine with the player, as nsgo outputs must, so a pipeline opening
// its device from its own goroutine only starts it.
type mediaOutput struct {
	out  audioOutput
	fill atomic.Pointer[func([]float32)]
}

// audioOutput is the nsgo output mediaOutput drives. *audio.Output
// satisfies it; tests inject a clock-driven fake.
type audioOutput interface {
	Start() error
	Pause()
	Close()
	Position() (frames int64, at time.Time)
}

func defaultOpenAudioOutput(cx *core.Scope, cfg audio.OutputConfig) (audioOutput, error) {
	return audio.NewOutput(cx, cfg)
}

// openMediaOutput opens the output on device, the system's default when
// device is gone or empty, owned by cx.
func openMediaOutput(cx *core.Scope, open func(*core.Scope, audio.OutputConfig) (audioOutput, error), device string, onInterrupt func(error)) (*mediaOutput, error) {
	if open == nil {
		open = defaultOpenAudioOutput
	}
	m := &mediaOutput{}
	cfg := audio.OutputConfig{
		SampleRate:  player.AudioDeviceRate,
		Channels:    player.AudioDeviceChannels,
		Device:      device,
		Session:     core.AudioSessionPlayback,
		Render:      m.render,
		OnInterrupt: onInterrupt,
	}
	out, err := open(cx, cfg)
	if err != nil && cfg.Device != "" && errors.Is(err, audio.ErrNoDevice) {
		cfg.Device = ""
		out, err = open(cx, cfg)
	}
	if err != nil {
		return nil, err
	}
	m.out = out
	return m, nil
}

func (m *mediaOutput) render(buf []float32) int {
	if fill := m.fill.Load(); fill != nil {
		(*fill)(buf)
	} else {
		clear(buf)
	}
	return len(buf) / player.AudioDeviceChannels
}

// option has a player play through m.
func (m *mediaOutput) option() player.Option {
	return player.WithAudioDevice(func(fill func([]float32)) (player.AudioDevice, error) {
		m.fill.Store(&fill)
		base, _ := m.out.Position()
		if err := m.out.Start(); err != nil {
			m.fill.Store(nil)
			return nil, err
		}
		return &mediaDevice{m: m, base: base}, nil
	})
}

func (m *mediaOutput) close() { m.out.Close() }

// mediaDevice is one pipeline's use of a mediaOutput.
type mediaDevice struct {
	m    *mediaOutput
	base int64 // the output's position when the pipeline opened it
}

func (d *mediaDevice) Played() int64 {
	frames, _ := d.m.out.Position()
	return max(frames-d.base, 0)
}

func (d *mediaDevice) SetPaused(paused bool) {
	if paused {
		d.m.out.Pause()
	} else {
		_ = d.m.out.Start()
	}
}

func (d *mediaDevice) Close() {
	d.m.out.Pause()
	d.m.fill.Store(nil)
}

type audioPlayerOptions struct {
	Device      string
	OpenOutput  func(cx *core.Scope, cfg audio.OutputConfig) (audioOutput, error)
	OnState     func(playbackState)
	OnInterrupt func(error)
}

// audioPlayer plays a local audio file through nsgo-media's player and an
// nsgo PCM output.
type audioPlayer struct {
	cx          *core.Scope
	player      *player.Player
	output      *mediaOutput
	onState     func(playbackState)
	onInterrupt func(error)

	mu        sync.Mutex
	stopPoll  func() bool
	closed    bool
	closeOnce sync.Once
}

// openAudioPlayer starts opening the audio file at path; OnState reports
// its duration once it opened, and Err when it holds no sound.
func openAudioPlayer(cx *core.Scope, path string, opts audioPlayerOptions) (*audioPlayer, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	ap := &audioPlayer{cx: cx, onState: opts.OnState, onInterrupt: opts.OnInterrupt}
	out, err := openMediaOutput(cx, opts.OpenOutput, opts.Device, ap.handleInterrupt)
	if err != nil {
		return nil, err
	}
	ap.output = out
	ap.player = player.New(cx, out.option())
	ap.player.Open(path)
	ap.schedulePoll()
	return ap, nil
}

func (ap *audioPlayer) State() playbackState {
	st := playbackStateOf(ap.player)
	if st.Err == nil && ap.player.State() != player.Opening && ap.player.AudioTrack() < 0 && ap.player.Info() != nil {
		st.Err = errNoAudio
	}
	return st
}

func (ap *audioPlayer) Play() error {
	if ap.isClosed() {
		return nil
	}
	ap.player.Play()
	return nil
}

func (ap *audioPlayer) Pause() {
	if !ap.isClosed() {
		ap.player.Pause()
	}
}

func (ap *audioPlayer) Seek(at time.Duration) {
	if !ap.isClosed() {
		ap.player.Seek(at, player.Exact)
	}
}

func (ap *audioPlayer) SetRate(rate float64) {
	if !ap.isClosed() {
		ap.player.SetRate(rate)
	}
}

func (ap *audioPlayer) isClosed() bool {
	ap.mu.Lock()
	defer ap.mu.Unlock()
	return ap.closed
}

// Close stops polling, closes the player, which joins its goroutines, then
// the output. Safe to call more than once.
func (ap *audioPlayer) Close() {
	if ap == nil {
		return
	}
	ap.closeOnce.Do(func() {
		ap.mu.Lock()
		ap.closed = true
		stop := ap.stopPoll
		ap.stopPoll = nil
		ap.mu.Unlock()
		if stop != nil {
			stop()
		}
		ap.player.Close()
		ap.output.close()
	})
}

func (ap *audioPlayer) handleInterrupt(err error) {
	if ap.isClosed() {
		return
	}
	ap.player.Pause()
	if ap.onInterrupt != nil {
		ap.onInterrupt(err)
	}
}

func (ap *audioPlayer) schedulePoll() {
	if ap.isClosed() || ap.cx.Disposed() {
		return
	}
	var stop func() bool
	ap.cx.Run(func() {
		stop = ap.cx.AfterFunc(audioPollInterval, ap.poll)
	})
	ap.mu.Lock()
	defer ap.mu.Unlock()
	if ap.closed {
		if stop != nil {
			stop()
		}
		return
	}
	ap.stopPoll = stop
}

func (ap *audioPlayer) poll() {
	ap.mu.Lock()
	ap.stopPoll = nil
	closed := ap.closed
	ap.mu.Unlock()
	if closed {
		return
	}
	if ap.onState != nil {
		ap.onState(ap.State())
	}
	ap.schedulePoll()
}
