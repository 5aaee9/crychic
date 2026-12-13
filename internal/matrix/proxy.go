// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"net/http"
	"net/url"

	"crychic/internal/netproxy"
	"crychic/internal/state"
)

func (s *Service) proxyRouter() *netproxy.Router {
	if s.proxy != nil {
		return s.proxy
	}
	return netproxy.Default()
}

func bindClientProxy(c *http.Client, proxy func(*http.Request) (*url.URL, error)) {
	if c.Transport == nil {
		c.Transport = http.DefaultTransport.(*http.Transport).Clone()
	}
	if t, ok := c.Transport.(*http.Transport); ok {
		t.Proxy = proxy
	}
}

// SetProxyRouter binds the service before use. For live changes, update the
// same router and call ApplyNetworkProxy instead of replacing transports.
func (s *Service) SetProxyRouter(r *netproxy.Router) {
	s.proxy = r
	r = s.proxyRouter()
	if s.client != nil {
		bindClientProxy(s.client.Client.Client, r.Proxy)
	}
	if s.net != nil {
		bindClientProxy(s.net.probeClient, r.Proxy)
	}
	if s.media != nil {
		s.media.publicClient.CloseIdleConnections()
		s.media.bindProxy(r)
		s.net.meterClient(s.media.publicClient)
	}
}

func (s *Service) ApplyNetworkProxy() {
	if t, ok := http.DefaultTransport.(*http.Transport); ok {
		t.CloseIdleConnections()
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
	return s.proxyRouter().EffectiveRoute(target)
}
