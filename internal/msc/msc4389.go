// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "crychic/internal/spec"

var MSC4389 = register(Proposal{Number: 4389, Title: "Image ordering within packs", Status: Open}).amends(spec.ImagePacks)

// ImageOrder is the image pack entry key that sorts the pack's images.
var ImageOrder = MSC4389.define(Name{Unstable: "fi.mau.msc4389.order"})
