// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"os"
	"testing"

	"crychic/internal/config"
	"crychic/internal/netproxy"
)

// TestMain sends requests to anything but loopback to a closed local port.
// Loading an account looks up its server name's well-known document.
func TestMain(m *testing.M) {
	r := netproxy.NewRouter()
	r.Apply(config.ProxyPrefs{Mode: config.ProxyModeManual, Scheme: config.ProxySchemeHTTP, Host: "127.0.0.1", Port: 1}, "")
	netproxy.InstallDefault(r)
	os.Exit(m.Run())
}
