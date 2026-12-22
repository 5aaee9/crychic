// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/cases"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix/mxerr"
	"crychic/internal/state"
)

var ErrThreePIDUnbindUnsupported = errors.New("server does not support unbinding this address")

func CanonicalizeThreePID(medium ThreePIDMedium, address string) (string, bool) {
	switch medium {
	case ThreePIDEmail:
		if addr, ok := NormalizeEmailAddress(address); ok {
			return cases.Fold().String(addr), true
		}
	case ThreePIDPhone:
		digits := strings.TrimPrefix(strings.TrimSpace(address), "+")
		for _, d := range digits {
			if d < '0' || d > '9' {
				return "", false
			}
		}
		return digits, digits != ""
	}
	return "", false
}

func HashThreePID(medium ThreePIDMedium, canonicalAddr, pepper string) string {
	sum := sha256.Sum256([]byte(canonicalAddr + " " + string(medium) + " " + pepper))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

type identityHashDetailsCache struct{ baseURL, pepper string }

func (s *IdentityClient) identityHashPepper(ctx context.Context, baseURL, locale string) (string, error) {
	s.identityMu.Lock()
	cached := s.identityHash
	s.identityMu.Unlock()
	if cached != nil && cached.baseURL == baseURL {
		return cached.pepper, nil
	}
	var resp struct {
		LookupPepper string   `json:"lookup_pepper"`
		Algorithms   []string `json:"algorithms"`
	}
	err := s.withIdentityAuth(ctx, baseURL, locale, func(token string) error {
		return s.identityRequest(ctx, http.MethodGet, baseURL, "/hash_details", token, nil, &resp)
	})
	if err != nil {
		return "", err
	}
	if resp.LookupPepper == "" || !slices.Contains(resp.Algorithms, "sha256") {
		return "", ErrIdentityServerUnavailable
	}
	s.identityMu.Lock()
	s.identityHash = &identityHashDetailsCache{baseURL: baseURL, pepper: resp.LookupPepper}
	s.identityMu.Unlock()
	return resp.LookupPepper, nil
}

func (s *IdentityClient) LookupThreePIDs(ctx context.Context, items []ThreePID, locale string) (map[ThreePID]id.UserID, error) {
	out := make(map[ThreePID]id.UserID)
	if len(items) == 0 {
		return out, nil
	}
	baseURL, _, _, err := s.ensureReadyIdentityServer(ctx, locale)
	if err != nil {
		return nil, err
	}
	for attempt := 0; attempt < 2; attempt++ {
		pepper, err := s.identityHashPepper(ctx, baseURL, locale)
		if err != nil {
			return nil, err
		}
		originals := make(map[string][]ThreePID)
		var addresses []string
		for _, p := range items {
			addr, ok := CanonicalizeThreePID(p.Medium, p.Address)
			if !ok {
				continue
			}
			hash := HashThreePID(p.Medium, addr, pepper)
			if len(originals[hash]) == 0 {
				addresses = append(addresses, hash)
			}
			originals[hash] = append(originals[hash], p)
		}
		if len(addresses) == 0 {
			return out, nil
		}
		body := map[string]any{"algorithm": "sha256", "pepper": pepper, "addresses": addresses}
		var resp struct {
			Mappings map[string]id.UserID `json:"mappings"`
		}
		err = s.withIdentityAuth(ctx, baseURL, locale, func(token string) error {
			return s.identityRequest(ctx, http.MethodPost, baseURL, "/lookup", token, body, &resp)
		})
		var failure *identityHTTPError
		if attempt == 0 && errors.As(err, &failure) && failure.StatusCode == http.StatusBadRequest && failure.ErrCode == "M_INVALID_PEPPER" {
			s.identityMu.Lock()
			s.identityHash = nil
			s.identityMu.Unlock()
			continue
		}
		if err != nil {
			return nil, err
		}
		for hash, uid := range resp.Mappings {
			if uid == "" {
				continue
			}
			for _, p := range originals[hash] {
				out[p] = uid
			}
		}
		break
	}
	return out, nil
}

func (s *IdentityClient) LookupThreePID(ctx context.Context, medium ThreePIDMedium, address, locale string) (id.UserID, error) {
	p := ThreePID{Medium: medium, Address: address}
	result, err := s.LookupThreePIDs(ctx, []ThreePID{p}, locale)
	return result[p], err
}

func (s *IdentityClient) RequestIdentityEmailValidation(ctx context.Context, email, locale string) (*ThreePIDValidation, error) {
	addr, ok := NormalizeEmailAddress(email)
	if !ok {
		return nil, ErrInvalidEmail
	}
	return s.requestIdentityValidation(ctx, ThreePIDEmail, map[string]any{"email": addr}, locale)
}

func (s *IdentityClient) RequestIdentityPhoneValidation(ctx context.Context, phone, locale string) (*ThreePIDValidation, error) {
	phone = strings.TrimSpace(phone)
	if !strings.HasPrefix(phone, "+") {
		return nil, ErrThreePIDPhoneFormat
	}
	return s.requestIdentityValidation(ctx, ThreePIDPhone, map[string]any{"country": unknownRegionForInternational, "phone_number": phone}, locale)
}

func (s *IdentityClient) requestIdentityValidation(ctx context.Context, medium ThreePIDMedium, body map[string]any, locale string) (*ThreePIDValidation, error) {
	baseURL, _, _, err := s.ensureReadyIdentityServer(ctx, locale)
	if err != nil {
		return nil, err
	}
	secret := rand.Text()
	body["client_secret"] = secret
	body["send_attempt"] = 1
	var resp struct {
		SID string `json:"sid"`
	}
	err = s.withIdentityAuth(ctx, baseURL, locale, func(token string) error {
		return s.identityRequest(ctx, http.MethodPost, baseURL, "/validate/"+string(medium)+"/requestToken", token, body, &resp)
	})
	if err != nil {
		var failure *identityHTTPError
		if errors.As(err, &failure) && failure.StatusCode == http.StatusBadRequest {
			switch failure.ErrCode {
			case "M_INVALID_EMAIL":
				return nil, ErrInvalidEmail
			case "M_INVALID_ADDRESS":
				return nil, ErrThreePIDPhoneFormat
			}
		}
		return nil, err
	}
	return &ThreePIDValidation{ClientSecret: secret, SID: resp.SID}, nil
}

func (s *IdentityClient) SubmitIdentityPhoneCode(ctx context.Context, v *ThreePIDValidation, code, locale string) error {
	if v == nil || v.SID == "" || v.ClientSecret == "" {
		return ErrThreePIDNotValidated
	}
	baseURL, _, _, err := s.ensureReadyIdentityServer(ctx, locale)
	if err != nil {
		return err
	}
	body := map[string]string{"sid": v.SID, "client_secret": v.ClientSecret, "token": strings.TrimSpace(code)}
	var resp struct {
		Success bool `json:"success"`
	}
	err = s.withIdentityAuth(ctx, baseURL, locale, func(token string) error {
		return s.identityRequest(ctx, http.MethodPost, baseURL, "/validate/msisdn/submitToken", token, body, &resp)
	})
	var failure *identityHTTPError
	if errors.As(err, &failure) {
		switch failure.ErrCode {
		case "M_TOKEN_INCORRECT":
			return ErrThreePIDCodeInvalid
		case "M_SESSION_EXPIRED":
			return ErrThreePIDNotValidated
		}
	}
	if err == nil && !resp.Success {
		return ErrThreePIDCodeInvalid
	}
	return err
}

func (s *IdentityClient) BindThreePID(ctx context.Context, v *ThreePIDValidation, locale string) error {
	if s.client() == nil || s.client().Client == nil {
		return mxerr.ErrClientUnavailable
	}
	if v == nil || v.SID == "" || v.ClientSecret == "" {
		return ErrThreePIDNotValidated
	}
	_, host, token, err := s.ensureReadyIdentityServer(ctx, locale)
	if err != nil {
		return err
	}
	cli := s.client().Client
	body := map[string]string{"client_secret": v.ClientSecret, "id_server": host, "id_access_token": token, "sid": v.SID}
	_, err = cli.MakeRequest(ctx, http.MethodPost, cli.BuildClientURL("v3", "account", "3pid", "bind"), body, nil)
	return threePIDError(err)
}

func (s *IdentityClient) UnbindThreePID(ctx context.Context, p ThreePID) error {
	if s.client() == nil || s.client().Client == nil {
		return mxerr.ErrClientUnavailable
	}
	body := map[string]string{"medium": string(p.Medium), "address": p.Address}
	if cfg := s.IdentityServerState(); cfg.Mode == state.IdentityServerConfigured && cfg.BaseURL != "" {
		host, err := IdentityServerHost(cfg.BaseURL)
		if err != nil {
			return err
		}
		body["id_server"] = host
	}
	cli := s.client().Client
	var resp struct {
		Result string `json:"id_server_unbind_result"`
	}
	_, err := cli.MakeRequest(ctx, http.MethodPost, cli.BuildClientURL("v3", "account", "3pid", "unbind"), body, &resp)
	if err != nil {
		return err
	}
	if resp.Result == "no-support" {
		return ErrThreePIDUnbindUnsupported
	}
	return nil
}

var ErrInvalidEmail = errors.New("enter a valid email address")

func NormalizeEmailAddress(raw string) (string, bool) {
	addr := strings.TrimSpace(raw)
	local, domain, ok := strings.Cut(addr, "@")
	if !ok || local == "" || strings.IndexFunc(addr, unicode.IsSpace) >= 0 || strings.Contains(domain, "@") ||
		!strings.Contains(domain, ".") || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") || strings.Contains(domain, "..") {
		return "", false
	}
	return local + "@" + strings.ToLower(domain), true
}

func LooksLikeEmail(raw string) bool {
	_, ok := NormalizeEmailAddress(raw)
	return ok
}
