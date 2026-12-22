// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/msc"
)

// Profile banners follow MSC4427: an MXC URI in the user's profile, shown
// above the avatar. Until the proposal is merged, clients write the unstable
// key; the stable key is read first so profiles keep working afterwards.

// extractBannerFromProfile returns the profile's banner MXC URI, or "" when
// it is absent or not an MXC URI. Only MXC URIs are loaded, as with avatars.
func extractBannerFromProfile(resp *mautrix.RespUserProfile) id.ContentURIString {
	if resp == nil || resp.Extra == nil {
		return ""
	}
	for _, key := range msc.ProfileBanner.Reads() {
		raw, ok := resp.Extra[key].(string)
		if !ok {
			continue
		}
		raw = strings.TrimSpace(raw)
		if parsed, err := id.ParseContentURI(raw); err == nil && parsed.IsValid() {
			return id.ContentURIString(raw)
		}
	}
	return ""
}

// GetUserBanner returns userID's profile banner, or "" if they have none.
func (s *Service) GetUserBanner(ctx context.Context, userID id.UserID) (id.ContentURIString, error) {
	if banner := s.cachedProfile(userID).banner; banner != nil {
		return *banner, nil
	}
	profile, err := s.fetchProfile(ctx, userID)
	if err != nil {
		return "", err
	}
	return *profile.banner, nil
}

// SetOwnBanner uploads an image file and sets it as the current account's
// profile banner.
func (s *Service) SetOwnBanner(ctx context.Context, filePath, filename, mimeHint string) error {
	if s == nil || s.client == nil || s.client.API == nil || s.client.Client == nil || s.media == nil {
		return mxerr.ErrClientUnavailable
	}
	if s.client.Client.UserID == "" {
		return mxerr.ErrNotLoggedIn
	}
	uploaded, err := s.media.UploadMedia(ctx, filePath, filename, mimeHint, false, nil)
	if err != nil {
		return fmt.Errorf("upload banner: %w", err)
	}
	value, _ := json.Marshal(string(uploaded.MXC))
	banner := uploaded.MXC
	for _, field := range msc.ProfileBanner.Writes() {
		err = s.setOwnProfileField(ctx, &jsoncmd.SetProfileFieldParams{Field: field, Value: value}, userProfile{banner: &banner})
		if err != nil {
			return classifyBannerError(err)
		}
	}
	if err := s.clearUnwrittenProfileForms(ctx, msc.ProfileBanner); err != nil {
		s.log.Warn().Err(err).Msg("Banner set, but a stale banner in another profile field remains")
	}
	return nil
}

// ClearOwnBanner removes the current account's profile banner under every
// key it is read from.
func (s *Service) ClearOwnBanner(ctx context.Context) error {
	if s == nil || s.client == nil || s.client.API == nil || s.client.Client == nil {
		return mxerr.ErrClientUnavailable
	}
	if s.client.Client.UserID == "" {
		return mxerr.ErrNotLoggedIn
	}
	empty := id.ContentURIString("")
	for _, field := range msc.ProfileBanner.Writes() {
		if err := s.setOwnProfileField(ctx, &jsoncmd.SetProfileFieldParams{Field: field}, userProfile{banner: &empty}); err != nil {
			return classifyBannerError(err)
		}
	}
	return classifyBannerError(s.clearUnwrittenProfileForms(ctx, msc.ProfileBanner))
}

func classifyBannerError(err error) error {
	if err == nil {
		return nil
	}
	if mxerr.IsEndpointUnsupported(err, http.StatusMethodNotAllowed) {
		return ErrBannerUnsupported
	}
	return err
}

func isNotFound(err error) bool {
	var httpErr mautrix.HTTPError
	return errors.Is(err, mautrix.MNotFound) || (errors.As(err, &httpErr) && httpErr.IsStatus(http.StatusNotFound))
}

// KnownUserBanner returns userID's last known profile banner without a
// request: ok is false when it was never fetched. It may be stale; call
// GetUserBanner to refresh it.
func (s *Service) KnownUserBanner(userID id.UserID) (id.ContentURIString, bool) {
	if s == nil || userID == "" {
		return "", false
	}
	return s.profiles.banner(userID)
}
