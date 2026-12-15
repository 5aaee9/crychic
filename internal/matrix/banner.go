// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/jsoncmd"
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
		return ErrClientUnavailable
	}
	if s.client.Client.UserID == "" {
		return ErrNotLoggedIn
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
	return nil
}

// ClearOwnBanner removes the current account's profile banner under every
// key it is read from.
func (s *Service) ClearOwnBanner(ctx context.Context) error {
	if s == nil || s.client == nil || s.client.API == nil || s.client.Client == nil {
		return ErrClientUnavailable
	}
	if s.client.Client.UserID == "" {
		return ErrNotLoggedIn
	}
	empty := id.ContentURIString("")
	written := msc.ProfileBanner.Writes()
	for _, field := range written {
		if err := s.setOwnProfileField(ctx, &jsoncmd.SetProfileFieldParams{Field: field}, userProfile{banner: &empty}); err != nil {
			return classifyBannerError(err)
		}
	}
	// Other keys are only ever set by other clients; a missing field is fine.
	for _, field := range msc.ProfileBanner.Reads() {
		if slices.Contains(written, field) {
			continue
		}
		if err := s.client.API.SetProfileField(ctx, &jsoncmd.SetProfileFieldParams{Field: field}); err != nil && !isNotFound(err) {
			return classifyBannerError(err)
		}
	}
	return nil
}

func classifyBannerError(err error) error {
	if err == nil {
		return nil
	}
	if isEndpointUnsupported(err, http.StatusMethodNotAllowed) {
		return ErrBannerUnsupported
	}
	return err
}

func isNotFound(err error) bool {
	var httpErr mautrix.HTTPError
	return errors.Is(err, mautrix.MNotFound) || (errors.As(err, &httpErr) && httpErr.IsStatus(http.StatusNotFound))
}

// Room and space banners follow MSC4221: a state event whose content names an
// MXC URI.
func roomBannerType(typ string) event.Type {
	return event.Type{Type: typ, Class: event.StateEventType}
}

type roomBannerContent struct {
	URL  id.ContentURIString `json:"url,omitempty"`
	Info *event.FileInfo     `json:"info,omitempty"`
}

// roomBannerFromContent returns the banner MXC URI in a banner event's
// content, or "" when it is cleared or not an MXC URI.
func roomBannerFromContent(raw json.RawMessage) id.ContentURIString {
	var c roomBannerContent
	if json.Unmarshal(raw, &c) != nil {
		return ""
	}
	if parsed, err := id.ParseContentURI(strings.TrimSpace(string(c.URL))); err == nil && parsed.IsValid() {
		return c.URL
	}
	return ""
}

// SetRoomBanner uploads an image file and sets it as roomID's banner.
func (s *Service) SetRoomBanner(ctx context.Context, roomID id.RoomID, filePath, filename, mimeHint string) (id.ContentURIString, error) {
	if s == nil || s.client == nil || s.client.Client == nil || s.media == nil || roomID == "" {
		return "", ErrClientUnavailable
	}
	uploaded, err := s.media.UploadMedia(ctx, filePath, filename, mimeHint, false, nil)
	if err != nil {
		return "", fmt.Errorf("upload banner: %w", err)
	}
	content := roomBannerContent{URL: uploaded.MXC}
	if uploaded.Content != nil && uploaded.Content.Info != nil && uploaded.Content.Info.MimeType != "" {
		content.Info = &event.FileInfo{MimeType: uploaded.Content.Info.MimeType}
	}
	for _, typ := range msc.RoomBanner.Writes() {
		if _, err := s.client.Client.SendStateEvent(ctx, roomID, roomBannerType(typ), "", &content); err != nil {
			return "", err
		}
	}
	return uploaded.MXC, nil
}

// ClearRoomBanner removes roomID's banner under both event types it may be
// set with.
func (s *Service) ClearRoomBanner(ctx context.Context, roomID id.RoomID) error {
	if s == nil || s.client == nil || s.client.Client == nil || roomID == "" {
		return ErrClientUnavailable
	}
	written := msc.RoomBanner.Writes()
	for _, typ := range written {
		if _, err := s.client.Client.SendStateEvent(ctx, roomID, roomBannerType(typ), "", &struct{}{}); err != nil {
			return err
		}
	}
	if s.client.DB == nil {
		return nil
	}
	// Other types are only ever set by other clients; clear those that are.
	for _, typ := range msc.RoomBanner.Reads() {
		if slices.Contains(written, typ) {
			continue
		}
		if evt, err := s.client.DB.CurrentState.Get(ctx, roomID, roomBannerType(typ), ""); err == nil && evt != nil && roomBannerFromContent(evt.Content) != "" {
			if _, err := s.client.Client.SendStateEvent(ctx, roomID, roomBannerType(typ), "", &struct{}{}); err != nil {
				return err
			}
		}
	}
	return nil
}

// KnownUserBanner returns userID's last known profile banner without a
// request: ok is false when it was never fetched. It may be stale; call
// GetUserBanner to refresh it.
func (s *Service) KnownUserBanner(userID id.UserID) (id.ContentURIString, bool) {
	if s == nil || userID == "" {
		return "", false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.knownBanners == nil {
		return "", false
	}
	return s.knownBanners.get(userID)
}
