// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

var MSC3391 = register(Proposal{Number: 3391, Title: "API to delete account data", Status: Abandoned})

// AccountDataDeletion is the endpoint prefix of DELETE account data.
var AccountDataDeletion = MSC3391.define(Name{Unstable: "org.matrix.msc3391"})
