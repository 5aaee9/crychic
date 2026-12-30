// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"context"
	"errors"
	"math"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"crychic/internal/matrix/media"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/microphone"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/mxrich"
	"crychic/internal/state"
	"crychic/internal/transcription"
	"crychic/internal/voicemsg"
)

// voiceSender stores, uploads, and sends a recorded voice message.
type voiceSender interface {
	CreateVoiceFile() (*os.File, error)
	UploadVoice(context.Context, id.RoomID, string, voicemsg.Result, func(media.UploadProgress)) (*media.UploadedMedia, error)
	SendMedia(context.Context, id.RoomID, *media.UploadedMedia, mxrich.Draft, bool, matrix.Relation) error
}

// voicePhase is where a composer's voice recording is.
type voicePhase uint8

const (
	voiceIdle voicePhase = iota
	// voiceStarting waits for the microphone.
	voiceStarting
	voiceRecording
	// voiceStopped holds a recording the user, the system, or the length limit
	// ended, ready to review, edit transcript, convert to text, send, or discard.
	voiceStopped
	voiceSending
)

// voiceView is what the composer shows of its voice recording.
type voiceView struct {
	phase   voicePhase
	elapsed time.Duration
	// levels are the live waveform's bars, from 0 to 1, newest last.
	levels []float32
	// Live transcription state for the recording.
	transcribing      bool
	transcript        string
	transcriptFinal   bool
	transcriptLoading bool
	transcriptErr     error
	attachTranscript  bool
	convertingToText  bool
}

func (v voiceView) active() bool { return v.phase != voiceIdle }

func (v voiceView) canSendOrConvert() bool {
	return (v.phase == voiceRecording || v.phase == voiceStopped) && !v.convertingToText
}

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

func (cs *composerState) resetVoiceTranscriptDraft() {
	cs.voiceTranscriptEdited = false
	if cs.voiceTranscriptDraft != nil {
		cs.voiceTranscriptDraft.Set("")
	}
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
	// voiceLiveFinishTimeout bounds waiting for live ASR to drain trailing audio
	// when sending or converting to text.
	voiceLiveFinishTimeout = 15 * time.Second
)

var (
	errVoiceTooShort = errors.New("voice message too short")
)

type voiceLiveConfig struct {
	session          transcription.LiveSession
	active           bool
	attachTranscript bool
	initErr          error
}

// voiceRecorder is a recording in progress and the file it writes.
type voiceRecorder struct {
	target composerTarget
	path   string
	enc    *voicemsg.Encoder
	// decim and pcm16 belong solely to the microphone capture thread until
	// rec.stop() returns, and afterwards to the single startLiveFinish worker.
	decim *voicemsg.Decimator48To16
	pcm16 []float32
	live  transcription.LiveSession
	// stopping is set before the app stops the stream, so its end is not
	// taken for the system's.
	stopping atomic.Bool
	stream   *microphone.Stream

	mu sync.Mutex
	// done is set once the recording finished or was removed.
	done   bool
	result *voicemsg.Result
	rel    matrix.Relation

	cancelSend context.CancelFunc // UI only, while the send worker owns the recording

	liveActive       bool
	liveText         string
	liveErr          error
	liveFinalized    bool
	liveFinStarted   bool
	liveFinDone      chan struct{}
	liveFinText      string
	liveFinErr       error
	attachTranscript bool
	convertingToText bool
}

// openVoiceRecorder creates the recording's file with create and starts
// capturing into it from device, the calls' microphone, or the system's
// default when that one is gone. It may wait for the user to answer a
// permission prompt.
func openVoiceRecorder(
	target composerTarget,
	create func() (*os.File, error),
	device string,
	liveCfg voiceLiveConfig,
	onSamples func(),
) (*voiceRecorder, error) {
	file, err := create()
	if err != nil {
		if liveCfg.session != nil {
			liveCfg.session.Close()
		}
		return nil, err
	}
	// The encoder writes beside the path and puts the file there as it
	// finishes.
	path := file.Name()
	_ = file.Close()
	_ = os.Remove(path)
	enc, err := voicemsg.NewEncoder(path)
	if err != nil {
		if liveCfg.session != nil {
			liveCfg.session.Close()
		}
		return nil, err
	}
	var decim *voicemsg.Decimator48To16
	if liveCfg.session != nil {
		decim = voicemsg.NewDecimator48To16()
	}
	rec := &voiceRecorder{
		target:           target,
		path:             path,
		enc:              enc,
		decim:            decim,
		live:             liveCfg.session,
		liveActive:       liveCfg.active,
		liveErr:          liveCfg.initErr,
		liveFinalized:    liveCfg.session == nil,
		attachTranscript: liveCfg.attachTranscript,
	}
	capture := func(samples []int16) {
		if rec.live != nil && rec.decim != nil {
			rec.pcm16 = rec.decim.PushInt16(samples, rec.pcm16[:0])
			if len(rec.pcm16) > 0 {
				_ = rec.live.Push(rec.pcm16)
			}
		}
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
	if !r.done {
		r.done = true
		r.enc.Abort()
	}
	r.mu.Unlock()
	if r.live != nil {
		r.live.Close()
	}
	_ = os.Remove(r.path)
}

func (r *voiceRecorder) applyLiveUpdate(u transcription.LiveUpdate) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if u.Text != "" {
		r.liveText = u.Text
		r.liveErr = nil
	}
	if u.Err != nil {
		r.liveErr = u.Err
	}
	if u.Final {
		r.liveFinalized = true
	}
}

func (r *voiceRecorder) toggleAttach() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.attachTranscript = !r.attachTranscript
	return r.attachTranscript
}

func (r *voiceRecorder) attachEnabled() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.liveActive && r.attachTranscript
}

func (r *voiceRecorder) setConverting(on bool) {
	r.mu.Lock()
	r.convertingToText = on
	r.mu.Unlock()
}

// startLiveFinish flushes the decimator tail and finalizes the live ASR
// session once. Call only after r.stop() has returned.
func (r *voiceRecorder) startLiveFinish(onDone func(text string, err error)) {
	r.mu.Lock()
	if !r.liveActive || r.live == nil {
		text, err := r.liveText, r.liveErr
		r.mu.Unlock()
		if onDone != nil {
			onDone(text, err)
		}
		return
	}
	if r.liveFinStarted {
		doneCh := r.liveFinDone
		r.mu.Unlock()
		if onDone != nil && doneCh != nil {
			go func() {
				<-doneCh
				r.mu.Lock()
				text, err := r.liveFinText, r.liveFinErr
				r.mu.Unlock()
				onDone(text, err)
			}()
		}
		return
	}
	r.liveFinStarted = true
	doneCh := make(chan struct{})
	r.liveFinDone = doneCh
	r.mu.Unlock()

	go func() {
		if r.decim != nil {
			r.pcm16 = r.decim.Flush(r.pcm16[:0])
			if len(r.pcm16) > 0 {
				_ = r.live.Push(r.pcm16)
			}
		}
		finCtx, finCancel := context.WithTimeout(context.Background(), voiceLiveFinishTimeout)
		defer finCancel()
		res, err := r.live.Finish(finCtx)

		r.mu.Lock()
		r.liveFinalized = true
		r.liveFinText = strings.TrimSpace(res.Text)
		r.liveFinErr = err
		if r.liveFinText != "" {
			r.liveText = r.liveFinText
			r.liveErr = nil
		} else if err != nil && !errors.Is(err, context.Canceled) {
			r.liveErr = err
		}
		finText, finErr := r.liveFinText, r.liveFinErr
		r.mu.Unlock()
		close(doneCh)
		if onDone != nil {
			onDone(finText, finErr)
		}
	}()
}

// waitLiveFinish ensures live finalization has started and waits for it or ctx.
func (r *voiceRecorder) waitLiveFinish(ctx context.Context) (string, error) {
	r.startLiveFinish(nil)
	r.mu.Lock()
	doneCh := r.liveFinDone
	if doneCh == nil {
		text, err := r.liveText, r.liveErr
		r.mu.Unlock()
		return text, err
	}
	r.mu.Unlock()

	select {
	case <-doneCh:
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.liveFinText, r.liveFinErr
	case <-ctx.Done():
		return "", ctx.Err()
	}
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
	r.mu.Lock()
	v := voiceView{
		phase:             phase,
		elapsed:           r.enc.Duration(),
		levels:            bars,
		transcribing:      r.liveActive,
		transcript:        r.liveText,
		transcriptFinal:   r.liveFinalized,
		transcriptLoading: r.liveActive && r.live != nil && !r.liveFinalized && (phase == voiceStopped || phase == voiceSending),
		transcriptErr:     r.liveErr,
		attachTranscript:  r.attachTranscript,
		convertingToText:  r.convertingToText,
	}
	r.mu.Unlock()
	return v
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

func (a *App) liveTranscriber() transcription.LiveTranscriber {
	if a == nil || a.transcriptionRuntime == nil || a.transcriptionCatalog == nil {
		return nil
	}
	lt, _ := a.transcriptionRuntime.(transcription.LiveTranscriber)
	return lt
}

func (a *App) voiceRoomTitle(roomID id.RoomID) string {
	if a == nil || roomID == "" {
		return ""
	}
	return readRoom(a, roomID, func(r *state.Room) string { return strings.TrimSpace(r.Name) })
}

func voiceComposerContext(cx *core.Scope) context.Context {
	var ctx context.Context
	cx.Run(func() { ctx = cx.Context() })
	return ctx
}

// Post drops callbacks on disposal. Keep cleanup armed until the composer
// accepts the newly opened recording or takes it back for a retry.
func (r *voiceRecorder) offerToComposer(owner context.Context, cx *core.Scope, accept func() bool) {
	stopCleanup := context.AfterFunc(owner, r.remove)
	cx.Post(func() {
		if stopCleanup() && !accept() {
			go r.remove()
		}
	})
}

// startVoice asks for the microphone and starts recording a voice message
// for cs's room.
func (a *App) startVoice(cx *core.Scope, cs *composerState) {
	target := a.composerTargetOf(cs)
	sender := a.voiceSender()
	if target.Room == "" || sender == nil || cs.voiceUntracked().active() {
		return
	}
	cs.resetVoiceTranscriptDraft()
	starting := &voiceView{phase: voiceStarting}
	cs.voice.Set(starting)
	cx.RequestPermission(core.PermissionMicrophone, func(status core.PermissionStatus) {
		if cs.voice.GetUntracked() != starting {
			return
		}
		if !status.Allowed() {
			cs.setVoice(voiceView{})
			a.showToast(microphoneErrorText(cx, microphone.ErrDenied))
			return
		}
		var device string
		if a.callPrefs != nil {
			device, _ = a.deviceChoice(a.callPrefs.GetUntracked())
		}
		var liveOpts *voiceLiveStartOptions
		if a.transcriptionEnabled() {
			if lt := a.liveTranscriber(); lt != nil && a.transcriptionPrefs != nil {
				prefs := a.transcriptionPrefs.GetUntracked()
				liveOpts = &voiceLiveStartOptions{
					transcriber: lt,
					catalog:     a.transcriptionCatalog,
					req: transcription.LiveRequest{
						Language:        prefs.Language,
						PreferredScript: preferredTranscriptionScript(cx),
						ContextTitle:    a.voiceRoomTitle(target.Room),
						LowCPU:          runtime.GOOS == "android" || runtime.GOOS == "ios",
					},
					attachTranscript: prefs.AttachOnSend,
				}
			}
		}
		go a.openVoice(voiceComposerContext(cx), cx, cs, starting, target, sender, device, liveOpts)
	})
}

type voiceLiveStartOptions struct {
	transcriber      transcription.LiveTranscriber
	catalog          *transcription.Catalog
	req              transcription.LiveRequest
	attachTranscript bool
}

func (a *App) openVoice(
	owner context.Context,
	cx *core.Scope,
	cs *composerState,
	starting *voiceView,
	target composerTarget,
	sender voiceSender,
	device string,
	liveOpts *voiceLiveStartOptions,
) {
	var rec *voiceRecorder
	var recMu sync.Mutex
	var posted atomic.Int64
	refresh := func() {
		now := time.Now().UnixNano()
		last := posted.Load()
		if now-last < int64(voiceRefresh) || !posted.CompareAndSwap(last, now) {
			return
		}
		cx.Post(func() {
			recMu.Lock()
			curRec := rec
			recMu.Unlock()
			if curRec == nil || cs.recorder != curRec || cs.voiceUntracked().phase != voiceRecording {
				return
			}
			cs.setVoice(curRec.view(voiceRecording))
			if curRec.enc.Duration() >= voicemsg.MaxDuration {
				curRec.stop()
				cs.setVoice(curRec.view(voiceStopped))
				a.finishVoiceTranscript(cx, cs, curRec)
				a.showToast(locales.ChatVoiceLimit(cx, strconv.Itoa(int(voicemsg.MaxDuration/time.Minute))))
			}
		})
	}

	var liveCfg voiceLiveConfig
	if liveOpts != nil {
		liveCfg.active = true
		liveCfg.attachTranscript = liveOpts.attachTranscript
		req := liveOpts.req
		req.OnUpdate = func(u transcription.LiveUpdate) {
			cx.Post(func() {
				recMu.Lock()
				curRec := rec
				recMu.Unlock()
				if curRec == nil || cs.recorder != curRec {
					return
				}
				curRec.applyLiveUpdate(u)
				if !cs.voiceTranscriptEdited && u.Text != "" && cs.voiceTranscriptDraft != nil {
					cs.voiceTranscriptDraft.Set(u.Text)
				}
				if p := cs.voiceUntracked().phase; p != voiceIdle {
					cs.setVoice(curRec.view(p))
				}
			})
		}
		sess, err := liveOpts.transcriber.StartLive(context.Background(), liveOpts.catalog, req)
		if err != nil {
			liveCfg.initErr = err
		} else {
			liveCfg.session = sess
		}
	}

	opened, err := openVoiceRecorder(target, sender.CreateVoiceFile, device, liveCfg, refresh)
	if err != nil {
		cx.Post(func() {
			if cs.voice.GetUntracked() == starting {
				cs.setVoice(voiceView{})
				a.showErrorToast(err, microphoneErrorText(cx, err))
			}
		})
		return
	}
	opened.offerToComposer(owner, cx, func() bool {
		if cs.voice.GetUntracked() != starting || a.composerTargetOf(cs) != target {
			return false
		}
		recMu.Lock()
		rec = opened
		recMu.Unlock()
		cs.recorder = opened
		cs.setVoice(opened.view(voiceRecording))
		go func() {
			<-opened.stream.Ended()
			if opened.stopping.Load() {
				return
			}
			cx.Post(func() {
				if cs.recorder == opened && cs.voiceUntracked().phase == voiceRecording {
					cs.setVoice(opened.view(voiceStopped))
					a.finishVoiceTranscript(cx, cs, opened)
					a.showToast(locales.ChatVoiceInterrupted(cx))
				}
			})
		}()
		return true
	})
}

func (a *App) finishVoiceTranscript(cx *core.Scope, cs *composerState, rec *voiceRecorder) {
	if rec == nil || !rec.liveActive {
		return
	}
	rec.startLiveFinish(func(text string, _ error) {
		cx.Post(func() {
			if cs.recorder != rec {
				return
			}
			if !cs.voiceTranscriptEdited && text != "" && cs.voiceTranscriptDraft != nil {
				cs.voiceTranscriptDraft.Set(text)
			}
			if p := cs.voiceUntracked().phase; p != voiceIdle {
				cs.setVoice(rec.view(p))
			}
		})
	})
}

// stopVoice ends active microphone capture and keeps the recording in
// voiceStopped so the user can review or edit the transcript before sending.
func (a *App) stopVoice(cx *core.Scope, cs *composerState) {
	rec := cs.recorder
	if rec == nil || cs.voiceUntracked().phase != voiceRecording {
		return
	}
	rec.stop()
	cs.setVoice(rec.view(voiceStopped))
	a.finishVoiceTranscript(cx, cs, rec)
}

// toggleVoiceAttachTranscript flips whether sending the current voice recording
// includes its transcript as a Matrix media caption.
func (a *App) toggleVoiceAttachTranscript(cs *composerState) {
	rec := cs.recorder
	v := cs.voiceUntracked()
	if rec == nil || (v.phase != voiceRecording && v.phase != voiceStopped) {
		return
	}
	rec.toggleAttach()
	cs.setVoice(rec.view(v.phase))
}

// convertVoiceToText stops the voice recording, discards the audio, and places
// the transcript into the composer's text input for editing or sending as text.
func (a *App) convertVoiceToText(cx *core.Scope, cs *composerState) {
	rec := cs.recorder
	v := cs.voiceUntracked()
	if rec == nil || !v.canSendOrConvert() {
		return
	}
	applyText := func(text string) {
		cs.discardVoice()
		cs.text.Set(text)
		cs.focusEditor()
	}

	if v.phase == voiceStopped && (v.transcriptFinal || cs.voiceTranscriptEdited) {
		var draft string
		if cs.voiceTranscriptDraft != nil {
			draft = strings.TrimSpace(cs.voiceTranscriptDraft.GetUntracked())
		}
		text := cmp.Or(draft, strings.TrimSpace(v.transcript))
		if text == "" {
			return
		}
		applyText(text)
		return
	}

	rec.stop()
	rec.setConverting(true)
	cs.setVoice(rec.view(voiceStopped))
	go func() {
		finCtx, finCancel := context.WithTimeout(context.Background(), voiceLiveFinishTimeout)
		defer finCancel()
		finText, finErr := rec.waitLiveFinish(finCtx)
		cx.Post(func() {
			if cs.recorder != rec {
				return
			}
			rec.setConverting(false)
			var draft string
			if cs.voiceTranscriptDraft != nil {
				draft = strings.TrimSpace(cs.voiceTranscriptDraft.GetUntracked())
			}
			var text string
			if cs.voiceTranscriptEdited {
				text = draft
			} else {
				text = cmp.Or(strings.TrimSpace(finText), draft, strings.TrimSpace(rec.view(voiceStopped).transcript))
			}
			if text == "" {
				cs.setVoice(rec.view(voiceStopped))
				if finErr != nil && !errors.Is(finErr, context.Canceled) {
					a.showToast(a.transcriptionError(cx, finErr))
				}
				return
			}
			applyText(text)
		})
	}()
}

// leaveVoice ends cs's recording as the composer leaves its room: a
// recording is discarded, while a send in flight goes on without the
// composer.
func (cs *composerState) leaveVoice() {
	if cs.voiceUntracked().phase == voiceSending {
		cs.recorder = nil
		cs.resetVoiceTranscriptDraft()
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
			cs.resetVoiceTranscriptDraft()
			cs.setVoice(voiceView{})
		case voiceRecording:
			if rec := cs.recorder; rec != nil {
				rec.stop()
				cs.setVoice(rec.view(voiceStopped))
				if a.rootCx != nil {
					a.finishVoiceTranscript(a.rootCx, cs, rec)
				}
			}
		}
	}
}

// discardVoice drops cs's recording. An upload in flight is aborted.
func (cs *composerState) discardVoice() {
	if rec := cs.recorder; rec != nil {
		cs.recorder = nil
		if rec.cancelSend != nil {
			rec.cancelSend()
		} else {
			go rec.remove()
		}
	}
	cs.resetVoiceTranscriptDraft()
	cs.setVoice(voiceView{})
}

// sendVoice ends cs's recording and sends it; a failed send keeps it to
// send again.
func (a *App) sendVoice(cx *core.Scope, cs *composerState, onSent func(id.RoomID)) {
	rec := cs.recorder
	v := cs.voiceUntracked()
	if rec == nil || !v.canSendOrConvert() {
		return
	}
	sender := a.voiceSender()
	if sender == nil {
		return
	}
	rec.stop()
	attach := rec.attachEnabled()
	edited := cs.voiceTranscriptEdited
	var draft string
	if cs.voiceTranscriptDraft != nil {
		draft = strings.TrimSpace(cs.voiceTranscriptDraft.GetUntracked())
	}

	owner := voiceComposerContext(cx)
	ctx, cancel := context.WithCancel(context.Background())
	rec.cancelSend = cancel
	rec.mu.Lock()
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

		// Finalize live transcript in parallel with upload when attaching.
		var finCh chan string
		if err == nil && attach && !edited && rec.live != nil {
			finCh = make(chan string, 1)
			go func() {
				finCtx, finCancel := context.WithTimeout(ctx, voiceLiveFinishTimeout)
				defer finCancel()
				text, _ := rec.waitLiveFinish(finCtx)
				finCh <- strings.TrimSpace(text)
			}()
		}

		var uploaded *media.UploadedMedia
		if err == nil {
			uploaded, err = sender.UploadVoice(ctx, room, rec.path, res, nil)
		}
		caption := ""
		if err == nil && attach {
			if edited {
				caption = draft
			} else if finCh != nil {
				caption = cmp.Or(<-finCh, draft)
			} else {
				caption = cmp.Or(draft, strings.TrimSpace(rec.view(voiceSending).transcript))
			}
		}
		if err == nil {
			err = sender.SendMedia(ctx, room, uploaded, mxrich.MarkdownDraft(caption), false, rel)
		}
		tooShort := errors.Is(err, errVoiceTooShort)
		if err != nil && !tooShort && ctx.Err() == nil {
			rec.offerToComposer(owner, cx, func() bool {
				current := cs.recorder == rec
				if current {
					rec.cancelSend = nil
					cs.setVoice(rec.view(voiceStopped))
				}
				a.showErrorToast(err, locales.ChatSendFailed(cx, formatMatrixError(locales.For(cx), err)))
				return current
			})
			return
		}
		rec.remove()
		cx.Post(func() {
			current := cs.recorder == rec
			if current {
				cs.recorder = nil
				cs.resetVoiceTranscriptDraft()
				cs.setVoice(voiceView{})
			}
			if tooShort {
				a.showToast(locales.ChatVoiceTooShort(cx))
			} else if err == nil && current && onSent != nil {
				onSent(room)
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
