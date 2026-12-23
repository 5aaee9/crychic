// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build windows

package netproxy

import (
	"context"

	"golang.org/x/sys/windows/registry"
)

// SystemDetectable reports whether the system's proxy settings can be read here.
const SystemDetectable = true

func detectSystem(context.Context) SystemProxy {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE)
	if err != nil {
		return SystemProxy{}
	}
	defer k.Close()
	enabled, _, _ := k.GetIntegerValue("ProxyEnable")
	get := func(key string) string { v, _, _ := k.GetStringValue(key); return v }
	return parseWindows(enabled != 0, get("ProxyServer"), get("ProxyOverride"), get("AutoConfigURL"))
}
