// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package providers

import (
	"context"
	"net/http"
	"time"

	"crychic/internal/config"
	"crychic/internal/secretstore"
	"crychic/internal/translation"
	"crychic/internal/translation/offline"
)

// Service holds immutable configured providers and a task manager for each.
// Its owner replaces the service when preferences change.
type Service struct {
	managers            map[string]*translation.Manager
	configurationErrors map[string]error
	cacheStore          translation.CacheStore
}

func NewService(prefs config.TranslationPrefs, secrets secretstore.Store, client *http.Client) (*Service, error) {
	return NewServiceWithCache(prefs, secrets, client, nil)
}

// ServiceOptions configures optional shared dependencies for a Service.
type ServiceOptions struct {
	CacheStore     translation.CacheStore
	OfflineCatalog *offline.Catalog
	OfflineRuntime *offline.Runtime
}

func NewServiceWithCache(prefs config.TranslationPrefs, secrets secretstore.Store, client *http.Client, cacheStore translation.CacheStore) (*Service, error) {
	return NewServiceWithOptions(prefs, secrets, client, ServiceOptions{CacheStore: cacheStore})
}

func NewServiceWithOptions(prefs config.TranslationPrefs, secrets secretstore.Store, client *http.Client, opts ServiceOptions) (*Service, error) {
	service := &Service{managers: make(map[string]*translation.Manager), cacheStore: opts.CacheStore}
	settingsByID := make(map[string]config.TranslationProviderPrefs)
	for _, settings := range prefs.Providers {
		if !settings.Enabled {
			continue
		}
		settingsByID[settings.ID] = settings
	}
	registry, failures := configuredRegistryWithOffline(prefs.Providers, secrets, client, nil, opts.OfflineCatalog, opts.OfflineRuntime)
	service.configurationErrors = failures
	for id := range registry.providers {
		settings := settingsByID[id]
		selection := translation.ProviderSelection{ID: id, Model: settings.Model}
		manager := translation.NewManager(registry)
		if isLLMKind(settings.Kind) {
			selection.PromptVersion = translationPromptVersion
			seconds := settings.TimeoutSeconds
			if seconds == 0 {
				seconds = 120
			}
			manager.SetTimeout(time.Duration(seconds) * time.Second)
		}
		if err := manager.SelectProvider(selection); err != nil {
			service.Close()
			return nil, err
		}
		manager.SetCache(prefs.CacheEnabled, time.Duration(prefs.CacheRetentionSeconds)*time.Second)
		manager.SetCacheStore(opts.CacheStore)
		service.managers[id] = manager
	}
	return service, nil
}

func (service *Service) managerFor(providerID string) (*translation.Manager, error) {
	manager := service.managers[providerID]
	if manager == nil {
		if err := service.configurationErrors[providerID]; err != nil {
			return nil, err
		}
		return nil, &translation.Error{Kind: translation.ErrorUnavailable, ProviderID: providerID}
	}
	return manager, nil
}

func (service *Service) Translate(ctx context.Context, providerID string, message translation.MessageRef, request translation.Request, refresh bool) (translation.Result, error) {
	manager, err := service.managerFor(providerID)
	if err != nil {
		return translation.Result{}, err
	}
	if refresh {
		manager.Invalidate(message)
	}
	return manager.Translate(ctx, message, request)
}

func (service *Service) TranslateText(ctx context.Context, providerID string, request translation.Request) (translation.Result, error) {
	manager, err := service.managerFor(providerID)
	if err != nil {
		return translation.Result{}, err
	}
	return manager.TranslateText(ctx, request)
}

func (service *Service) ClearCache() {
	for _, manager := range service.managers {
		manager.ClearCache()
	}
	if service.cacheStore != nil {
		service.cacheStore.ClearTranslations()
	}
}

func (service *Service) InvalidateRoom(roomID string) {
	for _, manager := range service.managers {
		manager.InvalidateRoom(roomID)
	}
}

func (service *Service) Close() {
	for _, manager := range service.managers {
		manager.Close()
	}
}
