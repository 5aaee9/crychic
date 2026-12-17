// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "crychic/internal/spec"

var MSC4427 = register(Proposal{Number: 4427, Title: "Custom banners for user profiles", Status: Open}).amends(spec.UserDataProfiles)

// ProfileBanner is the profile field naming a user's banner image.
var ProfileBanner = MSC4427.define(Name{Stable: "m.banner_url", Unstable: "chat.commet.profile_banner", Write: WriteUnstable})
