// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"crychic/internal/hicli/slidingsync"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto/signatures"
	"maunium.net/go/mautrix/id"
)

// fallbackKeyClient is a client whose device keys and one-time keys are
// already on the server, so a key upload carries only a fallback key. It
// returns the fallback keys of each upload.
func fallbackKeyClient(t *testing.T) (*HiClient, func() []map[id.KeyID]mautrix.OneTimeKey) {
	t.Helper()
	h, ctx, _ := leftClient(t)
	var lock sync.Mutex
	var uploads []map[id.KeyID]mautrix.OneTimeKey
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/_matrix/client/v3/keys/upload" {
			t.Errorf("unexpected request %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var req mautrix.ReqUploadKeys
		if err := json.Unmarshal(body, &req); err != nil {
			t.Error(err)
		}
		if req.FallbackKeys != nil {
			lock.Lock()
			uploads = append(uploads, req.FallbackKeys)
			lock.Unlock()
		}
		_, _ = w.Write([]byte(`{"one_time_key_counts":{"signed_curve25519":50}}`))
	}))
	t.Cleanup(srv.Close)
	client, err := mautrix.NewClient(srv.URL, h.Account.UserID, "token")
	if err != nil {
		t.Fatal(err)
	}
	client.DeviceID = "TESTDEVICE"
	h.Client = client
	h.Crypto.Client = client
	if err := h.Crypto.Load(ctx); err != nil {
		t.Fatal(err)
	}
	h.Crypto.GetAccount().Shared = true
	return h, func() []map[id.KeyID]mautrix.OneTimeKey {
		lock.Lock()
		defer lock.Unlock()
		out := uploads
		uploads = nil
		return out
	}
}

func checkSignedFallbackKey(t *testing.T, h *HiClient, keys map[id.KeyID]mautrix.OneTimeKey) id.Curve25519 {
	t.Helper()
	if len(keys) != 1 {
		t.Fatalf("fallback keys = %v, want one", keys)
	}
	for keyID, key := range keys {
		if algorithm, _ := keyID.Parse(); algorithm != id.KeyAlgorithmSignedCurve25519 {
			t.Errorf("key ID %s, want a signed_curve25519 key", keyID)
		}
		if key.Fallback == nil || !*key.Fallback {
			t.Error("uploaded key is not marked as a fallback key")
		}
		ok, err := signatures.VerifySignatureJSON(&key, h.Account.UserID, h.Client.DeviceID.String(), h.Crypto.OwnIdentity().SigningKey)
		if err != nil || !ok {
			t.Errorf("fallback key signature doesn't verify: %v", err)
		}
		return key.Key
	}
	return ""
}

// The sync paths hand device_unused_fallback_key_types to the olm machine:
// a list without signed_curve25519 means the server has no unused fallback
// key, and a missing field means the server didn't say, so nothing changes.
func TestSyncFallbackKeys(t *testing.T) {
	v3 := func(t *testing.T, raw string) *mautrix.RespSync {
		var resp mautrix.RespSync
		if err := json.Unmarshal([]byte(raw), &resp); err != nil {
			t.Fatal(err)
		}
		return &resp
	}
	sliding := func(t *testing.T, extensions string) *mautrix.RespSync {
		var resp slidingsync.Response
		if err := json.Unmarshal([]byte(`{"pos":"p2","extensions":`+extensions+`}`), &resp); err != nil {
			t.Fatal(err)
		}
		out, _ := slidingsync.ToRespSync(&resp, "")
		return out
	}
	const counts = `"device_one_time_keys_count":{"signed_curve25519":50}`
	cases := []struct {
		name   string
		resp   func(t *testing.T) *mautrix.RespSync
		upload bool
	}{
		{"sync without fallback key", func(t *testing.T) *mautrix.RespSync {
			return v3(t, `{"next_batch":"s2",`+counts+`,"device_unused_fallback_key_types":[]}`)
		}, true},
		{"sync with unused fallback key", func(t *testing.T) *mautrix.RespSync {
			return v3(t, `{"next_batch":"s2",`+counts+`,"device_unused_fallback_key_types":["signed_curve25519"]}`)
		}, false},
		{"sync from server without fallback keys", func(t *testing.T) *mautrix.RespSync {
			return v3(t, `{"next_batch":"s2",`+counts+`}`)
		}, false},
		{"sliding sync without fallback key", func(t *testing.T) *mautrix.RespSync {
			return sliding(t, `{"e2ee":{`+counts+`,"device_unused_fallback_key_types":[]}}`)
		}, true},
		{"sliding sync with unused fallback key", func(t *testing.T) *mautrix.RespSync {
			return sliding(t, `{"e2ee":{`+counts+`,"device_unused_fallback_key_types":["signed_curve25519"]}}`)
		}, false},
		{"sliding sync leaving the field out", func(t *testing.T) *mautrix.RespSync {
			return sliding(t, `{"e2ee":{`+counts+`}}`)
		}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, uploads := fallbackKeyClient(t)
			_, ctx, _ := leftClient(t)
			h.postProcessSyncResponse(ctx, tc.resp(t), "s1")
			got := uploads()
			if !tc.upload {
				if len(got) != 0 {
					t.Fatalf("uploaded fallback keys %v", got)
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("got %d fallback key uploads, want 1", len(got))
			}
			checkSignedFallbackKey(t, h, got[0])
		})
	}
}

// A fallback key that another device used is replaced on the next sync that
// reports it gone, and not before.
func TestSyncReplacesUsedFallbackKey(t *testing.T) {
	h, uploads := fallbackKeyClient(t)
	_, ctx, _ := leftClient(t)
	resp := func(types ...id.KeyAlgorithm) *mautrix.RespSync {
		if types == nil {
			types = []id.KeyAlgorithm{}
		}
		return &mautrix.RespSync{DeviceOTKCount: mautrix.OTKCount{SignedCurve25519: 50}, FallbackKeys: types}
	}

	h.postProcessSyncResponse(ctx, resp(), "s1")
	got := uploads()
	if len(got) != 1 {
		t.Fatalf("first sync: %d uploads", len(got))
	}
	first := checkSignedFallbackKey(t, h, got[0])

	h.postProcessSyncResponse(ctx, resp(id.KeyAlgorithmSignedCurve25519), "s2")
	if got := uploads(); len(got) != 0 {
		t.Fatalf("unused fallback key replaced: %v", got)
	}

	h.postProcessSyncResponse(ctx, resp(), "s3")
	got = uploads()
	if len(got) != 1 {
		t.Fatalf("after use: %d uploads", len(got))
	}
	if second := checkSignedFallbackKey(t, h, got[0]); second == first {
		t.Fatal("used fallback key uploaded again instead of a new one")
	}
}
