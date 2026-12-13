// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package mxlink identifies Matrix references in message text.
package mxlink

import (
	"net/url"
	"strings"
)

// LocalpartAndServer matches the shared part of a user ID or room alias after its sigil.
const LocalpartAndServer = `[a-zA-Z0-9._=\-/+]+:[a-zA-Z0-9.-]+(?::[0-9]+)?`

// permalinkHosts lists the hosts that serve matrix.to-format permalinks.
var permalinkHosts = []string{"matrix.to", "link.sable.moe"}

func IsPermalinkURL(u *url.URL) bool {
	if u.Scheme != "https" && u.Scheme != "http" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, h := range permalinkHosts {
		if host == h {
			return true
		}
	}
	return false
}
