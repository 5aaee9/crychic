// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"strings"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/matrix/pronouns"
	"crychic/internal/msc"
)

// MaxPronounsLength is the MSC4592 limit on the summary, in characters.
const MaxPronounsLength = pronouns.MaxLength

// CleanPronounsSummary makes raw safe to show: valid UTF-8, plain single-line
// text, trimmed and limited to MaxPronounsLength characters.
func CleanPronounsSummary(raw string) string {
	return pronouns.Clean(raw)
}

// ValidatePronouns checks the length limit. Control characters are cleaned
// when the summary is stored.
func ValidatePronouns(raw string) error {
	if err := pronouns.Validate(raw); err != nil {
		return ErrPronounsTooLong
	}
	return nil
}

func extractPronounsFromProfile(resp *mautrix.RespUserProfile) string {
	if resp == nil || resp.Extra == nil {
		return ""
	}
	return pronouns.FromMap(resp.Extra)
}

// GetUserPronouns returns the effective pronouns summary for userID in roomID:
// the room member's pronouns when set, otherwise the account profile's.
func (s *Service) GetUserPronouns(ctx context.Context, userID id.UserID, roomID id.RoomID) (string, error) {
	if p := s.roomMemberPronouns(roomID, userID); p != "" {
		return p, nil
	}
	if p := s.cachedProfile(userID).pronouns; p != nil {
		return *p, nil
	}
	profile, err := s.fetchProfile(ctx, userID)
	if err != nil {
		return "", err
	}
	if profile.pronouns == nil {
		return "", nil
	}
	return *profile.pronouns, nil
}

func (s *Service) roomMemberPronouns(roomID id.RoomID, userID id.UserID) string {
	if roomID == "" || s.roomState == nil {
		return ""
	}
	meta, _ := s.roomState.Member(roomID, userID)
	return meta.Pronouns
}

// GetOwnPronouns returns the current account's pronouns summary.
func (s *Service) GetOwnPronouns(ctx context.Context) (string, error) {
	if s == nil || s.client == nil || s.client.Client == nil {
		return "", mxerr.ErrClientUnavailable
	}
	uid := s.ownUserID()
	if uid == "" {
		return "", mxerr.ErrNotLoggedIn
	}
	return s.GetUserPronouns(ctx, uid, "")
}

// SetOwnPronouns writes the current account's pronouns in both MSC4592 and
// the legacy MSC4247 array shape for clients that still read it. An empty
// summary clears both unstable fields; stable fields are not supported for now.
func (s *Service) SetOwnPronouns(ctx context.Context, summary string) error {
	if s == nil || s.client == nil || s.client.API == nil || s.client.Client == nil {
		return mxerr.ErrClientUnavailable
	}
	if s.client.Client.UserID == "" {
		return mxerr.ErrNotLoggedIn
	}
	next := strings.TrimSpace(summary)
	if next != "" {
		if err := ValidatePronouns(next); err != nil {
			return err
		}
		next = CleanPronounsSummary(next)
	}
	if next == "" {
		empty := ""
		for _, field := range msc.Pronouns.Writes() {
			if err := s.setOwnProfileField(ctx, &jsoncmd.SetProfileFieldParams{Field: field}, userProfile{pronouns: &empty}); err != nil {
				return classifyPronounsError(err)
			}
		}
		for _, field := range msc.LegacyPronouns.Writes() {
			if err := s.client.API.SetProfileField(ctx, &jsoncmd.SetProfileFieldParams{Field: field}); err != nil && !isNotFound(err) {
				return classifyPronounsError(err)
			}
		}
		return nil
	}
	update := userProfile{pronouns: &next}
	value, _ := json.Marshal(map[string]string{"summary": next})
	for _, field := range msc.Pronouns.Writes() {
		if err := s.setOwnProfileField(ctx, &jsoncmd.SetProfileFieldParams{Field: field, Value: value}, update); err != nil {
			return classifyPronounsError(err)
		}
	}
	legacy, _ := json.Marshal([]map[string]string{{"language": "en", "summary": next}})
	for _, field := range msc.LegacyPronouns.Writes() {
		if err := s.setOwnProfileField(ctx, &jsoncmd.SetProfileFieldParams{Field: field, Value: legacy}, update); err != nil {
			return classifyPronounsError(err)
		}
	}
	return nil
}

func classifyPronounsError(err error) error {
	if err == nil {
		return nil
	}
	if mxerr.IsEndpointUnsupported(err, http.StatusMethodNotAllowed) {
		return ErrPronounsUnsupported
	}
	return err
}
