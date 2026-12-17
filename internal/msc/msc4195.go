// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "crychic/internal/spec"

var MSC4195 = register(Proposal{Number: 4195, Title: "LiveKit transport for MatrixRTC", Status: Accepted}).amends(spec.MatrixRTC)

var (
	// LiveKitEndpoint is the unstable endpoint prefix.
	LiveKitEndpoint = MSC4195.define(Name{Unstable: "io.element.msc4195"})
	// LiveKitStableFeature is the /versions flag of the stable endpoints. The
	// proposal names none; compat(synapse) advertises this one.
	LiveKitStableFeature = MSC4195.feature("org.matrix.msc4195.stable")
)
