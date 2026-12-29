// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package trust

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"slices"

	"crychic/internal/hicli"
	"crychic/internal/hicli/database"
	"crychic/internal/matrix/mxerr"

	"maunium.net/go/mautrix/event"

	"crychic/internal/msc"
	"crychic/internal/state"
)

const (
	keyBackupEnabledKey  = "enabled"
	keyBackupDisabledKey = "disabled"
)

func keyBackupType(typ string) event.Type {
	return event.Type{Type: typ, Class: event.AccountDataEventType}
}

// keyBackupFlag is the content key of typ, a form of msc.KeyBackup, and
// whether it records the opposite choice, as the unstable form does.
func keyBackupFlag(typ string) (key string, invert bool) {
	if typ == msc.KeyBackup.Unstable {
		return keyBackupDisabledKey, true
	}
	return keyBackupEnabledKey, false
}

// keyBackupPrefs holds the choice each form of msc.KeyBackup records, by
// event type. The first form read that records a choice wins.
type keyBackupPrefs map[string]state.KeyBackupPreference

func (p keyBackupPrefs) resolve() state.KeyBackupPreference {
	for _, typ := range msc.KeyBackup.Reads() {
		if pref := p[typ]; pref != state.KeyBackupUnset {
			return pref
		}
	}
	return state.KeyBackupUnset
}

// parseKeyBackupFlag reads the boolean at key. As MSC4287 requires, a missing
// event, a missing key, or a value that is not a boolean records no choice.
// invert maps true to off.
func parseKeyBackupFlag(raw []byte, key string, invert bool) state.KeyBackupPreference {
	var obj map[string]jsontext.Value
	if len(raw) == 0 || json.Unmarshal(raw, &obj) != nil {
		return state.KeyBackupUnset
	}
	rawFlag, ok := obj[key]
	if !ok {
		return state.KeyBackupUnset
	}
	var flag bool
	if json.Unmarshal(rawFlag, &flag) != nil || string(rawFlag) == "null" {
		return state.KeyBackupUnset
	}
	if flag != invert {
		return state.KeyBackupOn
	}
	return state.KeyBackupOff
}

// buildKeyBackupFlag sets key to value, keeping every other field of the
// existing content.
func buildKeyBackupFlag(existing []byte, key string, value bool) map[string]jsontext.Value {
	content := make(map[string]jsontext.Value)
	if len(existing) > 0 {
		if err := json.Unmarshal(existing, &content); err != nil || content == nil {
			content = make(map[string]jsontext.Value)
		}
	}
	raw, _ := json.Marshal(value)
	content[key] = raw
	return content
}

// with returns p with the choice raw records for typ. p itself is left
// unchanged.
func (p keyBackupPrefs) with(typ event.Type, raw []byte) keyBackupPrefs {
	if !slices.Contains(msc.KeyBackup.Reads(), typ.Type) {
		return p
	}
	out := maps.Clone(p)
	if out == nil {
		out = make(keyBackupPrefs, 2)
	}
	key, invert := keyBackupFlag(typ.Type)
	out[typ.Type] = parseKeyBackupFlag(raw, key, invert)
	return out
}

// The caller holds the store lock, which guards s.keyBackupPrefs.
func (s *Trust) setKeyBackupPrefLocked(st *state.Store, typ event.Type, raw []byte) {
	s.keyBackupPrefs = s.keyBackupPrefs.with(typ, raw)
	st.Account.KeyBackup = s.keyBackupPrefs.resolve()
}

// ApplyKeyBackupLocked takes key backup choices from a sync batch. The
// choice is only recorded here; it never changes what this device does.
func (s *Trust) ApplyKeyBackupLocked(st *state.Store, accountData map[event.Type]*database.AccountData) {
	for _, form := range msc.KeyBackup.Reads() {
		typ := keyBackupType(form)
		ad, ok := accountData[typ]
		if !ok {
			continue
		}
		var raw []byte
		if ad != nil {
			raw = ad.Content
		}
		s.setKeyBackupPrefLocked(st, typ, raw)
	}
}

func readKeyBackupPrefs(ctx context.Context, client *hicli.HiClient) (keyBackupPrefs, error) {
	var prefs keyBackupPrefs
	for _, form := range msc.KeyBackup.Reads() {
		typ := keyBackupType(form)
		ad, err := client.DB.AccountData.GetGlobal(ctx, client.Account.UserID, typ)
		if err != nil {
			return nil, fmt.Errorf("read %s from local DB: %w", typ.Type, err)
		}
		if ad != nil {
			prefs = prefs.with(typ, ad.Content)
		}
	}
	return prefs, nil
}

// ResetKeyBackupLocked forgets the choice. The caller holds the store lock.
func (s *Trust) ResetKeyBackupLocked(st *state.Store) {
	s.keyBackupPrefs = keyBackupPrefs{}
	st.Account.KeyBackup = state.KeyBackupUnset
}

// LoadKeyBackup reads the choice from the local database.
func (s *Trust) LoadKeyBackup(ctx context.Context) {
	if s.client() == nil || s.client().DB == nil || s.client().Account == nil || s.client().Account.UserID == "" {
		return
	}
	prefs, err := readKeyBackupPrefs(ctx, s.client())
	if err != nil {
		s.log.Debug().Err(err).Msg("Failed to load key backup choice")
		return
	}
	s.store.WithDomainLock(state.DomainAccount, func(st *state.Store) {
		s.keyBackupPrefs = prefs
		st.Account.KeyBackup = prefs.resolve()
	})
}

// ResumeKeyBackupUploads returns a hook for each committed sync.
// The request queue starts before the first sync. Keep uploads paused until
// that sync has refreshed the account data, including any changes made offline.
func ResumeKeyBackupUploads(client *hicli.HiClient) func(context.Context) {
	ready := false
	return func(ctx context.Context) {
		if ready {
			return
		}
		prefs, err := readKeyBackupPrefs(ctx, client)
		if err != nil {
			client.Log.Warn().Err(err).Msg("Key backup uploads remain paused until the account choice can be read")
			return
		}
		client.SetKeyBackupUploadEnabled(prefs.resolve() != state.KeyBackupOff)
		ready = true
	}
}

// SetKeyBackupPref records the user's key backup choice for the account
// (MSC4287) in every form Crychic writes, which includes the unstable one
// Element clients still read. It changes nothing about what this device
// backs up.
// compat(element)
func (s *Trust) SetKeyBackupPref(ctx context.Context, enabled bool) error {
	if s.client() == nil || s.client().Client == nil {
		return mxerr.ErrClientUnavailable
	}
	s.keyBackupPrefMu.Lock()
	defer s.keyBackupPrefMu.Unlock()

	forms := msc.KeyBackup.Writes()
	written := make([]map[string]jsontext.Value, len(forms))
	errs := make([]error, len(forms))
	for i, form := range forms {
		key, invert := keyBackupFlag(form)
		errs[i] = s.host.UpdateAccountData(ctx, form, func(existing jsontext.Value) (any, bool, error) {
			written[i] = buildKeyBackupFlag(existing, key, enabled != invert)
			return written[i], true, nil
		})
	}
	if s.store != nil {
		s.store.WithDomainLock(state.DomainAccount, func(st *state.Store) {
			for i, form := range forms {
				if errs[i] == nil {
					raw, _ := json.Marshal(written[i])
					s.setKeyBackupPrefLocked(st, keyBackupType(form), raw)
				}
			}
		})
	}
	s.host.Notify()
	return errors.Join(errs...)
}
