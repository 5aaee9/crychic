// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cache

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/liustack/sqlite"
	"go.mau.fi/util/dbutil"

	"crychic/internal/dbguard"
)

const (
	defaultMaxMediaAge   = 30 * 24 * time.Hour
	defaultTouchInterval = time.Hour
	// staleFileAge is how old a file in the files directory without a row
	// must be before Open deletes it, so a file another writer is about to
	// commit survives.
	staleFileAge      = time.Hour
	partialFileSuffix = ".part"
)

// Store is a bounded local SQLite cache for immutable MXC media/avatars with
// strict LRU + TTL eviction (Crychic's native equivalent of a browser media cache).
// Media too large for a blob, such as videos a player opens by path, live as
// files in a directory beside the database, under the same budget.
type Store struct {
	db       *sql.DB
	filesDir string
	maxBytes atomic.Int64
	maxAge   atomic.Int64

	closed                 atomic.Bool
	evictingMedia          atomic.Bool
	evictMediaPending      atomic.Bool
	evictMediaForce        atomic.Bool
	mediaBytesKnown        atomic.Bool
	approxMediaBytes       atomic.Int64
	lastTTLCheckMs         atomic.Int64
	evictingTranslations   atomic.Bool
	evictingTranscriptions atomic.Bool
	asyncMu                sync.Mutex
	wg                     sync.WaitGroup
}

// Stats summarizes current disk media cache usage.
type Stats struct {
	MediaCount int64
	MediaBytes int64
}

var cacheUpgrades = dbutil.BuildUpgradeTable().
	With(dbutil.WrapUpgrade(0, 1, 1, "Create cache tables", dbutil.TxnModeOn, upgradeCacheV1)).
	With(dbutil.WrapUpgrade(1, 2, 2, "Create transcription cache table", dbutil.TxnModeOn, upgradeCacheV2)).
	Finish()

// CheckFile verifies that the cache database at path is not newer than this build supports.
func CheckFile(ctx context.Context, path string) error {
	return CheckFileWithKey(ctx, path, nil)
}

func CheckFileWithKey(ctx context.Context, path string, key []byte) error {
	return dbguard.CheckFileWithKey(ctx, path, key, dbguard.TableCheck{Table: "version", MaxSupported: len(cacheUpgrades)})
}

// CheckFileCurrent is CheckFileWithKey that also refuses a cache opening it
// would upgrade, with dbguard.ErrUpgradePending.
func CheckFileCurrent(ctx context.Context, path string, key []byte) error {
	return dbguard.CheckFileCurrent(ctx, path, key, dbguard.TableCheck{Table: "version", MaxSupported: len(cacheUpgrades)})
}

// Open initializes or opens the media cache database at path, holding
// at most maxBytes of media, or any amount when maxBytes is 0. Media files
// live in the "media" directory beside it.
func Open(path string, maxBytes int64) (*Store, error) {
	return OpenWithKey(path, maxBytes, nil)
}

// OpenWithKey uses a nil key for a plaintext cache.
func OpenWithKey(path string, maxBytes int64, key []byte) (*Store, error) {
	if err := CheckFileWithKey(context.Background(), path, key); err != nil {
		return nil, err
	}
	dsn := dbguard.FileURI(path, "_pragma=synchronous(NORMAL)&_pragma=temp_store(MEMORY)&_pragma=journal_size_limit(67108864)")
	var db *sql.DB
	var err error
	if key == nil {
		db, err = sqlite.Open(dsn)
	} else {
		db, err = sqlite.OpenEncrypted(dsn, key)
	}
	if err != nil {
		return nil, fmt.Errorf("open cache db: %w", err)
	}
	// Bound open SQLite connections so bursty sticker/thumbnail scrolling
	// does not spin up a dozen connections each holding its own page cache.
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(2)

	s := &Store{
		db:       db,
		filesDir: filepath.Join(filepath.Dir(path), "media"),
	}
	s.maxBytes.Store(maxBytes)
	s.maxAge.Store(int64(defaultMaxMediaAge))
	if err := s.migrate(context.Background(), path); err != nil {
		_ = db.Close()
		return nil, err
	}
	s.runAsync(s.removeStaleFiles)
	return s, nil
}

// SetMaxBytes updates the global media cache byte limit, 0 for none, and schedules LRU eviction if over budget.
func (s *Store) SetMaxBytes(maxBytes int64) {
	if s == nil {
		return
	}
	s.maxBytes.Store(maxBytes)
	s.evictMediaForce.Store(true)
	s.scheduleMediaEviction()
}

// MaxBytes returns the media cache byte limit, 0 when there is none.
func (s *Store) MaxBytes() int64 {
	if s == nil {
		return 0
	}
	return s.maxBytes.Load()
}

// SetMaxAge updates the media cache retention duration, <= 0 for none, and
// schedules eviction of entries past the new deadline.
func (s *Store) SetMaxAge(maxAge time.Duration) {
	if s == nil {
		return
	}
	if maxAge < 0 {
		maxAge = 0
	}
	s.maxAge.Store(int64(maxAge))
	s.evictMediaForce.Store(true)
	s.scheduleMediaEviction()
}

// MaxAge returns the media cache retention duration, 0 when entries never expire.
func (s *Store) MaxAge() time.Duration {
	if s == nil {
		return 0
	}
	return time.Duration(s.maxAge.Load())
}

// Fits reports whether media of size bytes fits under the byte limit.
func (s *Store) Fits(size int64) bool {
	limit := s.maxBytes.Load()
	return limit == 0 || size <= limit
}

func upgradeCacheV1(ctx context.Context, db *dbutil.Database) error {
	const schema = `
		CREATE TABLE IF NOT EXISTS media_cache (
			key         TEXT PRIMARY KEY,
			mime_type   TEXT NOT NULL,
			data        BLOB NOT NULL,
			size_bytes  INTEGER NOT NULL,
			accessed_at INTEGER NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_media_cache_accessed ON media_cache(accessed_at);
		CREATE TABLE IF NOT EXISTS media_files (
			key         TEXT PRIMARY KEY,
			name        TEXT NOT NULL,
			size_bytes  INTEGER NOT NULL,
			accessed_at INTEGER NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_media_files_accessed ON media_files(accessed_at);
		CREATE TABLE IF NOT EXISTS translation_cache (
			key         TEXT PRIMARY KEY,
			room_id     TEXT NOT NULL,
			event_id    TEXT NOT NULL,
			payload     BLOB NOT NULL,
			expires_at  INTEGER NOT NULL,
			accessed_at INTEGER NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_translation_cache_message ON translation_cache(room_id, event_id);
		CREATE INDEX IF NOT EXISTS idx_translation_cache_accessed ON translation_cache(accessed_at);
		CREATE INDEX IF NOT EXISTS idx_translation_cache_expires ON translation_cache(expires_at);
	`
	_, err := db.Exec(ctx, schema)
	return err
}

func upgradeCacheV2(ctx context.Context, db *dbutil.Database) error {
	const schema = `
		CREATE TABLE IF NOT EXISTS transcription_cache (
			key         TEXT PRIMARY KEY,
			room_id     TEXT NOT NULL,
			event_id    TEXT NOT NULL,
			payload     BLOB NOT NULL,
			expires_at  INTEGER NOT NULL,
			accessed_at INTEGER NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_transcription_cache_message ON transcription_cache(room_id, event_id);
		CREATE INDEX IF NOT EXISTS idx_transcription_cache_accessed ON transcription_cache(accessed_at);
		CREATE INDEX IF NOT EXISTS idx_transcription_cache_expires ON transcription_cache(expires_at);
	`
	_, err := db.Exec(ctx, schema)
	return err
}

func (s *Store) migrate(ctx context.Context, path string) error {
	if err := dbguard.CheckDB(ctx, s.db, path, dbguard.TableCheck{Table: "version", MaxSupported: len(cacheUpgrades)}); err != nil {
		return err
	}
	raw, err := dbutil.NewWithDB(s.db, "sqlite3")
	if err != nil {
		return fmt.Errorf("wrap cache db: %w", err)
	}
	raw.UpgradeTable = cacheUpgrades
	if err := raw.Upgrade(ctx); err != nil {
		return fmt.Errorf("upgrade cache db: %w", err)
	}
	return nil
}

// Close waits for background maintenance tasks and closes the underlying cache database.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	s.asyncMu.Lock()
	s.closed.Store(true)
	s.asyncMu.Unlock()
	s.wg.Wait()
	return s.db.Close()
}

// GetMedia retrieves a cached media blob and throttles LRU access timestamp updates.
func (s *Store) GetMedia(ctx context.Context, key string) (data []byte, mimeType string, ok bool, err error) {
	if s == nil || s.db == nil || s.closed.Load() {
		return nil, "", false, nil
	}
	var accessedAt int64
	err = s.db.QueryRowContext(
		ctx,
		`SELECT data, mime_type, accessed_at FROM media_cache WHERE key = ?`,
		key,
	).Scan(&data, &mimeType, &accessedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", false, nil
	}
	if err != nil {
		return nil, "", false, err
	}

	now := time.Now().UnixMilli()
	if maxAge := s.MaxAge(); maxAge > 0 && now-accessedAt > maxAge.Milliseconds() {
		s.runAsync(func() {
			_, _ = s.db.ExecContext(context.Background(), `DELETE FROM media_cache WHERE key = ?`, key)
		})
		return nil, "", false, nil
	}

	// Throttle LRU timestamp writes to avoid write amplification during scrolling.
	if now-accessedAt > defaultTouchInterval.Milliseconds() {
		s.runAsync(func() {
			_, _ = s.db.ExecContext(context.Background(), `UPDATE media_cache SET accessed_at = ? WHERE key = ?`, now, key)
		})
	}
	return data, mimeType, true, nil
}

// PutMedia inserts or updates a media blob and triggers coalesced LRU + TTL eviction when over budget.
func (s *Store) PutMedia(ctx context.Context, key, mimeType string, data []byte) error {
	if s == nil || s.db == nil || len(data) == 0 || s.closed.Load() {
		return nil
	}
	if !s.Fits(int64(len(data))) {
		return nil
	}
	now := time.Now().UnixMilli()
	_, err := s.db.ExecContext(
		ctx,
		`INSERT INTO media_cache (key, mime_type, data, size_bytes, accessed_at)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(key) DO UPDATE SET
		   mime_type = excluded.mime_type,
		   data = excluded.data,
		   size_bytes = excluded.size_bytes,
		   accessed_at = excluded.accessed_at`,
		key, mimeType, data, len(data), now,
	)
	if err != nil {
		return err
	}
	s.noteMediaWritten(int64(len(data)))
	return nil
}

func (s *Store) scheduleMediaEviction() {
	if s.closed.Load() {
		return
	}
	s.evictMediaPending.Store(true)
	if !s.evictingMedia.CompareAndSwap(false, true) {
		return
	}
	s.runAsync(func() {
		for {
			s.evictMediaPending.Store(false)
			if !s.closed.Load() {
				s.evictMediaIfNeeded()
			}
			s.evictingMedia.Store(false)
			if s.closed.Load() || !s.evictMediaPending.Load() || !s.evictingMedia.CompareAndSwap(false, true) {
				return
			}
		}
	})
}

const mediaTTLCheckInterval = time.Minute

func (s *Store) noteMediaWritten(size int64) {
	total := s.approxMediaBytes.Add(size)
	if !s.mediaBytesKnown.Load() {
		s.scheduleMediaEviction()
		return
	}
	if capBytes := s.maxBytes.Load(); capBytes > 0 && total > capBytes {
		s.scheduleMediaEviction()
		return
	}
	if maxAge := s.MaxAge(); maxAge > 0 {
		interval := min(mediaTTLCheckInterval, maxAge)
		now := time.Now().UnixMilli()
		if now-s.lastTTLCheckMs.Load() >= interval.Milliseconds() {
			s.scheduleMediaEviction()
		}
	}
}

func (s *Store) evictMediaIfNeeded() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	forced := s.evictMediaForce.Swap(false)
	now := time.Now()
	if maxAge := s.MaxAge(); maxAge > 0 {
		interval := min(mediaTTLCheckInterval, maxAge)
		nowMs := now.UnixMilli()
		if forced || nowMs-s.lastTTLCheckMs.Load() >= interval.Milliseconds() {
			s.lastTTLCheckMs.Store(nowMs)
			cutoff := now.Add(-maxAge).UnixMilli()
			_, _ = s.db.ExecContext(ctx, `DELETE FROM media_cache WHERE accessed_at < ?`, cutoff)
			if names, err := s.deleteFileRows(ctx, `SELECT name FROM media_files WHERE accessed_at < ?`, `DELETE FROM media_files WHERE accessed_at < ?`, cutoff); err == nil {
				s.removeFiles(names)
			}
		}
	}

	st, err := s.Stats(ctx)
	if err != nil {
		return
	}
	s.approxMediaBytes.Store(st.MediaBytes)
	s.mediaBytesKnown.Store(true)

	capBytes := s.maxBytes.Load()
	if s.Fits(st.MediaBytes) {
		return
	}
	excess := st.MediaBytes - capBytes*8/10
	blobKeys, fileKeys, names, reclaimed := s.collectEvictTargets(ctx, excess)
	if len(blobKeys) == 0 && len(fileKeys) == 0 {
		return
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	for _, key := range blobKeys {
		_, _ = tx.ExecContext(ctx, `DELETE FROM media_cache WHERE key = ?`, key)
	}
	for _, key := range fileKeys {
		_, _ = tx.ExecContext(ctx, `DELETE FROM media_files WHERE key = ?`, key)
	}
	if tx.Commit() == nil {
		s.removeFiles(names)
		s.approxMediaBytes.Store(max(0, st.MediaBytes-reclaimed))
	}
}

type evictCandidate struct {
	key        string
	name       string
	size       int64
	accessedAt int64
}

// collectEvictTargets merges media_cache and media_files in accessed_at order
// and stops once excess bytes are covered. Reading length(data) from the record
// header with idx_media_cache_accessed avoids walking blob overflow pages.
func (s *Store) collectEvictTargets(ctx context.Context, excess int64) (blobKeys, fileKeys, names []string, reclaimed int64) {
	if excess <= 0 {
		return nil, nil, nil, 0
	}
	blobRows, err := s.db.QueryContext(ctx, `SELECT key, length(data), accessed_at FROM media_cache ORDER BY accessed_at ASC`)
	if err != nil {
		return nil, nil, nil, 0
	}
	defer func() { _ = blobRows.Close() }()

	fileRows, err := s.db.QueryContext(ctx, `SELECT key, name, size_bytes, accessed_at FROM media_files ORDER BY accessed_at ASC`)
	if err != nil {
		return nil, nil, nil, 0
	}
	defer func() { _ = fileRows.Close() }()

	nextBlob := func() (evictCandidate, bool) {
		for blobRows.Next() {
			var c evictCandidate
			if blobRows.Scan(&c.key, &c.size, &c.accessedAt) == nil {
				return c, true
			}
		}
		return evictCandidate{}, false
	}
	nextFile := func() (evictCandidate, bool) {
		for fileRows.Next() {
			var c evictCandidate
			if fileRows.Scan(&c.key, &c.name, &c.size, &c.accessedAt) == nil {
				return c, true
			}
		}
		return evictCandidate{}, false
	}

	blobCur, hasBlob := nextBlob()
	fileCur, hasFile := nextFile()
	for reclaimed < excess && (hasBlob || hasFile) {
		takeBlob := hasBlob && (!hasFile || blobCur.accessedAt < fileCur.accessedAt ||
			(blobCur.accessedAt == fileCur.accessedAt && blobCur.key <= fileCur.key))
		if takeBlob {
			blobKeys = append(blobKeys, blobCur.key)
			reclaimed += blobCur.size
			blobCur, hasBlob = nextBlob()
		} else {
			fileKeys = append(fileKeys, fileCur.key)
			names = append(names, fileCur.name)
			reclaimed += fileCur.size
			fileCur, hasFile = nextFile()
		}
	}
	return blobKeys, fileKeys, names, reclaimed
}

// PoolStats returns the connection pool statistics of the cache database.
func (s *Store) PoolStats() sql.DBStats {
	return s.db.Stats()
}

// Stats returns current disk media cache count and total size in bytes.
// length(data) is read from each SQLite record header so measuring media_cache
// never walks blob overflow pages (size_bytes sits after data).
func (s *Store) Stats(ctx context.Context) (Stats, error) {
	if s == nil || s.db == nil {
		return Stats{}, nil
	}
	var st Stats
	err := s.db.QueryRowContext(
		ctx,
		`SELECT
			(SELECT COUNT(*) FROM media_cache) + (SELECT COUNT(*) FROM media_files),
			(SELECT COALESCE(SUM(length(data)), 0) FROM media_cache) + (SELECT COALESCE(SUM(size_bytes), 0) FROM media_files)`,
	).Scan(&st.MediaCount, &st.MediaBytes)
	return st, err
}

// ClearMedia removes all cached media blobs and files.
func (s *Store) ClearMedia(ctx context.Context) error {
	if s == nil || s.db == nil {
		return nil
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM media_cache`); err != nil {
		return err
	}
	names, err := s.deleteFileRows(ctx, `SELECT name FROM media_files`, `DELETE FROM media_files`)
	if err != nil {
		return err
	}
	s.removeFiles(names)
	s.approxMediaBytes.Store(0)
	s.mediaBytesKnown.Store(true)
	return nil
}

// MediaEntry is one cached media item, without its bytes.
type MediaEntry struct {
	Key string
	// MIME is the blob's MIME type; files keep none.
	MIME string
	// File reports whether the item is a file rather than a blob, and
	// Name is then the file's name, whose extension tells its format.
	File  bool
	Name  string
	Bytes int64
}

// MediaEntries lists every cached blob and file.
func (s *Store) MediaEntries(ctx context.Context) ([]MediaEntry, error) {
	if s == nil || s.db == nil || s.closed.Load() {
		return nil, nil
	}
	// length(data) reads the size from the record header, where size_bytes,
	// stored after the blob, makes SQLite walk the blob's overflow pages.
	rows, err := s.db.QueryContext(ctx, `
		SELECT 0, key, mime_type, '', length(data) FROM media_cache
		UNION ALL
		SELECT 1, key, '', name, size_bytes FROM media_files`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var entries []MediaEntry
	for rows.Next() {
		var e MediaEntry
		if err := rows.Scan(&e.File, &e.Key, &e.MIME, &e.Name, &e.Bytes); err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

// DeleteMedia removes the blobs and files cached under keys and returns
// how many bytes that freed.
func (s *Store) DeleteMedia(ctx context.Context, keys []string) (int64, error) {
	if s == nil || s.db == nil || s.closed.Load() || len(keys) == 0 {
		return 0, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var freed int64
	var names []string
	const chunk = 500
	for part := range slices.Chunk(keys, chunk) {
		in := strings.TrimSuffix(strings.Repeat("?,", len(part)), ",")
		args := make([]any, len(part))
		for i, k := range part {
			args[i] = k
		}
		var blobBytes int64
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(length(data)), 0) FROM media_cache WHERE key IN (`+in+`)`, args...).Scan(&blobBytes); err != nil {
			return 0, err
		}
		freed += blobBytes
		rows, err := tx.QueryContext(ctx, `SELECT name, size_bytes FROM media_files WHERE key IN (`+in+`)`, args...)
		if err != nil {
			return 0, err
		}
		for rows.Next() {
			var name string
			var size int64
			if rows.Scan(&name, &size) == nil {
				names = append(names, name)
				freed += size
			}
		}
		_ = rows.Close()
		if _, err := tx.ExecContext(ctx, `DELETE FROM media_cache WHERE key IN (`+in+`)`, args...); err != nil {
			return 0, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM media_files WHERE key IN (`+in+`)`, args...); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	s.removeFiles(names)
	if freed > 0 {
		for {
			cur := s.approxMediaBytes.Load()
			next := max(0, cur-freed)
			if s.approxMediaBytes.CompareAndSwap(cur, next) {
				break
			}
		}
	}
	return freed, nil
}

// MediaFile returns the path of the file cached under key, if any.
func (s *Store) MediaFile(ctx context.Context, key string) (path string, ok bool, err error) {
	if s == nil || s.db == nil || s.closed.Load() {
		return "", false, nil
	}
	var name string
	var accessedAt int64
	err = s.db.QueryRowContext(ctx, `SELECT name, accessed_at FROM media_files WHERE key = ?`, key).Scan(&name, &accessedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	path = filepath.Join(s.filesDir, name)
	now := time.Now().UnixMilli()
	_, statErr := os.Stat(path)
	if maxAge := s.MaxAge(); statErr != nil || (maxAge > 0 && now-accessedAt > maxAge.Milliseconds()) {
		s.runAsync(func() {
			_, _ = s.db.ExecContext(context.Background(), `DELETE FROM media_files WHERE key = ? AND name = ?`, key, name)
			s.removeFiles([]string{name})
		})
		return "", false, nil //nolint:nilerr // Missing or unreadable file on disk is a cache miss.
	}
	if now-accessedAt > defaultTouchInterval.Milliseconds() {
		s.runAsync(func() {
			_, _ = s.db.ExecContext(context.Background(), `UPDATE media_files SET accessed_at = ? WHERE key = ?`, now, key)
		})
	}
	return path, true, nil
}

// CreateMediaFile opens a new file to write media into, for PutMediaFile to
// commit under a key. A caller that does not commit it removes it.
func (s *Store) CreateMediaFile() (*os.File, error) {
	if s == nil || s.db == nil || s.closed.Load() {
		return nil, errors.New("media cache is closed")
	}
	if err := os.MkdirAll(s.filesDir, 0o700); err != nil {
		return nil, fmt.Errorf("create media files directory: %w", err)
	}
	return os.CreateTemp(s.filesDir, "*"+partialFileSuffix)
}

// PutMediaFile moves the closed file at tmp, made by CreateMediaFile, into
// the cache under key and returns its new path. ext, such as ".mp4", ends
// the file's name, since players tell formats apart by it.
func (s *Store) PutMediaFile(ctx context.Context, key, ext, tmp string) (string, error) {
	if s == nil || s.db == nil || s.closed.Load() {
		return "", errors.New("media cache is closed")
	}
	if filepath.Dir(tmp) != s.filesDir {
		return "", fmt.Errorf("media file %q is outside the cache", tmp)
	}
	info, err := os.Stat(tmp)
	if err != nil {
		return "", err
	}
	if !s.Fits(info.Size()) {
		return "", fmt.Errorf("media file of %d bytes exceeds the cache budget", info.Size())
	}
	sum := sha256.Sum256([]byte(key))
	name := hex.EncodeToString(sum[:]) + mediaFileExt(ext)
	path := filepath.Join(s.filesDir, name)
	if err := os.Rename(tmp, path); err != nil {
		return "", err
	}
	_, err = s.db.ExecContext(
		ctx,
		`INSERT INTO media_files (key, name, size_bytes, accessed_at)
		 VALUES (?, ?, ?, ?)
		 ON CONFLICT(key) DO UPDATE SET
		   name = excluded.name,
		   size_bytes = excluded.size_bytes,
		   accessed_at = excluded.accessed_at`,
		key, name, info.Size(), time.Now().UnixMilli(),
	)
	if err != nil {
		_ = os.Remove(path)
		return "", err
	}
	s.noteMediaWritten(info.Size())
	return path, nil
}

// mediaFileExt keeps ext when it is a plain extension, as a file name from
// an event may carry anything.
func mediaFileExt(ext string) string {
	ext = strings.ToLower(ext)
	if len(ext) < 2 || len(ext) > 16 || ext[0] != '.' {
		return ""
	}
	for _, c := range ext[1:] {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return ""
		}
	}
	return ext
}

// deleteFileRows deletes the media_files rows del matches and returns the
// names query, run with the same args, found for them.
func (s *Store) deleteFileRows(ctx context.Context, query, del string, args ...any) ([]string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	var names []string
	for rows.Next() {
		var name string
		if rows.Scan(&name) == nil {
			names = append(names, name)
		}
	}
	_ = rows.Close()
	if _, err := tx.ExecContext(ctx, del, args...); err != nil {
		return nil, err
	}
	return names, tx.Commit()
}

// removeFiles deletes cached files. A file a player still holds open may
// fail to go on Windows; removeStaleFiles collects it on a later start.
func (s *Store) removeFiles(names []string) {
	for _, name := range names {
		_ = os.Remove(filepath.Join(s.filesDir, name))
	}
}

// removeStaleFiles deletes files that no row names, left by a crash, a
// failed removal or an interrupted download.
func (s *Store) removeStaleFiles() {
	entries, err := os.ReadDir(s.filesDir)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rows, err := s.db.QueryContext(ctx, `SELECT name FROM media_files`)
	if err != nil {
		return
	}
	known := make(map[string]bool)
	for rows.Next() {
		var name string
		if rows.Scan(&name) == nil {
			known[name] = true
		}
	}
	_ = rows.Close()
	cutoff := time.Now().Add(-staleFileAge)
	for _, e := range entries {
		if known[e.Name()] {
			continue
		}
		if info, err := e.Info(); err == nil && info.ModTime().Before(cutoff) {
			_ = os.RemoveAll(filepath.Join(s.filesDir, e.Name()))
		}
	}
}

func (s *Store) runAsync(fn func()) {
	s.asyncMu.Lock()
	defer s.asyncMu.Unlock()
	if s.closed.Load() {
		return
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		if s.closed.Load() {
			return
		}
		fn()
	}()
}
