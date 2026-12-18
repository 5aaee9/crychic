// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"maunium.net/go/mautrix"

	"crychic/internal/msc"
)

type accountModerationRequest struct {
	method, path string
	body         map[string]any
}

func accountModerationServer(t *testing.T, flag string, status int, reply string) (*mautrix.Client, *[]accountModerationRequest) {
	t.Helper()
	var reqs []accountModerationRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		reqs = append(reqs, accountModerationRequest{r.Method, r.URL.EscapedPath(), body})
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(reply))
	}))
	t.Cleanup(srv.Close)
	cli, err := mautrix.NewClient(srv.URL, "@admin:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}
	cli.SpecVersions = &mautrix.RespVersions{Versions: []mautrix.SpecVersion{mautrix.SpecV11}, UnstableFeatures: map[string]bool{}}
	if flag != "" {
		cli.SpecVersions.UnstableFeatures[flag] = true
	}
	return cli, &reqs
}

func TestGetAccountModerationStable(t *testing.T) {
	t.Parallel()
	cli, reqs := accountModerationServer(t, msc.AccountModerationStableFeature.UnstableFlag, http.StatusOK, `{"locked":true,"suspended":false}`)
	status, ok, err := getAccountModeration(context.Background(), cli, "@bob:example.org")
	if err != nil || !ok {
		t.Fatalf("ok = %v, err = %v", ok, err)
	}
	if !status.Locked || status.Suspended {
		t.Fatalf("status = %+v", status)
	}
	want := []string{
		"/_matrix/client/v1/admin/lock/@bob:example.org",
		"/_matrix/client/v1/admin/suspend/@bob:example.org",
	}
	if len(*reqs) != len(want) {
		t.Fatalf("requests = %+v", *reqs)
	}
	for i, r := range *reqs {
		if r.method != http.MethodGet || r.path != want[i] {
			t.Fatalf("request %d = %s %s, want GET %s", i, r.method, r.path, want[i])
		}
	}
}

func TestGetAccountModerationUnstable(t *testing.T) {
	t.Parallel()
	cli, reqs := accountModerationServer(t, msc.AccountModerationFeature.UnstableFlag, http.StatusOK, `{"suspended":true}`)
	status, ok, err := getAccountModeration(context.Background(), cli, "@bob:example.org")
	if err != nil || !ok || status.Locked || !status.Suspended {
		t.Fatalf("status = %+v, ok = %v, err = %v", status, ok, err)
	}
	if got := (*reqs)[0].path; got != "/_matrix/client/unstable/"+msc.AccountModerationUnstable.Unstable+"/admin/lock/@bob:example.org" {
		t.Fatalf("path = %s", got)
	}
}

func TestGetAccountModerationUnadvertised(t *testing.T) {
	t.Parallel()
	cli, reqs := accountModerationServer(t, "", http.StatusOK, `{}`)
	if _, ok, err := getAccountModeration(context.Background(), cli, "@bob:example.org"); ok || err != nil {
		t.Fatalf("ok = %v, err = %v", ok, err)
	}
	if len(*reqs) != 0 {
		t.Fatalf("requests = %+v, want none", *reqs)
	}
}

func TestGetAccountModerationNotAdmin(t *testing.T) {
	t.Parallel()
	for name, reply := range map[string]string{
		"forbidden": `{"errcode":"M_FORBIDDEN","error":"not an admin"}`,
		"remote":    `{"errcode":"M_INVALID_PARAM","error":"not local"}`,
	} {
		t.Run(name, func(t *testing.T) {
			status := http.StatusForbidden
			if name == "remote" {
				status = http.StatusBadRequest
			}
			cli, _ := accountModerationServer(t, msc.AccountModerationStableFeature.UnstableFlag, status, reply)
			if _, ok, err := getAccountModeration(context.Background(), cli, "@bob:example.org"); ok || err != nil {
				t.Fatalf("ok = %v, err = %v", ok, err)
			}
		})
	}
}

func TestSetAccountModeration(t *testing.T) {
	t.Parallel()
	cli, reqs := accountModerationServer(t, msc.AccountModerationStableFeature.UnstableFlag, http.StatusOK, `{}`)
	ctx := context.Background()
	if err := setAccountModeration(ctx, cli, accountLock, "@bob:example.org", false); err != nil {
		t.Fatal(err)
	}
	if err := setAccountModeration(ctx, cli, accountSuspend, "@bob:example.org", true); err != nil {
		t.Fatal(err)
	}
	lock, suspend := (*reqs)[0], (*reqs)[1]
	if lock.method != http.MethodPut || lock.path != "/_matrix/client/v1/admin/lock/@bob:example.org" || lock.body["locked"] != false || len(lock.body) != 1 {
		t.Fatalf("lock request = %+v", lock)
	}
	if suspend.method != http.MethodPut || suspend.path != "/_matrix/client/v1/admin/suspend/@bob:example.org" || suspend.body["suspended"] != true || len(suspend.body) != 1 {
		t.Fatalf("suspend request = %+v", suspend)
	}
}
