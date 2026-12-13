// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/secretstore"
	"crychic/internal/state"
	"crychic/internal/translation"
	"crychic/internal/translation/providers"
)

type messageTranslator interface {
	Translate(context.Context, string, translation.MessageRef, translation.Request, bool) (translation.Result, error)
	Close()
}

type translationState struct {
	translationPrefs    *core.Signal[config.TranslationPrefs]
	translationSecrets  secretstore.Store
	translator          messageTranslator
	translationInitErr  error
	translations        map[translation.MessageRef]*core.Signal[messageTranslation]
	translationCancels  map[translation.MessageRef]context.CancelFunc
	translationSequence uint64
}

type messageTranslation struct {
	Body     string
	Source   translation.Language
	Target   translation.Language
	Provider string
	Text     string
	Err      error
	Loading  bool
	Hidden   bool
	Version  uint64
}

func (a *App) SetTranslationSecrets(store secretstore.Store) { a.translationSecrets = store }

func (a *App) initTranslation(cx *core.Scope, prefs config.TranslationPrefs) {
	a.translationPrefs = core.NewSignalFunc(cx, prefs, nil)
	a.translations = make(map[translation.MessageRef]*core.Signal[messageTranslation])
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
	service, err := providers.NewService(prefs, a.translationSecrets, nil)
	a.translationInitErr = err
	if err == nil {
		a.translator = service
	}
}

func (a *App) bindTranslationAccount(cx *core.Scope) {
	var account string
	cx.Effect(func() {
		_ = a.rev.Get()
		var next string
		a.store.WithRLock(func(st *state.Store) {
			if st.Account.LoggedIn {
				next = string(st.Account.UserID)
			}
		})
		if account != "" && account != next {
			a.cancelTranslations()
			if a.translator != nil {
				a.translator.Close()
			}
			a.configureTranslator(a.translationPrefs.GetUntracked())
			for _, signal := range a.translations {
				signal.Set(messageTranslation{})
			}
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

func translationMessageRef(message *state.Message) translation.MessageRef {
	return translation.MessageRef{RoomID: string(message.RoomID), EventID: string(message.EventID)}
}

func translatableMessage(message *state.Message) bool {
	return message != nil && !message.IsRedacted && !message.IsPending && message.DecryptionError == "" && strings.TrimSpace(message.Body) != "" && message.EventID != ""
}

func translationMatches(current messageTranslation, message *state.Message, pair translation.LanguagePair) bool {
	return message != nil && current.Body != "" && current.Body == message.Body && current.Source == pair.Source && current.Target == pair.Target
}

func (a *App) translationFor(message *state.Message) *core.Signal[messageTranslation] {
	key := translationMessageRef(message)
	signal := a.translations[key]
	if signal == nil {
		signal = core.NewSignal(a.rootCx, messageTranslation{})
		a.translations[key] = signal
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

func (a *App) translationLanguages(cx *core.Scope, _ *state.Message) translation.LanguagePair {
	return translation.LanguagePair{Target: a.translationTarget(cx)}
}

func (a *App) defaultTranslationProvider() string {
	provider := a.translationPrefs.Get().DefaultProvider
	if provider == "" {
		return providers.GoogleWebID
	}
	return provider
}

func (a *App) translateMessage(cx *core.Scope, message *state.Message, refresh bool) {
	if !translatableMessage(message) || !a.translationPrefs.Get().Enabled {
		return
	}
	signal := a.translationFor(message)
	current := signal.GetUntracked()
	provider := a.defaultTranslationProvider()
	pair := a.translationLanguages(cx, message)
	if current.Loading && translationMatches(current, message, pair) && current.Provider == provider && !refresh {
		return
	}
	key := translationMessageRef(message)
	if cancel := a.translationCancels[key]; cancel != nil {
		cancel()
	}
	a.translationSequence++
	version := a.translationSequence
	next := messageTranslation{Body: message.Body, Source: pair.Source, Target: pair.Target, Provider: provider, Loading: true, Version: version}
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
	request := translation.Request{Languages: pair, Format: translation.TextPlain, Segments: []translation.Segment{{Text: message.Body}}}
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

func (a *App) messageTranslationRow(cx *core.Scope, msgAt func() *state.Message) core.Node {
	value := func() messageTranslation {
		message := msgAt()
		if !translatableMessage(message) || !a.translationPrefs.Get().Enabled {
			return messageTranslation{Hidden: true}
		}
		current := a.translationFor(message).Get()
		if !translationMatches(current, message, a.translationLanguages(cx, message)) {
			return messageTranslation{Hidden: true}
		}
		return current
	}
	sourceValue := value
	displayed := core.NewSignal(cx, messageTranslation{})
	cx.Effect(func() {
		current := sourceValue()
		held := a.chatView != nil && a.chatView.dragHeldSig != nil && a.chatView.dragHeldSig.Get()
		if !held || current.Hidden {
			displayed.Set(current)
		}
	})
	value = displayed.Get
	cx.Effect(func() {
		message := msgAt()
		if message == nil {
			return
		}
		signal := a.translationFor(message)
		current := signal.Get()
		if current.Body != "" && (!translatableMessage(message) || !translationMatches(current, message, a.translationLanguages(cx, message))) {
			a.cancelMessageTranslation(message)
			signal.Set(messageTranslation{})
		}
	})
	return core.Show{When: func() bool { current := value(); return !current.Hidden && current.Body != "" }, Then: func(rowCx *core.Scope) core.Node {
		return core.View{
			Style: core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignStretch,
				Gap:        8,
				Margin:     core.Edges{Top: 4},
				MinWidth:   core.Pt(0),
			},
			Children: []core.Node{
				core.View{
					StyleFunc: func() core.Style {
						return core.Style{
							Width:        core.Pt(2),
							CornerRadius: 1,
							Background:   a.palette().Surface2,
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
									Style: core.Style{
										Direction:  core.Row,
										AlignItems: core.AlignCenter,
										Gap:        6,
										MinHeight:  core.Pt(20),
									},
									Children: []core.Node{
										nsui.Spinner{Size: 12, LineWidth: 1.75, Tint: func() core.Color { return a.palette().Subtext1 }},
										core.Text{
											ContentFunc: func() string { return locales.TranslationLoading(rowCx) },
											StyleFunc: func() core.Style {
												return core.Style{FontSize: 13, LineHeight: 20, Color: a.palette().Subtext1}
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
									Style: core.Style{
										Direction:  core.Row,
										Wrap:       core.Wrap,
										AlignItems: core.AlignCenter,
										ColumnGap:  8,
										RowGap:     4,
										MinHeight:  core.Pt(20),
									},
									Children: []core.Node{
										core.Text{
											ContentFunc: func() string { return a.translationError(rowCx, value().Err) },
											StyleFunc: func() core.Style {
												return core.Style{FontSize: 13, LineHeight: 20, Color: a.palette().Subtext1}
											},
										},
										a.adwCompactButton(rowCx, func() string { return locales.MsgRetry(rowCx) }, adwButtonFlat, func() {
											a.translateMessage(rowCx, msgAt(), true)
										}),
									},
								}
							},
						},
						core.Show{
							When: func() bool { current := value(); return !current.Loading && current.Err == nil && current.Text != "" },
							Then: func(*core.Scope) core.Node {
								return core.Text{
									ContentFunc: func() string { return value().Text },
									Selectable:  core.SelectableOn,
									StyleFunc: func() core.Style {
										p := a.palette()
										return core.Style{
											FontSize:       13.5,
											LineHeight:     20,
											Color:          p.Subtext0,
											SelectionColor: p.SelectionBG,
											MinHeight:      core.Pt(20),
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
