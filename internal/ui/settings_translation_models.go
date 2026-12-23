// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/netproxy"
	"crychic/internal/secretstore"
	"crychic/internal/translation"
	"crychic/internal/translation/providers"
)

type draftSecretStore struct {
	base      secretstore.Store
	overrides map[string]string
}

func (s draftSecretStore) Get(key string) (string, bool, error) {
	if value, ok := s.overrides[key]; ok {
		return value, true, nil
	}
	if s.base == nil {
		return "", false, nil
	}
	return s.base.Get(key)
}

func (s draftSecretStore) Set(string, string) error {
	return errors.New("read-only draft secret store")
}
func (s draftSecretStore) Delete(string) error { return errors.New("read-only draft secret store") }

func isLLMTranslationKind(kind string) bool {
	return kind == providers.OllamaID || kind == providers.LMStudioID || kind == providers.OpenAICompatibleID
}

func defaultProviderEndpoint(kind string) string {
	switch kind {
	case providers.OllamaID:
		return "http://localhost:11434"
	case providers.LMStudioID:
		return "http://localhost:1234/v1"
	case providers.OpenAICompatibleID:
		return "https://api.openai.com/v1"
	default:
		return ""
	}
}

var newZeroConfigTranslationProvider = func(prefs config.TranslationProviderPrefs) (translation.Provider, error) {
	return providers.NewConfigured(prefs, nil, nil, nil)
}

func (s *settingsState) translationProviderConfig(cx *core.Scope, initial config.TranslationProviderPrefs) core.Node {
	a := s.app
	kind := initial.Kind
	if kind == "" {
		kind = initial.ID
		initial.Kind = kind
	}
	if initial.Endpoint == "" {
		initial.Endpoint = defaultProviderEndpoint(kind)
	}
	if kind == providers.GoogleCloudID && initial.APIVersion == "" {
		initial.APIVersion = "v2"
	}

	saved := core.NewSignalFunc(cx, initial, nil)
	endpoint := core.NewSignal(cx, initial.Endpoint)
	key := core.NewSignal(cx, "")
	queryToken := core.NewSignal(cx, "")
	model := core.NewSignal(cx, initial.Model)
	apiVersion := core.NewSignal(cx, initial.APIVersion)
	projectID := core.NewSignal(cx, initial.ProjectID)
	region := core.NewSignal(cx, initial.Region)
	resourceID := core.NewSignal(cx, initial.ResourceID)
	stream := core.NewSignal(cx, initial.Stream)
	models := core.NewSignalFunc(cx, []string(nil), nil)
	testingConn := core.NewSignal(cx, false)
	refreshingModels := core.NewSignal(cx, false)
	status := core.NewSignal(cx, "")

	var cancel context.CancelFunc
	var version uint64
	cx.Cleanup(func() {
		if cancel != nil {
			cancel()
		}
	})

	busy := func() bool { return testingConn.Get() || refreshingModels.Get() }

	draft := func() config.TranslationProviderPrefs {
		prefs := saved.GetUntracked()
		prefs.Kind = kind
		prefs.Enabled = true
		prefs.Endpoint = strings.TrimRight(strings.TrimSpace(endpoint.GetUntracked()), "/")
		prefs.Model = strings.TrimSpace(model.GetUntracked())
		prefs.Region = strings.TrimSpace(region.GetUntracked())
		prefs.ResourceID = strings.TrimSpace(resourceID.GetUntracked())
		prefs.ProjectID = strings.TrimSpace(projectID.GetUntracked())
		prefs.Stream = stream.GetUntracked()
		if kind == providers.GoogleCloudID {
			prefs.APIVersion = apiVersion.GetUntracked()
			if prefs.APIVersion == "v3" {
				prefs.AuthMode = "bearer"
			} else {
				prefs.AuthMode = ""
			}
		}
		return prefs
	}

	hasChanges := func() bool {
		base := saved.Get()
		if !base.Enabled || key.Get() != "" || queryToken.Get() != "" {
			return true
		}
		if strings.TrimRight(strings.TrimSpace(endpoint.Get()), "/") != strings.TrimRight(strings.TrimSpace(base.Endpoint), "/") {
			return true
		}
		if strings.TrimSpace(model.Get()) != strings.TrimSpace(base.Model) ||
			strings.TrimSpace(region.Get()) != strings.TrimSpace(base.Region) ||
			strings.TrimSpace(resourceID.Get()) != strings.TrimSpace(base.ResourceID) ||
			strings.TrimSpace(projectID.Get()) != strings.TrimSpace(base.ProjectID) ||
			stream.Get() != base.Stream {
			return true
		}
		if kind == providers.GoogleCloudID && apiVersion.Get() != base.APIVersion {
			return true
		}
		return false
	}

	invalidate := func() {
		version++
		if cancel != nil {
			cancel()
			cancel = nil
		}
		testingConn.Set(false)
		refreshingModels.Set(false)
		status.Set("")
	}

	type account struct{ endpoint, key string }
	core.Watch(cx, func() account { return account{endpoint.Get(), key.Get()} }, func(account) {
		invalidate()
		models.Set(nil)
	})
	type request struct {
		queryToken, model, apiVersion, projectID, region, resourceID string
		stream                                                       bool
	}
	core.Watch(cx, func() request {
		return request{
			queryToken: queryToken.Get(), model: model.Get(), apiVersion: apiVersion.Get(), projectID: projectID.Get(),
			region: region.Get(), resourceID: resourceID.Get(), stream: stream.Get(),
		}
	}, func(request) { invalidate() })

	save := func() {
		invalidate()
		prefs := draft()
		if _, err := providers.NewConfigured(prefs, a.translationSecrets, nil, nil); err != nil {
			status.Set("invalid")
			return
		}
		if value := key.GetUntracked(); value != "" {
			if strings.ContainsAny(value, "\r\n") || a.translationSecrets == nil {
				status.Set("credential")
				return
			}
			reference := prefs.CredentialID
			if reference == "" {
				reference = "translation/" + prefs.ID
			}
			if err := a.translationSecrets.Set(reference, value); err != nil {
				status.Set("credential")
				return
			}
			prefs.CredentialID = reference
		}
		if kind == providers.DeepLXID {
			if value := queryToken.GetUntracked(); value != "" {
				if strings.ContainsAny(value, "\r\n") || a.translationSecrets == nil {
					status.Set("credential")
					return
				}
				reference := prefs.QueryTokenID
				if reference == "" {
					reference = "translation/" + prefs.ID + "/query"
				}
				if err := a.translationSecrets.Set(reference, value); err != nil {
					status.Set("credential")
					return
				}
				prefs.QueryTokenID = reference
			}
		}
		saved.Set(prefs)
		a.saveTranslationPrefs(func(settings *config.TranslationPrefs) {
			settings.DefaultProvider = prefs.ID
			for i := range settings.Providers {
				settings.Providers[i].Enabled = false
			}
			index := slices.IndexFunc(settings.Providers, func(item config.TranslationProviderPrefs) bool { return item.ID == prefs.ID })
			if index < 0 {
				settings.Providers = append(settings.Providers, prefs)
			} else {
				settings.Providers[index] = prefs
			}
		})
		key.Set("")
		queryToken.Set("")
		cx.Post(func() { status.Set("saved") })
	}

	probe := func(connection bool) {
		invalidate()
		prefs := draft()
		secrets := a.translationSecrets
		overrides := map[string]string{}
		if value := key.GetUntracked(); value != "" {
			ref := prefs.CredentialID
			if ref == "" {
				ref = "translation/" + prefs.ID
			}
			prefs.CredentialID = ref
			overrides[ref] = value
		}
		if kind == providers.DeepLXID {
			if value := queryToken.GetUntracked(); value != "" {
				ref := prefs.QueryTokenID
				if ref == "" {
					ref = "translation/" + prefs.ID + "/query"
				}
				prefs.QueryTokenID = ref
				overrides[ref] = value
			}
		}
		if len(overrides) > 0 {
			secrets = draftSecretStore{base: secrets, overrides: overrides}
		}
		provider, err := providers.NewConfigured(prefs, secrets, nil, nil)
		if err != nil {
			status.Set("invalid")
			return
		}
		seconds := prefs.TimeoutSeconds
		if seconds == 0 {
			seconds = 120
		}
		if !connection || !isLLMTranslationKind(kind) {
			seconds = 15
		}
		ctx, stop := context.WithTimeout(context.Background(), time.Duration(seconds)*time.Second)
		cancel = stop
		requestVersion := version
		if connection {
			testingConn.Set(true)
		} else {
			refreshingModels.Set(true)
		}
		pair := a.translationTarget(cx)
		go func() {
			defer stop()
			var list []string
			var failure error
			if connection {
				failure = providers.CheckConnection(ctx, provider, translation.LanguagePair{Target: pair})
			} else if lister, ok := provider.(providers.ModelLister); ok {
				list, failure = lister.Models(ctx)
			} else {
				failure = errors.New("provider does not support listing models")
			}
			cx.Post(func() {
				if requestVersion != version {
					return
				}
				testingConn.Set(false)
				refreshingModels.Set(false)
				if failure != nil {
					if netproxy.IsProxyError(failure) {
						status.Set("proxy")
						return
					}
					var te *translation.Error
					if errors.As(failure, &te) && te.Kind == translation.ErrorCredentials {
						status.Set("credential")
						return
					}
					status.Set("unavailable")
					return
				}
				if connection {
					status.Set("connected")
					return
				}
				models.Set(list)
				if len(list) == 0 {
					status.Set("empty")
				} else {
					status.Set("connected")
				}
			})
		}()
	}

	keyPlaceholder := func(optional bool) func() string {
		return func() string {
			if saved.Get().CredentialID != "" {
				return locales.TranslationKeySavedPlaceholder(cx)
			}
			if optional {
				return locales.TranslationOptionalPlaceholder(cx)
			}
			return ""
		}
	}

	var rows []core.Node
	switch kind {
	case providers.GoogleCloudID:
		rows = []core.Node{
			a.adwInlineToggleRow(cx, func() string { return locales.TranslationAPIVersion(cx) }, []adwToggleOption{
				{
					LabelFunc: func() string { return "v2" },
					Active:    func() bool { return apiVersion.Get() != "v3" },
					OnPress:   func() { apiVersion.Set("v2") },
				},
				{
					LabelFunc: func() string { return "v3" },
					Active:    func() bool { return apiVersion.Get() == "v3" },
					OnPress:   func() { apiVersion.Set("v3") },
				},
			}),
			core.View{
				Children: []core.Node{
					a.adwEntryRowWithSuffixFunc(cx, func() string {
						if apiVersion.Get() == "v3" {
							return locales.TranslationBearerToken(cx)
						}
						return locales.TranslationCredential(cx)
					}, keyPlaceholder(false), key, true, save, nil),
					core.Show{
						When: func() bool { return apiVersion.Get() == "v3" },
						Then: func(v3Cx *core.Scope) core.Node {
							return core.Group{
								core.View{StyleFunc: func() core.Style { return core.Style{Height: core.Pt(1), Background: a.roles().Hairline} }},
								a.adwEntryRowFunc(v3Cx, func() string { return locales.TranslationProjectID(v3Cx) }, nil, projectID, false, save),
								core.View{StyleFunc: func() core.Style { return core.Style{Height: core.Pt(1), Background: a.roles().Hairline} }},
								a.adwEntryRowFunc(v3Cx, func() string { return locales.TranslationRegion(v3Cx) }, func() string { return "global" }, region, false, save),
							}
						},
					},
				},
			},
		}
	case providers.AzureTranslatorID:
		rows = []core.Node{
			a.adwEntryRowWithSuffixFunc(cx, func() string { return locales.TranslationCredential(cx) }, keyPlaceholder(false), key, true, save, nil),
			a.adwEntryRowFunc(cx, func() string { return locales.TranslationRegion(cx) }, func() string { return locales.TranslationOptionalPlaceholder(cx) }, region, false, save),
			a.adwEntryRowFunc(cx, func() string { return locales.TranslationResourceID(cx) }, func() string { return locales.TranslationOptionalPlaceholder(cx) }, resourceID, false, save),
		}
	case providers.DeepLID:
		rows = []core.Node{
			a.adwEntryRowWithSuffixFunc(cx, func() string { return locales.TranslationCredential(cx) }, keyPlaceholder(false), key, true, save, nil),
			a.adwEntryRowFunc(cx, func() string { return locales.TranslationServiceAddress(cx) }, func() string { return "https://api.deepl.com" }, endpoint, false, save),
		}
	case providers.DeepLXID:
		rows = []core.Node{
			a.adwEntryRowFunc(cx, func() string { return locales.TranslationServiceAddress(cx) }, func() string { return "http://localhost:1188" }, endpoint, false, save),
			a.adwEntryRowWithSuffixFunc(cx, func() string { return locales.TranslationCredential(cx) }, keyPlaceholder(true), key, true, save, nil),
			a.adwEntryRowWithSuffixFunc(cx, func() string { return locales.TranslationQueryToken(cx) }, func() string {
				if saved.Get().QueryTokenID != "" {
					return locales.TranslationKeySavedPlaceholder(cx)
				}
				return locales.TranslationOptionalPlaceholder(cx)
			}, queryToken, true, save, nil),
		}
	default:
		// LLM backends: Ollama, LM Studio, OpenAI compatible.
		modelSuffix := core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(2), FlexShrink: core.NoShrink},
			Children: []core.Node{
				core.Dynamic(func(dropCx *core.Scope) core.Node {
					list := models.Get()
					if len(list) == 0 {
						return core.Group{}
					}
					trigger := core.View{
						Tooltip: a.tooltipFunc(func() string { return locales.TranslationSelectModel(dropCx) }),
						StyleFunc: func() core.Style {
							return core.Style{
								Width:          core.Pt(uiPt(30)),
								Height:         core.Pt(uiPt(30)),
								CornerRadius:   uiPt(7),
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Cursor:         core.CursorPointer,
								Hover:          &core.Style{Background: a.roles().Active},
							}
						},
						Children: []core.Node{
							core.Icon{
								SVG: lucide.ChevronDown(),
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(15), Color: a.roles().TextMuted}
								},
							},
						},
					}
					return a.adwDropdownMenu(
						core.Style{},
						core.AlignEnd,
						func() string { return locales.TranslationSelectModel(dropCx) },
						"translation-model-"+initial.ID,
						trigger,
						core.Func(func(menuCx *core.Scope) core.Node {
							query := core.NewSignal(menuCx, "")
							return core.View{
								Style: core.Style{MinWidth: core.Pt(uiPt(240)), Gap: uiPt(4)},
								Children: []core.Node{
									core.View{
										TestID: "translation-model-search-" + initial.ID,
										Children: []core.Node{
											a.adwSearchField(menuCx, query,
												func() string { return locales.TranslationSearchModels(menuCx) },
												func() string { return locales.TranslationSearchModels(menuCx) },
												true, nil, query.Set, core.Edges{}),
										},
									},
									core.Scroll{
										Style: core.Style{MaxHeight: core.Pt(uiPt(240))},
										Children: []core.Node{
											core.Dynamic(func(listCx *core.Scope) core.Node {
												q := strings.ToLower(strings.TrimSpace(query.Get()))
												items := make([]core.Node, 0, len(list))
												for _, id := range list {
													if !strings.Contains(strings.ToLower(id), q) {
														continue
													}
													modelID := id
													items = append(items, a.adwContextMenuRadioItemFunc(
														nil,
														func() string { return modelID },
														func() bool { return model.Get() == modelID },
														func() { model.Set(modelID) },
													))
												}
												if len(items) == 0 {
													return core.Text{
														ContentFunc: func() string { return locales.TranslationNoMatchingModels(listCx) },
														StyleFunc: func() core.Style {
															return core.Style{Padding: core.All(uiPt(8)), FontSize: uiPt(13), Color: a.roles().TextMuted}
														},
													}
												}
												return core.Group(items)
											}),
										},
									},
								},
							}
						}),
					)
				}),
				core.View{
					Style: core.Style{
						Width:          core.Pt(uiPt(30)),
						Height:         core.Pt(uiPt(30)),
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						FlexShrink:     core.NoShrink,
					},
					Children: []core.Node{
						core.Show{
							When: refreshingModels.Get,
							Then: func(*core.Scope) core.Node {
								return nsui.Spinner{Size: uiPt(14), LineWidth: uiPt(2), Tint: func() core.Color { return a.roles().Accent }}
							},
							Else: func(btnCx *core.Scope) core.Node {
								return withTestID(
									a.adwIconButtonFunc(btnCx, lucide.RefreshCw, func() string { return locales.TranslationRefreshModels(btnCx) }, nil, func() {
										if !busy() {
											probe(false)
										}
									}),
									"translation-refresh-models-"+initial.ID,
								)
							},
						},
					},
				},
			},
		}
		rows = []core.Node{
			a.adwEntryRowFunc(cx, func() string { return locales.TranslationServiceAddress(cx) }, nil, endpoint, false, save),
			a.adwEntryRowWithSuffixFunc(cx, func() string { return locales.TranslationCredential(cx) }, keyPlaceholder(kind != providers.OpenAICompatibleID), key, true, save, nil),
			a.adwEntryRowWithSuffixFunc(cx, func() string { return locales.TranslationModelChoice(cx) }, nil, model, false, save, modelSuffix),
			a.adwSwitchRowFunc(cx, func() string { return locales.TranslationStream(cx) }, nil, stream.Get, nil, stream.Set),
		}
	}

	statusText := func() string {
		if testingConn.Get() || refreshingModels.Get() {
			return locales.TranslationTesting(cx)
		}
		switch status.Get() {
		case "saved":
			if saved.Get().CredentialID != "" {
				return locales.TranslationSavedKey(cx)
			}
			return locales.TranslationServiceSaved(cx)
		case "invalid":
			return locales.TranslationServiceInvalid(cx)
		case "credential":
			return locales.TranslationCredentials(cx)
		case "proxy":
			return locales.ConnProblemProxy(cx)
		case "unavailable":
			return locales.TranslationUnavailable(cx)
		case "empty":
			return locales.TranslationModelsEmpty(cx)
		case "connected":
			return locales.TranslationConnected(cx)
		default:
			return ""
		}
	}

	footer := core.View{
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Gap:            uiPt(8),
			MinHeight:      core.Pt(uiPt(34)),
			Padding:        edgesXY(uiPt(2), uiPt(2)),
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: statusText,
				StyleFunc: func() core.Style {
					p := a.roles()
					c := p.TextSecondary
					if !testingConn.Get() && !refreshingModels.Get() {
						switch status.Get() {
						case "connected", "saved":
							c = p.Success
						case "invalid", "credential", "proxy", "unavailable":
							c = p.Danger
						}
					}
					return core.Style{
						FlexGrow:   1,
						FlexShrink: core.Shrink(1),
						MinWidth:   core.Pt(0),
						FontSize:   uiPt(12.5),
						Color:      c,
					}
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(8), FlexShrink: core.NoShrink},
				Children: []core.Node{
					withTestID(
						a.adwCompactButtonDisabled(cx, func() string { return locales.TranslationTestConnection(cx) }, adwButtonFlat, busy, func() {
							if !busy() {
								probe(true)
							}
						}),
						"translation-test-connection",
					),
					withTestID(
						a.adwCompactButtonDisabled(cx, func() string { return locales.TranslationSave(cx) }, adwButtonSuggested, func() bool {
							return busy() || !hasChanges()
						}, save),
						"translation-save-service",
					),
				},
			},
		},
	}

	return core.View{
		Style: core.Style{Gap: uiPt(8)},
		Children: []core.Node{
			a.adwPreferencesGroupFunc(cx, func() string { return a.translationProviderName(cx, initial.ID) }, nil, rows...),
			footer,
		},
	}
}
