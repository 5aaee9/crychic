// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build android

package media

import (
	"context"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const getpropTimeout = 2 * time.Second

var androidPlatform = sync.OnceValue(func() platformInfo {
	ctx, cancel := context.WithTimeout(context.Background(), getpropTimeout)
	defer cancel()
	return platformInfo{
		model:     androidModel(getprop(ctx, "ro.product.manufacturer"), getprop(ctx, "ro.product.model")),
		os:        "Android",
		osVersion: getprop(ctx, "ro.build.version.release"),
	}
})

func currentPlatform() platformInfo { return androidPlatform() }

// getprop goes through the system binary because Go without cgo cannot call
// bionic's __system_property_get.
func getprop(ctx context.Context, name string) string {
	out, err := exec.CommandContext(ctx, "/system/bin/getprop", name).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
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
