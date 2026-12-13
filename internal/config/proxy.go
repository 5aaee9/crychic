// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"errors"
	"net"
	"net/url"
	"slices"
	"strings"
	"unicode"
)

type ProxyMode string

const (
	ProxyModeSystem ProxyMode = ""
	ProxyModeOff    ProxyMode = "off"
	ProxyModeManual ProxyMode = "manual"
)

type ProxyScheme string

const (
	ProxySchemeHTTP   ProxyScheme = "http"
	ProxySchemeHTTPS  ProxyScheme = "https"
	ProxySchemeSOCKS5 ProxyScheme = "socks5"
)

const ProxyCredentialID = "network/proxy/password"

func DefaultProxyBypass() []string { return []string{"localhost", "127.0.0.1", "::1"} }

type ProxyPrefs struct {
	Mode         ProxyMode   `json:"mode,omitempty"`
	Scheme       ProxyScheme `json:"scheme,omitempty"`
	Host         string      `json:"host,omitempty"`
	Port         int         `json:"port,omitempty"`
	Username     string      `json:"username,omitempty"`
	CredentialID string      `json:"credential_id,omitempty"`
	Bypass       []string    `json:"bypass,omitempty"`
}

func (p ProxyPrefs) Clone() ProxyPrefs { p.Bypass = slices.Clone(p.Bypass); return p }

func (p ProxyPrefs) Equal(o ProxyPrefs) bool {
	return p.Mode == o.Mode && p.Scheme == o.Scheme && p.Host == o.Host && p.Port == o.Port && p.Username == o.Username && p.CredentialID == o.CredentialID && slices.Equal(p.Bypass, o.Bypass)
}

func invalidSpace(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }

func proxyHost(h string) string {
	if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") && strings.Contains(h, ":") && net.ParseIP(h[1:len(h)-1]) != nil {
		return h[1 : len(h)-1]
	}
	return h
}

func (p ProxyPrefs) Validate() error {
	switch p.Mode {
	case ProxyModeSystem, ProxyModeOff, ProxyModeManual:
	default:
		return errors.New("invalid proxy mode")
	}
	switch p.Scheme {
	case ProxySchemeHTTP, ProxySchemeHTTPS, ProxySchemeSOCKS5:
	case "":
		if p.Mode == ProxyModeManual {
			return errors.New("missing proxy scheme")
		}
	default:
		return errors.New("invalid proxy scheme")
	}
	for _, v := range p.Bypass {
		if strings.IndexFunc(v, invalidSpace) >= 0 {
			return errors.New("invalid proxy bypass entry")
		}
	}
	if p.Mode != ProxyModeManual {
		return nil
	}
	h := proxyHost(p.Host)
	if h == "" || strings.ContainsAny(h, "/?#@[]%") || strings.IndexFunc(h, invalidSpace) >= 0 || strings.Contains(h, ":") && net.ParseIP(h) == nil {
		return errors.New("invalid proxy host")
	}
	if _, err := url.Parse("http://" + net.JoinHostPort(h, "80")); err != nil {
		return errors.New("invalid proxy host")
	}
	if p.Port < 1 || p.Port > 65535 {
		return errors.New("invalid proxy port")
	}
	if strings.ContainsAny(p.Username, "\r\n") {
		return errors.New("invalid proxy username")
	}
	return nil
}

func (p *ProxyPrefs) normalizeLoaded() {
	p.Mode = ProxyMode(strings.TrimSpace(string(p.Mode)))
	p.Scheme = ProxyScheme(strings.TrimSpace(string(p.Scheme)))
	p.Host = proxyHost(strings.TrimSpace(p.Host))
	p.Username = strings.TrimSpace(p.Username)
	p.CredentialID = strings.TrimSpace(p.CredentialID)
	var entries []string
	for _, v := range p.Bypass {
		if v = strings.TrimSpace(v); v != "" && strings.IndexFunc(v, invalidSpace) < 0 {
			entries = append(entries, v)
		} else if v != "" && p.Mode == ProxyModeManual {
			p.Mode = ProxyModeSystem
		}
	}
	p.Bypass = entries
	if p.Validate() != nil {
		p.Mode = ProxyModeSystem
		if p.Validate() != nil {
			p.Scheme = ""
		}
	}
}

func ParseBypassList(raw string) []string {
	var out []string
	for _, v := range strings.FieldsFunc(raw, func(r rune) bool { return strings.ContainsRune(",;\n", r) }) {
		if v = strings.TrimSpace(v); v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

func FormatBypassList(entries []string) string { return strings.Join(entries, ", ") }
