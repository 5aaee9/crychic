// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"context"
	"encoding/json/jsontext"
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

	mu        sync.RWMutex
	prefs     T
	rows      map[string]jsontext.Value
	overrides map[string]jsontext.Value
	pending   map[string]jsontext.Value
	nextSub   uint64
	subs      map[uint64]func(T)
	onErr     func(error)

	writeMu sync.Mutex
}

func newLayeredStore[T any](db *SettingsDB, scope string, settings []Setting, defaults func() T, clone func(T) T, initial T) *layeredStore[T] {
	s := &layeredStore[T]{
		db: db, scope: scope, settings: settings, defaults: defaults, clone: clone,
		prefs: clone(initial),
		subs:  make(map[uint64]func(T)),
	}
	s.rows = s.rowsOf(&s.prefs)
	// The next write saves initial, as a snapshot of it would.
	for key, v := range s.rows {
		s.queue(key, v)
	}
	return s
}

// rowsOf gives the values of p that differ from the defaults.
func (s *layeredStore[T]) rowsOf(p *T) map[string]jsontext.Value {
	def := s.defaults()
	rows := map[string]jsontext.Value{}
	for _, st := range s.settings {
		v := st.Value(p)
		if v != nil && !SameValue(v, st.Value(&def)) {
			rows[st.Key] = v
		}
	}
	return rows
}

// build applies rows and overrides onto the defaults, skipping values that do
// not fit their setting, and reports the keys it skipped.
func (s *layeredStore[T]) build(base T, rows, overrides map[string]jsontext.Value) (T, []error) {
	p := s.clone(base)
	def := s.defaults()
	var errs []error
	for _, st := range s.settings {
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
	s.mu.Unlock()
	if len(batch) == 0 || s.db == nil {
		return
	}
	if err := s.db.Write(context.Background(), s.scope, batch); err != nil {
		s.mu.Lock()
		for key, v := range batch {
			if _, newer := s.pending[key]; !newer {
				s.queue(key, v)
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

func notify[T any](subs []func(T), snap T, clone func(T) T) {
	for _, fn := range subs {
		fn(clone(snap))
	}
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
	s.mu.Lock()
	p, errs := s.build(s.defaults(), rows, s.overrides)
	for _, err := range errs {
		var se *SettingError
		if errors.As(err, &se) {
			delete(rows, se.Key)
		}
	}
	for key := range rows {
		if _, ok := s.lookup(key); !ok {
			delete(rows, key)
		}
	}
	s.rows = rows
	s.prefs = p
	s.mu.Unlock()
	if len(errs) > 0 {
		s.report(fmt.Errorf("ignored saved settings: %w", errors.Join(errs...)))
	}
	return nil
}
