// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package providers

import (
	"bufio"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"strings"
)

type modelResponse struct {
	Error   jsontext.Value `json:"error"`
	Message struct {
		Content string `json:"content"`
	} `json:"message"`
	Done       bool   `json:"done"`
	DoneReason string `json:"done_reason"`
	Choices    []struct {
		Index   int `json:"index"`
		Message struct {
			Content string  `json:"content"`
			Refusal *string `json:"refusal"`
		} `json:"message"`
		Delta struct {
			Content string  `json:"content"`
			Refusal *string `json:"refusal"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
}

func (provider *httpProvider) readModelResponse(body io.Reader) (string, error) {
	bytes, err := io.ReadAll(io.LimitReader(body, maxResponseBytes+1))
	if err != nil || len(bytes) > maxResponseBytes {
		return "", provider.responseError("model response exceeds limit or read failed")
	}
	var response modelResponse
	if json.Unmarshal(bytes, &response) != nil || len(response.Error) > 0 && string(response.Error) != "null" {
		return "", provider.responseError("invalid model response")
	}
	if provider.kind() == OllamaID {
		if !response.Done || response.DoneReason != "" && response.DoneReason != "stop" {
			return "", provider.responseError("model output was interrupted")
		}
		return response.Message.Content, nil
	}
	if len(response.Choices) != 1 || response.Choices[0].Index != 0 || response.Choices[0].Message.Refusal != nil || response.Choices[0].FinishReason == nil || *response.Choices[0].FinishReason != "stop" {
		return "", provider.responseError("model output was interrupted or refused")
	}
	return response.Choices[0].Message.Content, nil
}

func (provider *httpProvider) readModelStream(ctx context.Context, body io.Reader) (string, error) {
	limited := &io.LimitedReader{R: body, N: maxResponseBytes + 1}
	scanner := bufio.NewScanner(limited)
	scanner.Buffer(make([]byte, 4096), maxResponseBytes)
	var content strings.Builder
	var completed, terminated bool
	var event []string
	consume := func(data string) error {
		if data == "[DONE]" {
			terminated = true
			return nil
		}
		if terminated {
			return provider.responseError("model stream continued after termination")
		}
		var response modelResponse
		if json.Unmarshal([]byte(data), &response) != nil || len(response.Error) > 0 && string(response.Error) != "null" {
			return provider.responseError("invalid model stream event")
		}
		if provider.kind() == OllamaID {
			if completed {
				return provider.responseError("model stream continued after completion")
			}
			content.WriteString(response.Message.Content)
			if response.Done {
				if response.DoneReason != "" && response.DoneReason != "stop" {
					return provider.responseError("model output was interrupted")
				}
				completed = true
			}
			return nil
		}
		for _, choice := range response.Choices {
			if choice.Index != 0 || choice.Delta.Refusal != nil || completed {
				return provider.responseError("unexpected model stream choice")
			}
			content.WriteString(choice.Delta.Content)
			if choice.FinishReason != nil {
				if *choice.FinishReason != "stop" {
					return provider.responseError("model output was interrupted")
				}
				completed = true
			}
		}
		return nil
	}
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		line := scanner.Text()
		if provider.kind() == OllamaID {
			if strings.TrimSpace(line) == "" {
				continue
			}
			if err := consume(line); err != nil {
				return "", err
			}
		} else {
			if line == "" {
				if len(event) > 0 {
					if err := consume(strings.Join(event, "\n")); err != nil {
						return "", err
					}
					event = nil
				}
			} else if after, found := strings.CutPrefix(line, "data:"); found {
				event = append(event, strings.TrimPrefix(after, " "))
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if scanner.Err() != nil || limited.N <= 0 || len(event) > 0 || !completed {
		return "", provider.responseError("incomplete or oversized model stream")
	}
	if provider.kind() != OllamaID && !terminated {
		return "", provider.responseError("model stream terminator is missing")
	}
	return content.String(), nil
}
