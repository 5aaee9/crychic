// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"maps"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/mxhtml"
	"crychic/internal/netproxy"
	"crychic/internal/secretstore"
	"crychic/internal/state"
	"crychic/internal/translation"
	"crychic/internal/translation/offline"
	"crychic/internal/translation/providers"
)

type messageTranslator interface {
	Translate(context.Context, string, translation.MessageRef, translation.Request, bool) (translation.Result, error)
	TranslateText(context.Context, string, translation.Request) (translation.Result, error)
	Close()
}

type translationState struct {
	translationPrefs     *core.Signal[config.TranslationPrefs]
	roomTranslateSession *core.Signal[map[id.RoomID]bool]
	translationSecrets   secretstore.Store
	translationCache     translation.CacheStore
	offlineCatalog       *offline.Catalog
	offlineRuntime       *offline.Runtime
	translator           messageTranslator
	translationInitErr   error
	translations         map[translation.MessageRef]*core.Signal[messageTranslation]
	translationAdded     *core.Signal[uint64]
	translationCancels   map[translation.MessageRef]context.CancelFunc
	translationSequence  uint64
}

type messageTranslation struct {
	Body          string
	FormattedBody string
	Format        translation.TextFormat
	Source        translation.Language
	Target        translation.Language
	Provider      string
	Text          string
	Err           error
	Loading       bool
	Hidden        bool
	Version       uint64
}

func (a *App) SetTranslationSecrets(store secretstore.Store) { a.translationSecrets = store }

func (a *App) SetTranslationCache(store translation.CacheStore) { a.translationCache = store }

func (a *App) SetOfflineTranslation(catalog *offline.Catalog, runtime *offline.Runtime) {
	a.offlineCatalog = catalog
	a.offlineRuntime = runtime
}

func (a *App) initTranslation(cx *core.Scope, prefs config.TranslationPrefs) {
	a.translationPrefs = core.NewSignalFunc(cx, prefs, nil)
	a.roomTranslateSession = core.NewSignalFunc(cx, map[id.RoomID]bool{}, nil)
	a.translations = make(map[translation.MessageRef]*core.Signal[messageTranslation])
	a.translationAdded = core.NewSignal(cx, uint64(0))
	a.translationCancels = make(map[translation.MessageRef]context.CancelFunc)
	if a.translator == nil {
		a.configureTranslator(prefs)
	}
	cx.Cleanup(func() {
		a.cancelTranslations()
		if a.translator != nil {
			a.translator.Close()
		}
	})
}

func (a *App) configureTranslator(prefs config.TranslationPrefs) {
	a.translator = nil
	service, err := providers.NewServiceWithOptions(prefs, a.translationSecrets, nil, providers.ServiceOptions{
		CacheStore:     a.translationCache,
		OfflineCatalog: a.offlineCatalog,
		OfflineRuntime: a.offlineRuntime,
	})
	a.translationInitErr = err
	if err == nil {
		a.translator = service
	}
}

func (a *App) clearTranslationCache() {
	a.cancelTranslations()
	if clearer, ok := a.translator.(interface{ ClearCache() }); ok {
		clearer.ClearCache()
	} else if a.translationCache != nil {
		a.translationCache.ClearTranslations()
	}
	for _, signal := range a.translations {
		signal.Set(messageTranslation{})
	}
}

func (a *App) bindTranslationAccount(cx *core.Scope) {
	var account string
	cx.Effect(func() {
		_ = a.rev.Get()
		// Multi-account mode switches per-account cache DBs in bindSession and
		// removes cache dirs only on logout, so switching accounts must never
		// wipe another account's persisted translations.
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
			a.clearTranslationCache()
			if a.translator != nil {
				a.translator.Close()
			}
			a.configureTranslator(a.translationPrefs.GetUntracked())
			a.roomTranslateSession.Set(map[id.RoomID]bool{})
		}
		account = next
	})
}

func (a *App) cancelTranslations() {
	for message, cancel := range a.translationCancels {
		cancel()
		delete(a.translationCancels, message)
	}
}

func (a *App) cancelMessageTranslation(message *state.Message) {
	if message == nil {
		return
	}
	key := translationMessageRef(message)
	if cancel := a.translationCancels[key]; cancel != nil {
		cancel()
		delete(a.translationCancels, key)
	}
}

func (a *App) hideMessageTranslation(message *state.Message) {
	if message == nil {
		return
	}
	a.cancelMessageTranslation(message)
	signal := a.translationFor(message)
	current := signal.GetUntracked()
	current.Hidden = true
	current.Loading = false
	signal.Set(current)
}

func (a *App) showMessageTranslation(message *state.Message) {
	if message == nil {
		return
	}
	signal := a.translationFor(message)
	current := signal.GetUntracked()
	if current.Hidden && current.Text != "" {
		current.Hidden = false
		signal.Set(current)
	}
}

func translationMessageRef(message *state.Message) translation.MessageRef {
	return translation.MessageRef{RoomID: string(message.RoomID), EventID: string(message.EventID)}
}

func (a *App) translationDisplayMode() config.TranslationDisplayMode {
	if a.translationPrefs != nil && a.translationPrefs.Get().DisplayMode == config.TranslationDisplayBilingual {
		return config.TranslationDisplayBilingual
	}
	return config.TranslationDisplayReplace
}

func expectedTranslationFormat(message *state.Message) translation.TextFormat {
	if message != nil && strings.TrimSpace(message.FormattedBody) != "" {
		return translation.TextHTML
	}
	return translation.TextPlain
}

func translatableMessage(message *state.Message) bool {
	return message != nil && !message.IsIgnored && !message.IsRedacted && !message.IsPending && message.DecryptionError == "" &&
		!message.Unrenderable && !message.IsSticker && message.EventID != "" &&
		!(message.MediaMXC != "" && message.MediaFilename != "" && message.Body == message.MediaFilename &&
			strings.TrimSpace(message.FormattedBody) == "") &&
		(strings.TrimSpace(message.Body) != "" || strings.TrimSpace(message.FormattedBody) != "")
}

func translationMatches(current messageTranslation, message *state.Message, pair translation.LanguagePair) bool {
	return message != nil &&
		(current.Body != "" || current.FormattedBody != "") &&
		current.Body == message.Body &&
		current.FormattedBody == message.FormattedBody &&
		current.Format == expectedTranslationFormat(message) &&
		current.Source == pair.Source &&
		current.Target == pair.Target
}

func (a *App) translationFor(message *state.Message) *core.Signal[messageTranslation] {
	key := translationMessageRef(message)
	signal := a.translations[key]
	if signal == nil {
		signal = core.NewSignal(a.rootCx, messageTranslation{})
		a.translations[key] = signal
		a.translationAdded.Update(func(n uint64) uint64 { return n + 1 })
	}
	return signal
}

func (a *App) translationTarget(cx *core.Scope) translation.Language {
	target := a.translationPrefs.Get().TargetLanguage
	if target == "" {
		target = locales.Catalog.Match(cx.Env().Locale())
	}
	if target == "" {
		target = "en"
	}
	return translation.Language(target)
}

func (a *App) isOwnMessage(message *state.Message) bool {
	if message == nil || message.Sender == "" || a.store == nil {
		return false
	}
	var own id.UserID
	a.store.WithRLock(func(st *state.Store) {
		own = st.Account.UserID
	})
	return own != "" && message.Sender == own
}

func (a *App) roomTranslationPrefs(roomID id.RoomID) config.RoomTranslationPrefs {
	if roomID == "" || a.translationPrefs == nil {
		return config.RoomTranslationPrefs{}
	}
	return a.translationPrefs.Get().Rooms[string(roomID)]
}

func (a *App) saveRoomTranslationPrefs(roomID id.RoomID, roomPrefs config.RoomTranslationPrefs) {
	if roomID == "" {
		return
	}
	if a.accountPrefs().SetTranslationRoom(string(roomID), roomPrefs) {
		a.publishAccountEntry(config.SettingTranslationRooms)
	}
}

func (a *App) isRoomTranslationActive(roomID id.RoomID) bool {
	if roomID == "" || a.translationPrefs == nil || !a.translationPrefs.Get().Enabled {
		return false
	}
	if a.roomTranslationPrefs(roomID).AutoTranslate {
		return true
	}
	return a.roomTranslateSession != nil && a.roomTranslateSession.Get()[roomID]
}

func (a *App) unhideRoomTranslations(roomID id.RoomID) {
	rid := string(roomID)
	for ref, signal := range a.translations {
		if ref.RoomID != rid {
			continue
		}
		current := signal.GetUntracked()
		if current.Hidden && current.Text != "" {
			current.Hidden = false
			signal.Set(current)
		}
	}
}

func (a *App) startRoomTranslation(roomID id.RoomID) {
	if roomID == "" {
		return
	}
	a.unhideRoomTranslations(roomID)
	next := maps.Clone(a.roomTranslateSession.GetUntracked())
	if next == nil {
		next = map[id.RoomID]bool{}
	}
	next[roomID] = true
	a.roomTranslateSession.Set(next)
}

func (a *App) setRoomAutoTranslate(roomID id.RoomID, on bool) {
	if roomID == "" {
		return
	}
	if on {
		a.unhideRoomTranslations(roomID)
	}
	cfg := a.roomTranslationPrefs(roomID)
	cfg.AutoTranslate = on
	a.saveRoomTranslationPrefs(roomID, cfg)
}

// invalidateRoomTranslations drops all in-memory translations, cancels
// running jobs, and clears the provider manager cache for a forgotten room.
func (a *App) invalidateRoomTranslations(roomID id.RoomID) {
	if roomID == "" {
		return
	}
	if a.roomTranslateSession != nil {
		if cur := a.roomTranslateSession.GetUntracked(); cur[roomID] {
			next := maps.Clone(cur)
			delete(next, roomID)
			a.roomTranslateSession.Set(next)
		}
	}
	rid := string(roomID)
	for ref, cancel := range a.translationCancels {
		if ref.RoomID == rid {
			cancel()
			delete(a.translationCancels, ref)
		}
	}
	for ref := range a.translations {
		if ref.RoomID == rid {
			delete(a.translations, ref)
		}
	}
	if inv, ok := a.translator.(interface{ InvalidateRoom(string) }); ok {
		inv.InvalidateRoom(rid)
	}
}

func (a *App) stopRoomTranslation(roomID id.RoomID) {
	if roomID == "" {
		return
	}
	if cur := a.roomTranslateSession.GetUntracked(); cur[roomID] {
		next := maps.Clone(cur)
		delete(next, roomID)
		a.roomTranslateSession.Set(next)
	}
	if cfg := a.roomTranslationPrefs(roomID); cfg.AutoTranslate {
		cfg.AutoTranslate = false
		a.saveRoomTranslationPrefs(roomID, cfg)
	}
	rid := string(roomID)
	for ref, cancel := range a.translationCancels {
		if ref.RoomID == rid {
			cancel()
			delete(a.translationCancels, ref)
		}
	}
	for ref, signal := range a.translations {
		if ref.RoomID != rid {
			continue
		}
		current := signal.GetUntracked()
		if current.Body == "" && current.FormattedBody == "" {
			continue
		}
		current.Hidden = true
		current.Loading = false
		signal.Set(current)
	}
}

func (a *App) translationLanguages(cx *core.Scope, message *state.Message) translation.LanguagePair {
	var source, target string
	if message != nil && message.RoomID != "" {
		room := a.roomTranslationPrefs(message.RoomID)
		source = room.SourceLanguage
		target = room.TargetLanguage
	}
	if target == "" {
		return translation.LanguagePair{Source: translation.Language(source), Target: a.translationTarget(cx)}
	}
	return translation.LanguagePair{Source: translation.Language(source), Target: translation.Language(target)}
}

func (a *App) defaultTranslationProvider() string {
	provider := a.translationPrefs.Get().DefaultProvider
	if provider == "" {
		return providers.GoogleWebID
	}
	return provider
}

func (a *App) translateMessage(cx *core.Scope, message *state.Message, refresh bool) {
	if !a.translationPrefs.Get().Enabled {
		return
	}
	pair := a.translationLanguages(cx, message)
	key, request, ok := translation.RequestForMessage(message, pair)
	if !ok {
		return
	}
	signal := a.translationFor(message)
	current := signal.GetUntracked()
	provider := a.defaultTranslationProvider()
	if current.Loading && translationMatches(current, message, pair) && current.Provider == provider && !refresh {
		return
	}
	if cancel := a.translationCancels[key]; cancel != nil {
		cancel()
	}
	a.translationSequence++
	version := a.translationSequence
	next := messageTranslation{
		Body:          message.Body,
		FormattedBody: message.FormattedBody,
		Format:        request.Format,
		Source:        pair.Source,
		Target:        pair.Target,
		Provider:      provider,
		Loading:       true,
		Version:       version,
	}
	signal.Set(next)
	if a.translator == nil {
		next.Loading = false
		next.Err = a.translationInitErr
		signal.Set(next)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.translationCancels[key] = cancel
	translator := a.translator
	root := a.rootCx
	go func() {
		result, err := translator.Translate(ctx, provider, key, request, refresh)
		root.Post(func() {
			if ctx.Err() != nil || signal.GetUntracked().Version != version {
				return
			}
			delete(a.translationCancels, key)
			cancel()
			next.Loading = false
			next.Err = err
			if err == nil {
				if validationErr := result.ValidateAgainst(request); validationErr != nil {
					next.Err = validationErr
				} else {
					next.Text = result.Segments[0].Text
				}
			}
			signal.Set(next)
		})
	}()
}

func (a *App) translationError(cx *core.Scope, err error) string {
	if netproxy.IsProxyError(err) {
		return locales.ConnProblemProxy(cx)
	}
	var failure *translation.Error
	if errors.As(err, &failure) {
		switch failure.Kind {
		case translation.ErrorCredentials:
			return locales.TranslationCredentials(cx)
		case translation.ErrorModelRequired:
			return locales.TranslationModel(cx)
		case translation.ErrorUnavailable, translation.ErrorServiceRequired:
			return locales.TranslationUnavailable(cx)
		case translation.ErrorUnsupportedLanguage:
			return locales.TranslationLanguageUnsupported(cx)
		}
	}
	return locales.TranslationFailed(cx)
}

func (a *App) translationProviderName(cx *core.Scope, id string) string {
	kind := id
	for _, provider := range a.translationPrefs.Get().Providers {
		if provider.ID == id {
			kind = provider.Kind
			break
		}
	}
	switch kind {
	case providers.OfflineID:
		return locales.TranslationOffline(cx)
	case providers.AppleTranslateID:
		return locales.TranslationApple(cx)
	case providers.GoogleWebID:
		return locales.TranslationGoogleWeb(cx)
	case providers.MicrosoftEdgeID:
		return locales.TranslationEdge(cx)
	case providers.GoogleCloudID:
		return locales.TranslationGoogleCloud(cx)
	case providers.AzureTranslatorID:
		return locales.TranslationAzure(cx)
	case providers.DeepLID:
		return locales.TranslationDeepl(cx)
	case providers.DeepLXID:
		return locales.TranslationDeeplx(cx)
	case providers.OllamaID:
		return locales.TranslationOllama(cx)
	case providers.LMStudioID:
		return locales.TranslationLMStudio(cx)
	case providers.OpenAICompatibleID:
		return locales.TranslationOpenAICompatible(cx)
	}
	return id
}

func isTranslationModelRequired(err error) bool {
	var failure *translation.Error
	return errors.As(err, &failure) && failure.Kind == translation.ErrorModelRequired
}

func translatedPlainText(text string, format translation.TextFormat) string {
	if format == translation.TextHTML {
		return mxhtml.Parse(text).PlainText()
	}
	return text
}

func translatedMarkdown(text string, format translation.TextFormat) string {
	if format == translation.TextHTML {
		return markdownDisplayDocument(mxhtml.Parse(text)).Markdown()
	}
	return text
}

func (a *App) bindRowTranslation(cx *core.Scope, msgAt func() *state.Message) func() messageTranslation {
	var mountedRef translation.MessageRef
	cx.Effect(func() {
		message := msgAt()
		if message == nil {
			mountedRef = translation.MessageRef{}
			return
		}
		mountedRef = translationMessageRef(message)
		signal := a.translations[mountedRef]
		eligible := translatableMessage(message) && message.RoomID != ""
		auto := eligible && a.isRoomTranslationActive(message.RoomID) && !a.isOwnMessage(message)
		if signal == nil && !auto {
			if eligible && a.translationPrefs != nil && a.translationPrefs.Get().Enabled {
				_ = a.translationAdded.Get()
			}
			return
		}
		var current messageTranslation
		if signal != nil {
			if auto {
				// Clearing the cache or cancelling a request must not restart it.
				current = signal.GetUntracked()
			} else {
				current = signal.Get()
			}
			if (current.Body != "" || current.FormattedBody != "") &&
				(!eligible || !translationMatches(current, message, a.translationLanguages(cx, message))) {
				a.cancelMessageTranslation(message)
				signal.Set(messageTranslation{})
				current = messageTranslation{}
			}
		}
		if auto && !current.Hidden && !current.Loading && current.Text == "" && current.Err == nil {
			a.translateMessage(cx, message, false)
		}
	})
	cx.Cleanup(func() {
		if mountedRef.EventID == "" {
			return
		}
		signal := a.translations[mountedRef]
		if signal == nil {
			return
		}
		if current := signal.GetUntracked(); current.Loading {
			if cancel := a.translationCancels[mountedRef]; cancel != nil {
				cancel()
				delete(a.translationCancels, mountedRef)
			}
			current.Loading = false
			current.Body = ""
			current.FormattedBody = ""
			signal.Set(current)
		}
	})
	hidden := messageTranslation{Hidden: true}
	displayed := hidden
	var displayedRef translation.MessageRef
	return core.NewMemo(cx, func() messageTranslation {
		message := msgAt()
		if !translatableMessage(message) || message.RoomID == "" || a.translationPrefs == nil || !a.translationPrefs.Get().Enabled {
			displayed = hidden
			return hidden
		}
		ref := translationMessageRef(message)
		signal := a.translations[ref]
		if signal == nil {
			// A menu action can start translation without changing the row snapshot.
			_ = a.translationAdded.Get()
			displayed = hidden
			return hidden
		}
		current := signal.Get()
		if !translationMatches(current, message, a.translationLanguages(cx, message)) {
			current = hidden
		}
		if displayedRef != ref {
			displayedRef, displayed = ref, hidden
		}
		if current.Hidden || a.chatView == nil || !a.chatView.IsMotionHeld() {
			displayed = current
		}
		return displayed
	}).Get
}

func (a *App) messageTranslationStatusRow(cx *core.Scope, msgAt func() *state.Message, value func() messageTranslation) core.Node {
	shouldShow := func() bool {
		current := value()
		if current.Hidden || (current.Body == "" && current.FormattedBody == "") {
			return false
		}
		if a.translationDisplayMode() == config.TranslationDisplayReplace && showMessageBodyText(msgAt()) {
			return current.Loading || current.Err != nil
		}
		return true
	}
	return core.Show{When: shouldShow, Then: func(rowCx *core.Scope) core.Node {
		return core.View{
			Style: core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignStretch,
				Gap:        uiPt(8),
				Margin:     core.Edges{Top: uiPt(4)},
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
					Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
					Children: []core.Node{
						core.Show{
							When: func() bool { return value().Loading },
							Then: func(*core.Scope) core.Node {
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
											ContentFunc: func() string { return locales.TranslationLoading(rowCx) },
											StyleFunc: func() core.Style {
												return core.Style{FontSize: a.chatTextPt(uiPt(13)), LineHeight: a.chatTextPt(uiPt(20)), Color: a.roles().TextSecondary}
											},
										},
									},
								}
							},
						},
						core.Show{
							When: func() bool { current := value(); return !current.Loading && current.Err != nil },
							Then: func(*core.Scope) core.Node {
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
											ContentFunc: func() string { return a.translationError(rowCx, value().Err) },
											StyleFunc: func() core.Style {
												return core.Style{FontSize: a.chatTextPt(uiPt(13)), LineHeight: a.chatTextPt(uiPt(20)), Color: a.roles().TextSecondary}
											},
										},
										a.adwCompactButton(rowCx, func() string { return locales.MsgRetry(rowCx) }, adwButtonFlat, func() {
											a.translateMessage(rowCx, msgAt(), true)
										}),
										core.Show{
											When: func() bool { return isTranslationModelRequired(value().Err) },
											Then: func(btnCx *core.Scope) core.Node {
												return withTestID(
													a.adwCompactButton(btnCx, func() string { return locales.TranslationOpenSettings(btnCx) }, adwButtonFlat, func() {
														a.openSettingsTab("translation-service")
													}),
													"translation-error-open-settings",
												)
											},
										},
									},
								}
							},
						},
						core.Show{
							When: func() bool {
								current := value()
								return !current.Loading && current.Err == nil && current.Text != "" &&
									!(a.translationDisplayMode() == config.TranslationDisplayReplace && showMessageBodyText(msgAt()))
							},
							Then: func(*core.Scope) core.Node {
								var cachedReady bool
								var cachedFormat translation.TextFormat
								var cachedSrc string
								var cachedMarkdown string
								return core.Text{
									ContentFunc: func() string {
										current := value()
										if cachedReady && cachedFormat == current.Format && cachedSrc == current.Text {
											return cachedMarkdown
										}
										cachedReady = true
										cachedFormat = current.Format
										cachedSrc = current.Text
										cachedMarkdown = translatedMarkdown(current.Text, current.Format)
										return cachedMarkdown
									},
									Selectable: core.SelectableOn,
									StyleFunc: func() core.Style {
										p := a.roles()
										return core.Style{
											FontSize:       a.chatTextPt(uiPt(13.5)),
											LineHeight:     a.chatTextPt(uiPt(20)),
											Color:          p.TextMuted,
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
