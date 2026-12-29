// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"crychic/internal/msc"
	"encoding/json/jsontext"
	"sync"

	"context"
	"encoding/json/v2"
	"math"
	"strings"
	"time"

	"crychic/internal/hicli/database"
	"crychic/internal/matrix/mxerr"

	"maunium.net/go/mautrix/event"

	"crychic/internal/state"
)

const (
	// maxRecentEmoji is the spec's recommended maximum array length.
	maxRecentEmoji = 100
	// maxRecentEmojiTotal keeps counters below 2^53 as the schema requires.
	maxRecentEmojiTotal        = 1<<53 - 1
	defaultRecentEmojiDebounce = 2 * time.Second
)

var accountDataRecentEmoji = event.Type{Type: msc.RecentEmoji.ReadForm(), Class: event.AccountDataEventType}

// recentEmojiEntry is one schema-conforming element of recent_emoji. fields
// holds the element's full JSON object so unknown keys survive rewrites.
type recentEmojiEntry struct {
	emoji  string
	total  float64
	fields map[string]jsontext.Value
}

// recentEmojiContent is parsed m.recent_emoji content. extra holds every
// top-level key other than recent_emoji.
type recentEmojiContent struct {
	entries []recentEmojiEntry
	extra   map[string]jsontext.Value
}

// parseRecentEmoji decodes m.recent_emoji content, dropping elements that do
// not match the schema (missing or empty emoji, non-numeric, negative, or
// out-of-range totals). Entries with unrecognised emoji values are kept.
func parseRecentEmoji(raw []byte) recentEmojiContent {
	var out recentEmojiContent
	if len(raw) == 0 {
		return out
	}
	var obj map[string]jsontext.Value
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return out
	}
	var items []jsontext.Value
	if list, ok := obj["recent_emoji"]; ok {
		_ = json.Unmarshal(list, &items)
	}
	delete(obj, "recent_emoji")
	if len(obj) > 0 {
		out.extra = obj
	}
	for _, item := range items {
		var fields map[string]jsontext.Value
		if err := json.Unmarshal(item, &fields); err != nil || fields == nil {
			continue
		}
		var emoji string
		if err := json.Unmarshal(fields["emoji"], &emoji); err != nil || emoji == "" {
			continue
		}
		var total float64
		if err := json.Unmarshal(fields["total"], &total); err != nil || total < 0 || total > maxRecentEmojiTotal {
			continue
		}
		out.entries = append(out.entries, recentEmojiEntry{emoji: emoji, total: total, fields: fields})
	}
	return out
}

// withUses applies uses in order: each emoji moves (or is added) to the front
// with its counter incremented (or initialized), merging any duplicate
// entries. The result is truncated to maxRecentEmoji.
func (c recentEmojiContent) withUses(uses []string) recentEmojiContent {
	entries := append([]recentEmojiEntry(nil), c.entries...)
	for _, use := range uses {
		if use == "" {
			continue
		}
		used := recentEmojiEntry{emoji: use}
		kept := entries[:0:0]
		for _, e := range entries {
			if e.emoji != use {
				kept = append(kept, e)
				continue
			}
			if used.fields == nil {
				used.fields = e.fields
			}
			used.total += e.total
		}
		used.total = math.Min(used.total+1, maxRecentEmojiTotal)
		fields := make(map[string]jsontext.Value, len(used.fields)+2)
		for k, v := range used.fields {
			fields[k] = v
		}
		fields["emoji"], _ = json.Marshal(use)
		fields["total"], _ = json.Marshal(used.total)
		used.fields = fields
		entries = append([]recentEmojiEntry{used}, kept...)
	}
	if len(entries) > maxRecentEmoji {
		entries = entries[:maxRecentEmoji]
	}
	return recentEmojiContent{entries: entries, extra: c.extra}
}

func (c recentEmojiContent) marshal() map[string]any {
	out := make(map[string]any, len(c.extra)+1)
	for k, v := range c.extra {
		out[k] = v
	}
	list := make([]map[string]jsontext.Value, len(c.entries))
	for i, e := range c.entries {
		list[i] = e.fields
	}
	out["recent_emoji"] = list
	return out
}

// emojis returns the entries' emoji values in order without duplicates.
func (c recentEmojiContent) emojis() []string {
	out := make([]string, 0, len(c.entries))
	seen := make(map[string]struct{}, len(c.entries))
	for _, e := range c.entries {
		if _, ok := seen[e.emoji]; ok {
			continue
		}
		seen[e.emoji] = struct{}{}
		out = append(out, e.emoji)
	}
	return out
}

// recentEmoji holds the account's list and the uses not written to it yet. mu
// is taken inside the store lock when both are held.
type recentEmoji struct {
	// writeMu serializes m.recent_emoji writes.
	writeMu   sync.Mutex
	mu        sync.Mutex
	synced    recentEmojiContent
	pending   []string
	inflight  []string
	debouncer *debouncer
	debounce  time.Duration
}

// view is the synced list plus the uses the server has not confirmed.
func (r *recentEmoji) view() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	uses := append(append([]string(nil), r.inflight...), r.pending...)
	return r.synced.withUses(uses).emojis()
}

func (r *recentEmoji) setSynced(c recentEmojiContent) {
	r.mu.Lock()
	r.synced = c
	r.mu.Unlock()
}

// queue adds uses and runs flush once no more follow for a while.
func (r *recentEmoji) queue(uses []string, flush func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.debouncer == nil {
		r.debouncer = newDebouncer(&r.mu)
	}
	r.pending = append(r.pending, uses...)
	delay := r.debounce
	if delay <= 0 {
		delay = defaultRecentEmojiDebounce
	}
	r.debouncer.schedule(delay, func() any { return nil }, func(any) { flush() })
}

// take moves the queued uses in flight. confirm or requeue settles them.
func (r *recentEmoji) take() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.debouncer.cancel()
	uses := r.pending
	r.pending = nil
	r.inflight = uses
	return uses
}

func (r *recentEmoji) confirm(updated recentEmojiContent) {
	r.mu.Lock()
	r.synced = updated
	r.inflight = nil
	r.mu.Unlock()
}

func (r *recentEmoji) requeue(uses []string) {
	r.mu.Lock()
	r.pending = append(uses, r.pending...)
	r.inflight = nil
	r.mu.Unlock()
}

func (r *recentEmoji) discard() {
	r.mu.Lock()
	r.debouncer.cancel()
	r.pending = nil
	r.synced = recentEmojiContent{}
	r.mu.Unlock()
}

func (s *Service) setRecentEmojiSyncedLocked(st *state.Store, raw []byte) {
	s.recentEmoji.setSynced(parseRecentEmoji(raw))
	st.Account.RecentEmoji = s.recentEmoji.view()
	st.MarkDirtyLocked(state.DomainAccount)
}

func (s *Service) applyRecentEmojiLocked(st *state.Store, accountData map[event.Type]*database.AccountData) {
	for t, ad := range accountData {
		if t.Type != msc.RecentEmoji.ReadForm() {
			continue
		}
		var raw []byte
		if ad != nil {
			raw = ad.Content
		}
		s.setRecentEmojiSyncedLocked(st, raw)
		return
	}
}

func (s *Service) loadRecentEmoji(ctx context.Context) {
	if s.client == nil || s.client.DB == nil || s.client.Account == nil || s.client.Account.UserID == "" || s.store == nil {
		return
	}
	ad, err := s.client.DB.AccountData.GetGlobal(ctx, s.client.Account.UserID, accountDataRecentEmoji)
	if err != nil {
		s.log.Debug().Err(err).Msg("Failed to read recent emoji from local DB")
		return
	}
	var raw []byte
	if ad != nil {
		raw = ad.Content
	}
	s.store.WithTrackedLock(func(st *state.Store) { s.setRecentEmojiSyncedLocked(st, raw) })
}

// RecordEmojiUse records emoji uses (in usage order) in the account's recent
// emoji list. Uses are shown immediately and written in one coalesced update
// after a short delay or on Stop.
func (s *Service) RecordEmojiUse(emojis ...string) {
	uses := make([]string, 0, len(emojis))
	for _, e := range emojis {
		if e = strings.TrimSpace(e); e != "" {
			uses = append(uses, e)
		}
	}
	if s == nil || s.store == nil || len(uses) == 0 {
		return
	}
	s.store.WithDomainLock(state.DomainAccount, func(st *state.Store) {
		s.recentEmoji.queue(uses, func() { _ = s.FlushRecentEmoji(context.Background()) })
		st.Account.RecentEmoji = s.recentEmoji.view()
	})
	s.notify()
}

// FlushRecentEmoji writes queued emoji uses on top of the server's current
// m.recent_emoji content. Uses stay queued for the next flush on failure.
func (s *Service) FlushRecentEmoji(ctx context.Context) error {
	if s == nil {
		return nil
	}
	s.recentEmoji.writeMu.Lock()
	defer s.recentEmoji.writeMu.Unlock()

	uses := s.recentEmoji.take()
	if len(uses) == 0 {
		return nil
	}

	updated, err := s.writeRecentEmoji(ctx, uses)
	if err != nil {
		s.log.Warn().Err(err).Msg("Failed to save recent emoji")
		s.recentEmoji.requeue(uses)
		return err
	}
	s.store.WithDomainLock(state.DomainAccount, func(st *state.Store) {
		s.recentEmoji.confirm(updated)
		st.Account.RecentEmoji = s.recentEmoji.view()
	})
	s.notify()
	return nil
}

func (s *Service) writeRecentEmoji(ctx context.Context, uses []string) (recentEmojiContent, error) {
	if s.client == nil || s.client.Client == nil {
		return recentEmojiContent{}, mxerr.ErrClientUnavailable
	}
	var updated recentEmojiContent
	err := s.updateAccountData(ctx, msc.RecentEmoji.WriteForm(), func(existing jsontext.Value) (any, bool, error) {
		updated = parseRecentEmoji(existing).withUses(uses)
		return updated.marshal(), true, nil
	})
	if err != nil {
		return recentEmojiContent{}, err
	}
	return updated, nil
}

func (s *Service) flushRecentEmojiOnExit() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = s.FlushRecentEmoji(ctx)
}
