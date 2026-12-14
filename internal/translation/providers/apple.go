// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package providers

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/text/language"

	"crychic/internal/translation"
)

const (
	appleOpAvailability = "availability"
	appleOpTranslate    = "translate"
	appleOpPrepare      = "prepare"
	appleOpCancel       = "cancel"

	defaultAppleIdleTimeout   = 3 * time.Minute
	appleProcessShutdownGrace = 500 * time.Millisecond
)

// LanguagePreparer lets callers explicitly trigger on-device language model
// installation outside ordinary translation requests.
type LanguagePreparer interface {
	PrepareLanguage(context.Context, translation.LanguagePair) error
}

type appleTranslateConfig struct {
	helperPath     string
	helperArgs     []string
	helperEnv      []string
	idleTimeout    time.Duration
	unavailableErr error
}

type appleRequest struct {
	ID     uint64   `json:"id"`
	Op     string   `json:"op"`
	Source string   `json:"source,omitempty"`
	Target string   `json:"target,omitempty"`
	Texts  []string `json:"texts,omitempty"`
}

type appleResponse struct {
	ID             uint64      `json:"id"`
	Status         string      `json:"status,omitempty"`
	Texts          []string    `json:"texts,omitempty"`
	SourceDetected string      `json:"source_detected,omitempty"`
	Error          *appleError `json:"error,omitempty"`
}

type appleError struct {
	Code    string `json:"code"`
	Message string `json:"message,omitempty"`
}

type appleProvider struct {
	id     string
	cfg    appleTranslateConfig
	nextID atomic.Uint64

	mu        sync.Mutex
	closed    bool
	proc      *appleProcess
	inFlight  int
	idleTimer *time.Timer
}

type appleProcess struct {
	cmd    *exec.Cmd
	cancel context.CancelFunc

	stdin     io.WriteCloser
	closeOnce sync.Once
	writeMu   sync.Mutex

	pendingMu sync.Mutex
	pending   map[uint64]chan appleResponse

	dead   chan struct{}
	exited chan struct{}
}

func newAppleTranslate(id string, cfg appleTranslateConfig) *appleProvider {
	if id == "" {
		id = AppleTranslateID
	}
	if cfg.idleTimeout == 0 {
		cfg.idleTimeout = defaultAppleIdleTimeout
	}
	return &appleProvider{id: id, cfg: cfg}
}

func (provider *appleProvider) ID() string { return provider.id }

func (provider *appleProvider) Availability(ctx context.Context, pair translation.LanguagePair) translation.Availability {
	if err := ctx.Err(); err != nil {
		return translation.Availability{Status: translation.Unavailable, Err: err}
	}
	source, target, err := appleLanguagePair(pair, provider.id)
	if err != nil {
		return translation.Availability{Status: translation.UnsupportedLanguagePair, Err: err}
	}
	if err := provider.staticUnavailableError(); err != nil {
		return translation.Availability{Status: translation.Unavailable, Err: err}
	}
	response, err := provider.call(ctx, appleRequest{
		Op:     appleOpAvailability,
		Source: source,
		Target: target,
	})
	if err != nil {
		return availabilityFromError(err)
	}
	if response.Error != nil {
		return availabilityFromError(provider.helperError(response.Error))
	}
	switch response.Status {
	case "installed":
		return translation.Availability{Status: translation.Available}
	case "supported":
		return translation.Availability{
			Status: translation.ModelRequired,
			Err:    errors.New("Apple Translate language model is not installed"),
		}
	case "unsupported":
		return translation.Availability{
			Status: translation.UnsupportedLanguagePair,
			Err:    errors.New("language pair is not supported by Apple Translate"),
		}
	default:
		return translation.Availability{
			Status: translation.Unavailable,
			Err:    errors.New("Apple Translate is unavailable"),
		}
	}
}

func (provider *appleProvider) Translate(ctx context.Context, request translation.Request) (translation.Result, error) {
	if err := request.Validate(); err != nil {
		return translation.Result{}, err
	}
	if err := ctx.Err(); err != nil {
		return translation.Result{}, err
	}
	if request.Format == translation.TextHTML {
		return translation.TranslateHTML(ctx, provider.id, request, provider.Translate)
	}
	if request.Context != "" {
		return translation.Result{}, &translation.Error{
			Kind:       translation.ErrorInvalidRequest,
			ProviderID: provider.id,
			Err:        errors.New("provider does not accept surrounding context"),
		}
	}
	source, target, err := appleLanguagePair(request.Languages, provider.id)
	if err != nil {
		return translation.Result{}, err
	}
	if err := provider.staticUnavailableError(); err != nil {
		return translation.Result{}, err
	}

	texts := make([]string, len(request.Segments))
	for i, segment := range request.Segments {
		texts[i] = segment.Text
	}
	response, err := provider.call(ctx, appleRequest{
		Op:     appleOpTranslate,
		Source: source,
		Target: target,
		Texts:  texts,
	})
	if err != nil {
		return translation.Result{}, err
	}
	if response.Error != nil {
		return translation.Result{}, provider.helperError(response.Error)
	}
	if len(response.Texts) != len(request.Segments) {
		return translation.Result{}, &translation.Error{
			Kind:       translation.ErrorResponse,
			ProviderID: provider.id,
			Err:        errors.New("unexpected translation segment count"),
		}
	}

	detected := detectedLanguage(response.SourceDetected)
	segments := make([]translation.TranslatedSegment, len(response.Texts))
	for i, translated := range response.Texts {
		segments[i] = translation.TranslatedSegment{
			Text:           translated,
			SourceLanguage: detected,
		}
	}
	return translation.Result{
		Languages: translation.LanguagePair{
			Source: translation.CommonSource(segments),
			Target: request.Languages.Target,
		},
		Segments: segments,
	}, nil
}

// PrepareLanguage explicitly asks the macOS helper to request installation of
// the language models for pair. Ordinary Translate calls never invoke this path.
func (provider *appleProvider) PrepareLanguage(ctx context.Context, pair translation.LanguagePair) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	source, target, err := appleLanguagePair(pair, provider.id)
	if err != nil {
		return err
	}
	if err := provider.staticUnavailableError(); err != nil {
		return err
	}
	response, err := provider.call(ctx, appleRequest{
		Op:     appleOpPrepare,
		Source: source,
		Target: target,
	})
	if err != nil {
		return err
	}
	if response.Error != nil {
		return provider.helperError(response.Error)
	}
	if response.Status != "installed" {
		return &translation.Error{
			Kind:       translation.ErrorModelRequired,
			ProviderID: provider.id,
			Err:        errors.New("Apple Translate language model is not installed"),
		}
	}
	return nil
}

func (provider *appleProvider) Close() error {
	provider.mu.Lock()
	if provider.closed {
		provider.mu.Unlock()
		return nil
	}
	provider.closed = true
	if provider.idleTimer != nil {
		provider.idleTimer.Stop()
		provider.idleTimer = nil
	}
	proc := provider.proc
	provider.proc = nil
	provider.mu.Unlock()

	if proc != nil {
		proc.shutdown(appleProcessShutdownGrace)
	}
	return nil
}

func (provider *appleProvider) staticUnavailableError() error {
	if provider.cfg.unavailableErr != nil {
		return &translation.Error{
			Kind:       translation.ErrorUnavailable,
			ProviderID: provider.id,
			Err:        provider.cfg.unavailableErr,
		}
	}
	if provider.cfg.helperPath == "" {
		return &translation.Error{
			Kind:       translation.ErrorUnavailable,
			ProviderID: provider.id,
			Err:        errors.New("Apple Translate helper is unavailable"),
		}
	}
	return nil
}

func (provider *appleProvider) ensureProcess() (*appleProcess, error) {
	provider.mu.Lock()
	defer provider.mu.Unlock()

	if provider.closed {
		return nil, &translation.Error{
			Kind:       translation.ErrorUnavailable,
			ProviderID: provider.id,
			Err:        errors.New("translation provider is closed"),
		}
	}
	if err := provider.staticUnavailableError(); err != nil {
		return nil, err
	}
	if provider.idleTimer != nil {
		provider.idleTimer.Stop()
		provider.idleTimer = nil
	}
	if provider.proc != nil {
		select {
		case <-provider.proc.dead:
			provider.proc = nil
		default:
			provider.inFlight++
			return provider.proc, nil
		}
	}

	proc, err := startAppleProcess(provider.cfg)
	if err != nil {
		return nil, &translation.Error{
			Kind:       translation.ErrorUnavailable,
			ProviderID: provider.id,
			Err:        err,
		}
	}
	provider.proc = proc
	provider.inFlight++
	return proc, nil
}

func (provider *appleProvider) releaseInFlight(proc *appleProcess) {
	provider.mu.Lock()
	defer provider.mu.Unlock()

	if provider.inFlight > 0 {
		provider.inFlight--
	}
	if !provider.closed && provider.inFlight == 0 && provider.proc == proc && provider.cfg.idleTimeout > 0 {
		if provider.idleTimer != nil {
			provider.idleTimer.Stop()
		}
		provider.idleTimer = time.AfterFunc(provider.cfg.idleTimeout, func() {
			provider.shutdownIdle(proc)
		})
	}
}

func (provider *appleProvider) shutdownIdle(proc *appleProcess) {
	provider.mu.Lock()
	if provider.closed || provider.inFlight > 0 || provider.proc != proc {
		provider.mu.Unlock()
		return
	}
	provider.proc = nil
	provider.idleTimer = nil
	provider.mu.Unlock()

	proc.shutdown(appleProcessShutdownGrace)
}

func (provider *appleProvider) dropProcess(proc *appleProcess) {
	provider.mu.Lock()
	if provider.proc == proc {
		provider.proc = nil
		if provider.idleTimer != nil {
			provider.idleTimer.Stop()
			provider.idleTimer = nil
		}
	}
	provider.mu.Unlock()
}

func (provider *appleProvider) call(ctx context.Context, req appleRequest) (appleResponse, error) {
	if err := ctx.Err(); err != nil {
		return appleResponse{}, err
	}
	proc, err := provider.ensureProcess()
	if err != nil {
		return appleResponse{}, err
	}
	defer provider.releaseInFlight(proc)

	req.ID = provider.nextID.Add(1)
	ch := make(chan appleResponse, 1)
	proc.addPending(req.ID, ch)

	if err := proc.writeRequest(req); err != nil {
		proc.removePending(req.ID)
		provider.dropProcess(proc)
		proc.shutdown(appleProcessShutdownGrace)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return appleResponse{}, ctxErr
		}
		return appleResponse{}, &translation.Error{
			Kind:       translation.ErrorTemporary,
			ProviderID: provider.id,
			Err:        errors.New("write to Apple Translate helper failed"),
		}
	}

	select {
	case response := <-ch:
		return response, nil
	case <-ctx.Done():
		proc.removePending(req.ID)
		_ = proc.writeRequest(appleRequest{ID: req.ID, Op: appleOpCancel})
		return appleResponse{}, ctx.Err()
	case <-proc.dead:
		proc.removePending(req.ID)
		provider.dropProcess(proc)
		select {
		case response := <-ch:
			return response, nil
		default:
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return appleResponse{}, ctxErr
		}
		return appleResponse{}, &translation.Error{
			Kind:       translation.ErrorTemporary,
			ProviderID: provider.id,
			Err:        errors.New("Apple Translate helper exited unexpectedly"),
		}
	}
}

func (provider *appleProvider) helperError(failure *appleError) error {
	kind := translation.ErrorResponse
	switch failure.Code {
	case "model_required", "user_cancelled":
		kind = translation.ErrorModelRequired
	case "unsupported_language":
		kind = translation.ErrorUnsupportedLanguage
	case "unavailable":
		kind = translation.ErrorUnavailable
	case "invalid_request":
		kind = translation.ErrorInvalidRequest
	case "temporary":
		kind = translation.ErrorTemporary
	}
	message := strings.TrimSpace(failure.Message)
	if message == "" {
		message = failure.Code
	}
	return &translation.Error{
		Kind:       kind,
		ProviderID: provider.id,
		Err:        errors.New(message),
	}
}

func availabilityFromError(err error) translation.Availability {
	var failure *translation.Error
	if errors.As(err, &failure) {
		switch failure.Kind {
		case translation.ErrorModelRequired:
			return translation.Availability{Status: translation.ModelRequired, Err: err}
		case translation.ErrorUnsupportedLanguage:
			return translation.Availability{Status: translation.UnsupportedLanguagePair, Err: err}
		case translation.ErrorServiceRequired:
			return translation.Availability{Status: translation.ServiceRequired, Err: err}
		}
	}
	return translation.Availability{Status: translation.Unavailable, Err: err}
}

func startAppleProcess(cfg appleTranslateConfig) (*appleProcess, error) {
	procCtx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(procCtx, cfg.helperPath, cfg.helperArgs...)
	cmd.WaitDelay = appleProcessShutdownGrace
	if len(cfg.helperEnv) > 0 {
		cmd.Env = append(os.Environ(), cfg.helperEnv...)
	}
	cmd.Stderr = io.Discard

	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		cancel()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		cancel()
		return nil, err
	}

	proc := &appleProcess{
		cmd:     cmd,
		cancel:  cancel,
		stdin:   stdin,
		pending: make(map[uint64]chan appleResponse),
		dead:    make(chan struct{}),
		exited:  make(chan struct{}),
	}
	go proc.readLoop(stdout)
	return proc, nil
}

func (proc *appleProcess) readLoop(stdout io.Reader) {
	defer func() {
		proc.closeStdin()
		close(proc.dead)
		_ = proc.cmd.Wait()
		proc.cancel()
		close(proc.exited)
	}()

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), maxResponseBytes)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var response appleResponse
		if err := json.Unmarshal([]byte(line), &response); err != nil {
			// Discard the process on framing corruption so later requests never read stale data.
			proc.cancel()
			return
		}
		if response.ID == 0 {
			continue
		}
		proc.deliver(response)
	}
	if scanner.Err() != nil {
		proc.cancel()
	}
}

func (proc *appleProcess) addPending(id uint64, ch chan appleResponse) {
	proc.pendingMu.Lock()
	proc.pending[id] = ch
	proc.pendingMu.Unlock()
}

func (proc *appleProcess) removePending(id uint64) {
	proc.pendingMu.Lock()
	delete(proc.pending, id)
	proc.pendingMu.Unlock()
}

func (proc *appleProcess) deliver(response appleResponse) {
	proc.pendingMu.Lock()
	ch := proc.pending[response.ID]
	delete(proc.pending, response.ID)
	proc.pendingMu.Unlock()
	if ch != nil {
		ch <- response
	}
}

func (proc *appleProcess) writeRequest(req appleRequest) error {
	payload, err := json.Marshal(req)
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	proc.writeMu.Lock()
	defer proc.writeMu.Unlock()
	_, err = proc.stdin.Write(payload)
	return err
}

func (proc *appleProcess) closeStdin() {
	proc.closeOnce.Do(func() {
		proc.writeMu.Lock()
		_ = proc.stdin.Close()
		proc.writeMu.Unlock()
	})
}

func (proc *appleProcess) shutdown(grace time.Duration) {
	proc.closeStdin()
	timer := time.NewTimer(grace)
	defer timer.Stop()
	select {
	case <-proc.exited:
	case <-timer.C:
		proc.cancel()
		<-proc.exited
	}
}

func appleLanguage(value translation.Language, providerID string) (string, language.Base, error) {
	if value == "" {
		return "", language.Base{}, nil
	}
	tag, err := language.Parse(string(value))
	if err != nil || tag == language.Und {
		return "", language.Base{}, &translation.Error{
			Kind:       translation.ErrorUnsupportedLanguage,
			ProviderID: providerID,
		}
	}
	base, _ := tag.Base()
	switch base.String() {
	case "zh":
		script, _ := tag.Script()
		if script.String() == "Hant" {
			return "zh-Hant", base, nil
		}
		return "zh-Hans", base, nil
	case "en":
		region, confidence := tag.Region()
		if confidence == language.Exact {
			switch region.String() {
			case "GB":
				return "en-GB", base, nil
			case "US":
				return "en-US", base, nil
			}
		}
		return "en", base, nil
	case "pt":
		region, confidence := tag.Region()
		if confidence == language.Exact {
			return "pt-" + region.String(), base, nil
		}
		return "pt", base, nil
	default:
		return base.String(), base, nil
	}
}

func appleLanguagePair(pair translation.LanguagePair, providerID string) (string, string, error) {
	if pair.Target == "" {
		return "", "", &translation.Error{
			Kind:       translation.ErrorUnsupportedLanguage,
			ProviderID: providerID,
		}
	}
	source, sourceBase, err := appleLanguage(pair.Source, providerID)
	if err != nil {
		return "", "", err
	}
	target, targetBase, err := appleLanguage(pair.Target, providerID)
	if err != nil {
		return "", "", err
	}
	// Apple Translation rejects same-language pairs, including zh-Hans <-> zh-Hant and en-US <-> en-GB.
	if source != "" && sourceBase == targetBase {
		return "", "", &translation.Error{
			Kind:       translation.ErrorUnsupportedLanguage,
			ProviderID: providerID,
			Err:        errors.New("source and target languages must differ"),
		}
	}
	return source, target, nil
}

func parseMacOSMajor(version string) int {
	version = strings.TrimSpace(strings.ReplaceAll(version, "\x00", ""))
	if version == "" {
		return 0
	}
	majorText, _, _ := strings.Cut(version, ".")
	major, err := strconv.Atoi(majorText)
	if err != nil || major < 0 {
		return 0
	}
	return major
}
