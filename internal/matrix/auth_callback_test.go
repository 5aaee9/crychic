// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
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
		for name, browser := range map[string]AuthBrowser{
			"browser": {Open: func(string) { t.Error("unexpected browser launch") }},
			"session": {Session: func(context.Context, string, string) (string, error) {
				t.Error("unexpected sign-in session")
				return "", nil
			}},
		} {
			if err := new(Service).browserSignIn(t.Context(), info, nil, browser, target); err == nil {
				t.Fatalf("%s: expected invalid URL error", name)
			}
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
			err := new(Service).browserSignIn(ctx, info, nil, AuthBrowser{Open: open}, callbackTarget{})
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

// Servers refuse a client whose logo or redirect scheme belongs to another host
// than its ClientURI.
func TestAuthClientURIsShareHost(t *testing.T) {
	host := func(raw string) string {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" {
			t.Fatalf("servers refuse the address %q", raw)
		}
		return u.Hostname()
	}
	for _, redirect := range []authRedirect{loopbackRedirect{}, sessionRedirect{}} {
		client := redirect.client()
		home := host(client.ClientURI)
		if client.LogoURI != "" && !strings.HasSuffix("."+host(client.LogoURI), "."+home) {
			t.Errorf("%T: servers refuse the logo %q of a client at %q", redirect, client.LogoURI, client.ClientURI)
		}
		scheme, _, _ := strings.Cut(client.RedirectURIs[0], ":")
		if scheme == "http" {
			continue
		}
		labels := strings.Split(home, ".")
		slices.Reverse(labels)
		if prefix := strings.Join(labels, ".") + "."; !strings.HasPrefix(scheme, prefix) {
			t.Errorf("%T: servers refuse the scheme %q, which does not start with %q", redirect, scheme, prefix)
		}
	}
}

// registeringTarget records the redirect URI the OAuth client registers.
type registeringTarget struct {
	callbackTarget
	registered *[]string
}

func (target registeringTarget) registerClient(_ context.Context, _ string, meta oauth.ClientMetadata) (*oauth.ClientMetadata, error) {
	*target.registered = meta.RedirectURIs
	return &meta, nil
}

func TestSignInSessionOAuth(t *testing.T) {
	const redirect = AuthRedirectScheme + ":/callback"
	refused := errors.New("the session did not open")
	for _, tc := range []struct {
		name     string
		callback string
		err      error
		want     string
	}{
		{name: "code", callback: redirect + "?state=expected&code=valid", want: errCallbackAccepted.Error()},
		{name: "refused by the server", callback: redirect + "?state=expected&error=access_denied&error_description=Not+today", want: "Not today"},
		{name: "wrong state", callback: redirect + "?state=wrong&code=valid", want: "state mismatch"},
		{name: "no code", callback: redirect + "?state=expected", want: "no code"},
		{name: "other path", callback: AuthRedirectScheme + ":/other?state=expected&code=valid", want: "state mismatch"},
		{name: "other scheme", callback: "com.example:/callback?state=expected&code=valid", want: "state mismatch"},
		{name: "unreadable", callback: redirect + "?state=expected&code=valid%zz\x7f", want: "state mismatch"},
		{name: "closed by the user", err: context.Canceled, want: context.Canceled.Error()},
		{name: "failed", err: refused, want: refused.Error()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var registered []string
			browser := AuthBrowser{Session: func(_ context.Context, pageURL, path string) (string, error) {
				if pageURL != "https://example.org/authorize" || path != "/callback" {
					t.Errorf("session shows %q and catches %q", pageURL, path)
				}
				return tc.callback, tc.err
			}}
			target := registeringTarget{callbackTarget{authURL: "https://example.org/authorize"}, &registered}
			copyFn := func(string) AuthCallbackCopy {
				return AuthCallbackCopy{StateMismatch: "state mismatch", MissingCode: "no code"}
			}
			err := new(Service).browserSignIn(t.Context(), &LoginInfo{SupportsOAuth: true}, copyFn, browser, target)
			if err == nil || !strings.HasSuffix(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if !slices.Equal(registered, []string{redirect}) {
				t.Fatalf("registered %q, want %q", registered, redirect)
			}
		})
	}
}

func TestSignInSessionSSO(t *testing.T) {
	info := &LoginInfo{HomeserverURL: "https://example.org", SupportsSSO: true}
	copyFn := func(string) AuthCallbackCopy {
		return AuthCallbackCopy{StateMismatch: "state mismatch", MissingToken: "no token"}
	}
	paths := map[string]bool{}
	for _, tc := range []struct {
		name   string
		answer func(redirect string) string
		want   string
	}{
		{"token", func(redirect string) string { return redirect + "?loginToken=valid" }, errCallbackAccepted.Error()},
		{"no token", func(redirect string) string { return redirect }, "no token"},
		{"guessed path", func(string) string { return AuthRedirectScheme + ":/callback?loginToken=valid" }, "state mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			browser := AuthBrowser{Session: func(_ context.Context, pageURL, path string) (string, error) {
				paths[path] = true
				u, err := url.Parse(pageURL)
				if err != nil {
					return "", err
				}
				redirect := u.Query().Get("redirectUrl")
				if redirect != AuthRedirectScheme+":"+path {
					t.Errorf("the server redirects to %q, but the session catches %q", redirect, path)
				}
				return tc.answer(redirect), nil
			}}
			err := new(Service).browserSignIn(t.Context(), info, copyFn, browser, callbackTarget{})
			if err == nil || !strings.HasSuffix(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
	if len(paths) != 3 {
		t.Fatalf("sign-ins share a callback path: %v", paths)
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
