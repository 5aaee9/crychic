// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import (
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"

	"crychic/internal/spec"
)

var MSC2545 = register(Proposal{Number: 2545, Title: "Image Packs (Emoticons & Stickers)", Status: Released, Spec: mautrix.SpecV119}).amends(spec.ImagePacks)

var (
	// RoomImagePack is the state event type of an image pack published in
	// a room.
	RoomImagePack = MSC2545.define(Name{RoomState: RoomStateAnyKey, Stable: event.StateImagePack.Type, Unstable: event.StateUnstableImagePack.Type, Write: WriteStable})
	// UserImagePack is the account data type of the user's own image pack.
	// The spec defines none, so Crychic uses the one other clients share.
	UserImagePack = MSC2545.define(Name{Unstable: "im.ponies.user_emotes", Write: WriteUnstable})
	// LegacyUserImagePack is where Crychic used to keep the user's own image
	// pack. It is read only until the next change moves the pack to
	// UserImagePack.
	LegacyUserImagePack = MSC2545.define(Name{Unstable: "m.image_pack", Write: WriteNone})
	// ImagePackRooms is the account data type naming the room image packs
	// the user has enabled everywhere.
	ImagePackRooms = MSC2545.define(Name{Stable: event.AccountDataImagePackRooms.Type, Unstable: event.AccountDataUnstableImagePackRooms.Type, Write: WriteStable})
)
