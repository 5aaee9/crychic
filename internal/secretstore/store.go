// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package secretstore

import "github.com/nsgo-dev/nsgo/core"

// Store keeps small application secrets in the platform's protected store.
type Store interface {
	Get(account string) (string, bool, error)
	Set(account, value string) error
	Delete(account string) error
}

// BackendInfo describes the platform secret store backing a Store.
type BackendInfo struct {
	Kind      string
	Name      string
	Detail    string
	Service   string
	Available bool
}

// Describer is optionally implemented by a Store to report backend metadata
// without prompting the user or reading secrets.
type Describer interface {
	DescribeBackend() BackendInfo
}

// Describe returns backend metadata for store. It returns a zero BackendInfo
// when store is nil or does not expose backend details.
func Describe(store Store) BackendInfo {
	if store == nil {
		return BackendInfo{}
	}
	if d, ok := store.(Describer); ok {
		return d.DescribeBackend()
	}
	switch s := store.(type) {
	case core.Secrets:
		return fromCoreSecrets(s)
	case *core.Secrets:
		if s == nil {
			return BackendInfo{}
		}
		return fromCoreSecrets(*s)
	default:
		return BackendInfo{}
	}
}

func fromCoreSecrets(s core.Secrets) BackendInfo {
	b := s.Backend()
	return BackendInfo{
		Kind:      string(b.Kind),
		Name:      b.Name,
		Detail:    b.Detail,
		Service:   s.Service,
		Available: b.Available,
	}
}
