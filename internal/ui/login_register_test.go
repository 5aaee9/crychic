// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"crychic/internal/matrix/uia"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/config/configtest"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

type fakeLoginAuth struct {
	mu sync.Mutex

	discoverFn      func(ctx context.Context, raw string) (*matrix.LoginInfo, error)
	availFn         func(ctx context.Context, homeserverURL, username string) error
	registerFn      func(ctx context.Context, req matrix.RegisterRequest) error
	registerGuestFn func(ctx context.Context, homeserverURL string) error
	regBrowser      func(ctx context.Context, info *matrix.LoginInfo, copyFn func(string) matrix.AuthCallbackCopy, browser matrix.AuthBrowser) error
	deviceFn        func(context.Context, func(matrix.DeviceCode)) error
	tokenFn         func(ctx context.Context, info *matrix.LoginInfo, token string) error

	availCalls    []string
	registerCalls []matrix.RegisterRequest
}

func (f *fakeLoginAuth) DiscoverAndGetFlows(ctx context.Context, raw string) (*matrix.LoginInfo, error) {
	if f.discoverFn != nil {
		return f.discoverFn(ctx, raw)
	}
	return nil, matrix.ErrAuthEnterHomeserver
}

func (f *fakeLoginAuth) Login(context.Context, string, string, string) error {
	return nil
}

func (f *fakeLoginAuth) LoginBrowser(context.Context, *matrix.LoginInfo, func(string) matrix.AuthCallbackCopy, matrix.AuthBrowser) error {
	return nil
}

func (f *fakeLoginAuth) LoginDeviceCode(ctx context.Context, _ *matrix.LoginInfo, show func(matrix.DeviceCode)) error {
	if f.deviceFn != nil {
		return f.deviceFn(ctx, show)
	}
	return nil
}

func (f *fakeLoginAuth) LoginWithToken(ctx context.Context, info *matrix.LoginInfo, token string) error {
	if f.tokenFn != nil {
		return f.tokenFn(ctx, info, token)
	}
	return nil
}

func (f *fakeLoginAuth) RegisterBrowser(ctx context.Context, info *matrix.LoginInfo, copyFn func(string) matrix.AuthCallbackCopy, browser matrix.AuthBrowser) error {
	if f.regBrowser != nil {
		return f.regBrowser(ctx, info, copyFn, browser)
	}
	return nil
}

func (f *fakeLoginAuth) CheckUsernameAvailable(ctx context.Context, homeserverURL, username string) error {
	f.mu.Lock()
	f.availCalls = append(f.availCalls, username)
	fn := f.availFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, homeserverURL, username)
	}
	return nil
}

func (f *fakeLoginAuth) Register(ctx context.Context, req matrix.RegisterRequest) error {
	f.mu.Lock()
	f.registerCalls = append(f.registerCalls, req)
	fn := f.registerFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, req)
	}
	return nil
}

func (f *fakeLoginAuth) RegisterGuest(ctx context.Context, homeserverURL string) error {
	if f.registerGuestFn != nil {
		return f.registerGuestFn(ctx, homeserverURL)
	}
	return nil
}

func (f *fakeLoginAuth) Verify(context.Context, string) error {
	return nil
}

func (f *fakeLoginAuth) registered() []matrix.RegisterRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.registerCalls)
}

func newLoginRegisterTestApp(t *testing.T, fake *fakeLoginAuth, locale string, width core.Points) (*App, *nsgotest.App) {
	t.Helper()
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.Initialized = true
	})
	prefs := configtest.PrefsStore(t, t.TempDir(), config.DefaultPreferences())
	a := NewApp(config.Dirs{}, prefs, st)
	a.loginAuthOverride = fake
	a.registerAvailDebounce = 15 * time.Millisecond

	if locale == "" {
		locale = "en-US"
	}
	if width == 0 {
		width = 960
	}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(width, 720), nsgotest.Environment(core.Environment{Locale: locale}))
	return a, app
}

func advanceToLoginStep2(t *testing.T, app *nsgotest.App, preset string, waitText string) {
	t.Helper()
	app.Press("text:" + preset)
	waitUntil(t, app, "step 2 visible", func() bool {
		return slices.Contains(app.Texts(), waitText)
	})
}

func TestLoginHomeserverEasterEggs(t *testing.T) {
	steps := []struct{ input, title string }{
		{" WeChat.COM ", "你拍了拍 Crychic。"},
		{"qq.com", "对方正在输入…"},
		{"wechat.com", "你拍了拍 Crychic。"},
		{"t.me ", "为什么要演奏《春日影》？！"},
		{"t.me", "上次在线于很久以前"},
		{"discord.com", "Imagine a place…"},
		{"signal.org", "你愿意和我用一辈子 Matrix 吗？"},
		{"signal.org", "这条消息将在 5 秒后消失。"},
		{"whatsapp.com", "✓✓"},
		{"slack.com", "此消息已超过 90 天。"},
		{"teams.microsoft.com", "这场会议本可以是一封邮件。"},
	}
	for _, locale := range []string{"en-US", "ja", "zh-Hans", "zh-Hant"} {
		t.Run(locale, func(t *testing.T) {
			_, app := newLoginRegisterTestApp(t, &fakeLoginAuth{}, locale, 320)
			initialY := app.Find("role:textbox").Bounds().Origin.Y
			for _, step := range steps {
				app.Clear("role:textbox")
				app.Type("role:textbox", step.input)
				if locale == "zh-Hans" {
					requireTexts(t, app, step.title)
				}
				if y := app.Find("role:textbox").Bounds().Origin.Y; y != initialY {
					t.Errorf("%s moved the input from %v to %v", step.input, initialY, y)
				}
			}
		})
	}
}

func TestLoginEasterEggSkipsDiscoveryOnlyForBareDomain(t *testing.T) {
	called := make(chan string, 2)
	fake := &fakeLoginAuth{discoverFn: func(_ context.Context, raw string) (*matrix.LoginInfo, error) {
		called <- raw
		return nil, nil
	}}
	_, app := newLoginRegisterTestApp(t, fake, "en-US", 360)
	app.Type("role:textbox", "T.ME")
	app.Key("enter")
	app.Advance(0)
	requireTexts(t, app, "Last seen a long time ago")
	if app.Exists("label:Continue") {
		t.Fatal("continue button still present for an Easter egg")
	}
	for _, input := range []string{"t.me.example.org", "matrix.t.me", "@alice:t.me", "t.me:8448", "https://t.me"} {
		app.Clear("role:textbox")
		app.Type("role:textbox", input)
		requireTexts(t, app, "Choose a Homeserver")
		if !app.Exists("label:Continue") {
			t.Fatalf("missing continue button for %q", input)
		}
	}
	app.Press("label:Continue")
	waitUntil(t, app, "explicit URL discovery", func() bool { return len(called) > 0 })
	if got := <-called; got != "https://t.me" {
		t.Fatalf("unexpected discovery request for %q", got)
	}
}

func TestLoginBackStopsDeviceWaitBeforeLeavingServer(t *testing.T) {
	stopped := make(chan struct{})
	fake := &fakeLoginAuth{
		discoverFn: func(context.Context, string) (*matrix.LoginInfo, error) {
			return &matrix.LoginInfo{ServerName: "example.org", SupportsOAuth: true, SupportsDeviceCode: true}, nil
		},
		deviceFn: func(ctx context.Context, show func(matrix.DeviceCode)) error {
			show(matrix.DeviceCode{UserCode: "TEST-CODE", VerificationURI: "https://example.org/link"})
			<-ctx.Done()
			close(stopped)
			return ctx.Err()
		},
	}
	_, app := newLoginRegisterTestApp(t, fake, "en-US", 480)
	advanceToLoginStep2(t, app, "matrix.org", "Log in to example.org")
	app.Press("text:Log In with Another Device")
	waitUntil(t, app, "device code", func() bool { return app.Exists("text:TEST-CODE") })
	app.Back()
	waitUntil(t, app, "device wait cancelled", func() bool {
		select {
		case <-stopped:
			return true
		default:
			return false
		}
	})
	app.Find("text:Log in to example.org")
	app.Back()
	app.Find("text:matrix.org")
}

func TestHTTPLoginRequiresConfirmation(t *testing.T) {
	const target = "http://hs:8008"
	called := make(chan string, 1)
	fake := &fakeLoginAuth{discoverFn: func(_ context.Context, raw string) (*matrix.LoginInfo, error) {
		called <- raw
		return &matrix.LoginInfo{HomeserverURL: raw, ServerName: "hs", SupportsPassword: true}, nil
	}}
	_, app := newLoginRegisterTestApp(t, fake, "en-US", 960)
	app.Type("role:textbox", target)
	app.Key("enter")
	app.Advance(0)
	requireTexts(t, app, "Unencrypted Connection")
	app.Back()
	app.Advance(0)
	app.Find("label:Continue")
	app.Press("label:Continue")
	app.Advance(0)
	app.Press("text:Cancel")
	app.Advance(0)
	if len(called) != 0 {
		t.Fatal("contacted server without consent")
	}
	app.Press("label:Continue")
	app.Advance(0)
	app.Press("text:Connect Anyway")
	waitUntil(t, app, "confirmed server discovery", func() bool { return len(called) > 0 })
	if got := <-called; got != target {
		t.Fatalf("discovered %q, want %q", got, target)
	}
}

func TestLoginStep2ShowsCreateAccountOnlyWhenSupported(t *testing.T) {
	t.Run("closed server hides Create Account", func(t *testing.T) {
		fake := &fakeLoginAuth{
			discoverFn: func(context.Context, string) (*matrix.LoginInfo, error) {
				return &matrix.LoginInfo{
					HomeserverURL:    "https://closed.example.org",
					ServerName:       "closed.example.org",
					SupportsPassword: true,
				}, nil
			},
		}
		_, app := newLoginRegisterTestApp(t, fake, "en-US", 960)
		advanceToLoginStep2(t, app, "matrix.org", "Log in to closed.example.org")
		if app.Exists("id:login-create-account") {
			t.Fatal("Create Account button shown on server without registration support")
		}
	})

	t.Run("supported server toggles register view and back", func(t *testing.T) {
		fake := &fakeLoginAuth{
			discoverFn: func(context.Context, string) (*matrix.LoginInfo, error) {
				return &matrix.LoginInfo{
					HomeserverURL:    "https://open.example.org",
					ServerName:       "open.example.org",
					SupportsPassword: true,
					SupportsRegister: true,
				}, nil
			},
		}
		_, app := newLoginRegisterTestApp(t, fake, "en-US", 960)
		advanceToLoginStep2(t, app, "matrix.org", "Log in to open.example.org")

		if !app.Exists("id:login-create-account") {
			t.Fatal("expected Create Account button on registration-enabled server")
		}
		app.Press("id:login-create-account")
		app.Settle()
		requireTexts(t, app, "Create Account on open.example.org", "Confirm Password", "Log In Instead")

		app.Press("id:register-back-to-login")
		app.Settle()
		requireTexts(t, app, "Log in to open.example.org")

		// Header back from register view returns to login step 2, not step 1.
		app.Press("id:login-create-account")
		app.Settle()
		app.Press("id:login-back-button")
		app.Settle()
		requireTexts(t, app, "Log in to open.example.org")
	})
}

func TestRegisterUsernameAvailabilityAndValidation(t *testing.T) {
	fake := &fakeLoginAuth{
		discoverFn: func(context.Context, string) (*matrix.LoginInfo, error) {
			return &matrix.LoginInfo{
				HomeserverURL:    "https://open.example.org",
				ServerName:       "open.example.org",
				SupportsPassword: true,
				SupportsRegister: true,
			}, nil
		},
		availFn: func(_ context.Context, _ string, username string) error {
			if username == "taken" {
				return matrix.ErrUsernameInUse
			}
			return nil
		},
	}

	a, app := newLoginRegisterTestApp(t, fake, "en-US", 960)
	advanceToLoginStep2(t, app, "matrix.org", "Log in to open.example.org")
	app.Press("id:login-create-account")
	app.Settle()

	// Taken username surfaces availability indicator and blocks submit.
	app.Type("id:register-username >> role:textbox", "taken")
	app.Advance(a.registerAvailDebounce)
	waitUntil(t, app, "taken username flagged", func() bool {
		return app.Exists("id:register-username-unavailable") &&
			slices.Contains(app.Texts(), "This username is already taken")
	})
	app.Type("id:register-password >> role:textbox", "secret-pass")
	app.Type("id:register-confirm-password >> role:textbox", "secret-pass")
	app.Press("id:register-submit")
	app.Settle()
	if got := len(fake.registered()); got != 0 {
		t.Fatalf("Register called %d times for taken username, want 0", got)
	}

	// Changing to an available username clears the taken error.
	app.Clear("id:register-username >> role:textbox")
	app.Type("id:register-username >> role:textbox", "alice")
	app.Advance(a.registerAvailDebounce)
	waitUntil(t, app, "available username confirmed", func() bool {
		return app.Exists("id:register-username-available")
	})
	if slices.Contains(app.Texts(), "This username is already taken") {
		t.Fatal("stale username-taken error remained after switching to an available username")
	}

	// Mismatched passwords are rejected client-side.
	app.Clear("id:register-confirm-password >> role:textbox")
	app.Type("id:register-confirm-password >> role:textbox", "different-pass")
	app.Press("id:register-submit")
	app.Settle()
	requireTexts(t, app, "Passwords do not match")
	if got := len(fake.registered()); got != 0 {
		t.Fatalf("Register called %d times on password mismatch, want 0", got)
	}

	// Matching passwords complete registration and update preferences.
	app.Clear("id:register-confirm-password >> role:textbox")
	app.Type("id:register-confirm-password >> role:textbox", "secret-pass")
	app.Press("id:register-submit")
	waitUntil(t, app, "account created toast", func() bool {
		return a.toastText.Get() == "Account created"
	})

	calls := fake.registered()
	if len(calls) != 1 {
		t.Fatalf("Register calls = %d, want 1", len(calls))
	}
	if calls[0].HomeserverURL != "https://open.example.org" || calls[0].Username != "alice" || calls[0].Password != "secret-pass" || calls[0].Auth != nil {
		t.Fatalf("Register call = %+v", calls[0])
	}
	if got := a.prefsStore.Get().LastHomeserver; got != "https://open.example.org" {
		t.Fatalf("LastHomeserver = %q, want https://open.example.org", got)
	}
}

func TestRegisterMultiStageUIAAFlow(t *testing.T) {
	const (
		sessionID   = "sess-42"
		policyURL   = "https://example.org/terms-en"
		fallbackURL = "https://example.org/_matrix/client/v3/auth/m.login.recaptcha/fallback/web?session=sess-42"
	)

	fake := &fakeLoginAuth{
		discoverFn: func(context.Context, string) (*matrix.LoginInfo, error) {
			return &matrix.LoginInfo{
				HomeserverURL:    "https://uia.example.org",
				ServerName:       "uia.example.org",
				SupportsPassword: true,
				SupportsRegister: true,
			}, nil
		},
		registerFn: func(_ context.Context, req matrix.RegisterRequest) error {
			if req.Auth == nil {
				return &matrix.RegisterUIARequiredError{
					Session:    sessionID,
					NextStage:  matrix.AuthTypeRegistrationToken,
					StageIndex: 1,
					StageCount: 3,
				}
			}
			switch req.Auth.Stage {
			case matrix.AuthTypeRegistrationToken:
				if req.Auth.Token != "GOOD-TOKEN" {
					return &matrix.RegisterUIARequiredError{
						Session:    sessionID,
						NextStage:  matrix.AuthTypeRegistrationToken,
						StageIndex: 1,
						StageCount: 3,
						Rejected:   true,
						ErrorMsg:   "Invalid registration token",
					}
				}
				return &matrix.RegisterUIARequiredError{
					Session:    sessionID,
					NextStage:  matrix.AuthTypeTerms,
					StageIndex: 2,
					StageCount: 3,
					Policies: []matrix.RegisterPolicy{{
						ID:      "privacy",
						Version: "1.0",
						Docs: map[string]matrix.RegisterPolicyDoc{
							"en": {Name: "Privacy Policy", URL: policyURL},
						},
					}},
				}
			case matrix.AuthTypeTerms:
				return &matrix.RegisterUIARequiredError{
					Session:     sessionID,
					NextStage:   uia.AuthType("m.login.recaptcha"),
					StageIndex:  3,
					StageCount:  3,
					FallbackURL: fallbackURL,
				}
			case uia.AuthType("m.login.recaptcha"):
				return nil
			default:
				return matrix.ErrRegisterNoSupportedFlow
			}
		},
	}

	a, app := newLoginRegisterTestApp(t, fake, "en-US", 960)
	advanceToLoginStep2(t, app, "matrix.org", "Log in to uia.example.org")
	app.Press("id:login-create-account")
	app.Settle()

	app.Type("id:register-username >> role:textbox", "bob")
	app.Type("id:register-password >> role:textbox", "strong-pass")
	app.Type("id:register-confirm-password >> role:textbox", "strong-pass")
	app.Press("id:register-submit")

	// Stage 1: Registration token.
	waitUntil(t, app, "token stage shown", func() bool {
		return app.Exists("id:register-token-entry")
	})
	requireTexts(t, app, "Registration Token", "Step 1 of 3")

	// Empty token is caught locally.
	app.Press("id:register-uia-submit")
	app.Settle()
	requireTexts(t, app, "Enter a registration token.")

	// Wrong token keeps the stage open with server rejection text.
	app.Type("id:register-token-entry >> role:textbox", "WRONG")
	app.Press("id:register-uia-submit")
	waitUntil(t, app, "token rejection shown", func() bool {
		return slices.Contains(app.Texts(), "Invalid registration token")
	})

	// Valid token advances to Terms stage.
	app.Clear("id:register-token-entry >> role:textbox")
	app.Type("id:register-token-entry >> role:textbox", "GOOD-TOKEN")
	app.Press("id:register-uia-submit")
	waitUntil(t, app, "terms stage shown", func() bool {
		return slices.Contains(app.Texts(), "Server Terms") && slices.Contains(app.Texts(), "Privacy Policy")
	})
	requireTexts(t, app, "Step 2 of 3", "Agree & Continue")

	app.Press("text:Privacy Policy")
	if !slices.Contains(app.OpenedURLs, policyURL) {
		t.Fatalf("OpenedURLs = %v, want %q", app.OpenedURLs, policyURL)
	}

	// Agreeing to terms advances to Web Fallback stage.
	app.Press("id:register-uia-submit")
	waitUntil(t, app, "web fallback stage shown", func() bool {
		return app.Exists("id:register-open-fallback")
	})
	requireTexts(t, app, "Complete Verification", "Step 3 of 3")

	app.Press("id:register-open-fallback")
	if !slices.Contains(app.OpenedURLs, fallbackURL) {
		t.Fatalf("OpenedURLs = %v, want %q", app.OpenedURLs, fallbackURL)
	}

	// Continuing finishes registration.
	app.Press("id:register-uia-submit")
	waitUntil(t, app, "registration completed", func() bool {
		return a.toastText.Get() == "Account created"
	})

	calls := fake.registered()
	if len(calls) != 5 {
		t.Fatalf("Register calls = %d, want 5", len(calls))
	}
	if calls[1].Auth == nil || calls[1].Auth.Token != "WRONG" || calls[1].Auth.Session != sessionID {
		t.Fatalf("call[1].Auth = %+v", calls[1].Auth)
	}
	if calls[2].Auth == nil || calls[2].Auth.Token != "GOOD-TOKEN" {
		t.Fatalf("call[2].Auth = %+v", calls[2].Auth)
	}
	if calls[3].Auth == nil || calls[3].Auth.Stage != matrix.AuthTypeTerms {
		t.Fatalf("call[3].Auth = %+v", calls[3].Auth)
	}
	if calls[4].Auth == nil || calls[4].Auth.Stage != uia.AuthType("m.login.recaptcha") {
		t.Fatalf("call[4].Auth = %+v", calls[4].Auth)
	}
}

func TestRegisterWeakPasswordReturnsToCredentials(t *testing.T) {
	fake := &fakeLoginAuth{
		discoverFn: func(context.Context, string) (*matrix.LoginInfo, error) {
			return &matrix.LoginInfo{
				HomeserverURL:    "https://uia.example.org",
				ServerName:       "uia.example.org",
				SupportsPassword: true,
				SupportsRegister: true,
			}, nil
		},
		registerFn: func(_ context.Context, req matrix.RegisterRequest) error {
			if req.Auth == nil {
				return &matrix.RegisterUIARequiredError{
					Session:   "s1",
					NextStage: matrix.AuthTypeTerms,
				}
			}
			return &uia.WeakPasswordError{Reason: "must be at least 12 characters"}
		},
	}

	_, app := newLoginRegisterTestApp(t, fake, "en-US", 960)
	advanceToLoginStep2(t, app, "matrix.org", "Log in to uia.example.org")
	app.Press("id:login-create-account")
	app.Settle()

	app.Type("id:register-username >> role:textbox", "carol")
	app.Type("id:register-password >> role:textbox", "short")
	app.Type("id:register-confirm-password >> role:textbox", "short")
	app.Press("id:register-submit")

	waitUntil(t, app, "terms stage shown", func() bool {
		return slices.Contains(app.Texts(), "Server Terms")
	})

	app.Press("id:register-uia-submit")
	waitUntil(t, app, "returned to credentials with weak password error", func() bool {
		return app.Exists("id:register-password") &&
			slices.Contains(app.Texts(), "Password is too weak: must be at least 12 characters")
	})
}

func TestRegisterOAuthBrowserAndNarrowDualMode(t *testing.T) {
	t.Run("oauth-only server hides credential form and launches browser", func(t *testing.T) {
		const authURL = "https://auth.example.org/authorize?prompt=create"
		doneCh := make(chan error, 1)
		fake := &fakeLoginAuth{
			discoverFn: func(context.Context, string) (*matrix.LoginInfo, error) {
				return &matrix.LoginInfo{
					HomeserverURL:         "https://oauth.example.org",
					ServerName:            "oauth.example.org",
					SupportsOAuth:         true,
					SupportsOAuthRegister: true,
					SupportsRegister:      false,
				}, nil
			},
			regBrowser: func(ctx context.Context, _ *matrix.LoginInfo, _ func(string) matrix.AuthCallbackCopy, browser matrix.AuthBrowser) error {
				browser.Open(authURL)
				select {
				case err := <-doneCh:
					return err
				case <-ctx.Done():
					return ctx.Err()
				}
			},
		}

		a, app := newLoginRegisterTestApp(t, fake, "en-US", 960)
		advanceToLoginStep2(t, app, "matrix.org", "Log in to oauth.example.org")
		app.Press("id:login-create-account")
		app.Settle()

		if !app.Exists("id:register-browser-button") {
			t.Fatal("expected browser registration button")
		}
		if app.Exists("id:register-username") || app.Exists("id:register-submit") {
			t.Fatal("traditional registration fields shown on OAuth-only server")
		}

		app.Press("id:register-browser-button")
		waitUntil(t, app, "browser auth URL opened", func() bool {
			return slices.Contains(app.OpenedURLs, authURL) && slices.Contains(app.Texts(), "Waiting for Browser")
		})

		doneCh <- nil
		waitUntil(t, app, "account created toast", func() bool {
			return a.toastText.Get() == "Account created"
		})
	})

	t.Run("dual mode fits narrow 360pt window without overflow", func(t *testing.T) {
		const width = 360
		fake := &fakeLoginAuth{
			discoverFn: func(context.Context, string) (*matrix.LoginInfo, error) {
				return &matrix.LoginInfo{
					HomeserverURL:         "https://dual.example.org",
					ServerName:            "dual.example.org",
					SupportsOAuth:         true,
					SupportsOAuthRegister: true,
					SupportsPassword:      true,
					SupportsRegister:      true,
				}, nil
			},
		}

		_, app := newLoginRegisterTestApp(t, fake, "zh-CN", width)
		advanceToLoginStep2(t, app, "matrix.org", "登录到 dual.example.org")
		app.Press("id:login-create-account")
		app.Settle()

		requireTexts(t, app, "在 dual.example.org 创建账号", "在浏览器中创建账号", "用户名", "确认密码", "改为登录")
		for _, sel := range []string{
			"id:register-browser-button",
			"id:register-username",
			"id:register-password",
			"id:register-confirm-password",
			"id:register-submit",
			"id:register-back-to-login",
		} {
			f := app.Find(sel).Frame
			if f.Origin.X < 0 || f.Origin.X+f.Size.Width > width {
				t.Fatalf("%s overflows the %dpt window: %+v", sel, width, f)
			}
		}
	})
}
