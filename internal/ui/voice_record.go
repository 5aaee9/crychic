// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"math"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"crychic/internal/matrix/media"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/microphone"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/voicemsg"
)

// voiceSender stores, uploads, and sends a recorded voice message.
type voiceSender interface {
	CreateVoiceFile() (*os.File, error)
	UploadVoice(context.Context, id.RoomID, string, voicemsg.Result, func(media.UploadProgress)) (*media.UploadedMedia, error)
	SendMedia(context.Context, id.RoomID, *media.UploadedMedia, string, bool, matrix.Relation) error
}

// voicePhase is where a composer's voice recording is.
type voicePhase uint8

const (
	voiceIdle voicePhase = iota
	// voiceStarting waits for the microphone.
	voiceStarting
	voiceRecording
	// voiceStopped holds a recording the system or the length limit ended,
	// to send or discard.
	voiceStopped
	voiceSending
)

// voiceView is what the composer shows of its voice recording.
type voiceView struct {
	phase   voicePhase
	elapsed time.Duration
	// levels are the live waveform's bars, from 0 to 1, newest last.
	levels []float32
}

func (v voiceView) active() bool { return v.phase != voiceIdle }

// voiceNow is cs's voice recording as the composer shows it.
func (cs *composerState) voiceNow() voiceView {
	if v := cs.voice.Get(); v != nil {
		return *v
	}
	return voiceView{}
}

func (cs *composerState) voiceUntracked() voiceView {
	if v := cs.voice.GetUntracked(); v != nil {
		return *v
	}
	return voiceView{}
}

func (cs *composerState) setVoice(v voiceView) {
	if !v.active() {
		cs.voice.Set(nil)
		return
	}
	cs.voice.Set(&v)
}

const (
	// minVoiceDuration drops a recording too short to hold a word, as a
	// double press of the microphone button makes.
	minVoiceDuration = time.Second
	// voiceBarFrames is how many 20 ms frames one live waveform bar covers.
	voiceBarFrames = 5
	// voiceBars is the most live waveform bars the composer can show.
	voiceBars = 240
	// voiceRefresh is how often the composer shows a recording's progress.
	voiceRefresh = 50 * time.Millisecond
)

var (
	errVoiceTooShort = errors.New("voice message too short")
)

// voiceRecorder is a recording in progress and the file it writes.
type voiceRecorder struct {
	target composerTarget
	path   string
	enc    *voicemsg.Encoder
	// stopping is set before the app stops the stream, so its end is not
	// taken for the system's.
	stopping atomic.Bool
	stream   *microphone.Stream

	mu sync.Mutex
	// done is set once the recording finished or was removed.
	done   bool
	result *voicemsg.Result
	cancel context.CancelFunc
	rel    matrix.Relation
}

// openVoiceRecorder creates the recording's file with create and starts
// capturing into it from device, the calls' microphone, or the system's
// default when that one is gone. It may wait for the user to answer a
// permission prompt.
func openVoiceRecorder(target composerTarget, create func() (*os.File, error), device string, onSamples func()) (*voiceRecorder, error) {
	file, err := create()
	if err != nil {
		return nil, err
	}
	// The encoder writes beside the path and puts the file there as it
	// finishes.
	path := file.Name()
	_ = file.Close()
	_ = os.Remove(path)
	enc, err := voicemsg.NewEncoder(path)
	if err != nil {
		return nil, err
	}
	rec := &voiceRecorder{target: target, path: path, enc: enc}
	capture := func(samples []int16) {
		if rec.enc.Write(samples) == nil {
			onSamples()
		}
	}
	rec.stream, err = microphone.CaptureFrom(device, voicemsg.SampleRate, capture)
	if errors.Is(err, microphone.ErrNoDevice) && device != "" {
		rec.stream, err = microphone.CaptureFrom("", voicemsg.SampleRate, capture)
	}
	if err != nil {
		rec.remove()
		return nil, err
	}
	return rec, nil
}

// stop ends the capture; samples stop arriving once it returns.
func (r *voiceRecorder) stop() {
	r.stopping.Store(true)
	if r.stream != nil {
		r.stream.Stop()
	}
}

// finish ends the Ogg stream and puts the file at its path, once.
func (r *voiceRecorder) finish() (voicemsg.Result, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.result != nil {
		return *r.result, nil
	}
	if r.done {
		return voicemsg.Result{}, os.ErrClosed
	}
	r.done = true
	res, err := r.enc.Close()
	if err != nil {
		return voicemsg.Result{}, err
	}
	r.result = &res
	return res, nil
}

// remove stops everything the recording runs and deletes its file.
func (r *voiceRecorder) remove() {
	r.stop()
	r.mu.Lock()
	if r.cancel != nil {
		r.cancel()
	}
	if !r.done {
		r.done = true
		r.enc.Abort()
	}
	r.mu.Unlock()
	_ = os.Remove(r.path)
}

// view reads the recording's progress for the composer.
func (r *voiceRecorder) view(phase voicePhase) voiceView {
	frames := r.enc.Levels(nil, voiceBars*voiceBarFrames)
	bars := make([]float32, 0, len(frames)/voiceBarFrames+1)
	for i := len(frames) % voiceBarFrames; i < len(frames); i += voiceBarFrames {
		var peak float32
		for _, l := range frames[i:min(i+voiceBarFrames, len(frames))] {
			peak = max(peak, l)
		}
		bars = append(bars, loudness(peak))
	}
	return voiceView{phase: phase, elapsed: r.enc.Duration(), levels: bars}
}

// loudness maps an RMS level to a bar height from 0 to 1 on a 50 dB scale,
// which shows speech near the middle and silence near the floor.
func loudness(rms float32) float32 {
	if rms <= 0 {
		return 0
	}
	db := 20 * math.Log10(float64(rms))
	return float32(min(max((db+50)/50, 0), 1))
}

// startVoice asks for the microphone and starts recording a voice message
// for cs's room.
func (a *App) startVoice(cx *core.Scope, cs *composerState) {
	target := a.composerTargetOf(cs)
	sender := a.voiceSender()
	if target.Room == "" || sender == nil || cs.voiceUntracked().active() {
		return
	}
	cs.setVoice(voiceView{phase: voiceStarting})
	cx.RequestPermission(core.PermissionMicrophone, func(status core.PermissionStatus) {
		if cs.voiceUntracked().phase != voiceStarting {
			return
		}
		if !status.Allowed() {
			cs.setVoice(voiceView{})
			a.showToast(microphoneErrorText(cx, microphone.ErrDenied))
			return
		}
		var device string
		if a.callPrefs != nil {
			device = a.callPrefs.GetUntracked().InputDevice
		}
		go a.openVoice(cx, cs, target, sender, device)
	})
}

func (a *App) openVoice(cx *core.Scope, cs *composerState, target composerTarget, sender voiceSender, device string) {
	var rec *voiceRecorder
	var posted atomic.Int64
	refresh := func() {
		now := time.Now().UnixNano()
		last := posted.Load()
		if now-last < int64(voiceRefresh) || !posted.CompareAndSwap(last, now) {
			return
		}
		cx.Post(func() {
			if cs.recorder != rec || cs.voiceUntracked().phase != voiceRecording {
				return
			}
			cs.setVoice(rec.view(voiceRecording))
			if rec.enc.Duration() >= voicemsg.MaxDuration {
				rec.stop()
				cs.setVoice(rec.view(voiceStopped))
				a.showToast(locales.ChatVoiceLimit(cx, strconv.Itoa(int(voicemsg.MaxDuration/time.Minute))))
			}
		})
	}
	opened, err := openVoiceRecorder(target, sender.CreateVoiceFile, device, refresh)
	cx.Post(func() {
		if err != nil {
			if cs.voiceUntracked().phase == voiceStarting {
				cs.setVoice(voiceView{})
				a.showErrorToast(err, microphoneErrorText(cx, err))
			}
			return
		}
		if cs.voiceUntracked().phase != voiceStarting || a.composerTargetOf(cs) != target {
			opened.remove()
			return
		}
		rec = opened
		cs.recorder = rec
		cs.setVoice(rec.view(voiceRecording))
		go func() {
			<-rec.stream.Ended()
			if rec.stopping.Load() {
				return
			}
			cx.Post(func() {
				if cs.recorder == rec && cs.voiceUntracked().phase == voiceRecording {
					cs.setVoice(rec.view(voiceStopped))
					a.showToast(locales.ChatVoiceInterrupted(cx))
				}
			})
		}()
	})
}

// leaveVoice ends cs's recording as the composer leaves its room: a
// recording is discarded, while a send in flight goes on without the
// composer.
func (cs *composerState) leaveVoice() {
	if cs.voiceUntracked().phase == voiceSending {
		cs.recorder = nil
		cs.setVoice(voiceView{})
		return
	}
	cs.discardVoice()
}

// yieldVoiceToCall stops every composer's recording so a call joined or
// answered gets the microphone alone; a stopped recording stays to send or
// discard.
func (a *App) yieldVoiceToCall() {
	for _, cs := range []*composerState{a.composer, a.threadComposer} {
		if cs == nil {
			continue
		}
		switch cs.voiceUntracked().phase {
		case voiceStarting:
			cs.setVoice(voiceView{})
		case voiceRecording:
			if rec := cs.recorder; rec != nil {
				rec.stop()
				cs.setVoice(rec.view(voiceStopped))
			}
		}
	}
}

// discardVoice drops cs's recording. An upload in flight is aborted.
func (cs *composerState) discardVoice() {
	if rec := cs.recorder; rec != nil {
		cs.recorder = nil
		go rec.remove()
	}
	cs.setVoice(voiceView{})
}

// sendVoice ends cs's recording and sends it; a failed send keeps it to
// send again.
func (a *App) sendVoice(cx *core.Scope, cs *composerState, onSent func(id.RoomID)) {
	rec := cs.recorder
	v := cs.voiceUntracked()
	if rec == nil || (v.phase != voiceRecording && v.phase != voiceStopped) {
		return
	}
	sender := a.voiceSender()
	if sender == nil {
		return
	}
	rec.stop()
	ctx, cancel := context.WithCancel(context.Background())
	rec.mu.Lock()
	rec.cancel = cancel
	if rec.result == nil {
		rec.rel = cs.relation(cs.replyTo.GetUntracked())
		cs.replyTo.Set(nil)
	}
	rel := rec.rel
	rec.mu.Unlock()
	view := rec.view(voiceSending)
	cs.setVoice(view)
	room := rec.target.Room
	go func() {
		defer cancel()
		res, err := rec.finish()
		if errors.Is(err, voicemsg.ErrEmpty) || err == nil && res.Duration < minVoiceDuration {
			err = errVoiceTooShort
		}
		var media *media.UploadedMedia
		if err == nil {
			media, err = sender.UploadVoice(ctx, room, rec.path, res, nil)
		}
		if err == nil {
			err = sender.SendMedia(ctx, room, media, "", false, rel)
		}
		if err == nil || errors.Is(err, errVoiceTooShort) {
			_ = os.Remove(rec.path)
		}
		// Read before the deferred cancel, which would make every send look aborted.
		aborted := ctx.Err() != nil
		cx.Post(func() {
			current := cs.recorder == rec
			if current && (err == nil || errors.Is(err, errVoiceTooShort)) {
				cs.recorder = nil
				cs.setVoice(voiceView{})
			}
			switch {
			case err == nil:
				if current && onSent != nil {
					onSent(room)
				}
			case errors.Is(err, errVoiceTooShort):
				a.showToast(locales.ChatVoiceTooShort(cx))
			case aborted:
			default:
				// A composer that left the room cannot offer the
				// recording again.
				if current {
					view.phase = voiceStopped
					cs.setVoice(view)
				} else {
					go rec.remove()
				}
				a.showErrorToast(err, locales.ChatSendFailed(cx, formatMatrixError(locales.For(cx), err)))
			}
		})
	}()
}

func (a *App) voiceSender() voiceSender {
	if a.voiceSendHook != nil {
		return a.voiceSendHook
	}
	if a.matrix == nil {
		return nil
	}
	return a.matrix
}

// microphoneErrorText says why recording could not start.
func microphoneErrorText(cx *core.Scope, err error) string {
	switch {
	case errors.Is(err, microphone.ErrDenied), errors.Is(err, microphone.ErrNoUsageDescription):
		return locales.ChatVoiceMicDenied(cx)
	case errors.Is(err, microphone.ErrBusy):
		return locales.ChatVoiceMicBusy(cx)
	case errors.Is(err, microphone.ErrUnsupported), errors.Is(err, microphone.ErrUnavailable), errors.Is(err, microphone.ErrNoDevice):
		return locales.ChatVoiceMicUnavailable(cx)
	}
	return locales.ChatVoiceFailed(cx, formatMatrixError(locales.For(cx), err))
}
