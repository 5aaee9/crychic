// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"crychic/internal/matrix/media"

	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/config/configtest"
	"crychic/internal/matrix"
	"crychic/internal/mxrich"
	"crychic/internal/state"
	"crychic/internal/transcription"
	"crychic/internal/voicemsg"
)

type voiceSpy struct {
	mu      sync.Mutex
	header  string
	result  voicemsg.Result
	path    string
	caption string
	sent    []id.RoomID
	replyTo *state.ReplyRef
	dir     string

	fileReady  <-chan struct{}
	sendResult <-chan error
}

func (s *voiceSpy) CreateVoiceFile() (*os.File, error) {
	f, err := os.CreateTemp(s.dir, "*.part")
	if err == nil && s.fileReady != nil {
		<-s.fileReady
	}
	return f, err
}

func (s *voiceSpy) UploadVoice(_ context.Context, _ id.RoomID, path string, res voicemsg.Result, _ func(media.UploadProgress)) (*media.UploadedMedia, error) {
	head := make([]byte, 4)
	if f, err := os.Open(path); err == nil {
		_, _ = f.Read(head)
		_ = f.Close()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.header, s.result, s.path = string(head), res, path
	return &media.UploadedMedia{Content: &event.MessageEventContent{MsgType: event.MsgAudio}}, nil
}

func (s *voiceSpy) SendMedia(_ context.Context, rid id.RoomID, _ *media.UploadedMedia, caption mxrich.Draft, _ bool, rel matrix.Relation) error {
	s.mu.Lock()
	s.sent = append(s.sent, rid)
	s.caption = caption.PlainText()
	s.replyTo = rel.ReplyTo
	s.mu.Unlock()
	if s.sendResult != nil {
		return <-s.sendResult
	}
	return nil
}

func (s *voiceSpy) sentCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sent)
}

func startVoiceApp(t *testing.T) (*App, *nsgotest.App, *nsgotest.Microphone, *voiceSpy, id.RoomID) {
	t.Helper()
	rid := id.RoomID("!voice:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "VoiceRoom"}
	})
	a := NewApp(config.Dirs{}, configtest.PrefsStore(t, t.TempDir(), config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	spy := &voiceSpy{dir: t.TempDir()}
	a.voiceSendHook = spy
	mic := &nsgotest.Microphone{}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 720), nsgotest.MicrophoneInput(mic))
	app.Settle()
	return a, app, mic, spy, rid
}

// startRecording waits for the composer to record, which it learns after
// the microphone started capturing.
func startRecording(t *testing.T, a *App, app *nsgotest.App, mic *nsgotest.Microphone) {
	t.Helper()
	app.Press("id:composer-voice-record")
	app.WaitFor("id:composer-voice", 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool {
		return mic.Capturing() && a.composer.voiceUntracked().phase == voiceRecording
	})
}

func TestVoiceMessageRecordAndSend(t *testing.T) {
	a, app, mic, spy, rid := startVoiceApp(t)
	reply := &state.ReplyRef{EventID: "$parent", Sender: "@alice:example.org"}
	a.composer.replyTo.Set(reply)
	app.Settle()

	startRecording(t, a, app, mic)
	mic.Emit(make([]int16, 48000*3/2))
	app.WaitUntil(5*time.Second, func() bool { return app.Find("id:composer-voice-time").Text == "0:02" })

	app.Press("id:composer-voice-send")
	app.WaitForGone("id:composer-voice", 10*time.Second)
	if mic.Capturing() {
		t.Fatal("the microphone still records after sending")
	}
	spy.mu.Lock()
	defer spy.mu.Unlock()
	if len(spy.sent) != 1 || spy.sent[0] != rid {
		t.Fatalf("sent to %v, want %s once", spy.sent, rid)
	}
	if spy.header != "OggS" || spy.result.Duration != 1500*time.Millisecond || len(spy.result.Waveform) != 30 {
		t.Fatalf("uploaded %q, %+v", spy.header, spy.result)
	}
	if spy.replyTo != reply || a.composer.replyTo.GetUntracked() != nil {
		t.Fatalf("reply %v, composer still replying: %v", spy.replyTo, a.composer.replyTo.GetUntracked())
	}
	if filepath.Dir(spy.path) != spy.dir {
		t.Fatalf("recorded into %s, want the account's store %s", spy.path, spy.dir)
	}
	if _, err := os.Stat(spy.path); !os.IsNotExist(err) {
		t.Fatalf("the recording's file is still there: %v", err)
	}
	app.Find("id:composer-voice-record")
}

func TestVoiceMessageDiscard(t *testing.T) {
	a, app, mic, spy, _ := startVoiceApp(t)
	startRecording(t, a, app, mic)
	mic.Emit(make([]int16, 48000))
	app.Press("id:composer-voice-discard")
	app.WaitForGone("id:composer-voice", 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return !mic.Capturing() })
	if spy.sentCount() != 0 || a.composer.recorder != nil {
		t.Fatalf("discarding sent %d messages, recorder %v", spy.sentCount(), a.composer.recorder)
	}
}

func TestVoiceMessageTooShortIsDropped(t *testing.T) {
	a, app, mic, spy, _ := startVoiceApp(t)
	startRecording(t, a, app, mic)
	mic.Emit(make([]int16, 4800))
	app.Press("id:composer-voice-send")
	app.WaitForGone("id:composer-voice", 5*time.Second)
	if spy.sentCount() != 0 {
		t.Fatal("a recording under a second was sent")
	}
}

func TestVoiceMicHidesWhileDrafting(t *testing.T) {
	a, app, _, _, _ := startVoiceApp(t)
	app.Find("id:composer-voice-record")
	a.composer.text.Set("hello")
	app.Settle()
	if app.Exists("id:composer-voice-record") {
		t.Fatal("the microphone shows over a draft")
	}
}

// testAudioOutput is a clock-driven pull PCM output for headless nsgotest
// runs, where nsgo's headless driver has no AudioOutputFactory.
type testAudioOutput struct {
	mu       sync.Mutex
	clk      interface{ Now() time.Time }
	cfg      audio.OutputConfig
	started  bool
	closed   bool
	frames   int64
	lastTime time.Time
}

func newTestAudioOutput(clk interface{ Now() time.Time }, cfg audio.OutputConfig) *testAudioOutput {
	return &testAudioOutput{clk: clk, cfg: cfg}
}

func (o *testAudioOutput) Start() error {
	o.mu.Lock()
	o.started = true
	o.lastTime = o.clk.Now()
	o.mu.Unlock()
	return nil
}

func (o *testAudioOutput) Close() {
	o.mu.Lock()
	o.closed = true
	o.started = false
	o.mu.Unlock()
}

func (o *testAudioOutput) Pause() {
	o.Position()
	o.mu.Lock()
	o.started = false
	o.mu.Unlock()
}

func (o *testAudioOutput) Position() (int64, time.Time) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.started || o.closed {
		return o.frames, o.lastTime
	}
	now := o.clk.Now()
	elapsed := now.Sub(o.lastTime)
	if elapsed > 0 && o.cfg.SampleRate > 0 && o.cfg.Channels > 0 {
		want := int(elapsed * time.Duration(o.cfg.SampleRate) / time.Second)
		const chunk = 480
		buf := make([]float32, chunk*o.cfg.Channels)
		for want > 0 {
			n := min(want, chunk)
			got := o.cfg.Render(buf[:n*o.cfg.Channels])
			o.frames += int64(got)
			want -= n
		}
		o.lastTime = now
	}
	return o.frames, o.lastTime
}

func writeOggOpusFixture(t *testing.T, dir, name string, d time.Duration) string {
	t.Helper()
	path := filepath.Join(dir, name)
	enc, err := voicemsg.NewEncoder(path)
	if err != nil {
		t.Fatal(err)
	}
	total := int(d * 48000 / time.Second)
	samples := make([]int16, total)
	for i := range samples {
		samples[i] = int16(12000 * math.Sin(2*math.Pi*440*float64(i)/48000))
	}
	if err := enc.Write(samples); err != nil {
		enc.Abort()
		t.Fatal(err)
	}
	if _, err := enc.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

// advanceAudio plays d more of ap on the manual clock. A player that is
// still waiting for its first sound reports Playing, and Advance runs no
// other goroutine, so it steps the clock in slices and lets the player's
// goroutines decode between them until the position moved by d or the
// playback ended.
func advanceAudio(app *nsgotest.App, ap *audioPlayer, d time.Duration) {
	const slice = 50 * time.Millisecond
	target := ap.State().Position + d - time.Millisecond
	for budget := 4 * d; budget > 0; budget -= slice {
		app.WaitUntil(5*time.Second, func() bool {
			st := ap.State()
			return st.Ended || !st.Buffering
		})
		if st := ap.State(); st.Ended || st.Position >= target {
			return
		}
		app.Advance(min(slice, target-ap.State().Position+time.Millisecond))
		time.Sleep(time.Millisecond)
	}
}

func attachTestAudio(a *App, clk interface{ Now() time.Time }) *[]*testAudioOutput {
	var mu sync.Mutex
	var outputs []*testAudioOutput
	a.audioOutputFn = func(_ *core.Scope, cfg audio.OutputConfig) (audioOutput, error) {
		out := newTestAudioOutput(clk, cfg)
		mu.Lock()
		outputs = append(outputs, out)
		mu.Unlock()
		return out, nil
	}
	return &outputs
}

func TestVoiceMessagePlays(t *testing.T) {
	stubMediaSupport(t)
	rid := id.RoomID("!voiceplay:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "VoicePlay"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID: "$voice", RoomID: rid, Sender: "@alice:example.org", SenderName: "Alice",
			Timestamp: time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC),
			MsgType:   string(event.MsgAudio), Body: "Voice message", IsVoice: true,
			MediaMXC: "mxc://example.org/voice", MediaMime: "audio/ogg", MediaDuration: 2 * time.Second,
		})
	})
	oggPath := writeOggOpusFixture(t, t.TempDir(), "voice.ogg", 2*time.Second)
	var fetched []media.FileRef
	a := NewApp(config.Dirs{}, configtest.PrefsStore(t, t.TempDir(), config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	a.voiceFileFn = func(_ context.Context, ref media.FileRef) (string, error) {
		fetched = append(fetched, ref)
		return oggPath, nil
	}
	clk := core.NewManualClock(time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC))
	attachTestAudio(a, clk)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 720), nsgotest.Clock(clk), nsgotest.Environment(core.Environment{Audio: true}))
	app.Settle()

	if got := app.Find("id:voice-message-time").Text; got != "0:00" {
		t.Fatalf("idle time = %q, want 0:00", got)
	}
	if got := app.Find("id:voice-message-duration").Text; got != "0:02" {
		t.Fatalf("duration = %q, want 0:02", got)
	}
	if app.Exists("text:Voice message") {
		t.Fatal("the fallback body shows as a caption")
	}
	app.Press("id:voice-message-play")
	app.WaitFor("label:Pause voice message", 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool {
		return a.voicePlay != nil && a.voicePlay.player != nil && !a.voicePlay.player.State().Buffering
	})
	if len(fetched) != 1 || fetched[0].MXC != "mxc://example.org/voice" {
		t.Fatalf("fetched %+v", fetched)
	}
	if wf := a.voicePlay.state.GetUntracked().waveform; len(wf) == 0 {
		t.Fatal("missing waveform was not measured in memory")
	}
	advanceAudio(app, a.voicePlay.player, time.Second)
	if got := app.Find("id:voice-message-time").Text; got != "0:01" {
		t.Fatalf("time while playing = %q, want 0:01", got)
	}
	app.Press("id:voice-message-play")
	app.WaitFor("label:Play voice message", 5*time.Second)
	if st := a.voicePlay.player.State(); st.Playing {
		t.Fatalf("player still plays after pause: %+v", st)
	}
	// Resume and play to the end: state resets to 0:00 and Play replays from 0.
	app.Press("id:voice-message-play")
	app.WaitFor("label:Pause voice message", 5*time.Second)
	advanceAudio(app, a.voicePlay.player, 1500*time.Millisecond)
	app.WaitFor("label:Play voice message", 5*time.Second)
	if got := app.Find("id:voice-message-time").Text; got != "0:00" {
		t.Fatalf("time after end = %q, want 0:00", got)
	}
	app.Press("id:voice-message-play")
	app.WaitFor("label:Pause voice message", 5*time.Second)
	advanceAudio(app, a.voicePlay.player, time.Second)
	if got := app.Find("id:voice-message-time").Text; got != "0:01" {
		t.Fatalf("time after replay = %q, want 0:01", got)
	}
}

func TestVoiceMessageScrubDrag(t *testing.T) {
	stubMediaSupport(t)
	rid := id.RoomID("!voicescrub:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "VoiceScrub"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID: "$voice-scrub", RoomID: rid, Sender: "@alice:example.org", SenderName: "Alice",
			Timestamp: time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC),
			MsgType:   string(event.MsgAudio), Body: "Voice message", IsVoice: true,
			MediaMXC: "mxc://example.org/scrub", MediaMime: "audio/ogg", MediaDuration: 10 * time.Second,
			MediaWaveform: []int{100, 400, 900, 600, 200},
		})
	})
	oggPath := writeOggOpusFixture(t, t.TempDir(), "scrub.ogg", 10*time.Second)
	a := NewApp(config.Dirs{}, configtest.PrefsStore(t, t.TempDir(), config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	a.voiceFileFn = func(_ context.Context, _ media.FileRef) (string, error) {
		return oggPath, nil
	}
	clk := core.NewManualClock(time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC))
	attachTestAudio(a, clk)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 720), nsgotest.Clock(clk), nsgotest.Environment(core.Environment{Audio: true}))
	app.Settle()

	app.Press("id:voice-message-play")
	app.WaitFor("label:Pause voice message", 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool {
		return a.voicePlay != nil && a.voicePlay.player != nil && !a.voicePlay.player.State().Buffering
	})

	// Drag across the scrubber while playing: preview follows the drag and
	// ignores background playback ticks until release.
	scrubber := app.Find("id:voice-message-scrubber")
	w := scrubber.Frame.Size.Width
	if w <= 0 {
		t.Fatalf("scrubber width = %v, want > 0", w)
	}
	y := scrubber.Frame.Size.Height / 2
	finger := app.Touch("id:voice-message-scrubber", core.Point{X: w * 0.2, Y: y})
	finger.Move(core.Point{X: w * 0.6, Y: y})
	if got := app.Find("id:voice-message-time").Text; got != "0:06" {
		t.Fatalf("scrubbing time = %q, want 0:06", got)
	}
	app.Advance(2 * time.Second)
	if got := app.Find("id:voice-message-time").Text; got != "0:06" {
		t.Fatalf("playback tick overrode active scrub: got %q, want 0:06", got)
	}
	finger.Lift()
	pst := a.voicePlay.player.State()
	if !pst.Playing {
		t.Fatal("player paused after scrubbing while playing")
	}
	if pst.Position < 5500*time.Millisecond || pst.Position > 6500*time.Millisecond {
		t.Fatalf("player position after scrub = %v, want ~6s", pst.Position)
	}

	// Pause, then drag-scrub: position updates without resuming playback.
	app.Press("id:voice-message-play")
	app.WaitFor("label:Play voice message", 5*time.Second)
	finger = app.Touch("id:voice-message-scrubber", core.Point{X: w * 0.5, Y: y})
	finger.Move(core.Point{X: w * 0.3, Y: y})
	finger.Lift()
	pst = a.voicePlay.player.State()
	if pst.Playing {
		t.Fatal("dragging a paused voice message resumed playback")
	}
	if got := app.Find("id:voice-message-time").Text; got != "0:03" {
		t.Fatalf("paused scrub time = %q, want 0:03", got)
	}
	if pst.Position < 2500*time.Millisecond || pst.Position > 3500*time.Millisecond {
		t.Fatalf("paused player position after drag = %v, want ~3s", pst.Position)
	}

	// Clicking without dragging on a paused message seeks and resumes playback.
	tap := app.Touch("id:voice-message-scrubber", core.Point{X: w * 0.8, Y: y})
	tap.Lift()
	app.WaitFor("label:Pause voice message", 5*time.Second)
	pst = a.voicePlay.player.State()
	if !pst.Playing || pst.Position < 7500*time.Millisecond || pst.Position > 8500*time.Millisecond {
		t.Fatalf("click-to-seek on paused message gave playing=%v pos=%v, want true ~8s", pst.Playing, pst.Position)
	}
}

func TestVoiceBarLevels(t *testing.T) {
	if got := voiceBarLevels(nil, 40); got != nil {
		t.Fatalf("empty waveform gave %d bars, want nil for rail fallback", len(got))
	}
	got := voiceBarLevels([]int{0, 1024}, 5)
	if len(got) != 5 {
		t.Fatalf("len = %d, want 5", len(got))
	}
	for i := 1; i < len(got); i++ {
		if got[i] <= got[i-1] {
			t.Fatalf("interpolated levels %v are not strictly increasing", got)
		}
	}
}

func TestVoiceMessageRecordsFromTheCallMicrophone(t *testing.T) {
	a, app, mic, _, _ := startVoiceApp(t)
	mic.SetDevices([]nsgotest.MicrophoneDevice{{ID: "usb", Name: "USB"}, {ID: "builtin", Name: "Built-in", Default: true}})
	a.setCallPrefs(func(p *config.CallPrefs) { p.InputDevice = "usb" })
	app.Settle()
	startRecording(t, a, app, mic)
	if c := mic.Captures(); len(c) != 1 || c[0].Device != "usb" {
		t.Fatalf("captures %+v, want the calls' microphone", c)
	}
	app.Press("id:composer-voice-discard")
	app.WaitUntil(5*time.Second, func() bool { return !mic.Capturing() })

	// A microphone that went away falls back to the system's.
	a.setCallPrefs(func(p *config.CallPrefs) { p.InputDevice = "gone" })
	app.Settle()
	startRecording(t, a, app, mic)
	if c := mic.Captures(); len(c) != 2 || c[1].Device != "builtin" {
		t.Fatalf("captures %+v, want the default after a missing device", c)
	}
}

func TestVoiceRecordingYieldsToJoinedCall(t *testing.T) {
	a, app, mic, _, rid := startVoiceApp(t)
	startRecording(t, a, app, mic)
	a.activeCall.Set(state.ActiveCall{RoomID: rid, Phase: state.CallConnected})
	app.WaitUntil(5*time.Second, func() bool { return !mic.Capturing() })
	if v := a.composer.voiceUntracked(); v.phase != voiceStopped {
		t.Fatalf("recording phase %d after a call joined, want stopped to send or discard", v.phase)
	}
}

func TestVoiceMicHidesDuringCall(t *testing.T) {
	a, app, _, _, rid := startVoiceApp(t)
	app.Find("id:composer-voice-record")
	a.activeCall.Set(state.ActiveCall{RoomID: rid, Phase: state.CallConnected})
	app.Settle()
	if app.Exists("id:composer-voice-record") {
		t.Fatal("the microphone button shows while a call holds the microphone")
	}
}

func TestVoiceMessageSpeedCycle(t *testing.T) {
	stubMediaSupport(t)
	rid := id.RoomID("!voicespeed:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "VoiceSpeed"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID: "$voice-speed", RoomID: rid, Sender: "@alice:example.org", SenderName: "Alice",
			Timestamp: time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC),
			MsgType:   string(event.MsgAudio), Body: "Voice message", IsVoice: true,
			MediaMXC: "mxc://example.org/speed", MediaMime: "audio/ogg", MediaDuration: 4 * time.Second,
		})
	})
	oggPath := writeOggOpusFixture(t, t.TempDir(), "speed.ogg", 4*time.Second)
	a := NewApp(config.Dirs{}, configtest.PrefsStore(t, t.TempDir(), config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	a.voiceFileFn = func(_ context.Context, _ media.FileRef) (string, error) {
		return oggPath, nil
	}
	clk := core.NewManualClock(time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC))
	attachTestAudio(a, clk)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 720), nsgotest.Clock(clk), nsgotest.Environment(core.Environment{Audio: true}))
	app.Settle()

	if !app.Exists("id:voice-message-speed") {
		t.Fatal("expected speed pill on voice message card")
	}
	app.Press("id:voice-message-play")
	app.WaitFor("label:Pause voice message", 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool {
		return a.voicePlay != nil && a.voicePlay.player != nil && !a.voicePlay.player.State().Buffering
	})
	for _, want := range []float64{1.5, 2, 1} {
		app.Press("id:voice-message-speed")
		app.Settle()
		if got := a.voicePlay.player.player.Rate(); got != want {
			t.Fatalf("player rate = %v, want %v", got, want)
		}
	}
}

func TestAudioFileInlinePlayback(t *testing.T) {
	stubMediaSupport(t)
	rid := id.RoomID("!audioinline:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "AudioInline"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID: "$audio1", RoomID: rid, Sender: "@alice:example.org", SenderName: "Alice",
			Timestamp: time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC),
			MsgType:   string(event.MsgAudio), Body: "track.ogg", MediaFilename: "track.ogg",
			MediaMXC: "mxc://example.org/track", MediaMime: "audio/ogg", MediaSize: 4096, MediaDuration: 3 * time.Second,
		})
	})
	oggPath := writeOggOpusFixture(t, t.TempDir(), "track.ogg", 3*time.Second)
	a := NewApp(config.Dirs{}, configtest.PrefsStore(t, t.TempDir(), config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	a.voiceFileFn = func(_ context.Context, _ media.FileRef) (string, error) {
		return oggPath, nil
	}
	clk := core.NewManualClock(time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC))
	attachTestAudio(a, clk)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 720), nsgotest.Clock(clk), nsgotest.Environment(core.Environment{Audio: true}))
	app.Settle()

	if !app.Exists("id:audio-message") || !app.Exists("id:audio-message-download") {
		t.Fatal("expected inline audio message card with download button")
	}
	if app.Exists("id:message-attachment") {
		t.Fatal("playable audio file should render inline card instead of plain attachment row")
	}
	if got := app.Find("id:audio-message-duration").Text; got != "0:03" {
		t.Fatalf("duration = %q, want 0:03", got)
	}
	app.Press("id:audio-message-play")
	app.WaitFor("label:Pause audio", 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool {
		return a.voicePlay != nil && a.voicePlay.player != nil && !a.voicePlay.player.State().Buffering
	})
	if wf := a.voicePlay.state.GetUntracked().waveform; len(wf) != 0 {
		t.Fatalf("non-voice audio should not compute voice waveform, got %d points", len(wf))
	}
	advanceAudio(app, a.voicePlay.player, time.Second)
	if got := app.Find("id:audio-message-time").Text; got != "0:01" {
		t.Fatalf("time while playing = %q, want 0:01", got)
	}
	app.Press("id:audio-message-speed")
	app.Settle()
	if got := a.voicePlay.player.player.Rate(); got != 1.5 {
		t.Fatalf("audio rate = %v, want 1.5", got)
	}
}

type testLiveSession struct {
	mu       sync.Mutex
	onUpdate func(transcription.LiveUpdate)
	pushed   int
	closed   bool
	liveText string
	finText  string
	finErr   error
	finReady <-chan struct{}
	emitted  bool
}

func (s *testLiveSession) Push(pcm []float32) error {
	s.mu.Lock()
	s.pushed += len(pcm)
	shouldEmit := !s.emitted && s.pushed >= 16000 && s.liveText != ""
	if shouldEmit {
		s.emitted = true
	}
	onUpdate := s.onUpdate
	text := s.liveText
	s.mu.Unlock()
	if shouldEmit && onUpdate != nil {
		onUpdate(transcription.LiveUpdate{Text: text, Language: "en", PackID: "en-es-it-pt"})
	}
	return nil
}

func (s *testLiveSession) Finish(ctx context.Context) (transcription.Result, error) {
	if s.finReady != nil {
		select {
		case <-s.finReady:
		case <-ctx.Done():
			return transcription.Result{}, ctx.Err()
		}
	}
	s.mu.Lock()
	text := s.finText
	err := s.finErr
	s.mu.Unlock()
	if err != nil {
		return transcription.Result{}, err
	}
	return transcription.Result{Text: text, Language: "en", PackID: "en-es-it-pt"}, nil
}

func (s *testLiveSession) Close() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
}

type testLiveTranscriber struct {
	mu       sync.Mutex
	startErr error
	liveText string
	finText  string
	finErr   error
	finReady <-chan struct{}
	lastReq  transcription.LiveRequest
	sessions []*testLiveSession
}

func (tr *testLiveTranscriber) TranscribeFile(context.Context, *transcription.Catalog, transcription.Request) (transcription.Result, error) {
	return transcription.Result{}, nil
}

func (tr *testLiveTranscriber) StartLive(_ context.Context, _ *transcription.Catalog, req transcription.LiveRequest) (transcription.LiveSession, error) {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	tr.lastReq = req
	if tr.startErr != nil {
		return nil, tr.startErr
	}
	s := &testLiveSession{
		onUpdate: req.OnUpdate,
		liveText: tr.liveText,
		finText:  tr.finText,
		finErr:   tr.finErr,
		finReady: tr.finReady,
	}
	tr.sessions = append(tr.sessions, s)
	return s, nil
}

func startVoiceLiveApp(t *testing.T, tr *testLiveTranscriber, attachOnSend bool) (*App, *nsgotest.App, *nsgotest.Microphone, *voiceSpy, id.RoomID) {
	t.Helper()
	rid := id.RoomID("!voice:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "VoiceRoom"}
	})
	prefs := config.DefaultPreferences()
	prefs.Transcription.Enabled = true
	prefs.Transcription.AttachOnSend = attachOnSend
	a := NewApp(config.Dirs{}, configtest.PrefsStore(t, t.TempDir(), prefs), st)
	a.SetTranscription(transcription.NewCatalog(transcription.CatalogConfig{Root: t.TempDir()}), tr)
	a.SetInitialRoom(rid)
	spy := &voiceSpy{dir: t.TempDir()}
	a.voiceSendHook = spy
	mic := &nsgotest.Microphone{}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 720), nsgotest.MicrophoneInput(mic))
	app.Settle()
	return a, app, mic, spy, rid
}

func (tr *testLiveTranscriber) sessionClosed() bool {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if len(tr.sessions) == 0 {
		return false
	}
	s := tr.sessions[0]
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

func signOutVoiceApp(a *App, app *nsgotest.App) {
	// Going back to the room list keeps the chat mounted. Signing out removes it.
	a.store.WithDomainLock(state.DomainAccount, func(s *state.Store) { s.Account.LoggedIn = false })
	a.NotifyStateChanged()
	app.WaitFor("id:login-body", 5*time.Second)
}

func (s *voiceSpy) fileCount(t *testing.T) int {
	t.Helper()
	files, err := os.ReadDir(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	return len(files)
}

func waitForVoiceCleanup(t *testing.T, app *nsgotest.App, mic *nsgotest.Microphone, spy *voiceSpy, tr *testLiveTranscriber) {
	t.Helper()
	defer func() {
		if t.Failed() {
			t.Logf("after leaving: capturing=%t, recording files=%d, transcription closed=%t", mic.Capturing(), spy.fileCount(t), tr.sessionClosed())
		}
	}()
	app.WaitUntil(2*time.Second, func() bool {
		return tr.sessionClosed() && !mic.Capturing() && spy.fileCount(t) == 0
	})
}

func TestVoiceSignOutDuringRecordingStartup(t *testing.T) {
	tr := &testLiveTranscriber{}
	a, app, mic, spy, _ := startVoiceLiveApp(t, tr, false)
	ready := make(chan struct{}, 1)
	defer close(ready)
	spy.fileReady = ready

	app.Press("id:composer-voice-record")
	app.WaitUntil(5*time.Second, func() bool { return spy.fileCount(t) > 0 })
	signOutVoiceApp(a, app)
	ready <- struct{}{}

	waitForVoiceCleanup(t, app, mic, spy, tr)
}

func TestVoiceFailedSendAfterLeavingRoom(t *testing.T) {
	tr := &testLiveTranscriber{}
	a, app, mic, spy, _ := startVoiceLiveApp(t, tr, false)
	result := make(chan error, 1)
	defer close(result)
	spy.sendResult = result

	startRecording(t, a, app, mic)
	mic.Emit(make([]int16, 48000*3/2))
	app.Press("id:composer-voice-send")
	app.WaitUntil(5*time.Second, func() bool { return spy.sentCount() == 1 })
	app.Back()
	app.WaitForGone("id:composer-voice", 5*time.Second)
	signOutVoiceApp(a, app)
	result <- context.DeadlineExceeded

	waitForVoiceCleanup(t, app, mic, spy, tr)
}

func TestVoiceLiveTranscriptionStopEditAndSendCaption(t *testing.T) {
	tr := &testLiveTranscriber{liveText: "Meet at tree", finText: "Meet at tree."}
	a, app, mic, spy, _ := startVoiceLiveApp(t, tr, true)

	startRecording(t, a, app, mic)
	app.Find("id:composer-voice-transcript")
	mic.Emit(make([]int16, 48000*3/2))
	app.WaitUntil(5*time.Second, func() bool {
		return app.Exists("id:composer-voice-transcript-text") && app.Find("id:composer-voice-transcript-text").Text == "Meet at tree"
	})

	// Stop recording to review and edit the transcript before sending.
	app.Press("id:composer-voice-stop")
	app.WaitFor("id:composer-voice-transcript-input", 5*time.Second)
	if mic.Capturing() {
		t.Fatal("microphone stayed active after pressing stop")
	}
	app.WaitUntil(5*time.Second, func() bool {
		return a.composer.voiceTranscriptDraft.GetUntracked() == "Meet at tree."
	})

	// Edit the transcript draft before sending.
	app.Type("id:composer-voice-transcript-input", " See you there.")
	app.Settle()

	app.Press("id:composer-voice-send")
	app.WaitForGone("id:composer-voice", 10*time.Second)

	spy.mu.Lock()
	defer spy.mu.Unlock()
	if len(spy.sent) != 1 || spy.caption != "Meet at tree. See you there." {
		t.Fatalf("sent=%d caption=%q, want 1 send with edited caption", len(spy.sent), spy.caption)
	}
	tr.mu.Lock()
	gotCtx := tr.lastReq.ContextTitle
	tr.mu.Unlock()
	if gotCtx != "VoiceRoom" {
		t.Fatalf("ContextTitle = %q, want VoiceRoom", gotCtx)
	}
}

func TestVoiceLiveTranscriptionDirectSendAndAttachToggleOff(t *testing.T) {
	tr := &testLiveTranscriber{liveText: "Hello", finText: "Hello there."}
	a, app, mic, spy, _ := startVoiceLiveApp(t, tr, true)

	// Toggle attach off -> voice message sends without caption.
	startRecording(t, a, app, mic)
	mic.Emit(make([]int16, 48000*3/2))
	app.WaitUntil(5*time.Second, func() bool {
		return app.Exists("id:composer-voice-transcript-text") && app.Find("id:composer-voice-transcript-text").Text == "Hello"
	})
	app.Press("id:composer-voice-attach-toggle")
	app.Settle()
	app.Press("id:composer-voice-send")
	app.WaitForGone("id:composer-voice", 10*time.Second)

	spy.mu.Lock()
	if len(spy.sent) != 1 || spy.caption != "" {
		spy.mu.Unlock()
		t.Fatalf("with attach toggled off: sent=%d caption=%q, want empty caption", len(spy.sent), spy.caption)
	}
	spy.mu.Unlock()

	// Next recording uses default AttachOnSend=true and sends finalized text directly.
	startRecording(t, a, app, mic)
	mic.Emit(make([]int16, 48000*3/2))
	app.WaitUntil(5*time.Second, func() bool { return app.Find("id:composer-voice-time").Text == "0:02" })
	app.Press("id:composer-voice-send")
	app.WaitForGone("id:composer-voice", 10*time.Second)

	spy.mu.Lock()
	defer spy.mu.Unlock()
	if len(spy.sent) != 2 || spy.caption != "Hello there." {
		t.Fatalf("direct send: sent=%d caption=%q, want Hello there.", len(spy.sent), spy.caption)
	}
}

func TestVoiceLiveTranscriptionConvertToText(t *testing.T) {
	tr := &testLiveTranscriber{liveText: "Send as text", finText: "Send as text message."}
	a, app, mic, spy, _ := startVoiceLiveApp(t, tr, true)

	startRecording(t, a, app, mic)
	mic.Emit(make([]int16, 48000*3/2))
	app.WaitFor("id:composer-voice-to-text", 5*time.Second)
	app.Press("id:composer-voice-to-text")
	app.WaitForGone("id:composer-voice", 5*time.Second)

	if spy.sentCount() != 0 {
		t.Fatalf("convert to text sent %d voice messages, want 0", spy.sentCount())
	}
	if got := a.composer.text.GetUntracked(); got != "Send as text message." {
		t.Fatalf("composer text = %q, want Send as text message.", got)
	}
}

func TestVoiceSendDuringConversionKeepsTextReply(t *testing.T) {
	ready := make(chan struct{}, 1)
	defer close(ready)
	tr := &testLiveTranscriber{liveText: "Meet", finText: "Meet at noon.", finReady: ready}
	a, app, mic, spy, _ := startVoiceLiveApp(t, tr, true)
	reply := &state.ReplyRef{EventID: "$parent", Sender: "@alice:example.org"}
	a.composer.replyTo.Set(reply)
	app.Settle()

	startRecording(t, a, app, mic)
	mic.Emit(make([]int16, 48000*3/2))
	app.WaitFor("id:composer-voice-to-text", 5*time.Second)
	app.Press("id:composer-voice-to-text")
	if app.Exists("id:composer-voice-send") {
		size := app.Find("id:composer-voice-send").Frame.Size
		app.Touch("id:composer-voice-send", core.Point{X: size.Width / 2, Y: size.Height / 2}).Lift()
	}
	if got := a.composer.replyTo.GetUntracked(); got == nil || got.EventID != reply.EventID {
		t.Fatal("sending during conversion consumed the text reply target")
	}
	ready <- struct{}{}
	app.WaitForGone("id:composer-voice", 5*time.Second)
	if got := a.composer.text.GetUntracked(); got != tr.finText || spy.sentCount() != 0 {
		t.Fatalf("composer text = %q, sent %d voice messages; want %q and no send", got, spy.sentCount(), tr.finText)
	}
}

func TestVoiceLiveTranscriptionMissingModelDoesNotBlockRecording(t *testing.T) {
	tr := &testLiveTranscriber{
		startErr: &transcription.Error{Kind: transcription.ErrorModelRequired, PackID: "zh", Language: "zh-Hans"},
	}
	a, app, mic, spy, _ := startVoiceLiveApp(t, tr, true)

	startRecording(t, a, app, mic)
	app.Find("id:composer-voice-transcript-error")
	app.Find("id:composer-voice-transcript-settings")

	mic.Emit(make([]int16, 48000*3/2))
	app.WaitUntil(5*time.Second, func() bool { return app.Find("id:composer-voice-time").Text == "0:02" })
	app.Press("id:composer-voice-send")
	app.WaitForGone("id:composer-voice", 10*time.Second)

	spy.mu.Lock()
	defer spy.mu.Unlock()
	if len(spy.sent) != 1 || spy.caption != "" {
		t.Fatalf("missing model send: sent=%d caption=%q, want 1 plain voice send", len(spy.sent), spy.caption)
	}
}
