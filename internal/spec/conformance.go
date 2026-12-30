// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package spec

// conformance is how Crychic implements each top-level Client-Server
// section a desktop client must: the core sections and the modules the
// Desktop feature profile requires. A Ref may name the files that do the
// work; tests check they exist.
var conformance = map[*Section]Review{
	APIStandards:         implemented("mautrix"),
	WebBrowserClients:    notApplicable("asks servers for CORS headers that browser clients need; Crychic is a native app"),
	ServerDiscovery:      implemented("internal/matrix/auth.go"),
	ClientAuthentication: implemented("internal/matrix/auth.go, internal/matrix/auth_devicecode.go, internal/matrix/login_token.go"),
	Capabilities:         implemented("internal/matrix/capabilities.go"),
	Filtering:            implemented("internal/hicli/syncwrap.go"),
	Events:               implemented("internal/hicli/sync.go, internal/hicli/paginate.go, internal/matrix/client_send.go"),
	Rooms:                implemented("internal/matrix/room_create.go, internal/matrix/room_settings.go, internal/matrix/room_profile.go, internal/matrix/directory.go"),
	UserData:             implemented("internal/matrix/directory.go, internal/matrix/account.go"),

	InstantMessaging:      implemented("internal/matrix/client_send.go, internal/matrix/codec.go"),
	VoIP:                  wontImplement("calls run only over MatrixRTC (LiveKit and MSC4575 full mesh) in internal/rtc; legacy 1:1 m.call.* VoIP signalling is intentionally not implemented (internal/matrix/codec.go only renders m.call.* events in the timeline)"),
	TypingNotifications:   implemented("internal/matrix/presence/typing.go"),
	Receipts:              implemented("internal/matrix/readpos.go"),
	Presence:              implemented("internal/matrix/presence/fetch.go"),
	ContentRepository:     implemented("internal/matrix/client_send.go, internal/matrix/media/media_download.go"),
	RoomHistoryVisibility: implemented("internal/matrix/shared_history.go"),
	DirectMessaging:       implemented("internal/hicli/direct.go"),
	IgnoringUsers:         implemented("internal/matrix/ignored_users.go"),
	UserAndRoomMentions:   implemented("internal/mxrich/matrix.go, internal/matrix/text_format.go"),
	RoomUpgrades:          implemented("internal/matrix/room_settings.go, internal/matrix/details.go"),
}

// Conformance returns how Crychic implements s, for the sections a desktop
// client must implement.
func Conformance(s *Section) (Review, bool) {
	r, ok := conformance[s]
	return r, ok
}
