// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package secretstoretest

import "crychic/internal/secretstore"

// Faulty stores secrets in memory and fails reads or writes on request. The
// zero value is ready for use. It is not safe for concurrent use.
type Faulty struct {
	Values            map[string]string
	ReadErr, WriteErr error
}

var _ secretstore.Store = (*Faulty)(nil)

func (s *Faulty) Get(name string) (string, bool, error) {
	value, ok := s.Values[name]
	return value, ok, s.ReadErr
}

func (s *Faulty) Set(name, value string) error {
	if s.WriteErr != nil {
		return s.WriteErr
	}
	if s.Values == nil {
		s.Values = make(map[string]string)
	}
	s.Values[name] = value
	return nil
}

func (s *Faulty) Delete(name string) error { delete(s.Values, name); return nil }
