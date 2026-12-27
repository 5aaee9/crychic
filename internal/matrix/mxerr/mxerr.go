// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package mxerr holds the errors and error classifiers that every Matrix
// feature shares.
package mxerr

import (
	"errors"
	"net/http"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"

	"crychic/internal/msc"
)

var (
	ErrClientUnavailable    = errors.New("client unavailable")
	ErrNotLoggedIn          = errors.New("not logged in")
	ErrNoRoomSelected       = errors.New("no room selected")
	ErrHiddenDeletedMessage = errors.New("deleted message is hidden")
)

// IgnoredSender recognizes MSC4406 even if the server omits the sender.
func IgnoredSender(err error) (id.UserID, bool) {
	var httpErr mautrix.HTTPError
	if !errors.As(err, &httpErr) || httpErr.RespError == nil {
		return "", false
	}
	resp := httpErr.RespError
	if resp.ErrCode != msc.SenderIgnored.Stable && resp.ErrCode != msc.SenderIgnored.Unstable {
		return "", false
	}
	sender, _ := resp.ExtraData["sender"].(string)
	return id.UserID(sender), true
}

// IsEndpointUnsupported reports whether err means the homeserver does not
// implement the endpoint: M_UNRECOGNIZED, or a 404 without errcode from a
// reverse proxy or an old server. extraStatuses adds more bare statuses that
// mean the same thing for a particular endpoint.
func IsEndpointUnsupported(err error, extraStatuses ...int) bool {
	if errors.Is(err, mautrix.MUnrecognized) {
		return true
	}
	var httpErr mautrix.HTTPError
	if !errors.As(err, &httpErr) || (httpErr.RespError != nil && httpErr.RespError.ErrCode != "") {
		return false
	}
	if httpErr.IsStatus(http.StatusNotFound) {
		return true
	}
	for _, status := range extraStatuses {
		if httpErr.IsStatus(status) {
			return true
		}
	}
	return false
}

// IsHTTPStatus reports whether err is a homeserver response with status.
func IsHTTPStatus(err error, status int) bool {
	var httpErr mautrix.HTTPError
	return errors.As(err, &httpErr) && httpErr.IsStatus(status)
}
