// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// OverridesFile is settings.json in the config directory. It sets settings
// the app cannot change, as a system or a Nix module would write it; the app
// only reads it.
const OverridesFile = "settings.json"

// overridesPoll is how often settings.json is read again. Its content is
// compared rather than its time, which a Nix store gives every file alike.
const overridesPoll = 2 * time.Second

// Overrides are the settings settings.json sets.
type Overrides struct {
	// Device holds device settings by key.
	Device map[string]jsontext.Value
	// AllAccounts holds account settings set for every account.
	AllAccounts map[string]jsontext.Value
	// Accounts holds account settings by Matrix user ID; they win over
	// AllAccounts.
	Accounts map[string]map[string]jsontext.Value
}

// Account gives the overrides of the account userID.
func (o Overrides) Account(userID string) map[string]jsontext.Value {
	out := maps.Clone(o.AllAccounts)
	if extra := o.Accounts[userID]; len(extra) > 0 {
		if out == nil {
			out = map[string]jsontext.Value{}
		}
		maps.Copy(out, extra)
	}
	return out
}

// Len counts the settings o sets.
func (o Overrides) Len() int {
	n := len(o.Device) + len(o.AllAccounts)
	for _, a := range o.Accounts {
		n += len(a)
	}
	return n
}

// OverridesStatus is what the last reading of settings.json found.
type OverridesStatus struct {
	Path string
	// Found is false when there is no settings.json.
	Found bool
	// Err describes a failed reload. The last valid overrides remain active.
	Err error
	// Skipped lists the entries that do not apply, each a *SettingError
	// or an unknown or misplaced key.
	Skipped []error
	// Applied counts the settings that apply.
	Applied int
}

// ParseOverrides reads the JSON of settings.json. Keys nest as objects or
// join with dots, so {"chat": {"text_scale": 110}} and {"chat.text_scale":
// 110} are the same. Account settings at the top level apply to every
// account; under "accounts", to the account of each Matrix user ID. Entries
// that do not fit are skipped and listed. Duplicate paths reject the file.
func ParseOverrides(raw []byte) (Overrides, []error, error) {
	var root map[string]jsontext.Value
	if err := json.Unmarshal(raw, &root); err != nil {
		return Overrides{}, nil, err
	}
	if root == nil {
		return Overrides{}, nil, errors.New("settings.json must be an object")
	}
	var o Overrides
	var skipped []error
	values := map[string]jsontext.Value{}
	for name, v := range root {
		if strings.HasPrefix(name, "$") {
			continue
		}
		if name == "accounts" {
			var byUser map[string]jsontext.Value
			if err := json.Unmarshal(v, &byUser); err != nil {
				skipped = append(skipped, fmt.Errorf("accounts: %w", err))
				continue
			}
			for userID, sub := range byUser {
				key := "accounts." + userID
				if _, ok := LookupSetting(key); ok {
					if err := flattenOverrides("", key, sub, values, &skipped); err != nil {
						return Overrides{}, nil, err
					}
					continue
				}
				if !strings.HasPrefix(userID, "@") || !strings.Contains(userID, ":") {
					skipped = append(skipped, fmt.Errorf("accounts: %q is not a Matrix user ID", userID))
					continue
				}
				values := map[string]jsontext.Value{}
				if err := flattenOverrides(userID, "", sub, values, &skipped); err != nil {
					return Overrides{}, nil, err
				}
				validateOverrides(userID, values, &skipped)
				if len(values) > 0 {
					if o.Accounts == nil {
						o.Accounts = map[string]map[string]jsontext.Value{}
					}
					o.Accounts[userID] = values
				}
			}
			continue
		}
		if err := flattenOverrides("", name, v, values, &skipped); err != nil {
			return Overrides{}, nil, err
		}
	}
	validateOverrides("", values, &skipped)
	for key, raw := range values {
		st, _ := LookupSetting(key)
		if st.Scope == ScopeAccount {
			if o.AllAccounts == nil {
				o.AllAccounts = map[string]jsontext.Value{}
			}
			o.AllAccounts[key] = raw
		} else {
			if o.Device == nil {
				o.Device = map[string]jsontext.Value{}
			}
			o.Device[key] = raw
		}
	}
	return o, skipped, nil
}

func validateOverrides(userID string, values map[string]jsontext.Value, skipped *[]error) {
	for path, v := range values {
		st, _ := LookupSetting(path)
		var err error
		switch {
		case !st.Overridable():
			err = &SettingError{Key: path, Kind: SettingInvalid, Err: errors.New("settings.json cannot set this setting")}
		case userID != "" && st.Scope != ScopeAccount:
			err = &SettingError{Key: path, Kind: SettingInvalid, Err: fmt.Errorf("accounts.%s.%s is a device setting, not an account setting", userID, path)}
		default:
			err = st.Validate(v)
		}
		if err != nil {
			*skipped = append(*skipped, err)
			delete(values, path)
		}
	}
}

func flattenOverrides(userID, path string, v jsontext.Value, out map[string]jsontext.Value, skipped *[]error) error {
	where := path
	if userID != "" {
		where = "accounts." + userID + "." + path
	}
	if _, ok := LookupSetting(path); ok {
		if _, exists := out[path]; exists {
			return fmt.Errorf("duplicate setting %s", where)
		}
		out[path] = v
		return nil
	}
	if v.Kind() != '{' {
		if path == "" {
			*skipped = append(*skipped, errors.New("an account's settings are an object"))
		} else {
			*skipped = append(*skipped, fmt.Errorf("%s: no such setting", where))
		}
		return nil
	}
	var members map[string]jsontext.Value
	if err := json.Unmarshal(v, &members); err != nil {
		*skipped = append(*skipped, fmt.Errorf("%s: %w", where, err))
		return nil
	}
	for name, sub := range members {
		next := name
		if path != "" {
			next = path + "." + name
		}
		if err := flattenOverrides(userID, next, sub, out, skipped); err != nil {
			return err
		}
	}
	return nil
}

// OverridesWatcher reads settings.json, tells subscribers what it sets, and
// reads it again when it changes.
type OverridesWatcher struct {
	path string

	mu     sync.Mutex
	last   []byte
	cur    Overrides
	status OverridesStatus
	subs   map[uint64]func(Overrides)
	next   uint64
}

// NewOverridesWatcher reads settings.json in configDir.
func NewOverridesWatcher(configDir string) *OverridesWatcher {
	w := &OverridesWatcher{path: filepath.Join(configDir, OverridesFile), subs: map[uint64]func(Overrides){}}
	w.Reload()
	return w
}

// Path is where settings.json is read from.
func (w *OverridesWatcher) Path() string {
	if w == nil {
		return ""
	}
	return w.path
}

// Current gives what settings.json sets now.
func (w *OverridesWatcher) Current() Overrides {
	if w == nil {
		return Overrides{}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.cur
}

// Status gives what the last reading found.
func (w *OverridesWatcher) Status() OverridesStatus {
	if w == nil {
		return OverridesStatus{}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.status
}

// Subscribe runs fn now with the current overrides and again whenever they
// change, until the returned function is called.
func (w *OverridesWatcher) Subscribe(fn func(Overrides)) func() {
	if w == nil || fn == nil {
		return func() {}
	}
	w.mu.Lock()
	w.next++
	id := w.next
	w.subs[id] = fn
	cur := w.cur
	w.mu.Unlock()
	fn(cur)
	return func() {
		w.mu.Lock()
		delete(w.subs, id)
		w.mu.Unlock()
	}
}

// Reload keeps the last good settings on error. Only removal or a valid
// replacement can release an override.
func (w *OverridesWatcher) Reload() bool {
	raw, err := os.ReadFile(w.path)
	found := err == nil
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	w.mu.Lock()
	same := bytes.Equal(raw, w.last)
	if !found {
		same = fmt.Sprint(err) == fmt.Sprint(w.status.Err)
	}
	if w.status.Path != "" && found == w.status.Found && same {
		w.mu.Unlock()
		return false
	}
	w.last = raw
	st := OverridesStatus{Path: w.path, Found: found, Err: err}
	var o Overrides
	if found {
		o, st.Skipped, st.Err = ParseOverrides(raw)
	}
	if st.Err != nil {
		o = w.cur
	}
	st.Applied = o.Len()
	w.cur, w.status = o, st
	subs := make([]func(Overrides), 0, len(w.subs))
	for _, fn := range w.subs {
		subs = append(subs, fn)
	}
	w.mu.Unlock()
	for _, fn := range subs {
		fn(o)
	}
	return true
}

// Run reads settings.json again every few seconds until ctx ends, calling
// changed after each change.
func (w *OverridesWatcher) Run(ctx context.Context, changed func(OverridesStatus)) {
	t := time.NewTicker(overridesPoll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if w.Reload() && changed != nil {
				changed(w.Status())
			}
		}
	}
}
