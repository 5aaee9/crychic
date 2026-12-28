// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package media

import (
	"context"
	"errors"
	"image"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"maunium.net/go/mautrix"

	"crychic/internal/mediacodec"

	"golang.org/x/sync/singleflight"

	"crychic/internal/cache"
	"crychic/internal/netfault"
	"crychic/internal/netproxy"
)

const (
	maxAvatarDownloadBytes     = 4 * 1024 * 1024   // 4 MiB safety cap per avatar download
	MaxImageDownloadBytes      = 16 * 1024 * 1024  // 16 MiB safety cap per inline image download
	maxAnimatedImageBytes      = 4 * 1024 * 1024   // 4 MiB cap for in-memory animated GIF/WebP playback
	maxViewerAnimatedBytes     = 16 * 1024 * 1024  // 16 MiB cap for the one animation the image viewer plays
	maxAttachmentDownloadBytes = 64 * 1024 * 1024  // 64 MiB safety cap per file attachment download
	maxAttachmentCacheBytes    = 16 * 1024 * 1024  // Only cache attachments <= 16 MiB in cache.db
	maxMemoryItems             = 2048              // L1 media entry cap, until preferences set it
	maxMemoryBytes             = 128 * 1024 * 1024 // L1 media byte cap (128 MiB), until preferences set it
	maxFailedEntries           = 1024              // Bounded negative cache cap
	maxConcurrentFetches       = 8
	// largeDecodePixels is the area from which decodes take turns, so a
	// few large pictures cannot hold several such buffers at once.
	largeDecodePixels = 4096 * 4096

	thumbnailAttemptTimeout = 10 * time.Second

	transientBackoff = 2 * time.Minute
	permanentBackoff = 15 * time.Minute
)

// transientRetryBackoffs escalates the wait after recoverable media fetch
// failures (connection errors, timeouts, 5xx, and 429 without Retry-After).
var transientRetryBackoffs = []time.Duration{
	2 * time.Second,
	8 * time.Second,
	30 * time.Second,
	transientBackoff,
}

// Image is media ready to show: the bytes of an animated GIF, WebP or
// APNG for native playback, the source of an SVG document for the UI to
// draw as vectors, the bytes of a still picture, which the UI decodes at
// the size it shows it, or, for a use that needs them, its RGBA pixels.
// An animation decoded for a use that needs pixels holds both its bytes,
// to play, and its first frame.
type Image struct {
	Animated []byte
	SVG      []byte
	Still    []byte
	RGBA     *image.RGBA
}

// memBytes is what mi holds in memory, counted against the L1 byte budget.
func (mi *Image) memBytes() int64 {
	if mi == nil {
		return 0
	}
	n := int64(len(mi.Animated) + len(mi.SVG) + len(mi.Still))
	if mi.RGBA != nil {
		n += int64(len(mi.RGBA.Pix))
	}
	return n
}

type failedFetch struct {
	retryAfter time.Time
	err        error
	// transient is set when the failure may pass once the connection returns
	// (connection errors and 5xx server errors).
	transient bool
	// retryable allows bounded automatic UI retry once retryAfter expires.
	retryable bool
}

// Manager fetches and caches MXC avatars and inline images in a strictly
// bounded O(1) LRU (L1 memory): still and animated pictures as their encoded
// bytes, which the UI decodes, SVG as documents, and pixels only for the uses
// that need them. It is backed by compressed bytes in the local disk cache
// (L2) and Matrix homeserver media (L3), with single-flight deduplication,
// E2EE decryption, HTTP Cache-Control awareness, and bounded negative
// caching.
type Manager struct {
	client      Session
	cache       *cache.Store
	proxy       *netproxy.Router
	httpClient  *http.Client
	imageClient *http.Client
	// fileClient downloads files of any length, bounded by the caller's
	// context rather than a total timeout.
	fileClient *http.Client
	// publicClient fetches public non-Matrix assets (such as About page
	// avatars) using public-IP checks and the configured proxy.
	publicClient *http.Client
	sem          chan struct{}
	decodeSem    chan struct{}
	// largeDecodeSem admits one decode of largeDecodePixels or more.
	largeDecodeSem chan struct{}

	mu sync.Mutex
	// mem is L1: media in memory, least recently used first out.
	mem memPool
	// group deduplicates concurrent fetches of the same key.
	group singleflight.Group

	uploadSizeLimit atomic.Int64
	// keepSentCopies keeps uploaded files in the media cache.
	keepSentCopies atomic.Bool
	// retryGen increments when failures are cleared so mounted UI media
	// handles that failed earlier know to re-fetch.
	retryGen atomic.Uint64
	onRetry  func()
	// rangeSupport holds, per homeserver URL, whether it answers byte
	// range requests (servesRanges).
	rangeSupport sync.Map
	failed       map[string]failedFetch
	failAttempts map[string]int
	extAttempts  map[string]int
	// watchers hears the download progress of each in-flight key.
	watchers map[string][]*progressWatcher
	// partials holds, by FileKey, attachment downloads that stopped
	// partway, for the next download of the same attachment to resume.
	partials map[string]partialDownload
}

// progressWatcher is one caller waiting on a shared fetch.
type progressWatcher struct{ fn func(done, total int64) }

// New creates a Manager with bounded L1/L2 caches.
func New(client Session, cacheStore *cache.Store) *Manager {
	return NewWithRouter(client, cacheStore, netproxy.Default())
}

func NewWithRouter(client Session, cacheStore *cache.Store, r *netproxy.Router) *Manager {
	if r == nil {
		r = netproxy.Default()
	}
	m := &Manager{
		client: client,
		cache:  cacheStore,
		proxy:  r,
		httpClient: &http.Client{
			Timeout: 6 * time.Second,
		},
		imageClient: &http.Client{
			Timeout: 20 * time.Second,
		},
		fileClient:     newFileClient(),
		sem:            make(chan struct{}, maxConcurrentFetches),
		decodeSem:      make(chan struct{}, 4),
		largeDecodeSem: make(chan struct{}, 1),
		mem:            newMemPool(maxMemoryItems, maxMemoryBytes),
		failed:         make(map[string]failedFetch),
		failAttempts:   make(map[string]int),
		extAttempts:    make(map[string]int),
		watchers:       make(map[string][]*progressWatcher),
	}
	for _, c := range []*http.Client{m.httpClient, m.imageClient, m.fileClient} {
		netproxy.BindClientProxy(c, r.Proxy)
		netfault.WrapClient(c)
	}
	m.publicClient = netproxy.NewPublicHTTPClient(r)
	m.publicClient.Timeout = 10 * time.Second
	return m
}

func (m *Manager) Clients() []*http.Client {
	return []*http.Client{m.httpClient, m.imageClient, m.fileClient, m.publicClient}
}

// Session is the narrow slice of the authenticated Matrix session that
// Manager needs: the current homeserver base URL and access token for
// media downloads, and media upload. The token rotates at runtime, so
// Session must query it live rather than snapshot it at construction.
type Session interface {
	Session() (baseURL, token string, ok bool)
	UploadMedia(ctx context.Context, req *mautrix.ReqUploadMedia) (*mautrix.RespMediaUpload, error)
}

type staticSession struct{ baseURL, token string }

func (s staticSession) Session() (string, string, bool) {
	return s.baseURL, s.token, s.baseURL != "" && s.token != ""
}

func (staticSession) UploadMedia(context.Context, *mautrix.ReqUploadMedia) (*mautrix.RespMediaUpload, error) {
	return nil, errors.New("uploads unavailable")
}

// ReadOnlySession returns a Session backed by a fixed homeserver URL and token.
func ReadOnlySession(baseURL, token string) Session {
	return staticSession{baseURL: baseURL, token: token}
}

// TokenRefresher is optionally implemented by Session when access tokens can
// be refreshed after an HTTP 401 response (such as OAuth 2.0 refresh tokens).
type TokenRefresher interface {
	RefreshToken(ctx context.Context, failedToken string) (newToken string, ok bool)
}

func (m *Manager) refreshToken(ctx context.Context, failedToken string) (string, bool) {
	if m == nil || m.client == nil {
		return "", false
	}
	r, ok := m.client.(TokenRefresher)
	if !ok {
		return "", false
	}
	return r.RefreshToken(ctx, failedToken)
}

// RetryGeneration increments whenever failures are cleared (connection
// recovery or an original download succeeding), so mounted UI media views
// can retry failed loads.
func (m *Manager) RetryGeneration() uint64 {
	if m == nil {
		return 0
	}
	return m.retryGen.Load()
}

// SetOnRetryAvailable registers a callback invoked whenever RetryGeneration
// advances, so the UI notices cleared failures without waiting for a sync.
func (m *Manager) SetOnRetryAvailable(fn func()) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.onRetry = fn
	m.mu.Unlock()
}

func (m *Manager) bumpRetryGen() {
	m.retryGen.Add(1)
	m.mu.Lock()
	fn := m.onRetry
	m.mu.Unlock()
	if fn != nil {
		fn()
	}
}

var (
	ErrMediaTooLarge = errors.New("file is larger than the media cache allows")
	ErrImageTooLarge = mediacodec.ErrImageTooLarge
	ErrMediaBackoff  = errors.New("media fetch in backoff")
)
