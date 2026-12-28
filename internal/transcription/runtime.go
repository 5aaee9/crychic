// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package transcription

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync"
	"time"

	"crychic/internal/memstat"
	"crychic/internal/transcription/tinyasr"
	"crychic/internal/voicemsg"
)

const (
	defaultIdleTimeout = 2 * time.Minute
	lidMaxSamples      = 30 * voicemsg.TranscriptionSampleRate
)

// ErrRuntimeClosed is returned when transcribing on a closed Runtime.
var ErrRuntimeClosed = errors.New("transcription: runtime closed")

type asrFileBackend interface {
	SetContext(title, description, caption string, score float32)
	Push(pcm []float32)
	Finish()
	Language() string
	Next() ([]tinyasr.Word, bool, error)
	Close()
}

type asrSessionBackend interface {
	SetContext(title, description, caption string, score float32)
	Push(pcm []float32) ([]tinyasr.SessionEvent, error)
	Finish() ([]tinyasr.SessionEvent, error)
	Language() string
	Close()
}

type asrModelBackend interface {
	SetThreads(threads int)
	SetParagraphModel(paraPath string) error
	NewFile(lang string, beam uint32) (asrFileBackend, error)
	NewSession(lang string, beam uint32, lowCPU bool) (asrSessionBackend, error)
	Close()
}

type lidModelBackend interface {
	SetThreads(threads int)
	Detect(pcm []float32, candidates []string) (string, float32, bool, error)
	Close()
}

type nativeASRModel struct {
	m *tinyasr.Model
}

func (n *nativeASRModel) SetThreads(threads int) { n.m.SetThreads(threads) }
func (n *nativeASRModel) SetParagraphModel(paraPath string) error {
	return n.m.SetParagraphModel(paraPath)
}
func (n *nativeASRModel) Close() { n.m.Close() }
func (n *nativeASRModel) NewFile(lang string, beam uint32) (asrFileBackend, error) {
	return n.m.NewFile(lang, beam)
}
func (n *nativeASRModel) NewSession(lang string, beam uint32, lowCPU bool) (asrSessionBackend, error) {
	return n.m.NewSession(lang, beam, lowCPU)
}

// RuntimeConfig configures the lazy in-process TinyASR Runtime.
type RuntimeConfig struct {
	IdleTimeout time.Duration
	Threads     int

	loadASR      func(asrPath, vadPath string) (asrModelBackend, error)
	loadLID      func(lidPath, vadPath string) (lidModelBackend, error)
	decodeStream func(ctx context.Context, path string, maxDuration time.Duration, consume func([]float32) error) error
	onIdleUnload func()
}

type managedASR struct {
	packID   string
	backend  asrModelBackend
	inFlight int
	retired  bool
}

type managedLID struct {
	backend  lidModelBackend
	inFlight int
	retired  bool
}

// Runtime manages lazily loaded TinyASR and TinyLID models with reference-
// counted in-flight protection, idle unloading, and safe reset on model changes.
type Runtime struct {
	idleTimeout  time.Duration
	threads      int
	loadASR      func(asrPath, vadPath string) (asrModelBackend, error)
	loadLID      func(lidPath, vadPath string) (lidModelBackend, error)
	decodeStream func(ctx context.Context, path string, maxDuration time.Duration, consume func([]float32) error) error
	onIdleUnload func()

	mu        sync.Mutex
	closed    bool
	asr       *managedASR
	lid       *managedLID
	idleTimer *time.Timer
	wg        sync.WaitGroup
}

// NewRuntime creates a lazily loaded TinyASR Runtime.
func NewRuntime(cfg RuntimeConfig) *Runtime {
	threads := cfg.Threads
	if threads <= 0 {
		threads = defaultThreads(runtime.GOOS, runtime.NumCPU())
	}
	idleTimeout := cfg.IdleTimeout
	if idleTimeout == 0 {
		idleTimeout = defaultIdleTimeout
	}
	loadASR := cfg.loadASR
	if loadASR == nil {
		loadASR = func(asrPath, vadPath string) (asrModelBackend, error) {
			m, err := tinyasr.LoadModel(asrPath, vadPath)
			if err != nil {
				return nil, err
			}
			return &nativeASRModel{m: m}, nil
		}
	}
	loadLID := cfg.loadLID
	if loadLID == nil {
		loadLID = func(lidPath, vadPath string) (lidModelBackend, error) {
			return tinyasr.LoadLID(lidPath, vadPath)
		}
	}
	decodeStream := cfg.decodeStream
	if decodeStream == nil {
		decodeStream = voicemsg.DecodePCM16kStream
	}
	onIdleUnload := cfg.onIdleUnload
	if onIdleUnload == nil {
		onIdleUnload = func() { memstat.Reclaim() }
	}
	return &Runtime{
		idleTimeout:  idleTimeout,
		threads:      threads,
		loadASR:      loadASR,
		loadLID:      loadLID,
		decodeStream: decodeStream,
		onIdleUnload: onIdleUnload,
	}
}

func defaultThreads(goos string, cpus int) int {
	maxT := 4
	if goos == "android" {
		maxT = 2
	}
	return min(maxT, max(1, cpus/2))
}

// Loaded reports whether any native model is currently loaded in memory.
func (r *Runtime) Loaded() bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.asr != nil || r.lid != nil
}

// Reset detaches loaded models so installed/removed files take effect on the
// next transcription. In-flight calls finish safely before handles are freed.
func (r *Runtime) Reset() {
	if r == nil {
		return
	}
	var closeASR asrModelBackend
	var closeLID lidModelBackend

	r.mu.Lock()
	r.stopIdleTimerLocked()
	if r.asr != nil {
		inst := r.asr
		r.asr = nil
		inst.retired = true
		if inst.inFlight == 0 {
			closeASR = inst.backend
		}
	}
	if r.lid != nil {
		inst := r.lid
		r.lid = nil
		inst.retired = true
		if inst.inFlight == 0 {
			closeLID = inst.backend
		}
	}
	r.mu.Unlock()

	if closeASR != nil {
		closeASR.Close()
	}
	if closeLID != nil {
		closeLID.Close()
	}
	if closeASR != nil || closeLID != nil {
		r.onIdleUnload()
	}
}

// Close stops new transcriptions, waits for in-flight work, and frees models.
func (r *Runtime) Close() {
	if r == nil {
		return
	}
	var closeASR asrModelBackend
	var closeLID lidModelBackend

	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		r.wg.Wait()
		return
	}
	r.closed = true
	r.stopIdleTimerLocked()
	if r.asr != nil {
		inst := r.asr
		r.asr = nil
		inst.retired = true
		if inst.inFlight == 0 {
			closeASR = inst.backend
		}
	}
	if r.lid != nil {
		inst := r.lid
		r.lid = nil
		inst.retired = true
		if inst.inFlight == 0 {
			closeLID = inst.backend
		}
	}
	r.mu.Unlock()

	if closeASR != nil {
		closeASR.Close()
	}
	if closeLID != nil {
		closeLID.Close()
	}
	r.wg.Wait()
}

// TranscribeFile decodes req.AudioPath, optionally detects the spoken language
// with TinyLID, and transcribes it incrementally with TinyASR.
func (r *Runtime) TranscribeFile(ctx context.Context, catalog *Catalog, req Request) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if r == nil || catalog == nil {
		return Result{}, &Error{Kind: ErrorUnavailable, Err: errors.New("transcription runtime not configured")}
	}
	if req.AudioPath == "" {
		return Result{}, &Error{Kind: ErrorInvalidRequest, Err: errors.New("audio path is required")}
	}

	if strings.TrimSpace(req.Language) != "" {
		pack, canonical, installed, ok := catalog.ResolveLanguage(req.Language, req.PreferredScript)
		if !ok {
			return Result{}, &Error{Kind: ErrorUnsupportedLanguage, Language: req.Language}
		}
		if !installed {
			return Result{}, &Error{Kind: ErrorModelRequired, PackID: pack.ID, Language: canonical}
		}
		return r.runWithPack(ctx, catalog, pack, canonical, false, req)
	}

	installedPacks := catalog.InstalledPacks()
	if len(installedPacks) == 0 {
		suggestedPack, suggestedLang := defaultSuggestedPack(catalog, req.PreferredScript)
		return Result{}, &Error{Kind: ErrorModelRequired, PackID: suggestedPack, Language: suggestedLang}
	}
	if !catalog.IsLIDReady() {
		if len(installedPacks) == 1 && len(installedPacks[0].Languages) == 1 {
			return r.runWithPack(ctx, catalog, installedPacks[0], installedPacks[0].Languages[0], false, req)
		}
		return Result{}, &Error{Kind: ErrorModelRequired, PackID: installedPacks[0].ID, Language: installedPacks[0].Languages[0]}
	}

	var (
		prefixBuf    []float32
		resolvedPack PackSpec
		resolvedLang string
		asrInst      *managedASR
		fileSession  asrFileBackend
		words        []Word
		errResolve   error
	)
	defer func() {
		if fileSession != nil {
			fileSession.Close()
		}
		if asrInst != nil {
			r.releaseASR(asrInst)
		}
	}()

	startASR := func() (asrFileBackend, error) {
		detected, err := r.detectLanguage(ctx, catalog, prefixBuf)
		if err != nil {
			return nil, err
		}
		pack, canonical, installed, ok := catalog.ResolveLanguage(detected, req.PreferredScript)
		if !ok {
			return nil, &Error{Kind: ErrorUnsupportedLanguage, Language: detected}
		}
		if !installed {
			return nil, &Error{Kind: ErrorModelRequired, PackID: pack.ID, Language: canonical}
		}
		inst, err := r.acquireASR(catalog, pack)
		if err != nil {
			return nil, err
		}
		fs, err := openFileSession(inst.backend, canonical, req)
		if err != nil {
			r.releaseASR(inst)
			return nil, err
		}
		resolvedPack = pack
		resolvedLang = canonical
		asrInst = inst
		fileSession = fs

		const sliceLen = voicemsg.TranscriptionSampleRate
		for len(prefixBuf) > 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			n := min(sliceLen, len(prefixBuf))
			fs.Push(prefixBuf[:n])
			prefixBuf = prefixBuf[n:]
			if err := drainSegments(ctx, fs, resolvedPack.ID, resolvedLang, true, &words, req.OnUpdate); err != nil {
				return nil, err
			}
		}
		prefixBuf = nil
		return fs, nil
	}

	err := r.decodeStream(ctx, req.AudioPath, 0, func(chunk []float32) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if fileSession == nil {
			prefixBuf = append(prefixBuf, chunk...)
			if len(prefixBuf) >= lidMaxSamples {
				fs, err := startASR()
				if err != nil {
					errResolve = err
					return err
				}
				fileSession = fs
			}
			return nil
		}
		fileSession.Push(chunk)
		return drainSegments(ctx, fileSession, resolvedPack.ID, resolvedLang, true, &words, req.OnUpdate)
	})
	if err != nil {
		if errResolve != nil {
			return Result{}, errResolve
		}
		return Result{}, mapDecodeError(err)
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if fileSession == nil {
		fs, err := startASR()
		if err != nil {
			return Result{}, err
		}
		fileSession = fs
	}
	fileSession.Finish()
	if err := drainSegments(ctx, fileSession, resolvedPack.ID, resolvedLang, true, &words, req.OnUpdate); err != nil {
		return Result{}, err
	}
	return finalizeResult(words, resolvedPack.ID, resolvedLang, true)
}

func (r *Runtime) runWithPack(
	ctx context.Context,
	catalog *Catalog,
	pack PackSpec,
	lang string,
	detected bool,
	req Request,
) (Result, error) {
	inst, err := r.acquireASR(catalog, pack)
	if err != nil {
		return Result{}, err
	}
	defer r.releaseASR(inst)

	fs, err := openFileSession(inst.backend, lang, req)
	if err != nil {
		return Result{}, err
	}
	defer fs.Close()

	var words []Word
	err = r.decodeStream(ctx, req.AudioPath, 0, func(chunk []float32) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		fs.Push(chunk)
		return drainSegments(ctx, fs, pack.ID, lang, detected, &words, req.OnUpdate)
	})
	if err != nil {
		return Result{}, mapDecodeError(err)
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}

	fs.Finish()
	if err := drainSegments(ctx, fs, pack.ID, lang, detected, &words, req.OnUpdate); err != nil {
		return Result{}, err
	}
	return finalizeResult(words, pack.ID, lang, detected)
}

func openFileSession(model asrModelBackend, lang string, req Request) (asrFileBackend, error) {
	fs, err := model.NewFile(lang, req.Beam)
	if err != nil || fs == nil {
		return nil, &Error{Kind: ErrorFailed, Language: lang, Err: err}
	}
	if req.ContextTitle != "" || req.ContextDescription != "" || req.ContextCaption != "" {
		fs.SetContext(req.ContextTitle, req.ContextDescription, req.ContextCaption, 0)
	}
	return fs, nil
}

func drainSegments(
	ctx context.Context,
	fs asrFileBackend,
	packID, lang string,
	detected bool,
	words *[]Word,
	onUpdate func(Result),
) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		seg, ok, err := fs.Next()
		if err != nil {
			return &Error{Kind: ErrorFailed, PackID: packID, Language: lang, Err: err}
		}
		if !ok {
			return nil
		}
		if len(seg) == 0 {
			continue
		}
		*words = append(*words, seg...)
		if onUpdate != nil {
			if text := tinyasr.FormatWords(*words); text != "" {
				onUpdate(Result{
					Text:     text,
					Language: lang,
					Detected: detected,
					PackID:   packID,
					Words:    append([]Word(nil), (*words)...),
				})
			}
		}
	}
}

func finalizeResult(words []Word, packID, lang string, detected bool) (Result, error) {
	text := tinyasr.FormatWords(words)
	if strings.TrimSpace(text) == "" {
		return Result{}, &Error{Kind: ErrorNoSpeech, PackID: packID, Language: lang}
	}
	return Result{
		Text:     text,
		Language: lang,
		Detected: detected,
		PackID:   packID,
		Words:    words,
	}, nil
}

func (r *Runtime) detectLanguage(ctx context.Context, catalog *Catalog, pcm []float32) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if len(pcm) == 0 {
		return "", &Error{Kind: ErrorNoSpeech}
	}
	inst, err := r.acquireLID(catalog)
	if err != nil {
		return "", err
	}
	defer r.releaseLID(inst)

	// Pass nil candidates so TinyLID detects the true spoken language across all
	// known languages rather than forcing an uninstalled language into an installed one.
	lang, _, detected, err := inst.backend.Detect(pcm, nil)
	if err != nil {
		return "", &Error{Kind: ErrorFailed, Err: err}
	}
	if !detected || strings.TrimSpace(lang) == "" || strings.EqualFold(lang, "nospeech") || strings.EqualFold(lang, "other") {
		return "", &Error{Kind: ErrorNoSpeech}
	}
	return lang, nil
}

func defaultSuggestedPack(catalog *Catalog, preferredScript string) (string, string) {
	if preferredScript != "" {
		if pack, canonical, _, ok := catalog.ResolveLanguage(preferredScript, preferredScript); ok {
			return pack.ID, canonical
		}
	}
	if pack, canonical, _, ok := catalog.ResolveLanguage("en", ""); ok {
		return pack.ID, canonical
	}
	return "en-es-it-pt", "en"
}

func mapDecodeError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if errors.Is(err, voicemsg.ErrTooLong) {
		return &Error{Kind: ErrorAudioTooLong, Err: err}
	}
	if errors.Is(err, voicemsg.ErrEmpty) {
		return &Error{Kind: ErrorNoSpeech, Err: err}
	}
	return &Error{Kind: ErrorFailed, Err: err}
}

func (r *Runtime) acquireASR(catalog *Catalog, pack PackSpec) (*managedASR, error) {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil, &Error{Kind: ErrorUnavailable, Err: ErrRuntimeClosed}
	}
	r.stopIdleTimerLocked()
	if r.asr != nil && r.asr.packID == pack.ID {
		inst := r.asr
		inst.inFlight++
		r.wg.Add(1)
		r.mu.Unlock()
		return inst, nil
	}
	var oldToClose asrModelBackend
	if r.asr != nil {
		old := r.asr
		r.asr = nil
		old.retired = true
		if old.inFlight == 0 {
			oldToClose = old.backend
		}
	}
	r.mu.Unlock()

	if oldToClose != nil {
		oldToClose.Close()
	}

	asrPath := catalog.AssetPath(pack.AssetSpec)
	vadPath := catalog.AssetPath(VADAsset)
	backend, err := r.loadASR(asrPath, vadPath)
	if err != nil {
		if errors.Is(err, tinyasr.ErrUnavailable) {
			return nil, &Error{Kind: ErrorUnavailable, PackID: pack.ID, Err: err}
		}
		return nil, &Error{Kind: ErrorFailed, PackID: pack.ID, Err: err}
	}
	backend.SetThreads(r.threads)
	if paraPath := catalog.ParaPath(); paraPath != "" {
		_ = backend.SetParagraphModel(paraPath)
	}

	var replacedToClose asrModelBackend
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		backend.Close()
		return nil, &Error{Kind: ErrorUnavailable, Err: ErrRuntimeClosed}
	}
	r.stopIdleTimerLocked()
	if r.asr != nil {
		if r.asr.packID == pack.ID {
			inst := r.asr
			inst.inFlight++
			r.wg.Add(1)
			r.mu.Unlock()
			backend.Close()
			return inst, nil
		}
		old := r.asr
		old.retired = true
		if old.inFlight == 0 {
			replacedToClose = old.backend
		}
	}
	inst := &managedASR{packID: pack.ID, backend: backend, inFlight: 1}
	r.asr = inst
	r.wg.Add(1)
	r.mu.Unlock()
	if replacedToClose != nil {
		replacedToClose.Close()
	}
	return inst, nil
}

func (r *Runtime) releaseASR(inst *managedASR) {
	var toClose asrModelBackend
	var freeMem bool

	r.mu.Lock()
	inst.inFlight--
	if inst.retired && inst.inFlight == 0 {
		toClose = inst.backend
		freeMem = !r.closed
	} else if r.allIdleLocked() && r.idleTimeout > 0 {
		r.idleTimer = time.AfterFunc(r.idleTimeout, r.handleIdle)
	}
	r.mu.Unlock()

	if toClose != nil {
		toClose.Close()
		if freeMem {
			r.onIdleUnload()
		}
	}
	r.wg.Done()
}

func (r *Runtime) acquireLID(catalog *Catalog) (*managedLID, error) {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil, &Error{Kind: ErrorUnavailable, Err: ErrRuntimeClosed}
	}
	r.stopIdleTimerLocked()
	if r.lid != nil {
		inst := r.lid
		inst.inFlight++
		r.wg.Add(1)
		r.mu.Unlock()
		return inst, nil
	}
	r.mu.Unlock()

	backend, err := r.loadLID(catalog.AssetPath(LIDAsset), catalog.AssetPath(VADAsset))
	if err != nil {
		if errors.Is(err, tinyasr.ErrUnavailable) {
			return nil, &Error{Kind: ErrorUnavailable, Err: err}
		}
		return nil, &Error{Kind: ErrorFailed, Err: err}
	}
	backend.SetThreads(r.threads)

	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		backend.Close()
		return nil, &Error{Kind: ErrorUnavailable, Err: ErrRuntimeClosed}
	}
	r.stopIdleTimerLocked()
	if r.lid != nil {
		inst := r.lid
		inst.inFlight++
		r.wg.Add(1)
		r.mu.Unlock()
		backend.Close()
		return inst, nil
	}
	inst := &managedLID{backend: backend, inFlight: 1}
	r.lid = inst
	r.wg.Add(1)
	r.mu.Unlock()
	return inst, nil
}

func (r *Runtime) releaseLID(inst *managedLID) {
	var toClose lidModelBackend
	var freeMem bool

	r.mu.Lock()
	inst.inFlight--
	if inst.retired && inst.inFlight == 0 {
		toClose = inst.backend
		freeMem = !r.closed
	} else if r.allIdleLocked() && r.idleTimeout > 0 {
		r.idleTimer = time.AfterFunc(r.idleTimeout, r.handleIdle)
	}
	r.mu.Unlock()

	if toClose != nil {
		toClose.Close()
		if freeMem {
			r.onIdleUnload()
		}
	}
	r.wg.Done()
}

func (r *Runtime) allIdleLocked() bool {
	if r.closed {
		return false
	}
	if r.asr != nil && r.asr.inFlight > 0 {
		return false
	}
	if r.lid != nil && r.lid.inFlight > 0 {
		return false
	}
	return r.asr != nil || r.lid != nil
}

func (r *Runtime) handleIdle() {
	var closeASR asrModelBackend
	var closeLID lidModelBackend

	r.mu.Lock()
	if r.allIdleLocked() {
		r.idleTimer = nil
		if r.asr != nil {
			r.asr.retired = true
			closeASR = r.asr.backend
			r.asr = nil
		}
		if r.lid != nil {
			r.lid.retired = true
			closeLID = r.lid.backend
			r.lid = nil
		}
	}
	r.mu.Unlock()

	if closeASR != nil {
		closeASR.Close()
	}
	if closeLID != nil {
		closeLID.Close()
	}
	if closeASR != nil || closeLID != nil {
		r.onIdleUnload()
	}
}

func (r *Runtime) stopIdleTimerLocked() {
	if r.idleTimer != nil {
		r.idleTimer.Stop()
		r.idleTimer = nil
	}
}
