// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tidwall/gjson"
	"golang.org/x/sync/singleflight"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix/lru"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/matrix/mxlink"
	"crychic/internal/msc"
	"crychic/internal/state"
)

const (
	linkPreviewCacheMax     = 2048
	linkPreviewCacheTTL     = 7 * 24 * time.Hour
	linkPreviewMissCacheTTL = 30 * time.Minute
	linkPreviewTimeout      = 15 * time.Second
	linkPreviewMaxFailed    = 1024
)

// linkPreviewRetryBackoffs escalates waits after recoverable homeserver URL
// preview failures (network errors, timeouts, 5xx, and 429 without Retry-After).
var linkPreviewRetryBackoffs = []time.Duration{
	5 * time.Second,
	30 * time.Second,
	2 * time.Minute,
}

// ErrLinkPreviewBackoff is returned while a previously failed URL preview is
// waiting out its retry backoff.
var ErrLinkPreviewBackoff = errors.New("link preview fetch in backoff")

type cachedLinkPreview struct {
	preview   *state.LinkPreview
	expiresAt time.Time
}

type linkPreviewFailure struct {
	retryAfter time.Time
	err        error
	transient  bool
}

func (f linkPreviewFailure) error() error {
	if f.err != nil {
		return f.err
	}
	return ErrLinkPreviewBackoff
}

// linkPreviews holds the previews of links and of the images sent with them.
type linkPreviews struct {
	mu sync.Mutex
	// cache holds cachedLinkPreview{preview: nil} for URLs known to have no preview.
	cache        *lru.Cache[string, cachedLinkPreview]
	failed       map[string]linkPreviewFailure
	failAttempts map[string]int
	retryGen     atomic.Uint64
	group        singleflight.Group
	// rehosted maps server preview images to our uploads.
	rehosted *lru.Cache[rehostKey, rehostedImage]
	prefetch linkPreviewPrefetch
}

func (p *linkPreviews) cacheLocked() *lru.Cache[string, cachedLinkPreview] {
	if p.cache == nil {
		p.cache = lru.New[string, cachedLinkPreview](linkPreviewCacheMax)
	}
	return p.cache
}

func (p *linkPreviews) get(rawURL string) (*state.LinkPreview, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, ok := p.cacheLocked().Get(rawURL)
	if !ok {
		return nil, false
	}
	if !entry.expiresAt.IsZero() && !time.Now().Before(entry.expiresAt) {
		p.cacheLocked().Remove(rawURL)
		return nil, false
	}
	return entry.preview, true
}

func (p *linkPreviews) peek(rawURL string) *state.LinkPreview {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, ok := p.cacheLocked().Peek(rawURL)
	if !ok || (!entry.expiresAt.IsZero() && !time.Now().Before(entry.expiresAt)) {
		return nil
	}
	return entry.preview
}

func (p *linkPreviews) put(rawURL string, preview *state.LinkPreview) {
	p.putAt(rawURL, preview, time.Now())
}

func (p *linkPreviews) putAt(rawURL string, preview *state.LinkPreview, at time.Time) {
	ttl := linkPreviewCacheTTL
	if preview == nil {
		ttl = linkPreviewMissCacheTTL
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cacheLocked().Put(rawURL, cachedLinkPreview{preview: preview, expiresAt: at.Add(ttl)}, 0)
	delete(p.failed, rawURL)
	delete(p.failAttempts, rawURL)
}

func (p *linkPreviews) checkBackoff(rawURL string) (error, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	fail, ok := p.failed[rawURL]
	if !ok {
		return nil, false
	}
	if time.Now().Before(fail.retryAfter) {
		return fail.error(), true
	}
	delete(p.failed, rawURL)
	return nil, false
}

func linkPreviewRetryDelay(attempts int) time.Duration {
	if attempts <= 1 {
		return linkPreviewRetryBackoffs[0]
	}
	idx := attempts - 1
	if idx >= len(linkPreviewRetryBackoffs) {
		idx = len(linkPreviewRetryBackoffs) - 1
	}
	return linkPreviewRetryBackoffs[idx]
}

func parsePreviewRetryAfter(v string) (time.Duration, bool) {
	v = strings.TrimSpace(v)
	if secs, err := strconv.Atoi(v); err == nil {
		if secs <= 0 {
			return 0, false
		}
		return time.Duration(secs) * time.Second, true
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 {
			return d, true
		}
	}
	return 0, false
}

func (p *linkPreviews) recordFailure(rawURL string, err error) {
	now := time.Now()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.failed == nil {
		p.failed = make(map[string]linkPreviewFailure)
	}
	if p.failAttempts == nil {
		p.failAttempts = make(map[string]int)
	}
	if len(p.failed) >= linkPreviewMaxFailed {
		for k, v := range p.failed {
			if !now.Before(v.retryAfter) {
				delete(p.failed, k)
				delete(p.failAttempts, k)
			}
		}
		if len(p.failed) >= linkPreviewMaxFailed {
			clear(p.failed)
			clear(p.failAttempts)
		}
	}
	p.failAttempts[rawURL]++
	delay := linkPreviewRetryDelay(p.failAttempts[rawURL])
	transient := true
	var httpErr mautrix.HTTPError
	if errors.As(err, &httpErr) && httpErr.Response != nil && httpErr.Response.StatusCode == http.StatusTooManyRequests {
		transient = false
		if d, ok := parsePreviewRetryAfter(httpErr.Response.Header.Get("Retry-After")); ok {
			delay = min(max(d, 5*time.Second), 5*time.Minute)
		}
	}
	p.failed[rawURL] = linkPreviewFailure{retryAfter: now.Add(delay), err: err, transient: transient}
}

func (p *linkPreviews) retryAfter(rawURL string) (time.Duration, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	fail, ok := p.failed[rawURL]
	if !ok {
		return 0, false
	}
	return max(time.Duration(0), time.Until(fail.retryAfter)), true
}

func (p *linkPreviews) clearTransientFailures() {
	p.mu.Lock()
	for k, v := range p.failed {
		if v.transient {
			delete(p.failed, k)
			delete(p.failAttempts, k)
		}
	}
	p.mu.Unlock()
	p.retryGen.Add(1)
}

func (p *linkPreviews) rehostedImage(key rehostKey) (rehostedImage, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.rehosted == nil {
		return rehostedImage{}, false
	}
	return p.rehosted.Get(key)
}

func (p *linkPreviews) putRehosted(key rehostKey, img rehostedImage) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.rehosted == nil {
		p.rehosted = lru.New[rehostKey, rehostedImage](rehostedPreviewImagesMax)
	}
	p.rehosted.Put(key, img, 0)
}

// clear drops the previews and retry state but keeps the uploaded images.
func (p *linkPreviews) clear() {
	p.mu.Lock()
	p.cacheLocked().Clear()
	clear(p.failed)
	clear(p.failAttempts)
	p.mu.Unlock()
}

// URLPreviewsAllowed reports whether links in roomID may be sent to the
// homeserver for previews: the server offers them, the user has not turned
// them off, and encrypted rooms are opted in separately because the server
// would learn links it otherwise cannot read.
func (s *Service) URLPreviewsAllowed(roomID id.RoomID) bool {
	// An unjoined preview has no trusted local encryption state. Never
	// send its links to the server, even before the summary arrives.
	if s.store == nil {
		return false
	}
	var known, encrypted bool
	s.store.WithRLock(func(st *state.Store) {
		if r := st.TimelineRoomLocked(roomID); r != nil {
			known, encrypted = true, r.IsEncrypted
		}
	})
	if !known {
		return false
	}
	var prefs config.AccountPreferences
	if s.prefs != nil {
		prefs = s.prefs.Get()
	}
	return urlPreviewsAllowed(s.ServerCapabilities(), prefs, encrypted)
}

func urlPreviewsAllowed(caps ServerCapabilities, prefs config.AccountPreferences, encrypted bool) bool {
	if !caps.PreviewURLEnabled || prefs.DisableURLPreviews {
		return false
	}
	return !encrypted || prefs.URLPreviewsInEncrypted
}

// PeekURLPreview returns the cached homeserver preview of rawURL without
// fetching, so the timeline can reserve its height before the row mounts.
// Callers check URLPreviewsAllowed first.
func (s *Service) PeekURLPreview(rawURL string) *state.LinkPreview {
	return s.linkPreviews.peek(rawURL)
}

// URLPreviewRetryAfter reports whether rawURL's last preview failure is
// eligible for retry and how long callers should wait before trying again.
func (s *Service) URLPreviewRetryAfter(rawURL string) (time.Duration, bool) {
	if s == nil || rawURL == "" {
		return 0, false
	}
	return s.linkPreviews.retryAfter(rawURL)
}

// URLPreviewRetryGeneration increments whenever transient URL preview
// failures are cleared on connection recovery, so mounted cards retry.
func (s *Service) URLPreviewRetryGeneration() uint64 {
	if s == nil {
		return 0
	}
	return s.linkPreviews.retryGen.Load()
}

// URLPreview returns the homeserver's preview of rawURL as posted in
// roomID, or nil when the page has none or previews are not allowed there.
// Results, including misses, are cached and persisted so rows keep their
// height across restarts.
func (s *Service) URLPreview(ctx context.Context, roomID id.RoomID, rawURL string) (*state.LinkPreview, error) {
	if rawURL == "" || !s.URLPreviewsAllowed(roomID) {
		return nil, nil
	}
	if cached, ok := s.linkPreviews.get(rawURL); ok {
		return cached, nil
	}
	if err, backedOff := s.linkPreviews.checkBackoff(rawURL); backedOff {
		return nil, err
	}
	v, err, _ := s.linkPreviews.group.Do(rawURL, func() (any, error) {
		if cached, ok := s.linkPreviews.get(rawURL); ok {
			return cached, nil
		}
		if err, backedOff := s.linkPreviews.checkBackoff(rawURL); backedOff {
			return nil, err
		}
		return s.fetchURLPreview(ctx, rawURL)
	})
	if err != nil {
		return nil, err
	}
	preview, _ := v.(*state.LinkPreview)
	return preview, nil
}

func (s *Service) fetchURLPreview(ctx context.Context, rawURL string) (*state.LinkPreview, error) {
	if s.client == nil || s.client.Client == nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), linkPreviewTimeout)
	defer cancel()
	resp, err := s.client.Client.GetURLPreview(mautrix.WithMaxRetries(ctx, 0), rawURL, false)
	var preview *state.LinkPreview
	switch {
	case err == nil:
		preview = linkPreviewFromEvent(resp, rawURL)
	case !isPreviewMiss(err):
		s.linkPreviews.recordFailure(rawURL, err)
		return nil, err
	}
	now := time.Now()
	s.linkPreviews.putAt(rawURL, preview, now)
	if err := saveURLPreviewDB(ctx, s.sqlDB, rawURL, preview, now); err != nil {
		s.log.Warn().Err(err).Msg("Failed to persist link preview")
	}
	return preview, nil
}

func saveURLPreviewDB(ctx context.Context, db *sql.DB, rawURL string, p *state.LinkPreview, at time.Time) error {
	if db == nil {
		return nil
	}
	// Homeserver previews use the requested URL and never carry bundled encrypted files.
	hit := true
	if p == nil {
		hit = false
		p = &state.LinkPreview{}
	}
	_, err := db.ExecContext(ctx,
		`INSERT OR REPLACE INTO crychic_url_previews
		 (url, has_preview, title, description, site_name, image_mxc, image_mime, image_width, image_height, fetched_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rawURL, hit, p.Title, p.Description, p.SiteName, p.ImageMXC, p.ImageMime, p.ImageWidth, p.ImageHeight, at.UnixMilli(),
	)
	return err
}

// loadURLPreviewsDB drops expired rows and returns the newest ones that fit
// the memory cache, oldest first so the newest end up most recently used.
func loadURLPreviewsDB(ctx context.Context, db *sql.DB, now time.Time) ([]string, []*state.LinkPreview, error) {
	if db == nil {
		return nil, nil, nil
	}
	hitCutoff := now.Add(-linkPreviewCacheTTL).UnixMilli()
	missCutoff := now.Add(-linkPreviewMissCacheTTL).UnixMilli()
	if _, err := db.ExecContext(ctx,
		`DELETE FROM crychic_url_previews WHERE (has_preview = 1 AND fetched_at < ?) OR (has_preview = 0 AND fetched_at < ?)`,
		hitCutoff, missCutoff,
	); err != nil {
		return nil, nil, err
	}
	rows, err := db.QueryContext(ctx, `
		SELECT url, has_preview, title, description, site_name, image_mxc, image_mime, image_width, image_height FROM (
			SELECT * FROM crychic_url_previews ORDER BY fetched_at DESC LIMIT ?
		) ORDER BY fetched_at ASC`, linkPreviewCacheMax)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()
	var urls []string
	var previews []*state.LinkPreview
	for rows.Next() {
		var hit bool
		p := new(state.LinkPreview)
		if err := rows.Scan(&p.URL, &hit, &p.Title, &p.Description, &p.SiteName, &p.ImageMXC, &p.ImageMime, &p.ImageWidth, &p.ImageHeight); err != nil {
			return nil, nil, err
		}
		urls = append(urls, p.URL)
		if !hit {
			p = nil
		}
		previews = append(previews, p)
	}
	return urls, previews, rows.Err()
}

func (s *Service) loadURLPreviews(ctx context.Context) {
	urls, previews, err := loadURLPreviewsDB(ctx, s.sqlDB, time.Now())
	if err != nil {
		s.log.Warn().Err(err).Msg("Failed to load link previews")
		return
	}
	for i, u := range urls {
		if i < len(previews) {
			s.linkPreviews.put(u, previews[i])
		}
	}
}

// isPreviewMiss reports whether err is a definitive answer that rawURL has
// no preview, as opposed to a failure worth retrying: the server refused
// (MSC4452's 403), could not fetch the page, or does not implement previews.
func isPreviewMiss(err error) bool {
	if mxerr.IsEndpointUnsupported(err) {
		return true
	}
	var httpErr mautrix.HTTPError
	if !errors.As(err, &httpErr) || httpErr.Response == nil {
		return false
	}
	code := httpErr.Response.StatusCode
	return code >= 400 && code < 500 && code != http.StatusTooManyRequests
}

// parseBundledLinkPreview reads the first usable MSC4095 preview the sender
// bundled, in the stable form when there is one.
// Only http(s) matched URLs count: the card opens matched_url and shows its
// host, never og:url, so a sender cannot dress one link up as another.
func parseBundledLinkPreview(raw []byte) *state.LinkPreview {
	var list gjson.Result
	for _, key := range msc.URLPreviews.Reads() {
		if list = gjson.GetBytes(raw, gjson.Escape(key)); list.IsArray() {
			break
		}
	}
	if !list.IsArray() {
		return nil
	}
	var bundled []event.BeeperLinkPreview
	if json.Unmarshal([]byte(list.Raw), &bundled) != nil {
		return nil
	}
	for i := range bundled {
		b := &bundled[i]
		if !IsWebURL(b.MatchedURL) {
			continue
		}
		if p := LinkPreviewState(b); p != nil {
			return p
		}
	}
	return nil
}

// previewCandidateURL picks the first web link in a text message's body
// for the homeserver to preview. Matrix permalinks already render as pills.
func previewCandidateURL(msgType, body string) string {
	switch event.MessageType(msgType) {
	case event.MsgText, event.MsgNotice, event.MsgEmote:
	default:
		return ""
	}
	for _, loc := range PlainURLRe.FindAllStringIndex(body, -1) {
		raw := body[loc[0]:loc[1]]
		if u, err := url.Parse(raw); err == nil && u.Host != "" && !mxlink.IsPermalinkURL(u) {
			return raw
		}
	}
	return ""
}

// linkPreviewFromEvent keeps a preview only when it has text to show; an
// image alone does not tell the reader what the link is.
func linkPreviewFromEvent(p *event.LinkPreview, matchedURL string) *state.LinkPreview {
	if p == nil {
		return nil
	}
	title := strings.TrimSpace(p.Title)
	desc := strings.TrimSpace(p.Description)
	if title == "" && desc == "" {
		return nil
	}
	return &state.LinkPreview{
		URL:         matchedURL,
		Title:       title,
		Description: desc,
		SiteName:    strings.TrimSpace(p.SiteName),
		ImageMXC:    p.ImageURL,
		ImageMime:   p.ImageType,
		ImageWidth:  int(p.ImageWidth),
		ImageHeight: int(p.ImageHeight),
	}
}

const rehostedPreviewImagesMax = 64

type rehostKey struct {
	mxc     id.ContentURIString
	encrypt bool
}

type rehostedImage struct {
	mxc  id.ContentURIString
	file *event.EncryptedFileInfo
	mime string
	w, h int
}

// LinkPreviewState converts a bundled preview for display.
func LinkPreviewState(b *event.BeeperLinkPreview) *state.LinkPreview {
	if b == nil {
		return nil
	}
	p := linkPreviewFromEvent(&b.LinkPreview, b.MatchedURL)
	if p == nil {
		return nil
	}
	if enc := b.ImageEncryption; enc != nil && enc.URL != "" {
		p.ImageFile = enc
		p.ImageMXC = enc.URL
	}
	return p
}
