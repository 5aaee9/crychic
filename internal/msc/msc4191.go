// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "maunium.net/go/mautrix"

var MSC4191 = register(Proposal{Number: 4191, Title: "Account management for OAuth 2.0 API", Status: Released, Spec: mautrix.SpecV118}).uses("AccountManagementURI", "AccountManagementActionsSupported", "AccountManagementAction", "AccountManagementActionDeviceList", "AccountManagementActionDeviceDelete", "AccountManagementActionDeviceView")
