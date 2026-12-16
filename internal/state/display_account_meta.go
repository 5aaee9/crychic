// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state

import "maunium.net/go/mautrix/id"

// DisplayAccountMeta is a resolved account profile used where the UI shows
// an account's identity: messages, member lists, and user pills.
type DisplayAccountMeta interface {
	UserID() id.UserID
	DisplayName() string
	Abbr() string
	Avatar() id.ContentURIString
	ColorIndex() int
}

// displayAccountMeta is the concrete value behind the interface for
// sources whose own fields cannot become methods with the same names.
type displayAccountMeta struct {
	userID      id.UserID
	displayName string
	abbr        string
	avatar      id.ContentURIString
	colorIndex  int
}

func (p displayAccountMeta) UserID() id.UserID           { return p.userID }
func (p displayAccountMeta) DisplayName() string         { return p.displayName }
func (p displayAccountMeta) Abbr() string                { return p.abbr }
func (p displayAccountMeta) Avatar() id.ContentURIString { return p.avatar }
func (p displayAccountMeta) ColorIndex() int             { return p.colorIndex }

var _ DisplayAccountMeta = (*Message)(nil)

// UserID returns the real Matrix account that sent the message.
func (m *Message) UserID() id.UserID {
	if m == nil {
		return ""
	}
	return m.Sender
}

// DisplayName returns the sender's account display name before any
// per-message profile override.
func (m *Message) DisplayName() string {
	if m == nil {
		return ""
	}
	if m.SenderName != "" {
		return m.SenderName
	}
	return string(m.Sender)
}

// Abbr returns the abbreviation of the sender's account display name.
func (m *Message) Abbr() string {
	if m == nil {
		return ""
	}
	if m.SenderAbbr != "" {
		return m.SenderAbbr
	}
	return AbbrFor(m.DisplayName())
}

// Avatar returns the sender's account avatar before any per-message profile
// override.
func (m *Message) Avatar() id.ContentURIString {
	if m == nil {
		return ""
	}
	return m.SenderAvatarMXC
}

// ColorIndex returns the sender's identity color index.
func (m *Message) ColorIndex() int {
	if m == nil {
		return 0
	}
	return m.SenderColorIdx
}

// DisplayAccount returns the sender profile for display, merging the sender
// account with any per-message profile.
func (m *Message) DisplayAccount() DisplayAccountMeta {
	if m == nil {
		return displayAccountMeta{}
	}
	meta := displayAccountMeta{
		userID:      m.Sender,
		displayName: m.DisplayName(),
		abbr:        m.Abbr(),
		avatar:      m.Avatar(),
		colorIndex:  m.ColorIndex(),
	}
	if p := m.PerMessageProfile; p != nil {
		if p.DisplayName != "" {
			meta.displayName = p.DisplayName
			meta.abbr = AbbrFor(p.DisplayName)
		}
		if p.AvatarSet {
			meta.avatar = p.AvatarMXC
		}
	}
	return meta
}

// DisplayAccount adapts a room member to the display profile interface.
func (m Member) DisplayAccount() DisplayAccountMeta {
	return displayAccountMeta{
		userID:      m.UserID,
		displayName: m.DisplayName,
		abbr:        m.Abbr,
		avatar:      m.AvatarMXC,
		colorIndex:  m.ColorIndex,
	}
}

// DisplayAccount adapts the authenticated account state to the display
// profile interface.
func (a AccountState) DisplayAccount() DisplayAccountMeta {
	return displayAccountMeta{
		userID:      a.UserID,
		displayName: a.DisplayName,
		abbr:        AbbrFor(a.DisplayName),
		avatar:      a.AvatarMXC,
		colorIndex:  ColorIndexFor(string(a.UserID)),
	}
}
