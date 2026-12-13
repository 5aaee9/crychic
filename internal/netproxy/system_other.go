// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build !linux && !darwin && !windows

package netproxy

import "context"

func detectSystem(context.Context) SystemProxy { return SystemProxy{} }
