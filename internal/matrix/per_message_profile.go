// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"strings"
	"unicode/utf8"

	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/id"

	"crychic/internal/msc"
	"crychic/internal/state"
)

// parsePerMessageProfile reads the per-message profile object of message
// content, nil when it carries no valid profile. The stable field name wins
// over the unstable one, and invalid fields fall back to the sender account.
func parsePerMessageProfile(content gjson.Result) *state.PerMessageProfile {
	if !content.IsObject() {
		return nil
	}
	var obj gjson.Result
	for _, name := range msc.PerMessageProfile.Reads() {
		if v := content.Get(gjson.Escape(name)); v.IsObject() {
			obj = v
			break
		}
	}
	if !obj.IsObject() {
		return nil
	}
	idRes := obj.Get("id")
	if idRes.Type != gjson.String || idRes.Str == "" || !validProfileText(idRes.Str) {
		return nil
	}
	p := &state.PerMessageProfile{
		ID:          idRes.Str,
		HasFallback: obj.Get("has_fallback").Type == gjson.True,
	}
	if d := obj.Get("displayname"); d.Type == gjson.String && validProfileText(d.Str) {
		p.DisplayName = d.Str
	}
	if a := obj.Get("avatar_url"); a.Type == gjson.String {
		switch {
		case a.Str == "":
			p.AvatarSet = true
		case strings.HasPrefix(a.Str, "mxc://"):
			p.AvatarSet = true
			p.AvatarMXC = id.ContentURIString(a.Str)
		}
	}
	return p
}

// validProfileText reports whether s is a valid MSC4144 profile name field.
func validProfileText(s string) bool {
	return len(s) <= 255 && utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}
