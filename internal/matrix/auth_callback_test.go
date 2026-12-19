// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"maunium.net/go/mautrix/oauth"
)

type callbackTarget struct {
	signInTarget
	authURL string
}

func (callbackTarget) scopes() oauth.ScopeList { return nil }

func (callbackTarget) registerClient(context.Context, string, oauth.ClientMetadata) (*oauth.ClientMetadata, error) {
	return &oauth.ClientMetadata{}, nil
}

func (target callbackTarget) authorizationURL(_ context.Context, _ string, params oauth.GetAuthorizationURLParams) (*oauth.AuthorizationCodeResponse, error) {
	if target.authURL == "" {
		target.authURL = params.RedirectURI
	}
	return &oauth.AuthorizationCodeResponse{URL: target.authURL, State: "expected"}, nil
}

var errCallbackAccepted = errors.New("reached token exchange")

func (callbackTarget) exchange(_ context.Context, _ string, params oauth.ExchangeTokenParams) error {
	if params.Code != "valid" {
		return errors.New("unexpected authorization code")
	}
	return errCallbackAccepted
}

func (callbackTarget) loginToken(_ context.Context, _, token string) error {
	if token != "valid" {
		return errors.New("unexpected login token")
	}
	return errCallbackAccepted
}

func TestBrowserSignInRejectsNonWebURLs(t *testing.T) {
	for _, useOAuth := range []bool{true, false} {
		info := &LoginInfo{SupportsSSO: true, SupportsOAuth: useOAuth, HomeserverURL: "smb://example.org"}
		target := callbackTarget{authURL: "ms-settings:privacy"}
		err := new(Service).browserSignIn(t.Context(), info, nil, func(string) {
			t.Fatal("unexpected browser launch")
		}, target)
		if err == nil {
			t.Fatal("expected invalid URL error")
		}
	}
}

func TestBrowserCallbackIgnoresUnrelatedRequests(t *testing.T) {
	for _, flow := range []string{"SSO", "OAuth", "OAuth cancellation"} {
		t.Run(flow, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			visit := func(raw string) {
				t.Helper()
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
				if err != nil {
					t.Fatal(err)
				}
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				_ = resp.Body.Close()
			}
			info := &LoginInfo{HomeserverURL: "https://example.org", SupportsSSO: true, SupportsOAuth: flow != "SSO"}
			open := func(raw string) {
				if info.SupportsOAuth {
					visit(raw + "?error=denied")
					visit(raw + "?state=wrong&code=invalid")
					visit(raw + "?state=expected")
					if flow == "OAuth cancellation" {
						visit(raw + "?state=expected&error=cancelled")
					} else {
						visit(raw + "?state=expected&code=valid")
					}
					return
				}
				sso, err := url.Parse(raw)
				if err != nil {
					t.Fatal(err)
				}
				redirect := sso.Query().Get("redirectUrl")
				base, _, ok := strings.Cut(redirect, "/callback/")
				if !ok {
					t.Fatal("missing per-login callback path")
				}
				visit(base + "/callback?loginToken=invalid")
				visit(base + "/callback/wrong?loginToken=invalid")
				visit(redirect)
				visit(redirect + "?loginToken=valid")
			}
			err := new(Service).browserSignIn(ctx, info, nil, open, callbackTarget{})
			if flow == "OAuth cancellation" {
				if err == nil || err.Error() != "cancelled" {
					t.Fatalf("expected cancellation, got %v", err)
				}
			} else if !errors.Is(err, errCallbackAccepted) {
				t.Fatalf("expected token exchange, got %v", err)
			}
		})
	}
}

func TestWriteCallbackHTMLInjectedCopy(t *testing.T) {
	t.Parallel()
	t.Run("uses injected copy and Accept-Language", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/callback", nil)
		req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
		var gotAccept string
		cb := resolveAuthCallbackCopy(func(acceptLang string) AuthCallbackCopy {
			gotAccept = acceptLang
			return AuthCallbackCopy{
				Lang:          "zh-Hans",
				SignedInTitle: "已登录",
				FailedTitle:   "登录失败",
				Success:       "可以关闭此标签页",
				StateMismatch: "状态校验不匹配",
			}
		}, req)
		if gotAccept != "zh-CN" {
			t.Fatalf("acceptLang = %q, want zh-CN", gotAccept)
		}
		rec := httptest.NewRecorder()
		writeCallbackHTML(rec, cb, true, cb.Success)
		body := rec.Body.String()
		if !strings.Contains(body, `lang="zh-Hans"`) || !strings.Contains(body, "已登录") || !strings.Contains(body, "可以关闭此标签页") {
			t.Fatalf("expected injected Chinese callback HTML, got %q", body[:min(len(body), 240)])
		}
	})

	t.Run("falls back to English defaults when copyFn is nil", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/callback", nil)
		cb := resolveAuthCallbackCopy(nil, req)
		rec := httptest.NewRecorder()
		writeCallbackHTML(rec, cb, false, cb.StateMismatch)
		body := rec.Body.String()
		if !strings.Contains(body, `lang="en"`) || !strings.Contains(body, "Sign-in failed") || !strings.Contains(body, "Invalid login state") {
			t.Fatalf("expected English fallback HTML")
		}
	})
}
