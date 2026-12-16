// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package providers

import (
	"encoding/json/v2"
	"strings"

	"crychic/internal/translation"
)

func (provider *httpProvider) cloudErrorKind(body []byte, fallback translation.ErrorKind) translation.ErrorKind {
	if provider.kind() == GoogleCloudID {
		var response struct {
			Error struct {
				Status string `json:"status"`
				Errors []struct {
					Reason string `json:"reason"`
				} `json:"errors"`
			} `json:"error"`
		}
		if json.Unmarshal(body, &response) != nil {
			return fallback
		}
		for _, failure := range response.Error.Errors {
			switch strings.ToLower(failure.Reason) {
			case "dailylimitexceeded", "quotaexceeded", "billingnotactive":
				return translation.ErrorQuota
			case "userratelimitexceeded", "ratelimitexceeded":
				return translation.ErrorRateLimited
			case "keyinvalid", "autherror":
				return translation.ErrorCredentials
			}
		}
		if response.Error.Status == "RESOURCE_EXHAUSTED" {
			return translation.ErrorQuota
		}
	}
	if provider.kind() == AzureTranslatorID {
		var response struct {
			Error struct {
				Code int `json:"code"`
			} `json:"error"`
		}
		if json.Unmarshal(body, &response) == nil {
			switch response.Error.Code {
			case 403001:
				return translation.ErrorQuota
			case 400035, 400036, 400076, 400077:
				return translation.ErrorUnsupportedLanguage
			}
		}
	}
	return fallback
}
