// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package transcription

import (
	"context"
	"errors"
	"strings"
	"sync"

	"crychic/internal/transcription/tinyasr"
	"crychic/internal/voicemsg"
)

const (
	// liveLIDMinSamples is how much 16 kHz audio auto-detect gathers before
	// running the first TinyLID probe (~2 s).
	liveLIDMinSamples = 2 * voicemsg.TranscriptionSampleRate
	// liveLIDRetrySamples spaces follow-up TinyLID probes while waiting for
	// speech after leading silence (~1 s).
	liveLIDRetrySamples = voicemsg.TranscriptionSampleRate
	// liveReplayChunkSamples bounds each chunk replayed into a newly opened
	// session after TinyLID finishes (~0.5 s).
	liveReplayChunkSamples = voicemsg.TranscriptionSampleRate / 2
	// liveMaxSamples matches voicemsg.MaxDuration at 16 kHz.
	liveMaxSamples = int(voicemsg.MaxDuration/1e9) * voicemsg.TranscriptionSampleRate
)

// ErrLiveClosed is returned when pushing to a live session that has already
// begun finishing or been closed.
var ErrLiveClosed = errors.New("transcription: live session closed")

// LiveRequest configures a real-time microphone transcription session.
type LiveRequest struct {
	Language           string // empty for automatic spoken language detection
	PreferredScript    string // e.g. "zh-Hans" or "zh-Hant" when auto-detect resolves "zh"
	ContextTitle       string
	ContextDescription string
	ContextCaption     string
	Beam               uint32
	LowCPU             bool
	OnUpdate           func(LiveUpdate)
}

// LiveUpdate reports live transcript progress during recording.
type LiveUpdate struct {
	Text          string
	CommittedText string
	PartialText   string
	Language      string
	Detected      bool
	PackID        string
	Final         bool
	Err           error
}

// LiveSession accepts 16 kHz mono float32 PCM chunks during recording and
// finalizes into a Result when Finish is called.
type LiveSession interface {
	Push(pcm []float32) error
	Finish(ctx context.Context) (Result, error)
	Close()
}

// LiveTranscriber starts live streaming transcription sessions. *Runtime implements it.
type LiveTranscriber interface {
	StartLive(ctx context.Context, catalog *Catalog, req LiveRequest) (LiveSession, error)
}

type runtimeLiveSession struct {
	rt      *Runtime
	catalog *Catalog
	req     LiveRequest

	// Fixed pack/language resolved up front, or empty when auto-detecting via TinyLID.
	fixedPack PackSpec
	fixedLang string

	ctx    context.Context
	cancel context.CancelFunc

	mu        sync.Mutex
	pending   []float32
	total     int
	finishing bool
	closed    bool

	wake chan struct{}
	done chan struct{}

	result Result
	err    error
}

// StartLive starts a non-blocking streaming transcription session fed by 16 kHz
// mono float32 PCM chunks via Push.
func (r *Runtime) StartLive(ctx context.Context, catalog *Catalog, req LiveRequest) (LiveSession, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r == nil || catalog == nil {
		return nil, &Error{Kind: ErrorUnavailable, Err: errors.New("transcription runtime not configured")}
	}

	var fixedPack PackSpec
	var fixedLang string
	if strings.TrimSpace(req.Language) != "" {
		pack, canonical, installed, ok := catalog.ResolveLanguage(req.Language, req.PreferredScript)
		if !ok {
			return nil, &Error{Kind: ErrorUnsupportedLanguage, Language: req.Language}
		}
		if !installed {
			return nil, &Error{Kind: ErrorModelRequired, PackID: pack.ID, Language: canonical}
		}
		fixedPack = pack
		fixedLang = canonical
	} else {
		installedPacks := catalog.InstalledPacks()
		if len(installedPacks) == 0 {
			suggestedPack, suggestedLang := defaultSuggestedPack(catalog, req.PreferredScript)
			return nil, &Error{Kind: ErrorModelRequired, PackID: suggestedPack, Language: suggestedLang}
		}
		if !catalog.IsLIDReady() {
			if len(installedPacks) == 1 && len(installedPacks[0].Languages) == 1 {
				fixedPack = installedPacks[0]
				fixedLang = installedPacks[0].Languages[0]
			} else {
				return nil, &Error{Kind: ErrorModelRequired, PackID: installedPacks[0].ID, Language: installedPacks[0].Languages[0]}
			}
		}
	}

	liveCtx, cancel := context.WithCancel(context.Background())
	s := &runtimeLiveSession{
		rt:        r,
		catalog:   catalog,
		req:       req,
		fixedPack: fixedPack,
		fixedLang: fixedLang,
		ctx:       liveCtx,
		cancel:    cancel,
		wake:      make(chan struct{}, 1),
		done:      make(chan struct{}),
	}
	go s.run()
	return s, nil
}

func (s *runtimeLiveSession) Push(pcm []float32) error {
	if len(pcm) == 0 {
		return nil
	}
	s.mu.Lock()
	if s.closed || s.finishing {
		s.mu.Unlock()
		return ErrLiveClosed
	}
	if rem := liveMaxSamples - s.total; rem <= 0 {
		s.mu.Unlock()
		return nil
	} else if len(pcm) > rem {
		pcm = pcm[:rem]
	}
	s.total += len(pcm)
	s.pending = append(s.pending, pcm...)
	s.mu.Unlock()
	s.signal()
	return nil
}

func (s *runtimeLiveSession) Finish(ctx context.Context) (Result, error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return Result{}, context.Canceled
	}
	s.finishing = true
	s.mu.Unlock()
	s.signal()

	select {
	case <-s.done:
		return cloneResult(s.result), s.err
	case <-ctx.Done():
		s.Close()
		return Result{}, ctx.Err()
	}
}

func (s *runtimeLiveSession) Close() {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		s.pending = nil
	}
	s.mu.Unlock()
	s.cancel()
	s.signal()
}

func (s *runtimeLiveSession) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *runtimeLiveSession) run() {
	defer close(s.done)
	defer s.cancel()

	var (
		asrInst      *managedASR
		sess         asrSessionBackend
		packID       string
		lang         string
		detected     bool
		committed    []Word
		partial      []Word
		lastText     string
		prefixBuf    []float32
		lastProbeLen int
		fatalErr     error
	)
	defer func() {
		if sess != nil {
			sess.Close()
		}
		if asrInst != nil {
			s.rt.releaseASR(asrInst)
		}
	}()

	emit := func(final bool, err error) {
		if s.req.OnUpdate == nil || s.ctx.Err() != nil {
			return
		}
		committedText := tinyasr.FormatWords(committed)
		partialText := tinyasr.FormatWords(partial)
		fullText := tinyasr.FormatSessionWords(committed, partial)
		s.req.OnUpdate(LiveUpdate{
			Text:          fullText,
			CommittedText: committedText,
			PartialText:   partialText,
			Language:      lang,
			Detected:      detected,
			PackID:        packID,
			Final:         final,
			Err:           err,
		})
	}

	openSession := func(pack PackSpec, canonical string, isDetected bool) error {
		inst, err := s.rt.acquireASR(s.catalog, pack)
		if err != nil {
			return err
		}
		sh, err := openLiveSession(inst.backend, canonical, s.req)
		if err != nil {
			s.rt.releaseASR(inst)
			return err
		}
		asrInst = inst
		sess = sh
		packID = pack.ID
		lang = canonical
		detected = isDetected
		return nil
	}

	pushToSession := func(chunk []float32) error {
		if len(chunk) == 0 || sess == nil {
			return nil
		}
		events, err := sess.Push(chunk)
		if err != nil {
			return &Error{Kind: ErrorFailed, PackID: packID, Language: lang, Err: err}
		}
		if tinyasr.ApplySessionEvents(&committed, &partial, events) {
			full := tinyasr.FormatSessionWords(committed, partial)
			if full != lastText {
				lastText = full
				emit(false, nil)
			}
		}
		return nil
	}

	startDetected := func(finalAttempt bool) error {
		if len(prefixBuf) == 0 {
			if finalAttempt {
				return &Error{Kind: ErrorNoSpeech}
			}
			return nil
		}
		probe := prefixBuf
		if len(probe) > lidMaxSamples {
			probe = probe[len(probe)-lidMaxSamples:]
		}
		detLang, err := s.rt.detectLanguage(s.ctx, s.catalog, probe)
		if err != nil {
			var trErr *Error
			if !finalAttempt && errors.As(err, &trErr) && trErr.Kind == ErrorNoSpeech {
				lastProbeLen = len(prefixBuf)
				// Bound retained silence while waiting for speech.
				if len(prefixBuf) > lidMaxSamples {
					prefixBuf = append(prefixBuf[:0], prefixBuf[len(prefixBuf)-lidMaxSamples:]...)
					lastProbeLen = len(prefixBuf)
				}
				return nil
			}
			return err
		}
		pack, canonical, installed, ok := s.catalog.ResolveLanguage(detLang, s.req.PreferredScript)
		if !ok {
			return &Error{Kind: ErrorUnsupportedLanguage, Language: detLang}
		}
		if !installed {
			return &Error{Kind: ErrorModelRequired, PackID: pack.ID, Language: canonical}
		}
		if err := openSession(pack, canonical, true); err != nil {
			return err
		}
		for len(prefixBuf) > 0 {
			if err := s.ctx.Err(); err != nil {
				return err
			}
			n := min(liveReplayChunkSamples, len(prefixBuf))
			if err := pushToSession(prefixBuf[:n]); err != nil {
				return err
			}
			prefixBuf = prefixBuf[n:]
		}
		prefixBuf = nil
		return nil
	}

	// Open fixed-language session eagerly so model loading overlaps with speech.
	if s.fixedLang != "" {
		if err := openSession(s.fixedPack, s.fixedLang, false); err != nil {
			fatalErr = err
			emit(true, err)
		}
	}

	for {
		s.mu.Lock()
		closed := s.closed
		finishing := s.finishing
		var chunk []float32
		if len(s.pending) > 0 {
			chunk = s.pending
			s.pending = nil
		}
		s.mu.Unlock()

		if closed || s.ctx.Err() != nil {
			s.err = context.Canceled
			return
		}

		if len(chunk) > 0 && fatalErr == nil {
			voicemsg.SanitizePCM(chunk)
			if sess != nil {
				if err := pushToSession(chunk); err != nil {
					fatalErr = err
					emit(true, err)
				}
			} else {
				prefixBuf = append(prefixBuf, chunk...)
				if len(prefixBuf) >= liveLIDMinSamples && (lastProbeLen == 0 || len(prefixBuf)-lastProbeLen >= liveLIDRetrySamples) {
					if err := startDetected(false); err != nil {
						fatalErr = err
						emit(true, err)
					}
				}
			}
			continue
		}

		if finishing {
			if fatalErr != nil {
				s.err = fatalErr
				return
			}
			if sess == nil {
				if err := startDetected(true); err != nil {
					s.err = err
					emit(true, err)
					return
				}
			}
			if sess == nil {
				s.err = &Error{Kind: ErrorNoSpeech}
				emit(true, s.err)
				return
			}
			events, err := sess.Finish()
			if err != nil {
				s.err = &Error{Kind: ErrorFailed, PackID: packID, Language: lang, Err: err}
				emit(true, s.err)
				return
			}
			tinyasr.ApplySessionEvents(&committed, &partial, events)
			finalWords := committed
			if len(partial) > 0 {
				finalWords = append(append([]Word(nil), committed...), partial...)
			}
			res, err := finalizeResult(finalWords, packID, lang, detected)
			if err != nil {
				s.err = err
				emit(true, err)
				return
			}
			committed = res.Words
			partial = nil
			s.result = res
			emit(true, nil)
			return
		}

		select {
		case <-s.wake:
		case <-s.ctx.Done():
			s.err = context.Canceled
			return
		}
	}
}

func openLiveSession(model asrModelBackend, lang string, req LiveRequest) (asrSessionBackend, error) {
	sh, err := model.NewSession(lang, req.Beam, req.LowCPU)
	if err != nil || sh == nil {
		return nil, &Error{Kind: ErrorFailed, Language: lang, Err: err}
	}
	if req.ContextTitle != "" || req.ContextDescription != "" || req.ContextCaption != "" {
		sh.SetContext(req.ContextTitle, req.ContextDescription, req.ContextCaption, 0)
	}
	return sh, nil
}
