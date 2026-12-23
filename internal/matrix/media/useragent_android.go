// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build android

package media

import (
	"strings"

	"crychic/internal/sysprop"
)

func currentPlatform() platformInfo {
	return platformInfo{
		model:     androidModel(sysprop.Get("ro.product.manufacturer"), sysprop.Get("ro.product.model")),
		os:        "Android",
		osVersion: sysprop.Get("ro.build.version.release"),
	}
}

// androidModel joins maker and model as nsgo's Env.DeviceModel does on
// Android: "Google" and "Pixel 8" give "Google Pixel 8".
func androidModel(manufacturer, model string) string {
	switch {
	case model == "":
		return manufacturer
	case manufacturer == "" || strings.HasPrefix(strings.ToLower(model), strings.ToLower(manufacturer)):
		return model
	default:
		return manufacturer + " " + model
	}
}
