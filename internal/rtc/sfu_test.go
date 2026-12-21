// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"context"
	"net/http"
	"testing"

	"github.com/gorilla/websocket"

	"crychic/internal/config"
	"crychic/internal/netproxy"
)

func TestSFUConnectOptionsProxyToggle(t *testing.T) {
	r := netproxy.NewRouter(
		netproxy.WithGetenv(func(string) string { return "" }),
		netproxy.WithSystemDetector(func(context.Context) netproxy.SystemProxy { return netproxy.SystemProxy{} }),
	)
	direct := sfuConnectOptions(r)
	r.Apply(config.ProxyPrefs{Mode: config.ProxyModeManual, Scheme: config.ProxySchemeHTTP, Host: "127.0.0.1", Port: 7890}, "")
	proxied := sfuConnectOptions(r)
	if len(proxied) != len(direct)+1 {
		t.Fatalf("proxied options = %d, want one more than the %d direct ones (ICE proxy dialer)", len(proxied), len(direct))
	}
}

func TestWebSocketDefaultDialerFollowsNetproxy(t *testing.T) {
	prev := netproxy.Default()
	r := netproxy.NewRouter(
		netproxy.WithGetenv(func(string) string { return "" }),
		netproxy.WithSystemDetector(func(context.Context) netproxy.SystemProxy { return netproxy.SystemProxy{} }),
	)
	r.Apply(config.ProxyPrefs{Mode: config.ProxyModeManual, Scheme: config.ProxySchemeHTTP, Host: "127.0.0.1", Port: 7890}, "")
	netproxy.InstallDefault(r)
	defer netproxy.InstallDefault(prev)

	req, _ := http.NewRequest(http.MethodGet, "wss://livekit.example.org/rtc", nil)
	got, err := websocket.DefaultDialer.Proxy(req)
	if err != nil || got == nil || got.Host != "127.0.0.1:7890" {
		t.Fatalf("websocket proxy = %v, err = %v", got, err)
	}
}
