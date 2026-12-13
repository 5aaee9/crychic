// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build darwin

package netproxy

import (
	"context"
	"os/exec"
	"time"
)

func detectSystem(ctx context.Context) SystemProxy {
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, "scutil", "--proxy").Output()
	if err != nil {
		return SystemProxy{}
	}
	return parseScutil(string(out))
}
