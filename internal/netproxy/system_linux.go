// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux && !android

package netproxy

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

func detectSystem(ctx context.Context) SystemProxy {
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, "gsettings", "list-recursively", "org.gnome.system.proxy").Output()
	if err == nil {
		c := parseGNOME(string(out))
		if c.PAC || c.HTTP != "" || c.HTTPS != "" || c.All != "" {
			return c
		}
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return SystemProxy{}
	}
	data, _ := os.ReadFile(filepath.Join(dir, "kioslaverc"))
	return parseKDE(string(data))
}
