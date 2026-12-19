// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

//go:generate go test -run ^TestSettingsSchema$ -update-settings-schema

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"
)

// SettingKind is the type of a setting's value.
type SettingKind uint8

const (
	SettingBool SettingKind = iota + 1
	SettingInt
	SettingString
	// SettingEnum is a string from Choices, or any string Custom accepts.
	SettingEnum
	SettingStrings
	// SettingJSON is a structured value, written as a JSON object or array.
	SettingJSON
)

func (k SettingKind) String() string {
	switch k {
	case SettingBool:
		return "bool"
	case SettingInt:
		return "int"
	case SettingString:
		return "string"
	case SettingEnum:
		return "enum"
	case SettingStrings:
		return "strings"
	case SettingJSON:
		return "json"
	}
	return "unknown"
}

// SettingScope says whether a setting belongs to the device or to one account.
type SettingScope uint8

const (
	ScopeDevice SettingScope = iota + 1
	ScopeAccount
)

// SettingErrorKind says why a value does not fit a setting.
type SettingErrorKind uint8

const (
	SettingWrongType SettingErrorKind = iota + 1
	SettingOutOfRange
	SettingOffStep
	SettingUnknownChoice
	SettingInvalid
)

// SettingError is a value that does not fit its setting.
type SettingError struct {
	Key  string
	Kind SettingErrorKind
	Err  error
}

func (e *SettingError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("setting %s: %v", e.Key, e.Err)
	}
	switch e.Kind {
	case SettingWrongType:
		return fmt.Sprintf("setting %s: wrong type", e.Key)
	case SettingOutOfRange:
		return fmt.Sprintf("setting %s: out of range", e.Key)
	case SettingOffStep:
		return fmt.Sprintf("setting %s: not a multiple of the step", e.Key)
	case SettingUnknownChoice:
		return fmt.Sprintf("setting %s: unknown choice", e.Key)
	}
	return fmt.Sprintf("setting %s: invalid value", e.Key)
}

func (e *SettingError) Unwrap() error { return e.Err }

// Setting describes one typed key of the preferences: its type, default,
// allowed values, and the field of Preferences or AccountPreferences that
// holds it. Values travel as JSON in the settings database and settings.json.
type Setting struct {
	Key   string
	Kind  SettingKind
	Scope SettingScope
	// State marks remembered UI state, such as the window size: it is kept
	// like a setting, but cannot be overridden.
	State bool
	// Fixed keeps settings.json from overriding a setting whose value refers
	// to something stored elsewhere, such as a password in the keyring, or
	// that a menu changes in place, where an override would leave it dead.
	Fixed bool
	// Choices are the names an enum takes, the first being the default.
	Choices []string
	// Custom accepts enum values outside Choices.
	Custom bool
	// HasRange bounds an int to Min..Max, on multiples of Step from Min
	// when Step > 1; Special values are allowed outside the range.
	HasRange bool
	Min, Max int64
	Step     int64
	Special  []int64
	// Allowed lists the only values an int takes, when not empty.
	Allowed []int64
	// Entry stores each member of a JSON object setting as its own row in
	// setting_entry instead of serializing the whole map into setting.
	Entry bool

	encode        func(target any) (jsontext.Value, error)
	decode        func(target any, raw jsontext.Value) error
	validateEntry func(entry string, raw jsontext.Value) error
	clear         func(target any)
	// addr returns a pointer to the field backing this setting.
	addr func(target any) any
}

// Overridable reports whether settings.json may set s.
func (s Setting) Overridable() bool { return !s.State && !s.Fixed }

// Default is s's value in the default preferences.
func (s Setting) Default() jsontext.Value {
	var raw jsontext.Value
	switch s.Scope {
	case ScopeAccount:
		p := DefaultAccountPreferences()
		raw, _ = s.encode(&p)
	default:
		p := DefaultPreferences()
		raw, _ = s.encode(&p)
	}
	return raw
}

// Value reads s from target, a *Preferences or *AccountPreferences.
func (s Setting) Value(target any) jsontext.Value {
	raw, err := s.encode(target)
	if err != nil {
		return nil
	}
	return raw
}

// Validate reports whether raw fits s.
func (s Setting) Validate(raw jsontext.Value) error {
	switch s.Scope {
	case ScopeAccount:
		p := DefaultAccountPreferences()
		return s.decode(&p, raw)
	default:
		p := DefaultPreferences()
		return s.decode(&p, raw)
	}
}

// Set writes raw into target, a *Preferences or *AccountPreferences, if it
// fits s.
func (s Setting) Set(target any, raw jsontext.Value) error {
	return s.decode(target, raw)
}

// ValidateEntry reports whether raw fits one entry of an Entry setting.
func (s Setting) ValidateEntry(entry string, raw jsontext.Value) error {
	if s.validateEntry == nil {
		return &SettingError{Key: s.Key, Kind: SettingInvalid, Err: errors.New("not an entry setting")}
	}
	return s.validateEntry(entry, raw)
}

// SameValue reports whether a and b are the same JSON value.
func SameValue(a, b jsontext.Value) bool {
	ca, errA := canonical(a)
	cb, errB := canonical(b)
	if errA != nil || errB != nil {
		return bytes.Equal(a, b)
	}
	return bytes.Equal(ca, cb)
}

func canonical(raw jsontext.Value) (jsontext.Value, error) {
	v := raw.Clone()
	if err := v.Canonicalize(); err != nil {
		return nil, err
	}
	return v, nil
}

func marshalValue(v any) (jsontext.Value, error) {
	raw, err := json.Marshal(v, json.Deterministic(true))
	if err != nil {
		return nil, err
	}
	return jsontext.Value(raw), nil
}

type settingOption func(*Setting)

// state marks a setting as remembered UI state.
func state(s *Setting) { s.State = true }

// fixed keeps settings.json from overriding a setting: one whose value
// refers to something stored elsewhere, or one changed in place, such as a
// list kept from a menu, where an override would leave the control dead.
func fixed(s *Setting) { s.Fixed = true }

func (s Setting) fixed() Setting {
	s.Fixed = true
	return s
}

func wrongType(key string, err error) error {
	return &SettingError{Key: key, Kind: SettingWrongType, Err: err}
}

// field builds a setting kept in the field of P that ptr points to: toWire
// gives the JSON value of the field, fromWire checks a JSON value and gives
// the field's value.
func field[P, T, W any](key string, kind SettingKind, ptr func(*P) *T, toWire func(T) W, fromWire func(W) (T, error), opts ...settingOption) Setting {
	s := Setting{Key: key, Kind: kind}
	var zero P
	switch any(&zero).(type) {
	case *AccountPreferences:
		s.Scope = ScopeAccount
	default:
		s.Scope = ScopeDevice
	}
	for _, opt := range opts {
		opt(&s)
	}
	s.encode = func(target any) (jsontext.Value, error) {
		p, ok := target.(*P)
		if !ok {
			return nil, fmt.Errorf("setting %s: wrong target %T", key, target)
		}
		return marshalValue(toWire(*ptr(p)))
	}
	s.addr = func(target any) any {
		p, ok := target.(*P)
		if !ok {
			panic(fmt.Sprintf("setting %s: wrong target %T", key, target))
		}
		return ptr(p)
	}
	s.decode = func(target any, raw jsontext.Value) error {
		p, ok := target.(*P)
		if !ok {
			return fmt.Errorf("setting %s: wrong target %T", key, target)
		}
		var w W
		opts := []json.Options{}
		if kind == SettingJSON {
			opts = append(opts, json.RejectUnknownMembers(true))
		}
		if err := json.Unmarshal(raw, &w, opts...); err != nil {
			return wrongType(key, err)
		}
		v, err := fromWire(w)
		if err != nil {
			var se *SettingError
			if errors.As(err, &se) {
				if se.Key == "" {
					se.Key = key
				}
				return se
			}
			return &SettingError{Key: key, Kind: SettingInvalid, Err: err}
		}
		*ptr(p) = v
		return nil
	}
	return s
}

func same[T any](v T) T { return v }

func accept[T any](v T) (T, error) { return v, nil }

func boolKey[P any](key string, ptr func(*P) *bool, opts ...settingOption) Setting {
	return field(key, SettingBool, ptr, same[bool], accept[bool], opts...)
}

// notKey is a setting that reads the opposite of a "No…" field, so keys say
// what is on.
func notKey[P any](key string, ptr func(*P) *bool, opts ...settingOption) Setting {
	return field(key, SettingBool, ptr,
		func(v bool) bool { return !v },
		func(v bool) (bool, error) { return !v, nil }, opts...)
}

func stringKey[P any](key string, ptr func(*P) *string, check func(string) error, opts ...settingOption) Setting {
	return field(key, SettingString, ptr, same[string], func(v string) (string, error) {
		if check != nil {
			if err := check(v); err != nil {
				return "", err
			}
		}
		return v, nil
	}, opts...)
}

func stringsKey[P any](key string, ptr func(*P) *[]string, opts ...settingOption) Setting {
	return field(key, SettingStrings, ptr,
		func(v []string) []string {
			if v == nil {
				return []string{}
			}
			return v
		},
		func(v []string) ([]string, error) {
			if len(v) == 0 {
				return nil, nil
			}
			return slices.Clone(v), nil
		}, opts...)
}

func entryMapKey[P, V any](key string, ptr func(*P) *map[string]V, check func(string, V) error, opts ...settingOption) Setting {
	validateOne := func(entry string, raw jsontext.Value) (V, error) {
		var v V
		if err := json.Unmarshal(raw, &v, json.RejectUnknownMembers(true)); err != nil {
			return v, wrongType(key, err)
		}
		if check != nil {
			if err := check(entry, v); err != nil {
				return v, &SettingError{Key: key, Kind: SettingInvalid, Err: err}
			}
		}
		return v, nil
	}
	s := jsonKey(key, ptr, func(m map[string]V) error {
		if check == nil {
			return nil
		}
		for entry, v := range m {
			if err := check(entry, v); err != nil {
				return err
			}
		}
		return nil
	}, opts...)
	s.Entry = true
	s.validateEntry = func(entry string, raw jsontext.Value) error {
		_, err := validateOne(entry, raw)
		return err
	}
	s.clear = func(target any) {
		p, ok := target.(*P)
		if !ok {
			panic(fmt.Sprintf("setting %s: wrong target %T", key, target))
		}
		*ptr(p) = nil
	}
	return s
}

func jsonKey[P, T any](key string, ptr func(*P) *T, check func(T) error, opts ...settingOption) Setting {
	return field(key, SettingJSON, ptr, same[T], func(v T) (T, error) {
		if rv := reflect.ValueOf(&v).Elem(); (rv.Kind() == reflect.Slice || rv.Kind() == reflect.Map) && rv.Len() == 0 {
			var zero T
			v = zero
		}
		if check != nil {
			if err := check(v); err != nil {
				return v, err
			}
		}
		return v, nil
	}, opts...)
}

// rangeKey is an int in lo..hi on multiples of step from lo, or one of
// special.
func rangeKey[P any](key string, ptr func(*P) *int, lo, hi, step int, special ...int) Setting {
	s := field(key, SettingInt, ptr, same[int], func(v int) (int, error) {
		if slices.Contains(special, v) {
			return v, nil
		}
		if v < lo || v > hi {
			return 0, &SettingError{Kind: SettingOutOfRange}
		}
		if step > 1 && (v-lo)%step != 0 {
			return 0, &SettingError{Kind: SettingOffStep}
		}
		return v, nil
	})
	s.HasRange, s.Min, s.Max, s.Step = true, int64(lo), int64(hi), int64(step)
	for _, v := range special {
		s.Special = append(s.Special, int64(v))
	}
	return s
}

// intKey is an int with no bounds, for remembered UI state.
func intKey[P any](key string, ptr func(*P) *int, opts ...settingOption) Setting {
	return field(key, SettingInt, ptr, same[int], accept[int], opts...)
}

// allowedKey is an int that takes only the values in allowed.
func allowedKey[P any](key string, ptr func(*P) *int, allowed []int) Setting {
	s := field(key, SettingInt, ptr, same[int], func(v int) (int, error) {
		if !slices.Contains(allowed, v) {
			return 0, &SettingError{Kind: SettingUnknownChoice}
		}
		return v, nil
	})
	for _, v := range allowed {
		s.Allowed = append(s.Allowed, int64(v))
	}
	return s
}

// choice names a value of an enum field.
type choice[T ~string] struct {
	name  string
	value T
}

func ch[T ~string](name string, value T) choice[T] { return choice[T]{name, value} }

// enumKey is a string field that takes the named values in choices, the
// first being its default name; custom, when set, accepts other values too.
func enumKey[P any, T ~string](key string, ptr func(*P) *T, custom func(T) bool, choices ...choice[T]) Setting {
	toWire := func(v T) string {
		for _, c := range choices {
			if c.value == v {
				return c.name
			}
		}
		for _, c := range choices {
			if string(v) == c.name {
				return c.name
			}
		}
		if custom != nil && custom(v) {
			return string(v)
		}
		return choices[0].name
	}
	fromWire := func(name string) (T, error) {
		for _, c := range choices {
			if c.name == name {
				return c.value, nil
			}
		}
		if custom != nil && custom(T(name)) {
			return T(name), nil
		}
		return "", &SettingError{Kind: SettingUnknownChoice}
	}
	s := field(key, SettingEnum, ptr, toWire, fromWire)
	for _, c := range choices {
		s.Choices = append(s.Choices, c.name)
	}
	s.Custom = custom != nil
	return s
}

var (
	settingIndex   map[string]int
	deviceSettings []Setting
	accountSetting []Setting
)

func init() {
	deviceSettings = deviceSettingList()
	accountSetting = accountSettingList()
	all := Settings()
	settingIndex = make(map[string]int, len(all))
	for i, s := range all {
		if _, dup := settingIndex[s.Key]; dup {
			panic("config: duplicate setting " + s.Key)
		}
		settingIndex[s.Key] = i
	}
}

// Settings lists every setting, device settings first, each group sorted by
// key.
func Settings() []Setting {
	return append(slices.Clone(deviceSettings), accountSetting...)
}

// SettingsIn lists the settings of scope, sorted by key.
func SettingsIn(scope SettingScope) []Setting {
	if scope == ScopeAccount {
		return slices.Clone(accountSetting)
	}
	return slices.Clone(deviceSettings)
}

// LookupSetting finds the setting named key.
func LookupSetting(key string) (Setting, bool) {
	i, ok := settingIndex[key]
	if !ok {
		return Setting{}, false
	}
	if i < len(deviceSettings) {
		return deviceSettings[i], true
	}
	return accountSetting[i-len(deviceSettings)], true
}

func sortSettings(list []Setting) []Setting {
	sort.SliceStable(list, func(i, j int) bool { return list[i].Key < list[j].Key })
	return list
}

// KeyParts splits a setting key into its dot-separated path.
func KeyParts(key string) []string { return strings.Split(key, ".") }
