// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

var MSC3784 = register(Proposal{Number: 3784, Title: "Using room type of `m.policy` for policy rooms", Status: Unreleased})

var PolicyRoomType = MSC3784.define(Name{Stable: "m.policy", Unstable: "support.feline.policy.lists.msc.v1"})
