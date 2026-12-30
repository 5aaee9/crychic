// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package providers

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"crychic/internal/config"
	"crychic/internal/netproxy"
	"crychic/internal/translation"
)

var providerConstructors = map[string]func(*http.Client) translation.Provider{
	GoogleWebID:     NewGoogleWeb,
	MicrosoftEdgeID: NewMicrosoftEdge,
}

func testWebProvider(id string, client *http.Client, endpoint string) *httpProvider {
	provider := providerConstructors[id](client).(*httpProvider)
	provider.endpoint = endpoint
	return provider
}

func readTexts(t *testing.T, id string, request *http.Request) []string {
	t.Helper()
	if request.Method != http.MethodPost {
		t.Errorf("method = %s, want POST", request.Method)
	}
	if request.URL.Query().Has("q") {
		t.Error("request text appeared in URL")
	}
	if request.Header.Get("Authorization") != "" {
		t.Error("unexpected authentication header")
	}
	var texts []string
	if id == GoogleWebID {
		if err := request.ParseForm(); err != nil {
			t.Error(err)
			return nil
		}
		texts = request.PostForm["q"]
	} else if err := json.UnmarshalRead(request.Body, &texts); err != nil {
		t.Error(err)
	}
	return texts
}

func writeTranslations(t *testing.T, id string, writer http.ResponseWriter, request *http.Request, texts []string) {
	t.Helper()
	writer.Header().Set("Content-Type", "application/json")
	var rows []any
	for _, text := range texts {
		if id == GoogleWebID {
			if request.URL.Query().Get("sl") == "auto" {
				rows = append(rows, []string{text, "en"})
			} else {
				rows = append(rows, text)
			}
		} else {
			rows = append(rows, map[string]any{"detectedLanguage": map[string]string{"language": "en"}, "translations": []map[string]string{{"text": text, "to": request.URL.Query().Get("to")}}})
		}
	}
	if err := json.MarshalEncode(jsontext.NewEncoder(writer), rows); err != nil {
		t.Error(err)
	}
}

func basicRequest() translation.Request {
	return translation.Request{Languages: translation.LanguagePair{Target: "fr"}, Format: translation.TextPlain, Segments: []translation.Segment{{Text: "Hello"}, {Text: "Goodbye"}}}
}

func requireError(t *testing.T, err error, kind translation.ErrorKind) *translation.Error {
	t.Helper()
	var failure *translation.Error
	if !errors.As(err, &failure) || failure.Kind != kind {
		t.Fatalf("got %v, want %s", err, kind)
	}
	return failure
}

func TestWebProvidersBatchAndLanguageMapping(t *testing.T) {
	for id := range providerConstructors {
		t.Run(id, func(t *testing.T) {
			for _, source := range []translation.Language{"", "en"} {
				var calls atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
					calls.Add(1)
					query := request.URL.Query()
					if id == GoogleWebID {
						if query.Get("client") != "dict-chrome-ex" || query.Get("tl") != "zh-TW" {
							t.Error("wrong Google query")
						}
						expectedSource := string(source)
						if source == "" {
							expectedSource = "auto"
						}
						if query.Get("sl") != expectedSource {
							t.Error("wrong Google source")
						}
					} else if query.Get("isEnterpriseClient") != "false" || query.Get("to") != "zh-Hant" || query.Get("from") != string(source) {
						t.Error("wrong Edge query")
					}
					texts := readTexts(t, id, request)
					if !reflect.DeepEqual(texts, []string{"Hello", "Goodbye"}) {
						t.Errorf("texts = %q", texts)
					}
					writeTranslations(t, id, writer, request, []string{"你好", "再見"})
				}))
				defer server.Close()
				provider := testWebProvider(id, server.Client(), server.URL)
				request := basicRequest()
				request.Languages = translation.LanguagePair{Source: source, Target: "zh-Hant"}
				result, err := provider.Translate(t.Context(), request)
				if err != nil {
					t.Fatal(err)
				}
				if err := result.ValidateAgainst(request); err != nil {
					t.Fatal(err)
				}
				if calls.Load() != 1 || result.Segments[0].Text != "你好" || result.Segments[1].Text != "再見" || result.Languages.Source != "en" {
					t.Fatalf("result = %+v", result)
				}
			}
		})
	}
}

func TestWebProvidersChunkUnicodeWithoutLosingOrder(t *testing.T) {
	for id := range providerConstructors {
		t.Run(id, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				calls.Add(1)
				texts := readTexts(t, id, request)
				characters := 0
				for _, text := range texts {
					if !utf8.ValidString(text) {
						t.Error("split broke UTF-8")
					}
					characters += utf16Length(text)
				}
				if characters > maxBatchCharacters || len(texts) > maxBatchSegments {
					t.Error("batch exceeded limit")
				}
				writeTranslations(t, id, writer, request, texts)
			}))
			defer server.Close()
			provider := testWebProvider(id, server.Client(), server.URL)
			request := basicRequest()
			request.Segments = []translation.Segment{{Text: strings.Repeat("😀a", maxBatchCharacters)}, {Text: "tail"}}
			result, err := provider.Translate(t.Context(), request)
			if err != nil {
				t.Fatal(err)
			}
			for index, segment := range result.Segments {
				if segment.Text != request.Segments[index].Text {
					t.Fatal("chunking changed text or order")
				}
			}
			if calls.Load() < 3 {
				t.Fatal("long request was not grouped")
			}
		})
	}
}

func TestWebProvidersPreserveHTMLLocally(t *testing.T) {
	for id := range providerConstructors {
		t.Run(id, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				calls.Add(1)
				texts := readTexts(t, id, request)
				for _, seg := range texts {
					for _, secret := range []string{"private code", "Alice", "matrix.to", "only code"} {
						if strings.Contains(seg, secret) {
							t.Errorf("protected content %q reached service: %q", secret, texts)
						}
					}
				}
				if id == GoogleWebID {
					want := []string{`Hello <b id="1">world</b> <span id="2" translate="no">X0</span><span id="3" translate="no">X1</span>`}
					if !reflect.DeepEqual(texts, want) {
						t.Errorf("Google Web tagged HTML = %q, want %q", texts, want)
					}
					writeTranslations(t, id, writer, request, []string{`&lt;bonjour&gt; <b id="1">monde</b> <span id="2" translate="no">X0</span><span id="3" translate="no">X1</span>`})
					return
				}
				if !reflect.DeepEqual(texts, []string{"Hello", "world"}) {
					t.Errorf("HTML or protected contents reached service: %q", texts)
				}
				writeTranslations(t, id, writer, request, []string{"<bonjour>", "monde"})
			}))
			defer server.Close()
			provider := testWebProvider(id, server.Client(), server.URL)
			request := basicRequest()
			request.Format = translation.TextHTML
			request.Segments = []translation.Segment{{Text: `<p>Hello <b>world</b> <code>private code</code><a href="https://matrix.to/#/@alice:example.org">Alice</a></p>`}, {Text: "<pre>only code</pre>"}}
			result, err := provider.Translate(t.Context(), request)
			if err != nil {
				t.Fatal(err)
			}
			want := `<p>&lt;bonjour&gt; <b>monde</b> <code>private code</code><a href="https://matrix.to/#/@alice:example.org">Alice</a></p>`
			if result.Segments[0].Text != want || result.Segments[1].Text != "<pre>only code</pre>" || calls.Load() != 1 {
				t.Fatalf("result = %+v", result)
			}
			request.Segments = request.Segments[1:]
			if _, err := provider.Translate(t.Context(), request); err != nil {
				t.Fatal(err)
			}
			if calls.Load() != 1 {
				t.Fatal("protected-only HTML triggered a request")
			}
		})
	}
}

func TestGoogleWebHTMLFallsBackToSegmentedOnTagMismatch(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		n := calls.Add(1)
		texts := readTexts(t, GoogleWebID, request)
		if n == 1 {
			// Simulate the service stripping inline tags on the tagged HTML attempt.
			writeTranslations(t, GoogleWebID, writer, request, []string{"put cited blocks embedded in the list."})
			return
		}
		if !reflect.DeepEqual(texts, []string{"把", "引用块", "嵌进列表里"}) {
			t.Errorf("fallback segmented texts = %q", texts)
		}
		writeTranslations(t, GoogleWebID, writer, request, []string{"put", "cited blocks", "embedded in the list."})
	}))
	defer server.Close()
	provider := testWebProvider(GoogleWebID, server.Client(), server.URL)
	request := translation.Request{
		Languages: translation.LanguagePair{Source: "zh-Hans", Target: "en"},
		Format:    translation.TextHTML,
		Segments:  []translation.Segment{{Text: `<p>把<strong>引用块</strong>嵌进列表里</p>`}},
	}
	result, err := provider.Translate(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	want := `<p>put <strong>cited blocks</strong> embedded in the list.</p>`
	if calls.Load() != 2 || len(result.Segments) != 1 || result.Segments[0].Text != want {
		t.Fatalf("calls=%d result=%+v want=%q", calls.Load(), result, want)
	}
}

func TestWebProviderHTTPFailures(t *testing.T) {
	for id := range providerConstructors {
		t.Run(id, func(t *testing.T) {
			for _, test := range []struct {
				status int
				kind   translation.ErrorKind
			}{
				{403, translation.ErrorUnavailable}, {429, translation.ErrorRateLimited}, {503, translation.ErrorTemporary}, {400, translation.ErrorResponse},
			} {
				server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
					writer.Header().Set("Retry-After", "3")
					writer.WriteHeader(test.status)
					io.WriteString(writer, "private message and server diagnostics")
				}))
				provider := testWebProvider(id, server.Client(), server.URL)
				_, err := provider.Translate(t.Context(), basicRequest())
				failure := requireError(t, err, test.kind)
				if failure.StatusCode != test.status || failure.RetryAfter != 3*time.Second || strings.Contains(err.Error(), "private") {
					t.Fatalf("error = %v", err)
				}
				server.Close()
			}
		})
	}
}

func TestWebProviderRejectsMalformedResponses(t *testing.T) {
	for id := range providerConstructors {
		t.Run(id, func(t *testing.T) {
			for _, body := range []string{"null", "[]", "<html>failure</html>", "{}", `[[null,"en"],["hi","en"]]`, `[{"translations":[{"text":"hi","to":"de"}]},{}]`} {
				server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) { io.WriteString(writer, body) }))
				provider := testWebProvider(id, server.Client(), server.URL)
				_, err := provider.Translate(t.Context(), basicRequest())
				requireError(t, err, translation.ErrorResponse)
				server.Close()
			}
		})
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (roundTrip roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return roundTrip(request)
}

func TestWebProviderCancellationAndTransportRedaction(t *testing.T) {
	for id, constructor := range providerConstructors {
		t.Run(id, func(t *testing.T) {
			client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
				<-request.Context().Done()
				return nil, request.Context().Err()
			})}
			provider := constructor(client)
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if _, err := provider.Translate(ctx, basicRequest()); !errors.Is(err, context.Canceled) {
				t.Fatalf("cancellation: %v", err)
			}
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				if _, err := provider.Translate(ctx, basicRequest()); !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("timeout: %v", err)
				}
			})
			client.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, errors.New("private request URL and message") })
			provider = constructor(client)
			_, err := provider.Translate(t.Context(), basicRequest())
			requireError(t, err, translation.ErrorTemporary)
			if strings.Contains(err.Error(), "private") {
				t.Fatal("transport diagnostics leaked")
			}
		})
	}
}

func TestRegistryAndAvailability(t *testing.T) {
	registry := NewRegistry(nil)
	for id := range providerConstructors {
		provider, found := registry.Provider(id)
		if !found || provider.ID() != id {
			t.Fatalf("missing provider %s", id)
		}
		if status := provider.Availability(t.Context(), basicRequest().Languages); status.Status != translation.Available {
			t.Fatalf("availability: %+v", status)
		}
		if status := provider.Availability(t.Context(), translation.LanguagePair{Target: "bad_language!"}); status.Status != translation.UnsupportedLanguagePair {
			t.Fatalf("invalid language: %+v", status)
		}
	}
	if _, found := registry.Provider("missing"); found {
		t.Fatal("unknown provider resolved")
	}
}

func TestRetryAfter(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	for _, test := range []struct {
		value string
		want  time.Duration
	}{
		{"3", 3 * time.Second}, {"-1", 0}, {"9223372036854775807", 24 * time.Hour}, {"invalid", 0}, {now.Add(2 * time.Second).Format(http.TimeFormat), 2 * time.Second},
	} {
		if got := parseRetryAfter(test.value, now); got != test.want {
			t.Errorf("Retry-After %q = %v, want %v", test.value, got, test.want)
		}
	}
}

func TestWebProviderRejectsRedirectsAndOversizedBodies(t *testing.T) {
	for id := range providerConstructors {
		t.Run(id, func(t *testing.T) {
			var forwarded atomic.Int32
			target := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				forwarded.Add(1)
				writer.WriteHeader(http.StatusOK)
			}))
			defer target.Close()
			redirect := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				http.Redirect(writer, request, target.URL, http.StatusTemporaryRedirect)
			}))
			defer redirect.Close()
			provider := testWebProvider(id, redirect.Client(), redirect.URL)
			_, err := provider.Translate(t.Context(), basicRequest())
			failure := requireError(t, err, translation.ErrorResponse)
			if failure.StatusCode != http.StatusTemporaryRedirect || forwarded.Load() != 0 {
				t.Fatal("translation body followed redirect")
			}
			oversized := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				io.WriteString(writer, strings.Repeat("x", maxResponseBytes+1))
			}))
			defer oversized.Close()
			provider = testWebProvider(id, oversized.Client(), oversized.URL)
			_, err = provider.Translate(t.Context(), basicRequest())
			requireError(t, err, translation.ErrorResponse)
		})
	}
}

func TestWebProviderManagerRetriesRateLimit(t *testing.T) {
	for id := range providerConstructors {
		t.Run(id, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				if calls.Add(1) == 1 {
					writer.Header().Set("Retry-After", "1")
					writer.WriteHeader(http.StatusTooManyRequests)
					return
				}
				writeTranslations(t, id, writer, request, readTexts(t, id, request))
			}))
			defer server.Close()
			provider := testWebProvider(id, server.Client(), server.URL)
			manager := translation.NewManager(&Registry{providers: map[string]translation.Provider{id: provider}})
			if err := manager.SelectProvider(translation.ProviderSelection{ID: id}); err != nil {
				t.Fatal(err)
			}
			request := basicRequest()
			message := translation.MessageRef{RoomID: "room", EventID: "event"}
			result, err := manager.Translate(t.Context(), message, request)
			if err != nil {
				t.Fatal(err)
			}
			if calls.Load() != 2 || result.Segments[0].Text != "Hello" {
				t.Fatalf("result = %+v, calls = %d", result, calls.Load())
			}
		})
	}
}

func TestWebProviderProxyRoutingHotSwitchAndRedaction(t *testing.T) {
	// Proxy transport errors and HTTP 407 preserve proxy classification without leaking secrets.
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("proxyconnect tcp: dial tcp 127.0.0.1:7890: secret-token-123")
	})}
	provider := NewGoogleWeb(client)
	_, err := provider.Translate(t.Context(), basicRequest())
	requireError(t, err, translation.ErrorTemporary)
	if !netproxy.IsProxyError(err) || strings.Contains(err.Error(), "secret-token-123") {
		t.Fatalf("proxy transport err = %v", err)
	}

	authProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusProxyAuthRequired)
	}))
	defer authProxy.Close()
	p407 := testWebProvider(GoogleWebID, authProxy.Client(), authProxy.URL)
	_, err = p407.Translate(t.Context(), basicRequest())
	requireError(t, err, translation.ErrorTemporary)
	if !netproxy.IsProxyError(err) {
		t.Fatalf("407 err = %v, want proxy error", err)
	}

	// Default provider client routes through netproxy.Default() and hot-switches cleanly.
	prevRouter := netproxy.Default()
	defaultTP := http.DefaultTransport.(*http.Transport)
	prevProxy := defaultTP.Proxy
	router := netproxy.NewRouter(
		netproxy.WithGetenv(func(string) string { return "" }),
		netproxy.WithSystemDetector(func(context.Context) netproxy.SystemProxy { return netproxy.SystemProxy{} }),
	)
	netproxy.InstallDefault(router)
	t.Cleanup(func() {
		netproxy.InstallDefault(prevRouter)
		defaultTP.Proxy = prevProxy
		defaultTP.CloseIdleConnections()
	})

	makeProxy := func(label string) *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			texts := readTexts(t, GoogleWebID, r)
			out := make([]string, len(texts))
			for i, s := range texts {
				out[i] = label + ":" + s
			}
			writeTranslations(t, GoogleWebID, w, r, out)
		}))
		t.Cleanup(srv.Close)
		return srv
	}

	proxyA := makeProxy("A")
	proxyB := makeProxy("B")
	defaultProvider := testWebProvider(GoogleWebID, nil, "http://translate.invalid/translate_a/t")

	for _, step := range []struct {
		label string
		srv   *httptest.Server
	}{{"A", proxyA}, {"B", proxyB}} {
		addr := step.srv.Listener.Addr().(*net.TCPAddr)
		router.Apply(config.ProxyPrefs{Mode: config.ProxyModeManual, Scheme: config.ProxySchemeHTTP, Host: addr.IP.String(), Port: addr.Port}, "")
		res, err := defaultProvider.Translate(t.Context(), basicRequest())
		if err != nil {
			t.Fatalf("route %s: %v", step.label, err)
		}
		if want := step.label + ":Hello"; res.Segments[0].Text != want {
			t.Fatalf("route %s text = %q, want %q", step.label, res.Segments[0].Text, want)
		}
	}
}

func TestServiceLanguage(t *testing.T) {
	for _, test := range []struct {
		value        translation.Language
		google, edge string
	}{
		{"zh-Hant-HK", "zh-TW", "zh-Hant"}, {"zh-CN", "zh-CN", "zh-Hans"}, {"en-US", "en", "en"}, {"ja", "ja", "ja"},
	} {
		for id := range providerConstructors {
			want := test.google
			if id == MicrosoftEdgeID {
				want = test.edge
			}
			got, err := serviceLanguage(test.value, id)
			if err != nil || got != want {
				t.Errorf("%s language %s = %s, %v; want %s", id, test.value, got, err, want)
			}
		}
	}
}
