// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"strings"

	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/matrix/mxerr"
	"golang.org/x/net/html"
	"maunium.net/go/mautrix/format"
	"maunium.net/go/mautrix/id"

	"crychic/internal/msc"
)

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
		return UserBio{}, mxerr.ErrClientUnavailable
	}
	uid := s.ownUserID()
	if uid == "" {
		return UserBio{}, mxerr.ErrNotLoggedIn
	}
	return s.GetUserBio(ctx, uid)
}

func (s *Service) SetOwnBio(ctx context.Context, bio string) error {
	if s == nil || s.client == nil || s.client.API == nil || s.client.Client == nil {
		return mxerr.ErrClientUnavailable
	}
	if s.client.Client.UserID == "" {
		return mxerr.ErrNotLoggedIn
	}
	if strings.TrimSpace(bio) == "" {
		// hicli handles nil as DELETE.
		for _, field := range msc.Biography.Writes() {
			if err := s.setOwnProfileField(ctx, &jsoncmd.SetProfileFieldParams{Field: field}, userProfile{bio: &UserBio{}}); err != nil {
				return classifyBioError(err)
			}
		}
		return classifyBioError(s.clearUnwrittenProfileForms(ctx, msc.Biography))
	}
	// hicli renders the input pseudo-field into every written form. PUT
	// returns no rendered content, so preview locally until the next GET.
	params := &jsoncmd.SetProfileFieldParams{Field: "_gomuks_bio"}
	params.Value, _ = json.Marshal(bio)
	rendered := format.RenderMarkdown(bio, true, false)
	body := rendered.FormattedBody
	if body == "" {
		body = strings.ReplaceAll(html.EscapeString(bio), "\n", "<br/>")
	}
	preview := userBio(body, bio)
	if err := s.setOwnProfileField(ctx, params, userProfile{bio: &preview}); err != nil {
		return classifyBioError(err)
	}
	if err := s.clearUnwrittenProfileForms(ctx, msc.Biography); err != nil {
		s.log.Warn().Err(err).Msg("Biography set, but a stale biography in another profile field remains")
	}
	return nil
}

func classifyBioError(err error) error {
	if mxerr.IsEndpointUnsupported(err, http.StatusMethodNotAllowed) {
		return ErrBioUnsupported
	}
	return err
}
