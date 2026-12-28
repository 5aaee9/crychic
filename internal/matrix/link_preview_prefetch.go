// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"sync"
	"time"

	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

const (
	linkPreviewPrefetchWorkers = 2
	// linkPreviewPrefetchQueueMax bounds the backlog of a catch-up sync. The
	// oldest links give way, and load when their row first shows.
	linkPreviewPrefetchQueueMax = 256
	// linkPreviewPrefetchMaxRetries caps background retries per link; rows
	// still recover on mount or when the connection returns.
	linkPreviewPrefetchMaxRetries    = 1
	linkPreviewPrefetchMaxRetryDelay = 30 * time.Second
)

// linkPreviewJob is a link to preview as posted in a room. formatted is the
// message's formatted body, checked for a disguised link off the store lock.
type linkPreviewJob struct {
	room      id.RoomID
	url       string
	formatted string
	attempt   int
}

func linkPreviewJobOf(roomID id.RoomID, m *state.Message) (linkPreviewJob, bool) {
	if m == nil || m.IsRedacted || m.LinkPreview != nil || m.PreviewURL == "" || m.DecryptionError != "" {
		return linkPreviewJob{}, false
	}
	return linkPreviewJob{room: roomID, url: m.PreviewURL, formatted: m.FormattedBody}, true
}

// linkPreviewPrefetch fetches homeserver previews of links in synced
// messages, so a room opened later lays their rows out at full height
// instead of growing them under the reader.
type linkPreviewPrefetch struct {
	mu      sync.Mutex
	queue   []linkPreviewJob
	queued  map[string]bool
	workers int
	// retryable holds jobs that failed transiently, for connection recovery
	// to enqueue again without waiting for the user to reopen each room.
	retryable map[string]linkPreviewJob
	timers    map[string]*time.Timer
	// ctx ends the session's prefetching. A fetch in flight finishes on its
	// own, as one a preview card started would.
	ctx    context.Context
	cancel context.CancelFunc
	// closed rejects links between reset and the next session's database,
	// since sync events of the ending session may still arrive.
	closed bool
}

func (p *linkPreviewPrefetch) open() {
	p.mu.Lock()
	p.closed = false
	p.mu.Unlock()
}

func (p *linkPreviewPrefetch) reset() {
	p.mu.Lock()
	if p.cancel != nil {
		p.cancel()
	}
	for _, t := range p.timers {
		t.Stop()
	}
	p.queue, p.queued = nil, nil
	p.retryable, p.timers = nil, nil
	p.ctx, p.cancel = nil, nil
	p.workers = 0
	p.closed = true
	p.mu.Unlock()
}

// prefetchURLPreviews queues the links of jobs that a preview card would
// show and that are not cached yet.
func (s *Service) prefetchURLPreviews(jobs []linkPreviewJob) {
	if s.unattended {
		return
	}
	allowed := make(map[id.RoomID]bool)
	for _, j := range jobs {
		ok, seen := allowed[j.room]
		if !seen {
			ok = s.URLPreviewsAllowed(j.room)
			allowed[j.room] = ok
		}
		if !ok || Cautions(j.formatted)&CautionDisguisedLink != 0 {
			continue
		}
		if _, cached := s.linkPreviews.get(j.url); !cached {
			s.queueLinkPreview(j)
		}
	}
}

func (s *Service) queueLinkPreview(j linkPreviewJob) {
	p := &s.linkPreviews.prefetch
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.queued[j.url] {
		return
	}
	if p.queued == nil {
		p.queued = make(map[string]bool)
	}
	if len(p.queue) >= linkPreviewPrefetchQueueMax {
		delete(p.queued, p.queue[0].url)
		p.queue = p.queue[1:]
	}
	p.queued[j.url] = true
	p.queue = append(p.queue, j)
	if p.ctx == nil {
		p.ctx, p.cancel = context.WithCancel(context.Background())
	}
	if p.workers < linkPreviewPrefetchWorkers {
		p.workers++
		go s.runLinkPreviewPrefetch(p.ctx)
	}
}

func (s *Service) runLinkPreviewPrefetch(ctx context.Context) {
	for {
		j, ok := s.nextLinkPreview(ctx)
		if !ok {
			return
		}
		if _, err := s.URLPreview(ctx, j.room, j.url); err != nil {
			s.log.Debug().Err(err).Msg("Failed to prefetch link preview")
			s.scheduleLinkPreviewPrefetchRetry(ctx, j)
			continue
		}
		s.clearLinkPreviewPrefetchRetry(j.url)
	}
}

func (s *Service) clearLinkPreviewPrefetchRetry(rawURL string) {
	p := &s.linkPreviews.prefetch
	p.mu.Lock()
	delete(p.retryable, rawURL)
	if t, ok := p.timers[rawURL]; ok {
		t.Stop()
		delete(p.timers, rawURL)
	}
	p.mu.Unlock()
}

func (s *Service) scheduleLinkPreviewPrefetchRetry(ctx context.Context, j linkPreviewJob) {
	delay, ok := s.URLPreviewRetryAfter(j.url)
	if !ok {
		return
	}
	p := &s.linkPreviews.prefetch
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || ctx != p.ctx {
		return
	}
	if p.retryable == nil {
		p.retryable = make(map[string]linkPreviewJob)
	}
	if len(p.retryable) >= linkPreviewPrefetchQueueMax {
		clear(p.retryable)
	}
	p.retryable[j.url] = linkPreviewJob{room: j.room, url: j.url, formatted: j.formatted}
	if j.attempt >= linkPreviewPrefetchMaxRetries || delay > linkPreviewPrefetchMaxRetryDelay {
		return
	}
	if p.timers == nil {
		p.timers = make(map[string]*time.Timer)
	}
	if prev, exists := p.timers[j.url]; exists {
		prev.Stop()
	}
	nextJob := j
	nextJob.attempt++
	if delay < 50*time.Millisecond {
		delay = 50 * time.Millisecond
	}
	p.timers[j.url] = time.AfterFunc(delay, func() {
		s.requeueLinkPreviewTimer(ctx, nextJob)
	})
}

func (s *Service) requeueLinkPreviewTimer(ctx context.Context, j linkPreviewJob) {
	p := &s.linkPreviews.prefetch
	p.mu.Lock()
	delete(p.timers, j.url)
	if p.closed || ctx != p.ctx {
		p.mu.Unlock()
		return
	}
	p.mu.Unlock()
	if _, cached := s.linkPreviews.get(j.url); cached {
		s.clearLinkPreviewPrefetchRetry(j.url)
		return
	}
	s.queueLinkPreview(j)
}

func (s *Service) requeueFailedLinkPreviews() {
	p := &s.linkPreviews.prefetch
	p.mu.Lock()
	if p.closed || len(p.retryable) == 0 {
		p.mu.Unlock()
		return
	}
	jobs := make([]linkPreviewJob, 0, len(p.retryable))
	for _, j := range p.retryable {
		jobs = append(jobs, j)
	}
	for _, t := range p.timers {
		t.Stop()
	}
	clear(p.retryable)
	clear(p.timers)
	p.mu.Unlock()
	s.prefetchURLPreviews(jobs)
}

// nextLinkPreview pops the next link, or stops the calling worker when none
// is left or its session ended.
func (s *Service) nextLinkPreview(ctx context.Context) (linkPreviewJob, bool) {
	p := &s.linkPreviews.prefetch
	p.mu.Lock()
	defer p.mu.Unlock()
	if ctx != p.ctx {
		// reset already dropped this session's worker count.
		return linkPreviewJob{}, false
	}
	if len(p.queue) == 0 {
		p.workers--
		return linkPreviewJob{}, false
	}
	j := p.queue[0]
	p.queue = p.queue[1:]
	delete(p.queued, j.url)
	return j, true
}
