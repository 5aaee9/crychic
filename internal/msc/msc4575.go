// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "crychic/internal/spec"

var MSC4575 = register(Proposal{Number: 4575, Title: "Full mesh transport for MatrixRTC", Status: Open}).amends(spec.MatrixRTC)

var (
	// RTCFullMesh is the transport type of peer-to-peer call media.
	RTCFullMesh = MSC4575.define(Name{Stable: "m.full_mesh", Unstable: "org.matrix.msc4575.full_mesh", Write: WriteUnstable})
	// RTCMeshSubscribe is the to-device type that asks a publisher for a connection.
	RTCMeshSubscribe = MSC4575.define(Name{Stable: "m.rtc.full_mesh.subscribe", Unstable: "org.matrix.msc4575.rtc.full_mesh.subscribe", Write: WriteUnstable})
	// RTCMeshDescription is the to-device type that carries an SDP offer or answer.
	RTCMeshDescription = MSC4575.define(Name{Stable: "m.rtc.full_mesh.description", Unstable: "org.matrix.msc4575.rtc.full_mesh.description", Write: WriteUnstable})
	// RTCMeshCandidates is the to-device type that carries trickled ICE candidates.
	RTCMeshCandidates = MSC4575.define(Name{Stable: "m.rtc.full_mesh.candidates", Unstable: "org.matrix.msc4575.rtc.full_mesh.candidates", Write: WriteUnstable})
	// RTCMeshClose is the to-device type that closes a connection.
	RTCMeshClose = MSC4575.define(Name{Stable: "m.rtc.full_mesh.close", Unstable: "org.matrix.msc4575.rtc.full_mesh.close", Write: WriteUnstable})
	// RTCMeshControl is the label of a connection's control data channel.
	RTCMeshControl = MSC4575.define(Name{Stable: "m.rtc.full_mesh.control", Unstable: "org.matrix.msc4575.rtc.full_mesh.control", Write: WriteUnstable})
)
