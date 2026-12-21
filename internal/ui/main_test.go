// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"os"
	"testing"
	"time"

	"crychic/internal/config"
	"crychic/internal/netproxy"
)

func TestMain(m *testing.M) {
	// The timeline splits days in the local zone. Fixtures give times in UTC,
	// and a day divider falling between them moves rows.
	time.Local = time.UTC
	// Requests to anything but loopback go to a closed local port.
	r := netproxy.NewRouter()
	r.Apply(config.ProxyPrefs{Mode: config.ProxyModeManual, Scheme: config.ProxySchemeHTTP, Host: "127.0.0.1", Port: 1}, "")
	netproxy.InstallDefault(r)
	os.Exit(m.Run())
}
