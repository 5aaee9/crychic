// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix/media"
	"crychic/internal/state"
	"crychic/internal/transcription"
)

type transcriptionState struct {
	transcriptionPrefs   *core.Signal[config.TranscriptionPrefs]
	transcriptionCatalog *transcription.Catalog
	transcriptionRuntime transcription.Transcriber
	transcriptionCache   transcription.CacheStore
	transcriptionManager *transcription.Manager
	transcriptions       map[transcription.MessageRef]*core.Signal[messageTranscription]
	transcriptionCancels map[transcription.MessageRef]context.CancelFunc
	transcriptionSeq     uint64
}

type messageTranscription struct {
	FileKey  string
	Language string
	Text     string
	Detected string
	PackID   string
	Err      error
	Loading  bool
	Hidden   bool
	Version  uint64
}

// SetTranscription attaches the device-level TinyASR model catalog and runtime.
func (a *App) SetTranscription(catalog *transcription.Catalog, runtime transcription.Transcriber) {
	a.transcriptionCatalog = catalog
	a.transcriptionRuntime = runtime
}

// SetTranscriptionCache attaches the active account's persistent cache store.
func (a *App) SetTranscriptionCache(store transcription.CacheStore) {
	a.transcriptionCache = store
	if a.transcriptionManager != nil {
		a.transcriptionManager.SetCacheStore(store)
	}
}

func (a *App) initTranscription(cx *core.Scope, prefs config.TranscriptionPrefs) {
	a.transcriptionPrefs = core.NewSignalFunc(cx, prefs.Normalize(), nil)
	a.transcriptions = make(map[transcription.MessageRef]*core.Signal[messageTranscription])
	a.transcriptionCancels = make(map[transcription.MessageRef]context.CancelFunc)
	a.configureTranscriptionManager(prefs.Normalize())
	cx.Cleanup(func() {
		a.cancelTranscriptions()
		if a.transcriptionManager != nil {
			a.transcriptionManager.Close()
		}
	})
}

func (a *App) configureTranscriptionManager(prefs config.TranscriptionPrefs) {
	if a.transcriptionManager != nil {
		a.transcriptionManager.Close()
		a.transcriptionManager = nil
	}
	if a.transcriptionRuntime == nil {
		return
	}
	mgr := transcription.NewManager(a.transcriptionCatalog, a.transcriptionRuntime)
	mgr.SetCacheStore(a.transcriptionCache)
	mgr.SetCache(prefs.CacheEnabled, prefs.CacheRetention())
	a.transcriptionManager = mgr
}

func (a *App) saveTranscriptionPrefs(change func(*config.TranscriptionPrefs)) {
	a.savePrefs(func(prefs *config.Preferences) {
		change(&prefs.Transcription)
		prefs.Transcription = prefs.Transcription.Normalize()
	})
	a.applyTranscriptionPrefs(a.prefs.GetUntracked().Transcription.Normalize())
}

func (a *App) applyTranscriptionPrefs(effective config.TranscriptionPrefs) {
	effective = effective.Normalize()
	a.cancelTranscriptions()
	if !effective.CacheEnabled && a.transcriptionPrefs != nil && a.transcriptionPrefs.GetUntracked().CacheEnabled && a.transcriptionCache != nil {
		a.transcriptionCache.ClearTranscriptions()
	}
	if a.transcriptionManager != nil {
		a.transcriptionManager.SetCache(effective.CacheEnabled, effective.CacheRetention())
	} else {
		a.configureTranscriptionManager(effective)
	}
	if a.transcriptionPrefs != nil {
		a.transcriptionPrefs.Set(effective)
	}
	for _, sig := range a.transcriptions {
		sig.Set(messageTranscription{})
	}
}

func (a *App) clearTranscriptionCache() {
	a.cancelTranscriptions()
	if a.transcriptionManager != nil {
		a.transcriptionManager.ClearCache()
	} else if a.transcriptionCache != nil {
		a.transcriptionCache.ClearTranscriptions()
	}
	for _, sig := range a.transcriptions {
		sig.Set(messageTranscription{})
	}
}

func (a *App) bindTranscriptionAccount(cx *core.Scope) {
	var account string
	cx.Effect(func() {
		_ = a.rev.Get()
		// Multi-account mode switches per-account cache DBs in bindSession so
		// switching accounts never wipes another account's persisted transcripts.
		if a.accounts != nil {
			return
		}
		var next string
		if a.store != nil {
			a.store.WithRLock(func(st *state.Store) {
				if st.Account.LoggedIn {
					next = string(st.Account.UserID)
				}
			})
		}
		if account != "" && account != next {
			a.clearTranscriptionCache()
			a.configureTranscriptionManager(a.transcriptionPrefs.GetUntracked())
		}
		account = next
	})
}

func (a *App) transcriptionEnabled() bool {
	return a.transcriptionPrefs != nil && a.transcriptionPrefs.Get().Enabled
}

func transcriptionMessageRef(m *state.Message) transcription.MessageRef {
	if m == nil {
		return transcription.MessageRef{}
	}
	return transcription.MessageRef{RoomID: string(m.RoomID), EventID: string(m.EventID)}
}

func voiceMessageFileRef(m *state.Message) media.FileRef {
	if m == nil {
		return media.FileRef{}
	}
	return media.FileRef{
		MXC:  m.MediaMXC,
		File: m.MediaFile,
		Name: m.MediaFilename,
		MIME: m.MediaMime,
		Size: m.MediaSize,
	}
}

func (a *App) transcriptionFor(m *state.Message) *core.Signal[messageTranscription] {
	ref := transcriptionMessageRef(m)
	if sig, ok := a.transcriptions[ref]; ok {
		return sig
	}
	sig := core.NewSignal(a.rootCx, messageTranscription{})
	a.transcriptions[ref] = sig
	return sig
}

func (a *App) cancelTranscriptions() {
	for ref, cancel := range a.transcriptionCancels {
		cancel()
		delete(a.transcriptionCancels, ref)
	}
}

func (a *App) invalidateRoomTranscriptions(roomID id.RoomID) {
	if roomID == "" {
		return
	}
	rid := string(roomID)
	for ref, cancel := range a.transcriptionCancels {
		if ref.RoomID == rid {
			cancel()
			delete(a.transcriptionCancels, ref)
		}
	}
	for ref, sig := range a.transcriptions {
		if ref.RoomID == rid {
			sig.Set(messageTranscription{})
			delete(a.transcriptions, ref)
		}
	}
	if a.transcriptionManager != nil {
		a.transcriptionManager.InvalidateRoom(rid)
	} else if a.transcriptionCache != nil {
		_ = a.transcriptionCache.DeleteRoomTranscriptions(rid)
	}
}

func (a *App) cancelMessageTranscription(m *state.Message) {
	ref := transcriptionMessageRef(m)
	if cancel := a.transcriptionCancels[ref]; cancel != nil {
		cancel()
		delete(a.transcriptionCancels, ref)
	}
}

func transcriptionMatches(cur messageTranscription, m *state.Message, lang string) bool {
	if m == nil || cur.FileKey == "" {
		return false
	}
	return cur.FileKey == media.FileKey(m.MediaMXC, m.MediaFile) && cur.Language == lang
}

func preferredTranscriptionScript(cx *core.Scope) string {
	loc := strings.ToLower(strings.TrimSpace(cx.Env().Locale()))
	switch {
	case strings.HasPrefix(loc, "zh-hant"), strings.HasPrefix(loc, "zh-tw"), strings.HasPrefix(loc, "zh-hk"), strings.HasPrefix(loc, "zh-mo"):
		return "zh-Hant"
	case strings.HasPrefix(loc, "zh"):
		return "zh-Hans"
	default:
		return ""
	}
}

func (a *App) toggleMessageTranscription(cx *core.Scope, m *state.Message) {
	if !isVoiceMessage(m) || !a.transcriptionEnabled() {
		return
	}
	lang := a.transcriptionPrefs.GetUntracked().Language
	sig := a.transcriptionFor(m)
	cur := sig.GetUntracked()
	if cur.Loading && transcriptionMatches(cur, m, lang) {
		a.cancelMessageTranscription(m)
		sig.Set(messageTranscription{})
		return
	}
	if transcriptionMatches(cur, m, lang) && cur.Text != "" && cur.Err == nil {
		cur.Hidden = !cur.Hidden
		sig.Set(cur)
		return
	}
	a.transcribeMessage(cx, m, false)
}

func (a *App) transcribeMessage(cx *core.Scope, m *state.Message, refresh bool) {
	if !isVoiceMessage(m) || !a.transcriptionEnabled() {
		return
	}
	ref := transcriptionMessageRef(m)
	if ref.RoomID == "" || ref.EventID == "" {
		return
	}
	fileRef := voiceMessageFileRef(m)
	fileKey := media.FileKey(m.MediaMXC, m.MediaFile)
	prefs := a.transcriptionPrefs.GetUntracked()
	lang := prefs.Language
	script := preferredTranscriptionScript(cx)

	sig := a.transcriptionFor(m)
	cur := sig.GetUntracked()
	if cur.Loading && transcriptionMatches(cur, m, lang) && !refresh {
		return
	}

	// Return immediately on cache hit without touching audio files or inference.
	if !refresh && a.transcriptionManager != nil {
		if cached, ok := a.transcriptionManager.Cached(ref, transcription.Request{
			FileKey:         fileKey,
			Language:        lang,
			PreferredScript: script,
		}); ok {
			a.transcriptionSeq++
			sig.Set(messageTranscription{
				FileKey:  fileKey,
				Language: lang,
				Text:     cached.Text,
				Detected: cached.Language,
				PackID:   cached.PackID,
				Version:  a.transcriptionSeq,
			})
			return
		}
	}

	if cancel := a.transcriptionCancels[ref]; cancel != nil {
		cancel()
	}
	a.transcriptionSeq++
	version := a.transcriptionSeq
	next := messageTranscription{
		FileKey:  fileKey,
		Language: lang,
		Loading:  true,
		Version:  version,
	}
	sig.Set(next)

	if a.transcriptionManager == nil {
		next.Loading = false
		next.Err = &transcription.Error{Kind: transcription.ErrorUnavailable}
		sig.Set(next)
		return
	}

	fetch := a.voiceFileFn
	if fetch == nil && a.matrix != nil {
		mediaMgr := a.matrix.Media()
		fetch = func(ctx context.Context, r media.FileRef) (string, error) {
			return mediaMgr.MediaFile(ctx, r, nil)
		}
	}
	if fetch == nil {
		next.Loading = false
		next.Err = &transcription.Error{Kind: transcription.ErrorUnavailable}
		sig.Set(next)
		return
	}

	if refresh {
		a.transcriptionManager.Invalidate(ref)
	}

	ctx, cancel := context.WithCancel(context.Background())
	a.transcriptionCancels[ref] = cancel
	mgr := a.transcriptionManager
	root := a.rootCx

	go func() {
		audioPath, err := fetch(ctx, fileRef)
		var res transcription.Result
		if err == nil {
			res, err = mgr.Transcribe(ctx, ref, transcription.Request{
				AudioPath:       audioPath,
				FileKey:         fileKey,
				Language:        lang,
				PreferredScript: script,
				OnUpdate: func(partial transcription.Result) {
					root.Post(func() {
						if ctx.Err() != nil {
							return
						}
						cur := sig.GetUntracked()
						if cur.Version != version || !cur.Loading {
							return
						}
						cur.Text = partial.Text
						cur.Detected = partial.Language
						cur.PackID = partial.PackID
						sig.Set(cur)
					})
				},
			})
		}
		root.Post(func() {
			if ctx.Err() != nil || sig.GetUntracked().Version != version {
				return
			}
			delete(a.transcriptionCancels, ref)
			cancel()
			next.Loading = false
			next.Err = err
			if err == nil {
				next.Text = res.Text
				next.Detected = res.Language
				next.PackID = res.PackID
			}
			sig.Set(next)
		})
	}()
}

func (a *App) transcriptionError(cx *core.Scope, err error) string {
	var trErr *transcription.Error
	if errors.As(err, &trErr) {
		switch trErr.Kind {
		case transcription.ErrorModelRequired:
			label := transcriptionPackLabel(a.transcriptionCatalog, trErr.PackID)
			if label == "" {
				label = trErr.PackID
			}
			return locales.TranscriptionModelRequired(cx, label)
		case transcription.ErrorUnavailable:
			return locales.TranscriptionUnavailable(cx)
		case transcription.ErrorNoSpeech:
			return locales.TranscriptionNoSpeech(cx)
		case transcription.ErrorAudioTooLong:
			return locales.TranscriptionAudioTooLong(cx)
		case transcription.ErrorUnsupportedLanguage:
			return locales.TranscriptionUnsupportedLanguage(cx)
		}
	}
	return locales.TranscriptionFailed(cx)
}

func isTranscriptionModelRequired(err error) bool {
	var trErr *transcription.Error
	return errors.As(err, &trErr) && trErr.Kind == transcription.ErrorModelRequired
}

func (a *App) messageTranscriptionAction(msgAt func() *state.Message) messageMenuAction {
	isVisible := func() bool {
		m := msgAt()
		if !isVoiceMessage(m) || !a.transcriptionEnabled() {
			return false
		}
		cur := a.transcriptionFor(m).Get()
		lang := a.transcriptionPrefs.Get().Language
		return !cur.Hidden && transcriptionMatches(cur, m, lang) && (cur.Text != "" || cur.Loading)
	}
	return messageMenuAction{
		ID: "transcribe", Icon: lucide.AudioLines,
		When: func() bool { return isVoiceMessage(msgAt()) },
		Label: func(menuCx *core.Scope) string {
			if isVisible() {
				return locales.TranscriptionHide(menuCx)
			}
			return locales.TranscriptionAction(menuCx)
		},
		OnSelect: func(menuCx *core.Scope) {
			if !a.transcriptionEnabled() {
				a.openSettingsTab("transcription")
				return
			}
			a.toggleMessageTranscription(menuCx, msgAt())
		},
	}
}

func (a *App) bindRowTranscription(cx *core.Scope, msgAt func() *state.Message) func() messageTranscription {
	hidden := messageTranscription{Hidden: true}
	displayed := core.NewSignal(cx, hidden)
	var mountedRef transcription.MessageRef
	cx.Effect(func() {
		m := msgAt()
		ref := transcriptionMessageRef(m)
		if mountedRef != ref {
			mountedRef = ref
			displayed.Set(hidden)
		}
		if !isVoiceMessage(m) {
			if sig := a.transcriptions[ref]; sig != nil {
				a.cancelMessageTranscription(m)
				sig.Set(messageTranscription{})
			}
			displayed.Set(hidden)
			return
		}
		if ref.RoomID == "" || ref.EventID == "" || !a.transcriptionEnabled() {
			displayed.Set(hidden)
			return
		}
		sig := a.transcriptionFor(m)
		cur := sig.Get()
		if !transcriptionMatches(cur, m, a.transcriptionPrefs.Get().Language) {
			if cur.FileKey != "" {
				a.cancelMessageTranscription(m)
				sig.Set(messageTranscription{})
			}
			cur = hidden
		}
		if cur.Hidden || a.chatView == nil || !a.chatView.IsMotionHeld() {
			displayed.Set(cur)
		}
	})
	cx.Cleanup(func() {
		if mountedRef.EventID == "" {
			return
		}
		sig := a.transcriptions[mountedRef]
		if sig == nil {
			return
		}
		// Redaction can unmount the voice branch before its effect observes the edit.
		m := msgAt()
		if sig.GetUntracked().Loading || (transcriptionMessageRef(m) == mountedRef && !isVoiceMessage(m)) {
			if cancel := a.transcriptionCancels[mountedRef]; cancel != nil {
				cancel()
				delete(a.transcriptionCancels, mountedRef)
			}
			sig.Set(messageTranscription{})
		}
	})
	return displayed.Get
}

func (a *App) messageTranscriptionStatusRow(cx *core.Scope, msgAt func() *state.Message, value func() messageTranscription) core.Node {
	shouldShow := func() bool {
		cur := value()
		return !cur.Hidden && cur.FileKey != "" && (cur.Loading || cur.Err != nil || cur.Text != "")
	}
	return core.Show{When: shouldShow, Then: func(rowCx *core.Scope) core.Node {
		return core.View{
			TestID: "voice-transcript-row",
			Style: core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignStretch,
				Gap:        uiPt(8),
				Margin:     core.Edges{Top: uiPt(4), Bottom: uiPt(2)},
				MaxWidth:   core.Pt(uiPt(460)),
				MinWidth:   core.Pt(0),
			},
			Children: []core.Node{
				core.View{
					StyleFunc: func() core.Style {
						return core.Style{
							Width:        core.Pt(uiPt(2)),
							CornerRadius: 1,
							Background:   a.roles().FillStronger,
							FlexShrink:   core.NoShrink,
						}
					},
				},
				core.View{
					Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Direction: core.Column, Gap: uiPt(4)},
					Children: []core.Node{
						core.Show{
							When: func() bool { return value().Loading },
							Then: func(loadCx *core.Scope) core.Node {
								return core.View{
									StyleFunc: func() core.Style {
										return core.Style{
											Direction:  core.Row,
											AlignItems: core.AlignCenter,
											Gap:        uiPt(6),
											MinHeight:  core.Pt(a.chatTextPt(uiPt(20))),
										}
									},
									Children: []core.Node{
										nsui.Spinner{Size: uiPt(12), LineWidth: uiPt(1.75), Tint: func() core.Color { return a.roles().TextSecondary }},
										core.Text{
											ContentFunc: func() string { return locales.TranscriptionLoading(loadCx) },
											StyleFunc: func() core.Style {
												return core.Style{FontSize: a.chatTextPt(uiPt(13)), LineHeight: a.chatTextPt(uiPt(20)), Color: a.roles().TextSecondary}
											},
										},
										withTestID(
											a.adwCompactButton(loadCx, func() string { return locales.TranscriptionCancel(loadCx) }, adwButtonFlat, func() {
												a.toggleMessageTranscription(loadCx, msgAt())
											}),
											"transcription-cancel",
										),
									},
								}
							},
						},
						core.Show{
							When: func() bool { cur := value(); return !cur.Loading && cur.Err != nil },
							Then: func(errCx *core.Scope) core.Node {
								return core.View{
									StyleFunc: func() core.Style {
										return core.Style{
											Direction:  core.Row,
											Wrap:       core.Wrap,
											AlignItems: core.AlignCenter,
											ColumnGap:  uiPt(8),
											RowGap:     uiPt(4),
											MinHeight:  core.Pt(a.chatTextPt(uiPt(20))),
										}
									},
									Children: []core.Node{
										core.Text{
											ContentFunc: func() string { return a.transcriptionError(errCx, value().Err) },
											StyleFunc: func() core.Style {
												return core.Style{FontSize: a.chatTextPt(uiPt(13)), LineHeight: a.chatTextPt(uiPt(20)), Color: a.roles().TextSecondary}
											},
										},
										a.adwCompactButton(errCx, func() string { return locales.MsgRetry(errCx) }, adwButtonFlat, func() {
											a.transcribeMessage(errCx, msgAt(), true)
										}),
										core.Show{
											When: func() bool { return isTranscriptionModelRequired(value().Err) },
											Then: func(btnCx *core.Scope) core.Node {
												return withTestID(
													a.adwCompactButton(btnCx, func() string { return locales.TranslationOpenSettings(btnCx) }, adwButtonFlat, func() {
														a.openSettingsTab("transcription-models")
													}),
													"transcription-error-open-settings",
												)
											},
										},
									},
								}
							},
						},
						core.Show{
							When: func() bool { cur := value(); return cur.Err == nil && cur.Text != "" },
							Then: func(*core.Scope) core.Node {
								return core.Text{
									TestID:      "voice-transcript-text",
									ContentFunc: func() string { return value().Text },
									Selectable:  core.SelectableOn,
									StyleFunc: func() core.Style {
										p := a.roles()
										return core.Style{
											FontSize:       a.chatTextPt(uiPt(13.5)),
											LineHeight:     a.chatTextPt(uiPt(20)),
											Color:          p.TextSecondary,
											SelectionColor: p.Selection,
											MinHeight:      core.Pt(a.chatTextPt(uiPt(20))),
										}
									},
								}
							},
						},
					},
				},
			},
		}
	}}
}
