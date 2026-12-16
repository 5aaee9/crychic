// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package providers

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"net/http"
	"net/url"

	"crychic/internal/translation"
)

func NewMicrosoftEdge(client *http.Client) translation.Provider {
	provider := &httpProvider{id: MicrosoftEdgeID, endpoint: "https://edge.microsoft.com/translate/translatetext", client: providerClient(client)}
	provider.batch = provider.edgeBatch
	return provider
}

func (provider *httpProvider) edgeBatch(ctx context.Context, source, target string, texts []string) ([]translation.TranslatedSegment, error) {
	endpoint, err := url.Parse(provider.endpoint)
	if err != nil {
		return nil, provider.responseError("invalid Edge endpoint")
	}
	query := endpoint.Query()
	query.Set("isEnterpriseClient", "false")
	query.Set("to", target)
	if source != "" {
		query.Set("from", source)
	}
	endpoint.RawQuery = query.Encode()
	payload, err := json.Marshal(texts)
	if err != nil {
		return nil, provider.responseError("encode Edge request failed")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(payload))
	if err != nil {
		return nil, provider.responseError("construct Edge request failed")
	}
	request.Header.Set("Content-Type", "application/json")
	body, err := provider.send(request)
	if err != nil {
		return nil, err
	}
	return provider.decodeMicrosoft(body, source, target, len(texts))
}
