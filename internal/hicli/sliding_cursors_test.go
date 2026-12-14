package hicli

import (
	"context"
	"encoding/json"
	"testing"

	"maunium.net/go/mautrix"

	"crychic/internal/hicli/slidingsync"
)

func TestSlidingCursorUpgrade(t *testing.T) {
	h := newSendTestServer(t).client
	ctx := t.Context()
	h.Account.NextBatch = "v3"
	if err := h.DB.Account.Put(ctx, h.Account); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{"ALTER TABLE account DROP COLUMN sliding_pos", "ALTER TABLE account DROP COLUMN sliding_to_device_since", "UPDATE version SET version=33"} {
		if _, err := h.DB.Exec(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.DB.Upgrade(ctx); err != nil {
		t.Fatal(err)
	}
	check := func(pos, since string) {
		t.Helper()
		a, err := h.DB.Account.Get(ctx, h.Account.UserID)
		if err != nil {
			t.Fatal(err)
		}
		if a.NextBatch != "v3" || a.SlidingPos != pos || a.SlidingToDeviceSince != since {
			t.Fatalf("unexpected cursors %q %q %q", a.NextBatch, a.SlidingPos, a.SlidingToDeviceSince)
		}
	}
	check("", "")
	if err := h.DB.Account.PutSlidingCursors(ctx, h.Account.UserID, "p", "d"); err != nil {
		t.Fatal(err)
	}
	check("p", "d")
}

func TestSlidingCursorTransaction(t *testing.T) {
	h, _, _ := leftClient(t)
	if err := h.Crypto.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	ctx := context.WithValue(t.Context(), slidingCursorsKey{}, slidingsync.Cursors{Pos: "new", ToDeviceSince: "d2"})
	h.Account.NextBatch, h.Account.SlidingPos, h.Account.SlidingToDeviceSince = "v3", "old", "d1"
	if err := h.DB.Account.Put(ctx, h.Account); err != nil {
		t.Fatal(err)
	}
	if _, err := h.DB.Exec(ctx, "CREATE TRIGGER reject_cursor BEFORE UPDATE OF sliding_pos ON account BEGIN SELECT RAISE(ABORT, 'reject cursor'); END"); err != nil {
		t.Fatal(err)
	}
	process := func() error {
		var resp mautrix.RespSync
		if err := json.Unmarshal([]byte(`{"device_one_time_keys_count":{"signed_curve25519":100},"next_batch":"v3","account_data":{"events":[{"type":"test.cursor","content":{"key":"value"}}]}}`), &resp); err != nil {
			t.Fatal(err)
		}
		return (*hiSyncer)(h).ProcessResponse(ctx, &resp, "old")
	}
	check := func(pos, since string, count int) {
		t.Helper()
		a, err := h.DB.Account.Get(ctx, h.Account.UserID)
		if err != nil {
			t.Fatal(err)
		}
		if a.NextBatch != "v3" || a.SlidingPos != pos || a.SlidingToDeviceSince != since || h.Account.SlidingPos != pos || h.Account.SlidingToDeviceSince != since {
			t.Fatalf("unexpected DB cursors %q %q %q, memory %q %q", a.NextBatch, a.SlidingPos, a.SlidingToDeviceSince, h.Account.SlidingPos, h.Account.SlidingToDeviceSince)
		}
		data, err := h.DB.AccountData.GetAllGlobal(ctx, h.Account.UserID)
		if err != nil {
			t.Fatal(err)
		}
		if len(data) != count {
			t.Fatalf("got %d events, want %d", len(data), count)
		}
	}
	if process() == nil {
		t.Fatal("expected cursor failure")
	}
	check("old", "d1", 0)
	if _, err := h.DB.Exec(ctx, "DROP TRIGGER reject_cursor"); err != nil {
		t.Fatal(err)
	}
	if err := process(); err != nil {
		t.Fatal(err)
	}
	check("new", "d2", 1)
}
