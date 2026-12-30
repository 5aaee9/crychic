// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package providers

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"crychic/internal/config"
	"crychic/internal/secretstore/secretstoretest"
	"crychic/internal/translation"
)

func TestModelTranslationProtocols(t *testing.T) {
	for _, kind := range []string{OllamaID, LMStudioID, OpenAICompatibleID} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/stream=%v", kind, stream), func(t *testing.T) {
				secrets := &secretstoretest.Memory{}
				secrets.Set("key", "synthetic-key")
				secrets.Set("header", "synthetic-header")
				plainOutput := `{"translations":["Bonjour","Au revoir"],"source_language":"en"}`
				htmlOutput := `{"translations":["Bonjour <span id=\"1\" translate=\"no\">X0</span> <b id=\"2\">Au revoir</b>"],"source_language":"en"}`
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Header.Get("Authorization") != "Bearer synthetic-key" || r.Header.Get("X-Route") != "synthetic-header" {
						t.Error("missing configured credentials")
					}
					var payload struct {
						Model    string `json:"model"`
						Stream   bool   `json:"stream"`
						Messages []struct {
							Role    string `json:"role"`
							Content string `json:"content"`
						} `json:"messages"`
						Format    string `json:"format"`
						MaxTokens int    `json:"max_tokens"`
						Options   struct {
							Predict int `json:"num_predict"`
							Context int `json:"num_ctx"`
						} `json:"options"`
					}
					if err := json.UnmarshalRead(r.Body, &payload); err != nil {
						t.Error(err)
					}
					if payload.Model != "translator" || payload.Stream != stream || len(payload.Messages) != 2 {
						t.Fatalf("invalid model request")
					}
					var input struct {
						Segments []string `json:"segments"`
						Context  string   `json:"context"`
						Target   string   `json:"target_language"`
					}
					output := plainOutput
					if err := json.Unmarshal([]byte(payload.Messages[1].Content), &input); err != nil || input.Context != "surrounding text" || input.Target != "fr" {
						t.Errorf("input = %+v", input)
					} else if reflect.DeepEqual(input.Segments, []string{`Hello <span id="1" translate="no">X0</span> <b id="2">Goodbye</b>`}) {
						if payload.Messages[0].Content != translationHTMLSystemPrompt {
							t.Error("HTML model request did not use HTML system prompt")
						}
						output = htmlOutput
					} else if !reflect.DeepEqual(input.Segments, []string{"Hello", "Goodbye"}) {
						t.Errorf("input = %+v", input)
					}
					if kind == OllamaID {
						if r.URL.Path != "/api/chat" || payload.Format != "json" || payload.Options.Predict != 200 || payload.Options.Context != 4096 {
							t.Error("invalid Ollama request")
						}
						if stream {
							json.MarshalEncode(jsontext.NewEncoder(w), map[string]any{"message": map[string]string{"thinking": "private reasoning", "content": output[:15]}})
							json.MarshalEncode(jsontext.NewEncoder(w), map[string]any{"message": map[string]string{"content": output[15:]}, "done": true, "done_reason": "stop", "prompt_eval_count": 10, "eval_count": 8})
						} else {
							json.MarshalEncode(jsontext.NewEncoder(w), map[string]any{"message": map[string]string{"thinking": "private reasoning", "content": output}, "done": true, "done_reason": "stop", "prompt_eval_count": 10, "eval_count": 8})
						}
					} else {
						if r.URL.Path != "/v1/chat/completions" || payload.MaxTokens != 200 {
							t.Error("invalid compatible request")
						}
						if stream {
							w.Header().Set("Content-Type", "text/event-stream")
							for _, part := range []string{output[:15], output[15:]} {
								event, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": map[string]string{"content": part, "reasoning_content": "private reasoning"}}}})
								fmt.Fprintf(w, "data: %s\n\n", event)
							}
							event, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": map[string]string{}, "finish_reason": "stop"}}, "usage": map[string]int{"prompt_tokens": 10, "completion_tokens": 8}})
							fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", event)
						} else {
							json.MarshalEncode(jsontext.NewEncoder(w), map[string]any{"choices": []any{map[string]any{"index": 0, "message": map[string]string{"content": "<think>private reasoning</think>\n" + output}, "finish_reason": "stop"}}, "usage": map[string]int{"prompt_tokens": 10, "completion_tokens": 8}})
						}
					}
				}))
				defer server.Close()
				endpoint := server.URL
				if kind != OllamaID {
					endpoint += "/v1"
				}
				prefs := config.TranslationProviderPrefs{ID: "custom", Kind: kind, Endpoint: endpoint, Model: "translator", Stream: stream, MaxTokens: 200, ContextLength: 4096, CredentialID: "key", HeaderCredentials: map[string]string{"X-Route": "header"}}
				provider, err := NewConfigured(prefs, secrets, server.Client(), nil)
				if err != nil {
					t.Fatal(err)
				}
				request := basicRequest()
				request.Context = "surrounding text"
				result, err := provider.Translate(t.Context(), request)
				if err != nil {
					t.Fatal(err)
				}
				if result.Segments[0].Text != "Bonjour" || result.Segments[1].Text != "Au revoir" || result.Languages.Source != "en" {
					t.Fatalf("result = %+v", result)
				}
				request.Format = translation.TextHTML
				request.Segments = []translation.Segment{
					{Text: `<p>Hello <code>keep()</code> <b>Goodbye</b></p>`},
					{Text: `<a href="matrix:u/alice:example.org">Alice</a>`},
				}
				result, err = provider.Translate(t.Context(), request)
				if err != nil || len(result.Segments) != 2 ||
					result.Segments[0].Text != `<p>Bonjour <code>keep()</code> <b>Au revoir</b></p>` ||
					result.Segments[1].Text != request.Segments[1].Text || result.Languages.Source != "en" {
					t.Fatalf("HTML model result: %+v, %v", result, err)
				}
			})
		}
	}
}

func TestLocalModelsAndAvailability(t *testing.T) {
	for _, kind := range []string{OllamaID, LMStudioID} {
		t.Run(kind, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "" {
					t.Error("local service required credentials")
				}
				if kind == OllamaID {
					if r.URL.Path != "/api/tags" {
						t.Error("wrong model path")
					}
					io.WriteString(w, `{"models":[{"name":"translator:latest"},{"name":"another"},{"name":"another"}]}`)
				} else {
					if r.URL.Path != "/models" {
						t.Error("wrong model path")
					}
					io.WriteString(w, `{"data":[{"id":"translator"},{"id":"another"}]}`)
				}
			}))
			defer server.Close()
			prefs := config.TranslationProviderPrefs{ID: "local", Kind: kind, Endpoint: server.URL, Model: "translator"}
			provider, err := NewConfigured(prefs, nil, server.Client(), nil)
			if err != nil {
				t.Fatal(err)
			}
			models, err := provider.(ModelLister).Models(t.Context())
			if err != nil || len(models) != 2 || models[0] != "another" {
				t.Fatalf("models = %v, %v", models, err)
			}
			if status := provider.Availability(t.Context(), basicRequest().Languages); status.Status != translation.Available {
				t.Fatalf("availability = %+v", status)
			}
			prefs.Model = "missing"
			provider, err = NewConfigured(prefs, nil, server.Client(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if status := provider.Availability(t.Context(), basicRequest().Languages); status.Status != translation.ModelRequired {
				t.Fatalf("missing model = %+v", status)
			}
		})
	}
}

func TestModelOutputValidation(t *testing.T) {
	provider := &httpProvider{id: "test"}
	for _, content := range []string{
		`{"translations":["one"]}`,
		`{"translations":[null,"two"]}`,
		`{"translations":["one","two"]} trailing explanation`,
		"<think>unfinished",
	} {
		_, _, err := provider.parseModelTranslation(content, 2)
		requireError(t, err, translation.ErrorResponse)
	}
	fence := strings.Repeat(string(rune(96)), 3)
	texts, _, err := provider.parseModelTranslation(fence+"json\n"+`{"translations":["one","two"]}`+"\n"+fence, 2)
	if err != nil || !reflect.DeepEqual(texts, []string{"one", "two"}) {
		t.Fatalf("fenced output = %v, %v", texts, err)
	}
}

func TestModelStreamRejectsTruncation(t *testing.T) {
	for _, test := range []struct{ kind, body string }{
		{OllamaID, `{"message":{"content":"partial"}}`},
		{OllamaID, `{"done":true,"done_reason":"length"}`},
		{OpenAICompatibleID, "data: " + `{"choices":[{"index":0,"delta":{"content":"partial"}}]}` + "\n\ndata: [DONE]\n\n"},
		{OpenAICompatibleID, "data: " + `{"choices":[{"index":0,"delta":{},"finish_reason":"length"}]}` + "\n\ndata: [DONE]\n\n"},
		{OpenAICompatibleID, "data: " + `{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}` + "\n\n"},
	} {
		provider := &httpProvider{id: test.kind, prefs: config.TranslationProviderPrefs{Kind: test.kind}}
		_, err := provider.readModelStream(t.Context(), strings.NewReader(test.body))
		requireError(t, err, translation.ErrorResponse)
	}
}

func TestModelStreamCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reader, writer := io.Pipe()
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		go func() { <-ctx.Done(); reader.CloseWithError(ctx.Err()); writer.Close() }()
		provider := &httpProvider{id: OllamaID}
		_, err := provider.readModelStream(ctx, reader)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("cancel = %v", err)
		}
	})
}

func TestModelHTTPStreamCancellation(t *testing.T) {
	started := make(chan struct{})
	canceled := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		close(started)
		<-r.Context().Done()
		close(canceled)
	}))
	defer server.Close()
	provider, err := NewConfigured(config.TranslationProviderPrefs{ID: "cancel", Kind: OpenAICompatibleID, Model: "test", Endpoint: server.URL, Stream: true}, nil, server.Client(), nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	outcome := make(chan error, 1)
	go func() { _, err := provider.Translate(ctx, basicRequest()); outcome <- err }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("stream did not start")
	}
	cancel()
	select {
	case err := <-outcome:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("stream ignored cancellation")
	}
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("HTTP request remained active")
	}
}

func TestModelSettingsValidation(t *testing.T) {
	for _, prefs := range []config.TranslationProviderPrefs{
		{ID: "invalid", Kind: OllamaID, Temperature: 3},
		{ID: "invalid", Kind: OllamaID, MaxTokens: -1},
		{ID: "invalid", Kind: OllamaID, HeaderCredentials: map[string]string{"Authorization": "test"}},
		{ID: "invalid", Kind: OllamaID, HeaderCredentials: map[string]string{"X-Route": ""}},
	} {
		_, err := NewConfigured(prefs, nil, nil, nil)
		requireError(t, err, translation.ErrorInvalidRequest)
	}
}

func TestModelServiceUsesLongerDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			body := `{"models":[{"name":"translator:latest"}]}`
			if request.URL.Path == "/api/chat" {
				time.Sleep(20 * time.Second)
				body = `{"message":{"content":"{\"translations\":[\"Bonjour\",\"Au revoir\"],\"source_language\":\"en\"}"},"done":true,"done_reason":"stop"}`
			}
			return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		prefs := config.TranslationPrefs{CacheEnabled: true, Providers: []config.TranslationProviderPrefs{{ID: "local", Kind: OllamaID, Enabled: true, Model: "translator"}}}
		service, err := NewService(prefs, nil, client)
		if err != nil {
			t.Fatal(err)
		}
		defer service.Close()
		result, err := service.Translate(t.Context(), "local", translation.MessageRef{RoomID: "room", EventID: "event"}, basicRequest(), false)
		if err != nil || result.Segments[0].Text != "Bonjour" {
			t.Fatalf("local model service = %+v, %v", result, err)
		}
	})
}
