// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"go.mau.fi/gomuks/pkg/hicli/jsoncmd"
	"golang.org/x/net/html"
	"maunium.net/go/mautrix/format"
	"maunium.net/go/mautrix/id"
)

const profileFieldBio = "gay.fomx.biography"

// UserBio carries display text and, only for the current account, editable input.
type UserBio struct {
	HTML       string
	PlainText  string
	EditSource string
}

func userBio(body, source string) UserBio {
	return UserBio{HTML: body, PlainText: plainHTMLText(body), EditSource: source}
}

// mautrix's HTMLToText inserts Markdown around inline formatting.
func plainHTMLText(body string) string {
	var text strings.Builder
	tokens := html.NewTokenizer(strings.NewReader(body))
	for {
		switch tokens.Next() {
		case html.ErrorToken:
			return strings.TrimSpace(text.String())
		case html.TextToken:
			text.Write(tokens.Text())
		case html.StartTagToken, html.SelfClosingTagToken:
			tag, _ := tokens.TagName()
			if string(tag) == "br" {
				text.WriteByte('\n')
			}
		case html.EndTagToken:
			tag, _ := tokens.TagName()
			switch string(tag) {
			case "p", "div", "li", "pre", "blockquote":
				text.WriteByte('\n')
			}
		}
	}
}

func (s *Service) GetUserBio(ctx context.Context, userID id.UserID) (UserBio, error) {
	if bio := s.cachedProfile(userID).bio; bio != nil {
		return *bio, nil
	}
	profile, err := s.fetchProfile(ctx, userID)
	if err != nil {
		return UserBio{}, err
	}
	return *profile.bio, nil
}

func (s *Service) GetOwnBio(ctx context.Context) (UserBio, error) {
	if s == nil || s.client == nil || s.client.Client == nil {
		return UserBio{}, ErrClientUnavailable
	}
	uid := s.ownUserID()
	if uid == "" {
		return UserBio{}, ErrNotLoggedIn
	}
	return s.GetUserBio(ctx, uid)
}

func (s *Service) SetOwnBio(ctx context.Context, bio string) error {
	if s == nil || s.client == nil || s.client.API == nil || s.client.Client == nil {
		return ErrClientUnavailable
	}
	if s.client.Client.UserID == "" {
		return ErrNotLoggedIn
	}
	// hicli handles nil as DELETE before translating the input pseudo-field.
	params := &jsoncmd.SetProfileFieldParams{Field: profileFieldBio}
	var preview UserBio
	if strings.TrimSpace(bio) != "" {
		params.Field = "_gomuks_bio"
		params.Value, _ = json.Marshal(bio)
		// PUT returns no rendered content. Preview locally until the next GET.
		rendered := format.RenderMarkdown(bio, true, false)
		body := rendered.FormattedBody
		if body == "" {
			body = strings.ReplaceAll(html.EscapeString(bio), "\n", "<br/>")
		}
		preview = userBio(body, bio)
	}
	err := s.setOwnProfileField(ctx, params, userProfile{bio: &preview})
	if isEndpointUnsupported(err, http.StatusMethodNotAllowed) {
		return ErrBioUnsupported
	}
	return err
}
