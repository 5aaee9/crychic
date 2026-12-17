// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "crychic/internal/spec"

var MSC4196 = register(Proposal{Number: 4196, Title: "Voice and video calling application for MatrixRTC", Status: Accepted}).amends(spec.MatrixRTC)

// RenderAudio is the call capability of a member that can play audio.
var RenderAudio = MSC4196.define(Name{Stable: "m.render_audio", Write: WriteStable})
