// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"crychic/internal/hicli/database"
	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/id"
)

func openSearchDB(t *testing.T) (*sql.DB, *database.Database) {
	t.Helper()
	sqlDB, db := openMatrixTestDB(t, t.TempDir()+"/matrix.db")
	for _, room := range []id.RoomID{"!a:example.org", "!b:example.org"} {
		if _, err := sqlDB.Exec(`INSERT INTO room (room_id) VALUES (?)`, room); err != nil {
			t.Fatal(err)
		}
	}
	return sqlDB, db
}

func storeMessage(t *testing.T, db *database.Database, room id.RoomID, n int, body string) database.EventRowID {
	t.Helper()
	content, _ := json.Marshal(map[string]string{"msgtype": "m.text", "body": body})
	evt := &database.Event{
		RoomID:    room,
		ID:        id.EventID(fmt.Sprintf("$%d:example.org", n)),
		Sender:    "@alice:example.org",
		Type:      "m.room.message",
		Timestamp: jsontime.UM(time.UnixMilli(int64(n) * 1000)),
		Content:   content,
		Unsigned:  json.RawMessage("{}"),
	}
	rowID, err := db.Event.Upsert(context.Background(), evt)
	if err != nil {
		t.Fatal(err)
	}
	return rowID
}

func TestSearchIndex(t *testing.T) {
	ctx := context.Background()
	sqlDB, db := openSearchDB(t)

	beijing := storeMessage(t, db, "!a:example.org", 1, "我们明天去北京大学吃饭")
	english := storeMessage(t, db, "!a:example.org", 2, "plain english release notes")
	glued := storeMessage(t, db, "!b:example.org", 3, "用NSGo写的客户端")
	later := storeMessage(t, db, "!a:example.org", 4, "北京见")

	search := func(query string, room id.RoomID) []database.EventRowID {
		t.Helper()
		ids, err := searchEventRowIDs(ctx, sqlDB, query, room, 50)
		if err != nil {
			t.Fatalf("search %q: %v", query, err)
		}
		return ids
	}
	for _, tc := range []struct {
		query string
		room  id.RoomID
		want  []database.EventRowID
	}{
		{"北京", "", []database.EventRowID{later, beijing}},
		{"北京", "!b:example.org", nil},
		{"京大", "", []database.EventRowID{beijing}},
		{"饭", "", []database.EventRowID{beijing}},
		{"去北京大学", "", []database.EventRowID{beijing}},
		{"北京大学 食堂", "", nil},
		{"nsgo", "", []database.EventRowID{glued}},
		{"客户端 nsgo", "", []database.EventRowID{glued}},
		{"releases", "", []database.EventRowID{english}},
		{"foo-bar", "", nil},
	} {
		if got := search(tc.query, tc.room); !slices.Equal(got, tc.want) {
			t.Errorf("search %q in %q = %v, want %v", tc.query, tc.room, got, tc.want)
		}
	}

	if _, err := sqlDB.Exec(`DELETE FROM event WHERE rowid = ?`, later); err != nil {
		t.Fatal(err)
	}
	if got := search("北京", ""); !slices.Equal(got, []database.EventRowID{beijing}) {
		t.Errorf("after deleting, search 北京 = %v, want [%d]", got, beijing)
	}

}

func TestSearchFTSTokenizerMatchesGomuks(t *testing.T) {
	// crychic_search tokenizes words as gomuks' event_search does, so a word
	// query means the same in both.
	sqlDB, _ := openSearchDB(t)
	var gomuks, ours string
	q := `SELECT sql FROM sqlite_master WHERE name = ?`
	if err := sqlDB.QueryRow(q, "event_search").Scan(&gomuks); err != nil {
		t.Fatal(err)
	}
	if err := sqlDB.QueryRow(q, "crychic_search").Scan(&ours); err != nil {
		t.Fatal(err)
	}
	const tokenize = "tokenize='porter unicode61 remove_diacritics 2'"
	for name, s := range map[string]string{"event_search": gomuks, "crychic_search": ours} {
		if !strings.Contains(s, tokenize) {
			t.Errorf("%s is %s, want %s", name, s, tokenize)
		}
	}
}

func TestClientSchemaUpgrade(t *testing.T) {
	for _, mode := range []string{"fresh", "legacy", "missing trigger", "no index"} {
		t.Run(mode, func(t *testing.T) {
			raw, db := openSearchDB(t)
			ctx := context.Background()
			exec := func(q string) {
				t.Helper()
				if _, err := raw.Exec(q); err != nil {
					t.Fatal(err)
				}
			}
			if mode != "fresh" {
				exec("UPDATE version SET version=34")
				if err := saveURLPreviewDB(ctx, raw, "example", nil, time.UnixMilli(123)); err != nil {
					t.Fatal(err)
				}
				if mode == "legacy" {
					exec(`DROP TABLE crychic_scheduled_messages;
                    CREATE TABLE crychic_scheduled_messages (delay_id TEXT PRIMARY KEY, room_id TEXT, text TEXT, formatted INTEGER, thread_root TEXT, reply_to TEXT, reply_sender TEXT, send_at INTEGER, failed INTEGER);
                    INSERT INTO crychic_scheduled_messages VALUES ('d','!a:example.org','hello',1,'','$1:example.org','@stale:example.org',123,0)`)
				}
				if mode != "no index" {
					exec("CREATE TABLE crychic_search_version (version INTEGER NOT NULL)")
					exec("INSERT INTO crychic_search_version VALUES (1)")
				}
				if mode != "legacy" {
					exec("DROP TRIGGER crychic_search_insert")
				}
				if mode == "no index" {
					exec("DROP TRIGGER crychic_search_decrypted")
					exec("DROP TRIGGER crychic_search_delete")
					exec("DROP TABLE crychic_search")
					exec("DROP TABLE crychic_read_positions")
					exec("DROP TABLE crychic_revealed_media")
					exec("DROP TABLE crychic_scheduled_messages")
				}
				row := storeMessage(t, db, "!a:example.org", 1, "北京大学")
				if err := db.Upgrade(ctx); err != nil {
					t.Fatal(err)
				}
				if mode == "legacy" {
					msgs, err := loadScheduledDB(ctx, raw)
					if err != nil || len(msgs) != 1 || msgs[0].ReplySender != "@alice:example.org" {
						t.Fatalf("scheduled after upgrade = %+v, err = %v", msgs, err)
					}
				}
				var at int
				if err := raw.QueryRow("SELECT fetched_at FROM crychic_url_previews WHERE url='example'").Scan(&at); err != nil || at != 123 {
					t.Fatalf("preview timestamp = %d, err = %v", at, err)
				}
				ids, err := searchEventRowIDs(ctx, raw, "京大", "", 10)
				if err != nil || !slices.Equal(ids, []database.EventRowID{row}) {
					t.Fatalf("index after upgrade = %v, err = %v", ids, err)
				}
			}
			for _, name := range []string{"crychic_read_positions", "crychic_revealed_media", "crychic_url_previews", "crychic_scheduled_messages", "crychic_search", "crychic_search_insert", "crychic_search_decrypted", "crychic_search_delete"} {
				var typ string
				if err := raw.QueryRow("SELECT type FROM sqlite_master WHERE name=? AND (type='table' OR (type='trigger' AND tbl_name='event'))", name).Scan(&typ); err != nil {
					t.Errorf("%s: %v", name, err)
				}
			}
		})
	}
}
