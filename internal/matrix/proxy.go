// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"net/http"

	"crychic/internal/netproxy"
	"crychic/internal/state"
)

func (s *Service) ApplyNetworkProxy() {
	if t, ok := http.DefaultTransport.(*http.Transport); ok {
		t.CloseIdleConnections()
	}
	if s.client != nil && s.client.Client != nil && s.client.Client.Client != nil {
		s.client.Client.Client.CloseIdleConnections()
	}
	s.identity.CloseIdle()
	if s.media != nil {
		for _, c := range s.media.Clients() {
			c.CloseIdleConnections()
		}
	}
	s.conn.RetryNow()
	s.notify()
}

func (s *Service) EffectiveProxyRoute() netproxy.EffectiveRoute {
	var target string
	if s.store != nil {
		s.store.WithRLock(func(st *state.Store) { target = st.Account.HomeserverURL })
	}
	return netproxy.Default().EffectiveRoute(target)
}
