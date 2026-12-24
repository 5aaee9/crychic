// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"os"
	"strings"
	"time"

	"crychic/internal/matrix/media"

	"maunium.net/go/mautrix"

	"crychic/internal/matrix/mxerr"
)

// hicliSession adapts Service to media.Session. A separate type (rather than
// methods on Service) keeps the session UploadMedia signature from colliding
// with Service.UploadMedia, which uploads a local file for a room.
type hicliSession struct {
	svc *Service
}

// AccessToken returns the current account's Matrix access token, or "" when
// no authenticated session is bound. The token rotates at runtime, so callers
// must query it live rather than snapshot it.
func (s *Service) AccessToken() string {
	if s == nil || s.client == nil || s.client.Client == nil || !s.client.IsLoggedIn() {
		return ""
	}
	return s.client.Client.AccessToken
}

func (h *hicliSession) Session() (baseURL, token string, ok bool) {
	s := h.svc
	if s == nil || s.client == nil || s.client.Client == nil || !s.client.IsLoggedIn() {
		return "", "", false
	}
	cli := s.client.Client
	if cli.HomeserverURL == nil || cli.AccessToken == "" {
		return "", "", false
	}
	return strings.TrimRight(cli.HomeserverURL.String(), "/"), cli.AccessToken, true
}

func (h *hicliSession) RefreshToken(ctx context.Context, failedToken string) (string, bool) {
	s := h.svc
	if s == nil || s.client == nil || s.client.Client == nil || !s.client.IsLoggedIn() {
		return "", false
	}
	cli := s.client.Client
	if tok := cli.AccessToken; tok != "" && tok != failedToken {
		return tok, true
	}
	if s.client.Account == nil || s.client.Account.RefreshToken == "" {
		return "", false
	}
	if err := cli.OAuthRefreshToken(ctx, time.Minute); err != nil {
		return "", false
	}
	if tok := cli.AccessToken; tok != "" && tok != failedToken {
		return tok, true
	}
	return "", false
}

func (h *hicliSession) UploadMedia(ctx context.Context, req *mautrix.ReqUploadMedia) (*mautrix.RespMediaUpload, error) {
	s := h.svc
	if s == nil || s.client == nil || s.client.Client == nil || !s.client.IsLoggedIn() {
		return nil, mxerr.ErrNotLoggedIn
	}
	return s.client.Client.UploadMedia(ctx, *req)
}

// CreateVoiceFile opens a new file in the account's media cache for a voice
// recording. The caller removes it; a file left behind by a crash is swept
// when the cache next opens.
func (s *Service) CreateVoiceFile() (*os.File, error) {
	if s == nil || s.media == nil || s.cache == nil {
		return nil, media.ErrNoMediaCache
	}
	return s.cache.CreateMediaFile()
}
