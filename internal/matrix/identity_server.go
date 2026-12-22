// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/netproxy"
	"crychic/internal/state"
)

var (
	accountDataIdentityServer      = event.Type{Type: "m.identity_server", Class: event.AccountDataEventType}
	accountDataAcceptedTerms       = event.Type{Type: "m.accepted_terms", Class: event.AccountDataEventType}
	ErrIdentityServerNotConfigured = errors.New("no identity server is configured")
	ErrIdentityServerInvalidURL    = errors.New("enter a valid identity server address")
	ErrIdentityServerUnavailable   = errors.New("server is not a compatible identity server")
)

type IdentityPolicy struct{ ID, Version, Name, URL string }

type IdentityTermsRequiredError struct {
	ServerURL string
	Policies  []IdentityPolicy
}

func (e *IdentityTermsRequiredError) Error() string { return "identity server terms must be accepted" }

func NormalizeIdentityServerURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsAny(raw, "?#") {
		return "", ErrIdentityServerInvalidURL
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil {
		return "", ErrIdentityServerInvalidURL
	}
	u.Host = strings.ToLower(u.Host)
	return strings.TrimRight(u.String(), "/"), nil
}

func IdentityServerHost(baseURL string) (string, error) {
	normalized, err := NormalizeIdentityServerURL(baseURL)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(normalized)
	if err != nil || u == nil {
		return "", err
	}
	return u.Host, nil
}

func parseIdentityServerAccountData(raw []byte) (state.IdentityServerMode, string) {
	v := gjson.GetBytes(raw, "base_url")
	if v.Exists() {
		switch v.Type {
		case gjson.Null:
			return state.IdentityServerDisabled, ""
		case gjson.String:
			if base, err := NormalizeIdentityServerURL(v.Str); err == nil {
				return state.IdentityServerConfigured, base
			}
		}
	}
	return state.IdentityServerUnset, ""
}

func parseAcceptedTermsAccountData(raw []byte) []string {
	urls := []string{}
	values := gjson.GetBytes(raw, "accepted")
	if values.IsArray() {
		for _, v := range values.Array() {
			if v.Type == gjson.String && !slices.Contains(urls, v.Str) {
				urls = append(urls, v.Str)
			}
		}
	}
	return urls
}

func identityContent(existing []byte) map[string]any {
	content := make(map[string]any)
	for key, v := range gjson.ParseBytes(existing).Map() {
		content[key] = jsontext.Value(v.Raw)
	}
	return content
}

func buildIdentityServerAccountData(existing []byte, baseURL *string) map[string]any {
	content := identityContent(existing)
	content["base_url"] = nil
	if baseURL != nil {
		content["base_url"] = *baseURL
	}
	return content
}

func buildAcceptedTermsAccountData(existing []byte, addURLs []string) map[string]any {
	content := identityContent(existing)
	urls := parseAcceptedTermsAccountData(existing)
	for _, u := range addURLs {
		if !slices.Contains(urls, u) {
			urls = append(urls, u)
		}
	}
	content["accepted"] = urls
	return content
}

func (s *Service) setAcceptedTermsLocked(urls []string) {
	s.acceptedTerms = make(map[string]struct{}, len(urls))
	for _, u := range urls {
		s.acceptedTerms[u] = struct{}{}
	}
}

func applyIdentityServerAccountDataLocked(s *Service, st *state.Store, accountData map[event.Type]*database.AccountData) {
	for typ, ad := range accountData {
		var raw []byte
		if ad != nil {
			raw = ad.Content
		}
		switch typ.Type {
		case accountDataIdentityServer.Type:
			mode, base := parseIdentityServerAccountData(raw)
			if base != st.IdentityServer.BaseURL || mode == state.IdentityServerDisabled {
				s.identityMu.Lock()
				s.identityToken = nil
				s.identityHash = nil
				s.identityMu.Unlock()
			}
			st.IdentityServer.Mode, st.IdentityServer.BaseURL = mode, base
		case accountDataAcceptedTerms.Type:
			s.identityMu.Lock()
			s.setAcceptedTermsLocked(parseAcceptedTermsAccountData(raw))
			s.identityMu.Unlock()
		}
	}
}

func (s *Service) loadIdentityServerConfig(ctx context.Context) {
	if s.client == nil || s.client.DB == nil || s.client.Account == nil || s.store == nil {
		return
	}
	uid := s.client.Account.UserID
	if uid == "" {
		return
	}
	data := make(map[event.Type]*database.AccountData)
	for _, typ := range []event.Type{accountDataIdentityServer, accountDataAcceptedTerms} {
		ad, err := s.client.DB.AccountData.GetGlobal(ctx, uid, typ)
		if err != nil {
			s.log.Debug().Err(err).Str("type", typ.Type).Msg("Failed to load identity account data")
			continue
		}
		data[typ] = ad
	}
	s.store.WithLock(func(st *state.Store) { applyIdentityServerAccountDataLocked(s, st, data) })
	go s.discoverIdentityServer(context.WithoutCancel(ctx), uid)
}

func (s *Service) discoverIdentityServer(ctx context.Context, uid id.UserID) {
	_, server, ok := strings.Cut(string(uid), ":")
	if !ok {
		return
	}
	endpoint := "https://" + server + "/.well-known/matrix/client"
	if s.identityWellKnownURL != nil {
		endpoint = s.identityWellKnownURL(server)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var result struct {
		Identity struct {
			BaseURL string `json:"base_url"`
		} `json:"m.identity_server"`
	}
	if err := s.identityJSON(ctx, http.MethodGet, endpoint, "", nil, &result, true); err != nil {
		return
	}
	base, err := NormalizeIdentityServerURL(result.Identity.BaseURL)
	if err != nil {
		return
	}
	changed := false
	s.store.WithLock(func(st *state.Store) {
		if st.Account.UserID == uid && st.IdentityServer.SuggestedURL != base {
			st.IdentityServer.SuggestedURL = base
			changed = true
		}
	})
	if changed {
		s.notify()
	}
}

type identityTokenCache struct {
	userID         id.UserID
	baseURL, token string
	verified       bool
}

func (s *Service) identityHTTPClient() *http.Client {
	s.identityMu.Lock()
	defer s.identityMu.Unlock()
	if s.identityHTTP == nil {
		s.identityHTTP = netproxy.NewPublicHTTPClient(netproxy.Default())
		s.identityHTTP.Timeout = 30 * time.Second
		s.identityHTTP.CheckRedirect = func(_ *http.Request, via []*http.Request) error {
			if len(via) > 0 && via[0].Header.Get("Authorization") != "" {
				return http.ErrUseLastResponse
			}
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			return nil
		}
	}
	return s.identityHTTP
}

type identityHTTPError struct {
	StatusCode int
	ErrCode    string `json:"errcode"`
	Message    string `json:"error"`
}

func (e *identityHTTPError) Error() string {
	return fmt.Sprintf("identity server HTTP %d: %s %s", e.StatusCode, e.ErrCode, e.Message)
}

func (s *Service) identityRequest(ctx context.Context, method, baseURL, path, token string, body, out any) error {
	endpoint := strings.TrimRight(baseURL, "/") + "/_matrix/identity/v2" + path
	return s.identityJSON(ctx, method, endpoint, token, body, out, path == "")
}

func (s *Service) identityJSON(ctx context.Context, method, endpoint, token string, body, out any, requireOK bool) error {
	var payload bytes.Buffer
	if body != nil {
		if err := json.MarshalWrite(&payload, body); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, &payload)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := s.identityHTTPClient().Do(req)
	if err != nil {
		return err
	}
	if resp == nil {
		return ErrIdentityServerUnavailable
	}
	defer resp.Body.Close()
	const limit = 1 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return err
	}
	if len(data) > limit {
		return ErrIdentityServerUnavailable
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || (requireOK && resp.StatusCode != 200) {
		var failure identityHTTPError
		_ = json.Unmarshal(data, &failure)
		failure.StatusCode = resp.StatusCode
		return &failure
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(data, out)
}

func (s *Service) pingIdentityServer(ctx context.Context, baseURL string) error {
	var result map[string]jsontext.Value
	if err := s.identityRequest(ctx, http.MethodGet, baseURL, "", "", nil, &result); err != nil || result == nil {
		return ErrIdentityServerUnavailable
	}
	return nil
}

func (s *Service) cachedIdentityToken(base string) *identityTokenCache {
	uid := s.selfUserID()
	s.identityMu.Lock()
	defer s.identityMu.Unlock()
	if c := s.identityToken; c != nil && c.userID == uid && (base == "" || c.baseURL == base) {
		copy := *c
		return &copy
	}
	return nil
}

func (s *Service) ensureIdentityToken(ctx context.Context, baseURL string) (string, error) {
	if c := s.cachedIdentityToken(baseURL); c != nil {
		return c.token, nil
	}
	if s.client == nil || s.client.Client == nil {
		return "", mxerr.ErrClientUnavailable
	}
	uid := s.selfUserID()
	var openID *mautrix.RespOpenIDToken
	var err error
	if s.client.API != nil {
		openID, err = s.client.API.RequestOpenIDToken(ctx)
	} else {
		openID, err = s.client.Client.RequestOpenIDToken(ctx)
	}
	if err != nil {
		return "", err
	}
	var result struct {
		Token string `json:"token"`
	}
	if err = s.identityRequest(ctx, http.MethodPost, baseURL, "/account/register", "", openID, &result); err != nil {
		return "", err
	}
	if result.Token == "" {
		return "", ErrIdentityServerUnavailable
	}
	s.identityMu.Lock()
	s.identityToken = &identityTokenCache{userID: uid, baseURL: baseURL, token: result.Token}
	s.identityMu.Unlock()
	return result.Token, nil
}

func (s *Service) withIdentityAuth(ctx context.Context, baseURL, locale string, fn func(string) error) error {
	for attempt := 0; ; attempt++ {
		token, err := s.ensureIdentityToken(ctx, baseURL)
		if err == nil {
			err = fn(token)
		}
		var failure *identityHTTPError
		if !errors.As(err, &failure) {
			return err
		}
		if failure.StatusCode == 403 && failure.ErrCode == "M_TERMS_NOT_SIGNED" {
			return s.identityTermsRequired(ctx, baseURL, locale)
		}
		if attempt != 0 || failure.StatusCode != 401 || (failure.ErrCode != "M_UNKNOWN_TOKEN" && failure.ErrCode != "M_UNAUTHORIZED") {
			return err
		}
		s.identityMu.Lock()
		if c := s.identityToken; c != nil && c.baseURL == baseURL && c.token == token {
			s.identityToken = nil
			s.identityHash = nil
		}
		s.identityMu.Unlock()
	}
}

func (s *Service) identityTermsRequired(ctx context.Context, baseURL, locale string) error {
	var response struct {
		Policies map[string]jsontext.Value `json:"policies"`
	}
	if err := s.identityRequest(ctx, http.MethodGet, baseURL, "/terms", "", nil, &response); err != nil {
		return err
	}
	s.identityMu.Lock()
	accepted := maps.Clone(s.acceptedTerms)
	s.identityMu.Unlock()
	var all, pending []IdentityPolicy
	lang, _, _ := strings.Cut(locale, "-")
	for _, key := range slices.Sorted(maps.Keys(response.Policies)) {
		fields := gjson.ParseBytes(response.Policies[key]).Map()
		policy := IdentityPolicy{ID: key, Version: fields["version"].String()}
		delete(fields, "version")
		signed := false
		for _, v := range fields {
			if _, ok := accepted[v.Get("url").Str]; ok {
				signed = true
			}
		}
		for _, code := range append([]string{locale, lang, "en"}, slices.Sorted(maps.Keys(fields))...) {
			v := fields[code]
			if u := v.Get("url").Str; IsWebURL(u) {
				policy.Name = v.Get("name").Str
				policy.URL = u
				break
			}
		}
		if policy.URL == "" {
			return ErrIdentityServerUnavailable
		}
		all = append(all, policy)
		if !signed {
			pending = append(pending, policy)
		}
	}
	if len(pending) == 0 {
		pending = all
	}
	return &IdentityTermsRequiredError{ServerURL: baseURL, Policies: pending}
}

func (s *Service) verifyIdentityToken(ctx context.Context, base, locale string) (string, error) {
	var token string
	err := s.withIdentityAuth(ctx, base, locale, func(t string) error {
		token = t
		return s.identityRequest(ctx, http.MethodGet, base, "/account", token, nil, nil)
	})
	if err != nil {
		return "", err
	}
	s.identityMu.Lock()
	if c := s.identityToken; c != nil && c.baseURL == base && c.token == token {
		c.verified = true
	}
	s.identityMu.Unlock()
	return token, nil
}

func (s *Service) ensureReadyIdentityServer(ctx context.Context, locale string) (baseURL, host, token string, err error) {
	config := s.IdentityServerState()
	if config.Mode != state.IdentityServerConfigured || config.BaseURL == "" {
		return "", "", "", ErrIdentityServerNotConfigured
	}
	baseURL = config.BaseURL
	host, err = IdentityServerHost(baseURL)
	if err != nil {
		return "", "", "", err
	}
	if c := s.cachedIdentityToken(baseURL); c != nil && c.verified {
		return baseURL, host, c.token, nil
	}
	token, err = s.verifyIdentityToken(ctx, baseURL, locale)
	return
}

func (s *Service) IdentityServerState() state.IdentityServerState {
	var config state.IdentityServerState
	s.store.WithRLock(func(st *state.Store) { config = st.IdentityServer })
	return config
}

func (s *Service) ConnectIdentityServer(ctx context.Context, rawURL, locale string) (string, error) {
	base, err := NormalizeIdentityServerURL(rawURL)
	if err != nil {
		return "", err
	}
	if err = s.pingIdentityServer(ctx, base); err != nil {
		return "", err
	}
	old := s.cachedIdentityToken("")
	if _, err = s.verifyIdentityToken(ctx, base, locale); err != nil {
		return "", err
	}
	if old != nil && old.baseURL != base {
		s.logoutIdentityToken(ctx, old)
	}
	if err = s.saveIdentityServer(ctx, &base); err != nil {
		return "", err
	}
	return base, nil
}

func (s *Service) saveIdentityServer(ctx context.Context, base *string) error {
	if s.client == nil || s.client.Client == nil {
		return mxerr.ErrClientUnavailable
	}
	err := s.updateAccountData(ctx, accountDataIdentityServer.Type, func(existing jsontext.Value) (any, bool, error) {
		return buildIdentityServerAccountData(existing, base), true, nil
	})
	if err != nil {
		return err
	}
	s.store.WithLock(func(st *state.Store) {
		if base == nil {
			st.IdentityServer.Mode, st.IdentityServer.BaseURL = state.IdentityServerDisabled, ""
		} else {
			st.IdentityServer.Mode, st.IdentityServer.BaseURL = state.IdentityServerConfigured, *base
		}
	})
	s.notify()
	return nil
}

func (s *Service) AcceptIdentityTerms(ctx context.Context, baseURL string, urls []string) error {
	base, err := NormalizeIdentityServerURL(baseURL)
	if err != nil {
		return err
	}
	err = s.withIdentityAuth(ctx, base, "", func(token string) error {
		return s.identityRequest(ctx, http.MethodPost, base, "/terms", token, map[string][]string{"user_accepts": urls}, nil)
	})
	if err != nil {
		return err
	}
	var accepted []string
	err = s.updateAccountData(ctx, accountDataAcceptedTerms.Type, func(existing jsontext.Value) (any, bool, error) {
		content := buildAcceptedTermsAccountData(existing, urls)
		accepted, _ = content["accepted"].([]string)
		return content, true, nil
	})
	if err != nil {
		return err
	}
	s.identityMu.Lock()
	s.setAcceptedTermsLocked(accepted)
	s.identityMu.Unlock()
	return nil
}

func (s *Service) DisconnectIdentityServer(ctx context.Context) error {
	s.identityMu.Lock()
	old := s.identityToken
	s.identityToken = nil
	s.identityHash = nil
	s.identityMu.Unlock()
	s.logoutIdentityToken(ctx, old)
	return s.saveIdentityServer(ctx, nil)
}

func (s *Service) logoutIdentityToken(ctx context.Context, c *identityTokenCache) {
	if c == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_ = s.identityRequest(ctx, http.MethodPost, c.baseURL, "/account/logout", c.token, struct{}{}, nil)
}

func (s *Service) clearIdentitySession() *identityTokenCache {
	s.identityMu.Lock()
	defer s.identityMu.Unlock()
	old := s.identityToken
	s.identityToken = nil
	s.identityHash = nil
	s.acceptedTerms = nil
	return old
}

func (s *Service) logoutIdentityServer(ctx context.Context) {
	s.logoutIdentityToken(ctx, s.clearIdentitySession())
}
