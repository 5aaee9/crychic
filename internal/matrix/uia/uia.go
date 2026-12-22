// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package uia

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"slices"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"
)

// AuthType identifies a Matrix user-interactive authentication stage.
type AuthType = mautrix.AuthType

// AuthTypeOAuth is the OAuth 2.0 UIA approval stage.
const AuthTypeOAuth = mautrix.AuthTypeOAuth

// Auth answers the server's user-interactive authentication. Password is
// empty after the user completed Stage in the browser, which leaves only
// the session to send.
type Auth struct {
	Session  string
	Stage    mautrix.AuthType
	Password string
}

// RequiredError means the server wants the user to authenticate before
// it carries out the request.
type RequiredError struct {
	Session string
	// PasswordFlow is true when a password alone completes authentication.
	PasswordFlow bool
	// NextStage is the first incomplete stage of the first flow, which the
	// browser completes when PasswordFlow is false.
	NextStage mautrix.AuthType
	// ApprovalURL is the page the server names for NextStage, such as the
	// account management page that approves a cross-signing reset. It is
	// empty when the stage uses the client-server API's fallback page.
	ApprovalURL string
	// Rejected is true when the server refused the previous attempt, such as
	// a wrong password.
	Rejected bool
}

func (e *RequiredError) Error() string { return "authentication required" }

// Answer returns the auth that completes e: the password when the server
// takes one, otherwise the stage the user completed in the browser.
func (e *RequiredError) Answer(password string) *Auth {
	if e.PasswordFlow {
		return &Auth{Session: e.Session, Stage: mautrix.AuthTypePassword, Password: password}
	}
	return &Auth{Session: e.Session, Stage: e.NextStage}
}

// uiaPasswordAuth is the m.login.password stage. mautrix.ReqUIAuthLogin only
// has the deprecated top-level user field, so the spec's identifier is sent here.
type uiaPasswordAuth struct {
	mautrix.BaseAuthData
	Identifier mautrix.UserIdentifier `json:"identifier"`
	Password   string                 `json:"password"`
}

// SessionAuth answers after the user completed a stage in the browser.
// The spec lets the type be left out then, and servers such as Synapse
// reject the empty type mautrix.BaseAuthData would send.
// compat(synapse)
type SessionAuth struct {
	Session string `json:"session"`
}

// authData is the auth object of a request answering auth for userID, or
// nil to start authentication.
func (auth *Auth) authData(userID id.UserID) any {
	switch {
	case auth == nil:
		return nil
	case auth.Password != "":
		return &uiaPasswordAuth{
			BaseAuthData: mautrix.BaseAuthData{Type: mautrix.AuthTypePassword, Session: auth.Session},
			Identifier:   mautrix.UserIdentifier{Type: mautrix.IdentifierTypeUser, User: string(userID)},
			Password:     auth.Password,
		}
	case auth.Stage == mautrix.AuthTypeOAuth:
		// Some servers, such as Continuwuity, want the type with the session.
		// compat(continuwuity)
		return &mautrix.BaseAuthData{Type: mautrix.AuthTypeOAuth, Session: auth.Session}
	default:
		return &SessionAuth{Session: auth.Session}
	}
}

// Request is a POST to url behind user-interactive authentication. body
// builds the request from its auth object. Without auth, or when auth is not
// enough, it returns a *RequiredError.
func Request(ctx context.Context, cli *mautrix.Client, userID id.UserID, url string, auth *Auth, body func(auth any) any, resp any) error {
	// mautrix's endpoint helpers drop the 401 body, which holds the UIA flows.
	content, err := cli.MakeFullRequest(ctx, mautrix.FullRequest{
		Method:           http.MethodPost,
		URL:              url,
		RequestJSON:      body(auth.authData(userID)),
		ResponseJSON:     resp,
		SensitiveContent: true,
	})
	var httpErr mautrix.HTTPError
	if !errors.As(err, &httpErr) || !httpErr.IsStatus(http.StatusUnauthorized) {
		return err
	}
	var uia mautrix.RespUserInteractive
	if json.Unmarshal(content, &uia) != nil || len(uia.Flows) == 0 {
		return err
	}
	return newUIARequiredError(&uia, auth != nil)
}

func newUIARequiredError(uia *mautrix.RespUserInteractive, retried bool) *RequiredError {
	out := &RequiredError{Session: uia.Session, Rejected: retried && uia.ErrCode != ""}
	for _, flow := range uia.Flows {
		if len(flow.Stages) == 1 && flow.Stages[0] == mautrix.AuthTypePassword {
			out.PasswordFlow = true
		}
	}
	for _, stage := range uia.Flows[0].Stages {
		if !slices.Contains(uia.Completed, string(stage)) {
			out.NextStage = stage
			break
		}
	}
	if params, ok := uia.Params[out.NextStage].(map[string]any); ok {
		out.ApprovalURL, _ = params["url"].(string)
	}
	return out
}

// WeakPasswordError means the server refused a new password as too weak.
// Reason is the server's explanation, such as its length rule, and may be
// empty.
type WeakPasswordError struct {
	Reason string
}

func (e *WeakPasswordError) Error() string {
	if e.Reason == "" {
		return "password is too weak"
	}
	return "password is too weak: " + e.Reason
}
