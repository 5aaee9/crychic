// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestProxyPreferences(t *testing.T) {
	dir := t.TempDir()
	p := DefaultPreferences()
	p.Proxy = ProxyPrefs{Mode: ProxyModeManual, Scheme: ProxySchemeSOCKS5, Host: "[::1]", Port: 1080, Username: "user", CredentialID: ProxyCredentialID, Bypass: DefaultProxyBypass()}
	clone := p.Clone()
	clone.Proxy.Bypass[0] = "changed"
	if clone.Proxy.Equal(p.Proxy) || p.Proxy.Bypass[0] != "localhost" {
		t.Fatal("shared bypass")
	}
	if err := writeLegacyPrefs(dir, p); err != nil {
		t.Fatal(err)
	}
	p.Proxy.Host = "::1"
	if got := mustReadLegacy(t, dir).Proxy; !got.Equal(p.Proxy) {
		t.Fatal(got)
	}
	for _, raw := range []string{`{"mode":"bad"}`, `{"mode":"manual","host":" x ","port":0,"scheme":"http"}`, `{"mode":"manual","scheme":"ftp"}`} {
		if err := os.WriteFile(filepath.Join(dir, "preferences.json"), []byte(`{"proxy":`+raw+`}`), 0600); err != nil {
			t.Fatal(err)
		}
		if got := mustReadLegacy(t, dir).Proxy; got.Mode != ProxyModeSystem || got.Validate() != nil {
			t.Fatal(got)
		}
	}
	for _, h := range []string{"", "x:80", "[broken]", "http://x", "x/y", "x?", "x#", "u@x", "a b", "a\x00"} {
		p.Proxy.Host = h
		raw, err := marshalValue(p.Proxy)
		if err != nil {
			t.Fatal(err)
		}
		if setting, _ := LookupSetting("network.proxy"); setting.Validate(raw) == nil {
			t.Errorf("accepted %q", h)
		}
	}
}

func TestProxyBypassList(t *testing.T) {
	got := ParseBypassList(" x, ;y\nx; ::1,")
	if !slices.Equal(got, []string{"x", "y", "::1"}) || FormatBypassList(got) != "x, y, ::1" {
		t.Fatal(got)
	}
}
