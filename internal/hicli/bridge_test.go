// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"context"
	"encoding/json/v2"
	"testing"

	"maunium.net/go/mautrix"
)

func TestBridgeStateStoredOnRoom(t *testing.T) {
	h, ctx, _ := leftClient(t)
	syncBridgeRoom(t, h, ctx)
	checkBridge(t, h, ctx)
}

func TestBridgeUpgradeBackfill(t *testing.T) {
	h, ctx, _ := leftClient(t)
	syncBridgeRoom(t, h, ctx)
	for _, stmt := range []string{"ALTER TABLE room DROP COLUMN bridge", "UPDATE version SET version=35"} {
		if _, err := h.DB.Exec(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.DB.Upgrade(ctx); err != nil {
		t.Fatal(err)
	}
	checkBridge(t, h, ctx)
}

func syncBridgeRoom(t *testing.T, h *HiClient, ctx context.Context) {
	t.Helper()
	var joined mautrix.SyncJoinedRoom
	if err := json.Unmarshal([]byte(`{"state":{"events":[{"type":"uk.half-shot.bridge","state_key":"net.example://tg/1","event_id":"$b","origin_server_ts":1,"sender":"@bot:x","content":{"bridgebot":"@bot:x","protocol":{"id":"telegram","displayname":"Telegram","avatar_url":"mxc://x/tg"}}}]}}`), &joined); err != nil {
		t.Fatal(err)
	}
	if err := h.processSyncJoinedRoom(ctx, sendTestRoom, &joined, nil); err != nil {
		t.Fatal(err)
	}
}

func checkBridge(t *testing.T, h *HiClient, ctx context.Context) {
	t.Helper()
	room, err := h.DB.Room.Get(ctx, sendTestRoom)
	if err != nil {
		t.Fatal(err)
	}
	if room.Bridge == nil || room.Bridge.Protocol.DisplayName != "Telegram" || room.Bridge.Protocol.AvatarURL != "mxc://x/tg" {
		t.Fatalf("bridge not stored: %+v", room.Bridge)
	}
}
