// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "crychic/internal/spec"

var MSC4385 = register(Proposal{Number: 4385, Title: "Pushing secrets to other devices", Status: Open}).amends(spec.SecretsSharing).uses("PushSecretToDevice", "SecretPushEventContent")
