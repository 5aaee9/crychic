// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package providers

import (
	"net/http"
	"sync"

	"crychic/internal/translation"
)

const (
	GoogleWebID     = "google-web"
	MicrosoftEdgeID = "microsoft-edge"
)

type Registry struct {
	mutex     sync.RWMutex
	providers map[string]translation.Provider
}

// NewRegistry registers the built-in web services. A nil client uses the default transport.
func NewRegistry(client *http.Client) *Registry {
	return &Registry{providers: map[string]translation.Provider{
		GoogleWebID:     NewGoogleWeb(client),
		MicrosoftEdgeID: NewMicrosoftEdge(client),
	}}
}

func (registry *Registry) Provider(id string) (translation.Provider, bool) {
	registry.mutex.RLock()
	defer registry.mutex.RUnlock()
	provider, found := registry.providers[id]
	return provider, found
}

var _ translation.Registry = (*Registry)(nil)
