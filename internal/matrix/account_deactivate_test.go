// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"testing"

	"crychic/internal/matrix/uia"
)

func TestDeactivateAccountUIA(t *testing.T) {
	t.Parallel()
	var bodies []map[string]any
	cli := uiaServer(t, &bodies)
	ctx := context.Background()

	var uiaErr *uia.RequiredError
	if err := deactivateAccount(ctx, cli, "@alice:example.org", true, nil); !errors.As(err, &uiaErr) || !uiaErr.PasswordFlow {
		t.Fatalf("first attempt = %v", err)
	}
	if err := deactivateAccount(ctx, cli, "@alice:example.org", true, &uia.Auth{Session: "S", Password: "wrong"}); !errors.As(err, &uiaErr) || !uiaErr.Rejected {
		t.Fatalf("wrong password = %v", err)
	}
	if err := deactivateAccount(ctx, cli, "@alice:example.org", true, &uia.Auth{Session: "S", Password: "right"}); err != nil {
		t.Fatalf("authenticated attempt = %v", err)
	}
	for i, body := range bodies {
		if body["erase"] != true {
			t.Fatalf("request %d = %v, want erase", i, body)
		}
	}
	if _, ok := bodies[0]["auth"]; ok {
		t.Fatal("the first attempt should carry no auth")
	}
}

func TestDeactivateAccountKeepsData(t *testing.T) {
	t.Parallel()
	var bodies []map[string]any
	cli := uiaServer(t, &bodies)
	_ = deactivateAccount(context.Background(), cli, "@alice:example.org", false, nil)
	if erase, ok := bodies[0]["erase"]; !ok || erase != false {
		t.Fatalf("body = %v, want erase sent as false", bodies[0])
	}
}
