// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package netproxy

import (
	"context"
	"net/http"
	"reflect"
	"testing"

	"crychic/internal/config"
)

func isolated() []Option {
	return []Option{WithGetenv(func(string) string { return "" }), WithSystemDetector(func(context.Context) SystemProxy { return SystemProxy{} })}
}

func TestBypass(t *testing.T) {
	r := NewRouter(isolated()...)
	r.Apply(config.ProxyPrefs{Mode: "manual", Scheme: "https", Host: "[::1]", Port: 8888, Bypass: []string{"localhost", "192.0.2.1", "2001:db8::1", "*.local", ".example.org", "10.0.0.0/8", "specific.test:443"}}, "")
	for host, want := range map[string]bool{"localhost": true, "192.0.2.1": true, "[2001:db8::1]": true, "test.local": true, "sub.example.org": true, "example.org": false, "10.1.2.3": true, "specific.test": true, "specific.test:80": false} {
		target := "https://" + host
		req, _ := http.NewRequest("GET", target, nil)
		u, err := r.Proxy(req)
		route := r.EffectiveRoute(target)
		if err != nil || (u == nil) != want || route.Direct != want || route.Bypassed != want {
			t.Errorf("%s: %+v %v", host, route, err)
		}
	}
}

func TestHotSwap(t *testing.T) {
	env := map[string]string{"HTTP_PROXY": "env:8080", "http_proxy": "ignored", "all_proxy": "socks5h://user:pass@fallback", "NO_PROXY": "skip.test"}
	osProxy := SystemProxy{HTTPS: "https://os"}
	r := NewRouter(WithGetenv(func(k string) string { return env[k] }), WithSystemDetector(func(context.Context) SystemProxy { return osProxy }))
	if r.RefreshSystem(t.Context()) || r.EffectiveRoute("http://x").Host != "env:8080" || !r.EffectiveRoute("https://skip.test").Bypassed {
		t.Fatal("env precedence")
	}
	if got := r.EffectiveRoute(""); got.Host != "fallback:1080" || got.Source != SourceEnv {
		t.Fatal(got)
	}
	if got := r.EffectiveRoute("wss://livekit.example.org"); got.Host != "fallback:1080" || got.Direct {
		t.Fatalf("wss should use HTTPS proxy: %+v", got)
	}
	r.Apply(config.ProxyPrefs{Mode: "off"}, "")
	if !r.EffectiveRoute("").Direct || r.IsActiveProxyDialAddr("env:8080") {
		t.Fatal("off")
	}
	clear(env)
	if !r.RefreshSystem(t.Context()) || r.EffectiveSystemSummary("").Host != "os:443" || !r.EffectiveRoute("").Direct {
		t.Fatal("OS fallback")
	}
	p := config.ProxyPrefs{Mode: "manual", Host: "a", Port: 80, Scheme: "http"}
	r.Apply(p, "")
	if !r.IsActiveProxyDialAddr("a:80") {
		t.Fatal("manual")
	}
	p.Host = "b"
	r.Apply(p, "")
	if r.IsActiveProxyDialAddr("a:80") || !r.IsActiveProxyDialAddr("b:80") {
		t.Fatal("stale address")
	}
	osProxy = SystemProxy{PAC: true, PACURL: "https://user:password@os/pac?token=x"}
	r.RefreshSystem(t.Context())
	r.Apply(config.ProxyPrefs{}, "")
	if got := r.EffectiveRoute(""); !got.Direct || !got.PAC || got.Source != SourceSystem || got.PACURL != "https://os/pac" {
		t.Fatal(got)
	}
}

func TestSOCKSScheme(t *testing.T) {
	for _, raw := range []string{"socks://x:1080", "x 1080", "x:1080"} {
		if got := parseKDE("[Proxy Settings]\nProxyType=1\nsocksProxy=" + raw).All; got != "socks5://x:1080" {
			t.Errorf("%q: %q", raw, got)
		}
	}
	if got := proxyURL("socks://x:1080"); got.Scheme != "socks5" {
		t.Fatal(got)
	}
}

func TestSystemParsers(t *testing.T) {
	for name, tc := range map[string]struct{ got, want SystemProxy }{
		"gnome":   {parseGNOME("org.gnome.system.proxy mode 'manual'\norg.gnome.system.proxy.http host 'x'\norg.gnome.system.proxy.http port 80\norg.gnome.system.proxy ignore-hosts ['a', 'b']"), SystemProxy{HTTP: "http://x:80", Bypass: []string{"a", "b"}}},
		"kde":     {parseKDE("[Proxy Settings]\nProxyType=1\nhttpsProxy=http://x 80\nNoProxyFor=a,b"), SystemProxy{HTTPS: "http://x:80", Bypass: []string{"a", "b"}}},
		"scutil":  {parseScutil("ExceptionsList : <array> {\n 0 : a\n}\nHTTPEnable : 1\nHTTPProxy : x\nHTTPPort : 80"), SystemProxy{HTTP: "http://x:80", Bypass: []string{"a"}}},
		"windows": {parseWindows(true, "http=x:80;https=y:81;socks=z:1080", "a;b", ""), SystemProxy{HTTP: "x:80", HTTPS: "y:81", All: "socks5://z:1080", Bypass: []string{"a", "b"}}}} {
		if !reflect.DeepEqual(tc.got, tc.want) {
			t.Errorf("%s: %+v", name, tc.got)
		}
	}
}
