// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build !ios

package ui

import "github.com/nsgo-dev/nsgo/core"

// systemBarBack is nil: only iOS has such a strip.
var systemBarBack func(edge core.VerticalBarEdge, moved func(core.Point)) (stop func())
