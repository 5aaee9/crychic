// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

var Synapse = vendor("Synapse", "element-hq/synapse")

var (
	// SoftFailed is the unsigned key Synapse sets on an event it soft
	// failed, which other servers' clients never see.
	SoftFailed = Synapse.define(Name{Unstable: "io.element.synapse.soft_failed"})
	// PolicyServerSpammy is the unsigned key Synapse sets on an event its
	// policy server classified as spam.
	PolicyServerSpammy = Synapse.define(Name{Unstable: "io.element.synapse.policy_server_spammy"})
)
