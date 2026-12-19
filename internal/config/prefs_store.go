// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
)

// AcceptsNotification reports whether a device-level room override allows a
// notification for a message; highlight indicates a mention.
func AcceptsNotification(override RoomNotifyOverride, highlight bool) bool {
	switch override {
	case RoomNotifyOff:
		return false
	case RoomNotifyMentions:
		return highlight
	default:
		return true
	}
}

// PrefsStore owns the device's live Preferences: thread-safe reads, saving
// to the settings database, settings.json overrides, and change
// subscriptions.
type PrefsStore struct {
	*layeredStore[Preferences]
}

// NewPrefsStore holds initial, writing changes to db; with a nil db,
// changes stay in memory.
func NewPrefsStore(db *SettingsDB, initial Preferences) *PrefsStore {
	return &PrefsStore{newLayeredStore(db, GlobalScope, deviceSettings, DefaultPreferences, Preferences.Clone, initial)}
}

// OpenPrefsStore loads the device's settings from db. The first time, it
// moves them there from the preferences.json older versions kept in
// configDir, which stays as it was. warn receives saved values that no
// longer fit their setting.
func OpenPrefsStore(ctx context.Context, db *SettingsDB, configDir string, warn func(error)) (*PrefsStore, error) {
	if db == nil {
		return nil, errors.New("no settings database")
	}
	s := NewPrefsStore(db, DefaultPreferences())
	imported, err := db.Imported(ctx, GlobalScope)
	if err != nil {
		return nil, err
	}
	if !imported {
		p, err := readLegacyPreferences(configDir)
		if err != nil {
			return nil, fmt.Errorf("read legacy preferences: %w", err)
		}
		rows := s.rowsOf(&p)
		if err := db.Import(ctx, GlobalScope, validRows(deviceSettings, rows, warn)); err != nil {
			return nil, fmt.Errorf("move preferences: %w", err)
		}
	}
	s.setErrorHandler(warn)
	err = s.load(ctx)
	s.setErrorHandler(nil)
	if err == nil {
		s.mu.Lock()
		normalizePreferences(&s.prefs)
		s.mu.Unlock()
	}
	return s, err
}

// validRows keeps the rows that fit their setting, telling warn about the
// others.
func validRows(settings []Setting, rows map[string]jsontext.Value, warn func(error)) map[string]jsontext.Value {
	out := make(map[string]jsontext.Value, len(rows))
	for _, st := range settings {
		raw, ok := rows[st.Key]
		if !ok {
			continue
		}
		if err := st.Validate(raw); err != nil {
			if warn != nil {
				warn(err)
			}
			continue
		}
		out[st.Key] = raw
	}
	return out
}

// SetErrorHandler registers a callback invoked when saving fails.
func (s *PrefsStore) SetErrorHandler(fn func(error)) {
	if s != nil {
		s.setErrorHandler(fn)
	}
}

// Get returns a deep copy of the current preferences.
func (s *PrefsStore) Get() Preferences {
	if s == nil {
		return DefaultPreferences()
	}
	return s.get()
}

// Update changes preferences in memory and notifies subscribers without
// saving (for high-frequency state such as window frames); the change is
// saved with the next Save or Flush.
func (s *PrefsStore) Update(fn func(*Preferences)) Preferences {
	if s == nil {
		return DefaultPreferences()
	}
	return s.update(fn)
}

// Save changes preferences, saves the change in the background, and notifies
// subscribers.
func (s *PrefsStore) Save(fn func(*Preferences)) Preferences {
	if s == nil {
		return DefaultPreferences()
	}
	return s.save(fn)
}

// Flush saves pending changes before returning.
func (s *PrefsStore) Flush() {
	if s != nil {
		s.write()
	}
}

// Subscribe registers fn to run on preference updates and returns an
// unsubscribe function.
func (s *PrefsStore) Subscribe(fn func(Preferences)) func() {
	if s == nil || fn == nil {
		return func() {}
	}
	return s.subscribe(fn)
}

// Source reports where the setting key's value comes from.
func (s *PrefsStore) Source(key string) SettingSource {
	if s == nil {
		return SourceDefault
	}
	return s.source(key)
}

// Value reads the setting key.
func (s *PrefsStore) Value(key string) (jsontext.Value, bool) {
	if s == nil {
		return nil, false
	}
	return s.value(key)
}

// SetOverrides replaces the values settings.json sets for this device and
// reports whether the preferences changed.
func (s *PrefsStore) SetOverrides(values map[string]jsontext.Value) bool {
	if s == nil {
		return false
	}
	return s.setOverrides(values)
}

// DB is the settings database s saves to, nil when it keeps changes in
// memory.
func (s *PrefsStore) DB() *SettingsDB {
	if s == nil {
		return nil
	}
	return s.db
}
