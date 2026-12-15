// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package netproxy

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"crychic/internal/config"
	"golang.org/x/net/http/httpproxy"
)

type Source int

const (
	SourceNone Source = iota
	SourceManual
	SourceEnv
	SourceSystem
)

type EffectiveRoute struct {
	Mode                  config.ProxyMode
	Source                Source
	Scheme, Host          string
	Direct, Bypassed, PAC bool
	PACURL                string
}

type SystemProxy struct {
	HTTP, HTTPS, All string
	Bypass           []string
	PAC              bool
	PACURL           string
}

type Option func(*Router)

func WithGetenv(f func(string) string) Option { return func(r *Router) { r.getenv = f } }

func WithSystemDetector(f func(context.Context) SystemProxy) Option {
	return func(r *Router) { r.detect = f }
}

type Router struct {
	state  atomic.Pointer[snapshot]
	mu     sync.Mutex
	getenv func(string) string
	detect func(context.Context) SystemProxy
}

type snapshot struct {
	mode           config.ProxyMode
	manual, system policy
	detected       SystemProxy
}

type policy struct {
	source      Source
	http, https *url.URL
	match       func(*url.URL) (*url.URL, error)
	pac         bool
	pacURL      string
}

func NewRouter(opts ...Option) *Router {
	r := &Router{getenv: os.Getenv, detect: detectSystem}
	for _, opt := range opts {
		opt(r)
	}
	r.state.Store(&snapshot{})
	r.RefreshSystem(context.Background())
	return r
}

// Use httpproxy only for bypass matching. Credentials never pass through its URL parser.
func matcher(entries []string) func(*url.URL) (*url.URL, error) {
	rules := make([]string, len(entries))
	for i, s := range entries {
		if strings.HasPrefix(s, "*.") {
			s = s[1:]
		}
		rules[i] = s
	}
	return (&httpproxy.Config{HTTPProxy: "http://proxy", HTTPSProxy: "http://proxy", NoProxy: strings.Join(rules, ",")}).ProxyFunc()
}

func (r *Router) Apply(p config.ProxyPrefs, password string) {
	r.mu.Lock()
	s := *r.state.Load()
	s.mode = p.Mode
	s.manual = policy{}
	if p.Mode == config.ProxyModeManual {
		u := &url.URL{Scheme: string(p.Scheme), Host: net.JoinHostPort(strings.Trim(p.Host, "[]"), strconv.Itoa(p.Port))}
		if password != "" {
			u.User = url.UserPassword(p.Username, password)
		} else if p.Username != "" {
			u.User = url.User(p.Username)
		}
		s.manual = policy{source: SourceManual, http: u, https: u, match: matcher(p.Bypass)}
	}
	r.state.Store(&s)
	r.mu.Unlock()
	if r == defaultRouter.Load() {
		closeDefaultTransportIdle()
	}
}

func proxyURL(raw string) *url.URL {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return nil
	}
	if u.Scheme == "socks" {
		u.Scheme = "socks5"
	}
	return u
}

func (r *Router) RefreshSystem(ctx context.Context) bool {
	get := func(key string) string {
		if v := r.getenv(key); v != "" {
			return v
		}
		return r.getenv(strings.ToLower(key))
	}
	c := SystemProxy{HTTP: get("HTTP_PROXY"), HTTPS: get("HTTPS_PROXY"), All: get("ALL_PROXY"), Bypass: config.ParseBypassList(get("NO_PROXY"))}
	src := SourceEnv
	if c.HTTP == "" && c.HTTPS == "" && c.All == "" {
		c = r.detect(ctx)
		c.Bypass = slices.Clone(c.Bypass)
		src = SourceSystem
		if c.HTTP == "" && c.HTTPS == "" && c.All == "" && !c.PAC {
			src = SourceNone
		}
	}
	if c.HTTP == "" {
		c.HTTP = c.All
	}
	if c.HTTPS == "" {
		c.HTTPS = c.All
	}
	c.All = ""
	if u, err := url.Parse(c.PACURL); err == nil && u.IsAbs() && u.Opaque == "" {
		u.User = nil
		u.RawQuery = ""
		u.Fragment = ""
		c.PACURL = u.String()
	} else {
		c.PACURL = ""
	}
	r.mu.Lock()
	s := *r.state.Load()
	if src == s.system.source && reflect.DeepEqual(c, s.detected) {
		r.mu.Unlock()
		return false
	}
	s.detected = c
	s.system = policy{source: src, http: proxyURL(c.HTTP), https: proxyURL(c.HTTPS), match: matcher(c.Bypass), pac: c.PAC, pacURL: c.PACURL}
	r.state.Store(&s)
	r.mu.Unlock()
	if r == defaultRouter.Load() {
		closeDefaultTransportIdle()
	}
	return true
}

func (s *snapshot) active() policy {
	switch s.mode {
	case config.ProxyModeOff:
		return policy{}
	case config.ProxyModeManual:
		return s.manual
	default:
		return s.system
	}
}

func (p policy) resolve(target *url.URL) (*url.URL, bool) {
	u := p.http
	check := *target
	switch {
	case strings.EqualFold(target.Scheme, "https"), strings.EqualFold(target.Scheme, "wss"):
		u = p.https
		check.Scheme = "https"
	case strings.EqualFold(target.Scheme, "ws"):
		check.Scheme = "http"
	}
	if u == nil {
		return nil, false
	}
	if match, _ := p.match(&check); match == nil {
		return nil, true
	}
	return u, false
}

func (r *Router) Proxy(req *http.Request) (*url.URL, error) {
	u, _ := r.state.Load().active().resolve(req.URL)
	if u == nil {
		return nil, nil
	}
	copyURL := *u
	return &copyURL, nil
}

func (p policy) summary(mode config.ProxyMode, target string) EffectiveRoute {
	if target == "" {
		target = "https://matrix.org"
	}
	out := EffectiveRoute{Mode: mode, Source: p.source, Direct: true, PAC: p.pac, PACURL: p.pacURL}
	t, err := url.Parse(target)
	if err != nil {
		return out
	}
	u, bypass := p.resolve(t)
	out.Bypassed = bypass
	if u != nil {
		out.Direct = false
		out.Scheme = u.Scheme
		out.Host = ProxyDialAddr(u)
	}
	return out
}

func (r *Router) EffectiveRoute(targetURL string) EffectiveRoute {
	s := r.state.Load()
	return s.active().summary(s.mode, targetURL)
}

func (r *Router) EffectiveSystemSummary(targetURL string) EffectiveRoute {
	return r.state.Load().system.summary(config.ProxyModeSystem, targetURL)
}

func (r *Router) HasActiveProxy() bool {
	p := r.state.Load().active()
	return p.http != nil || p.https != nil
}

func (r *Router) IsActiveProxyDialAddr(addr string) bool {
	p := r.state.Load().active()
	return p.http != nil && strings.EqualFold(addr, ProxyDialAddr(p.http)) || p.https != nil && strings.EqualFold(addr, ProxyDialAddr(p.https))
}

func ProxyDialAddr(u *url.URL) string {
	port := u.Port()
	if port == "" {
		switch u.Scheme {
		case "https":
			port = "443"
		case "socks5", "socks5h":
			port = "1080"
		default:
			port = "80"
		}
	}
	return net.JoinHostPort(u.Hostname(), port)
}

var defaultRouter atomic.Pointer[Router]

func Default() *Router {
	if r := defaultRouter.Load(); r != nil {
		return r
	}
	defaultRouter.CompareAndSwap(nil, NewRouter())
	return defaultRouter.Load()
}

// CloneDefaultTransport returns a copy of http.DefaultTransport when it is an
// *http.Transport, or a fresh transport otherwise.
func CloneDefaultTransport() *http.Transport {
	if tp, ok := http.DefaultTransport.(*http.Transport); ok && tp != nil {
		return tp.Clone()
	}
	return &http.Transport{}
}

func closeDefaultTransportIdle() {
	if tp, ok := http.DefaultTransport.(*http.Transport); ok && tp != nil {
		tp.CloseIdleConnections()
	}
}

// InstallDefault must run before the first use of http.DefaultTransport.
func InstallDefault(r *Router) {
	if tp, ok := http.DefaultTransport.(*http.Transport); ok && tp != nil {
		tp.Proxy = r.Proxy
		tp.CloseIdleConnections()
	}
	defaultRouter.Store(r)
}
