package matrix

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestMigrateSlidingCursors(t *testing.T) {
	t.Parallel()
	s := newHicliTestService(t, nil)
	ctx := t.Context()
	a := s.client.Account
	if err := s.client.DB.Account.Put(ctx, a); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.dirs.Data, "sliding_sync.json")
	for _, data := range []string{`{"pos":"first","to_device_since":"device"}`, `{"pos":"stale"}`} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if err := s.migrateSlidingCursors(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("legacy file not removed: %v", err)
		}
		stored, err := s.client.DB.Account.Get(ctx, a.UserID)
		if err != nil {
			t.Fatal(err)
		}
		if a.SlidingPos != "first" || a.SlidingToDeviceSince != "device" || stored.SlidingPos != a.SlidingPos || stored.SlidingToDeviceSince != a.SlidingToDeviceSince {
			t.Fatal("legacy cursors not migrated exactly once")
		}
	}
}
