// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"testing"

	"maunium.net/go/mautrix"

	"crychic/internal/hicli"
	"crychic/internal/hicli/database"
)

func TestAccessToken(t *testing.T) {
	t.Parallel()
	var nilService *Service
	if got := nilService.AccessToken(); got != "" {
		t.Fatalf("nil service token = %q, want empty", got)
	}
	if got := (&Service{}).AccessToken(); got != "" {
		t.Fatalf("service without client token = %q, want empty", got)
	}
	cli := &mautrix.Client{AccessToken: "syt_first"}
	svc := &Service{client: &hicli.HiClient{
		Account: &database.Account{UserID: "@me:example.org"},
		Client:  cli,
	}}
	if got := svc.AccessToken(); got != "syt_first" {
		t.Fatalf("token = %q, want syt_first", got)
	}
	cli.AccessToken = "syt_rotated"
	if got := svc.AccessToken(); got != "syt_rotated" {
		t.Fatalf("rotated token = %q, want syt_rotated", got)
	}
	loggedOut := &Service{client: &hicli.HiClient{Client: cli}}
	if got := loggedOut.AccessToken(); got != "" {
		t.Fatalf("logged-out token = %q, want empty", got)
	}
}
