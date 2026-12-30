// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package translation

// AvailabilityStatus describes whether a language pair can be used now.
type AvailabilityStatus string

const (
	Available               AvailabilityStatus = "available"
	Unavailable             AvailabilityStatus = "unavailable"
	CredentialsRequired     AvailabilityStatus = "credentials_required"
	ServiceRequired         AvailabilityStatus = "service_required"
	ModelRequired           AvailabilityStatus = "model_required"
	UnsupportedLanguagePair AvailabilityStatus = "unsupported_language_pair"
)

// Availability reports the status and an optional underlying cause.
// When Status is ModelRequired, Language optionally identifies the missing language model.
type Availability struct {
	Status   AvailabilityStatus
	Language Language
	Err      error
}
