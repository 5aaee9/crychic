// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build android || ios || (!linux && !darwin && !windows)

package netproxy

import "context"

// SystemDetectable reports whether the system's proxy settings can be read
// here. Android keeps them behind Java APIs, and iOS cannot run scutil.
const SystemDetectable = false

func detectSystem(context.Context) SystemProxy { return SystemProxy{} }
