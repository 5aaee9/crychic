// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"net/http"
	"net/url"

	"crychic/internal/netfault"
	"crychic/internal/netproxy"
	"crychic/internal/state"
)

func bindClientProxy(c *http.Client, proxy func(*http.Request) (*url.URL, error)) {
	if c.Transport == nil {
		c.Transport = netproxy.CloneDefaultTransport()
	}
	if t := netfault.BaseTransport(c); t != nil {
		t.Proxy = proxy
	}
}

func (s *Service) ApplyNetworkProxy() {
	if t, ok := http.DefaultTransport.(*http.Transport); ok {
		t.CloseIdleConnections()
	}
	if s.client != nil && s.client.Client != nil && s.client.Client.Client != nil {
		s.client.Client.Client.CloseIdleConnections()
	}
	s.identityMu.Lock()
	identityClient := s.identityHTTP
	s.identityMu.Unlock()
	if identityClient != nil {
		identityClient.CloseIdleConnections()
	}
	if s.media != nil {
		for _, c := range s.media.clients() {
			c.CloseIdleConnections()
		}
	}
	if s.net != nil {
		s.net.probeClient.CloseIdleConnections()
		s.net.internet.Store(uint32(internetUnknown))
	}
	s.RetryNow()
	s.notify()
}

func (s *Service) EffectiveProxyRoute() netproxy.EffectiveRoute {
	var target string
	if s.store != nil {
		s.store.WithRLock(func(st *state.Store) { target = st.Account.HomeserverURL })
	}
	return netproxy.Default().EffectiveRoute(target)
}
