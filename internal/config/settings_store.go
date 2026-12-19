// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"sync"
)

// SettingSource says where a setting's value comes from.
type SettingSource uint8

const (
	// SourceDefault is a setting nobody changed.
	SourceDefault SettingSource = iota
	// SourceStored is a value saved in the settings database.
	SourceStored
	// SourceOverride is a value settings.json sets; it cannot be changed here.
	SourceOverride
)

// layeredStore owns live preferences of type T built from three layers:
// the defaults, the values saved in the settings database, and the values
// settings.json overrides. Changes go to the database layer only, so an
// override never ends up saved.
type layeredStore[T any] struct {
	db       *SettingsDB
	scope    string
	settings []Setting
	defaults func() T
	clone    func(T) T

	mu             sync.RWMutex
	prefs          T
	rows           map[string]jsontext.Value
	entries        map[string]map[string]jsontext.Value
	overrides      map[string]jsontext.Value
	pending        map[string]jsontext.Value
	pendingEntries map[string]map[string]jsontext.Value
	nextSub        uint64
	subs           map[uint64]func(T)
	entrySubs      map[uint64]func(string)
	onErr          func(error)

	writeMu sync.Mutex
}

func newLayeredStore[T any](db *SettingsDB, scope string, settings []Setting, defaults func() T, clone func(T) T, initial T) *layeredStore[T] {
	s := &layeredStore[T]{
		db: db, scope: scope, settings: settings, defaults: defaults, clone: clone,
		prefs:     clone(initial),
		subs:      make(map[uint64]func(T)),
		entrySubs: make(map[uint64]func(string)),
	}
	def := s.defaults()
	s.rows, s.entries = splitSettings(s.settings, &def, &s.prefs, nil)
	// Keep entry maps out of s.prefs so cloning and diffing scalar settings
	// never touch unbounded maps.
	for _, st := range s.settings {
		if st.Entry && st.clear != nil {
			st.clear(&s.prefs)
		}
	}
	// The next write saves initial, as a snapshot of it would.
	for key, v := range s.rows {
		s.queue(key, v)
	}
	for key, m := range s.entries {
		for entry, v := range m {
			s.queueEntry(key, entry, v)
		}
	}
	return s
}

// splitSettings separates scalar rows from per-entry map rows in target,
// keeping values that differ from def and fit their setting.
func splitSettings(settings []Setting, def any, target any, warn func(error)) (map[string]jsontext.Value, map[string]map[string]jsontext.Value) {
	rows := map[string]jsontext.Value{}
	entries := map[string]map[string]jsontext.Value{}
	for _, st := range settings {
		v := st.Value(target)
		if v == nil {
			continue
		}
		if st.Entry {
			var m map[string]jsontext.Value
			if err := json.Unmarshal(v, &m); err != nil {
				if warn != nil {
					warn(wrongType(st.Key, err))
				}
				continue
			}
			for entry, raw := range m {
				if err := st.ValidateEntry(entry, raw); err != nil {
					if warn != nil {
						warn(err)
					}
					continue
				}
				if entries[st.Key] == nil {
					entries[st.Key] = map[string]jsontext.Value{}
				}
				entries[st.Key][entry] = raw
			}
			continue
		}
		if SameValue(v, st.Value(def)) {
			continue
		}
		if err := st.Validate(v); err != nil {
			if warn != nil {
				warn(err)
			}
			continue
		}
		rows[st.Key] = v
	}
	return rows, entries
}

// build applies rows and overrides onto the defaults, skipping values that do
// not fit their setting, and reports the keys it skipped.
func (s *layeredStore[T]) build(base T, rows, overrides map[string]jsontext.Value) (T, []error) {
	p := s.clone(base)
	def := s.defaults()
	var errs []error
	for _, st := range s.settings {
		if st.Entry {
			continue
		}
		raw, ok := overrides[st.Key]
		if !ok {
			raw, ok = rows[st.Key]
		}
		if !ok {
			raw = st.Value(&def)
		}
		if err := st.Set(&p, raw); err != nil {
			errs = append(errs, err)
			_ = st.Set(&p, st.Value(&def))
		}
	}
	return p, errs
}

func (s *layeredStore[T]) setErrorHandler(fn func(error)) {
	s.mu.Lock()
	s.onErr = fn
	s.mu.Unlock()
}

func (s *layeredStore[T]) report(err error) {
	if err == nil {
		return
	}
	s.mu.RLock()
	onErr := s.onErr
	s.mu.RUnlock()
	if onErr != nil {
		onErr(err)
	}
}

func (s *layeredStore[T]) get() T {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.clone(s.prefs)
}

// change applies fn to a copy of the preferences and keeps what changed in
// the database layer, except keys settings.json overrides, which keep the
// override. It reports the new preferences and the subscribers to notify.
func (s *layeredStore[T]) change(fn func(*T)) (T, []func(T), bool) {
	s.mu.Lock()
	next := s.clone(s.prefs)
	if fn != nil {
		fn(&next)
	}
	def := s.defaults()
	changed := false
	var errs []error
	for _, st := range s.settings {
		if st.Entry {
			continue
		}
		if reflect.DeepEqual(st.addr(&next), st.addr(&s.prefs)) {
			continue
		}
		if raw, ok := s.overrides[st.Key]; ok {
			_ = st.Set(&next, raw)
			continue
		}
		old, stored := s.rows[st.Key]
		if !stored {
			old = st.Value(&def)
		}
		v, err := st.encode(&next)
		if err == nil {
			if SameValue(v, old) {
				continue
			}
			err = st.Validate(v)
		}
		if err != nil {
			_ = st.Set(&next, old)
			errs = append(errs, err)
			continue
		}
		changed = true
		if SameValue(v, st.Value(&def)) {
			delete(s.rows, st.Key)
			s.queue(st.Key, nil)
		} else {
			s.rows[st.Key] = v
			s.queue(st.Key, v)
		}
	}
	s.prefs = next
	snap, subs, onErr := s.clone(next), s.subsLocked(), s.onErr
	s.mu.Unlock()
	if len(errs) > 0 && onErr != nil {
		onErr(errors.Join(errs...))
	}
	return snap, subs, changed
}

func (s *layeredStore[T]) queue(key string, v jsontext.Value) {
	if s.db == nil {
		return
	}
	if s.pending == nil {
		s.pending = map[string]jsontext.Value{}
	}
	s.pending[key] = v
}

func (s *layeredStore[T]) queueEntry(key, entry string, v jsontext.Value) {
	if s.db == nil {
		return
	}
	if s.pendingEntries == nil {
		s.pendingEntries = map[string]map[string]jsontext.Value{}
	}
	if s.pendingEntries[key] == nil {
		s.pendingEntries[key] = map[string]jsontext.Value{}
	}
	s.pendingEntries[key][entry] = v
}

func (s *layeredStore[T]) update(fn func(*T)) T {
	snap, subs, _ := s.change(fn)
	notify(subs, snap, s.clone)
	return snap
}

func (s *layeredStore[T]) save(fn func(*T)) T {
	snap, subs, _ := s.change(fn)
	go s.write()
	notify(subs, snap, s.clone)
	return snap
}

// write stores the queued changes.
func (s *layeredStore[T]) write() {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.mu.Lock()
	batch := s.pending
	s.pending = nil
	entryBatch := s.pendingEntries
	s.pendingEntries = nil
	s.mu.Unlock()
	if (len(batch) == 0 && len(entryBatch) == 0) || s.db == nil {
		return
	}
	if err := s.db.WriteBatch(context.Background(), s.scope, batch, entryBatch); err != nil {
		s.mu.Lock()
		for key, v := range batch {
			if _, newer := s.pending[key]; !newer {
				s.queue(key, v)
			}
		}
		for key, entries := range entryBatch {
			for entry, v := range entries {
				if _, newer := s.pendingEntries[key][entry]; !newer {
					s.queueEntry(key, entry, v)
				}
			}
		}
		s.mu.Unlock()
		s.report(fmt.Errorf("save settings: %w", err))
	}
}

func (s *layeredStore[T]) subscribe(fn func(T)) func() {
	s.mu.Lock()
	s.nextSub++
	id := s.nextSub
	s.subs[id] = fn
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		delete(s.subs, id)
		s.mu.Unlock()
	}
}

func (s *layeredStore[T]) subscribeEntry(fn func(string)) func() {
	s.mu.Lock()
	s.nextSub++
	id := s.nextSub
	s.entrySubs[id] = fn
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		delete(s.entrySubs, id)
		s.mu.Unlock()
	}
}

func (s *layeredStore[T]) subsLocked() []func(T) {
	if len(s.subs) == 0 {
		return nil
	}
	out := make([]func(T), 0, len(s.subs))
	for _, fn := range s.subs {
		out = append(out, fn)
	}
	return out
}

func (s *layeredStore[T]) entrySubsLocked() []func(string) {
	if len(s.entrySubs) == 0 {
		return nil
	}
	out := make([]func(string), 0, len(s.entrySubs))
	for _, fn := range s.entrySubs {
		out = append(out, fn)
	}
	return out
}

func notify[T any](subs []func(T), snap T, clone func(T) T) {
	for _, fn := range subs {
		fn(clone(snap))
	}
}

func notifyEntry(subs []func(string), key string) {
	for _, fn := range subs {
		fn(key)
	}
}

func decodeEntryMap[V any](raw map[string]jsontext.Value) map[string]V {
	if len(raw) == 0 {
		return nil
	}
	out := make(map[string]V, len(raw))
	for entry, val := range raw {
		var v V
		if err := json.Unmarshal(val, &v); err == nil {
			out[entry] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func writeEntry[P, V any](s *layeredStore[P], key, entry string, cache *map[string]V, val V, remove, save bool) bool {
	st, ok := s.lookup(key)
	if !ok || !st.Entry {
		return false
	}
	var raw jsontext.Value
	if !remove {
		var err error
		raw, err = marshalValue(val)
		if err == nil {
			err = st.ValidateEntry(entry, raw)
		}
		if err != nil {
			s.report(err)
			return false
		}
	}
	s.mu.Lock()
	var subs []func(string)
	changed := false
	if remove {
		if cur := s.entries[key]; cur != nil {
			if _, exists := cur[entry]; exists {
				delete(cur, entry)
				if len(cur) == 0 {
					delete(s.entries, key)
				}
				delete(*cache, entry)
				if len(*cache) == 0 {
					*cache = nil
				}
				s.queueEntry(key, entry, nil)
				changed = true
			}
		}
	} else {
		prev, exists := s.entries[key][entry]
		if !exists || !SameValue(prev, raw) {
			if s.entries == nil {
				s.entries = map[string]map[string]jsontext.Value{}
			}
			if s.entries[key] == nil {
				s.entries[key] = map[string]jsontext.Value{}
			}
			s.entries[key][entry] = raw
			m := *cache
			if m == nil {
				m = map[string]V{}
				*cache = m
			}
			m[entry] = val
			s.queueEntry(key, entry, raw)
			changed = true
		}
	}
	if changed {
		subs = s.entrySubsLocked()
	}
	s.mu.Unlock()
	if !changed {
		return false
	}
	if save {
		go s.write()
	}
	notifyEntry(subs, key)
	return true
}

// setOverrides replaces the settings.json layer with values, which must fit
// their settings, and reports whether the preferences changed.
func (s *layeredStore[T]) setOverrides(values map[string]jsontext.Value) bool {
	s.mu.Lock()
	keep := map[string]jsontext.Value{}
	for _, st := range s.settings {
		if raw, ok := values[st.Key]; ok && st.Overridable() && st.Validate(raw) == nil {
			keep[st.Key] = raw
		}
	}
	if len(keep) == 0 {
		keep = nil
	}
	if mapsEqual(keep, s.overrides) {
		s.mu.Unlock()
		return false
	}
	s.overrides = keep
	next, _ := s.build(s.prefs, s.rows, s.overrides)
	s.prefs = next
	snap, subs := s.clone(next), s.subsLocked()
	s.mu.Unlock()
	notify(subs, snap, s.clone)
	return true
}

func mapsEqual(a, b map[string]jsontext.Value) bool {
	return maps.EqualFunc(a, b, SameValue)
}

// source reports where key's value comes from.
func (s *layeredStore[T]) source(key string) SettingSource {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if _, ok := s.overrides[key]; ok {
		return SourceOverride
	}
	if _, ok := s.rows[key]; ok {
		return SourceStored
	}
	if len(s.entries[key]) > 0 {
		return SourceStored
	}
	return SourceDefault
}

func (s *layeredStore[T]) lookup(key string) (Setting, bool) {
	for _, st := range s.settings {
		if st.Key == key {
			return st, true
		}
	}
	return Setting{}, false
}

// value reads key's current value.
func (s *layeredStore[T]) value(key string) (jsontext.Value, bool) {
	st, ok := s.lookup(key)
	if !ok {
		return nil, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if st.Entry {
		raw, err := marshalValue(s.entries[key])
		if err != nil || string(raw) == "null" {
			return jsontext.Value("{}"), true
		}
		return raw, true
	}
	return st.Value(&s.prefs), true
}

// load reads the stored values of the store's scope.
func (s *layeredStore[T]) load(ctx context.Context) error {
	if s.db == nil {
		return nil
	}
	rows, err := s.db.Rows(ctx, s.scope)
	if err != nil {
		return err
	}
	entries, err := s.db.Entries(ctx, s.scope)
	if err != nil {
		return err
	}
	s.mu.Lock()
	p, errs := s.build(s.defaults(), rows, s.overrides)
	for _, err := range errs {
		var se *SettingError
		if errors.As(err, &se) {
			delete(rows, se.Key)
		}
	}
	for key := range rows {
		if st, ok := s.lookup(key); !ok || st.Entry {
			delete(rows, key)
		}
	}
	validEntries := map[string]map[string]jsontext.Value{}
	for key, m := range entries {
		st, ok := s.lookup(key)
		if !ok || !st.Entry {
			continue
		}
		for entry, raw := range m {
			if err := st.ValidateEntry(entry, raw); err != nil {
				errs = append(errs, err)
				continue
			}
			if validEntries[key] == nil {
				validEntries[key] = map[string]jsontext.Value{}
			}
			validEntries[key][entry] = raw
		}
	}
	s.rows = rows
	s.entries = validEntries
	s.prefs = p
	s.mu.Unlock()
	if len(errs) > 0 {
		s.report(fmt.Errorf("ignored saved settings: %w", errors.Join(errs...)))
	}
	return nil
}
