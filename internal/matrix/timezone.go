// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"crychic/internal/matrix/mxerr"
	"crychic/internal/msc"

	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	_ "time/tzdata"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"
)

// ParseTimeZone validates an IANA Time Zone Database identifier (MSC4175 / Matrix v1.16)
// and returns its *time.Location. Empty values, Go's "Local" pseudo-location,
// whitespace-padded strings, and path-like names are rejected.
func ParseTimeZone(raw string) (*time.Location, bool) {
	if raw == "" || raw == "Local" || strings.TrimSpace(raw) != raw {
		return nil, false
	}
	if strings.HasPrefix(raw, "/") || strings.Contains(raw, "..") || strings.ContainsAny(raw, "\\\x00") {
		return nil, false
	}
	loc, err := time.LoadLocation(raw)
	if err != nil || loc == nil {
		return nil, false
	}
	return loc, true
}

// FormatUTCOffset formats a UTC offset in seconds as "UTC", "UTC+9", "UTC-5",
// or "UTC+5:30".
func FormatUTCOffset(offsetSec int) string {
	if offsetSec == 0 {
		return "UTC"
	}
	sign := "+"
	if offsetSec < 0 {
		sign = "-"
		offsetSec = -offsetSec
	}
	hours := offsetSec / 3600
	mins := (offsetSec % 3600) / 60
	if mins == 0 {
		return fmt.Sprintf("UTC%s%d", sign, hours)
	}
	return fmt.Sprintf("UTC%s%d:%02d", sign, hours, mins)
}

// DetectSystemTimeZone returns the host's IANA time zone name when it can be
// determined cleanly, or "" when unknown (for example in minimal containers).
func DetectSystemTimeZone() string {
	return detectSystemTimeZone(
		os.Getenv("TZ"),
		time.Local.String(),
		filepath.EvalSymlinks,
		os.Readlink,
		os.ReadFile,
	)
}

func detectSystemTimeZone(
	tzEnv string,
	localName string,
	evalSymlinks func(string) (string, error),
	readLink func(string) (string, error),
	readFile func(string) ([]byte, error),
) string {
	if tz := strings.TrimSpace(tzEnv); tz != "" {
		if path, ok := strings.CutPrefix(tz, ":"); ok {
			if name := timeZoneFromPath(path, evalSymlinks, readLink); name != "" {
				return name
			}
		} else if _, ok := ParseTimeZone(tz); ok {
			return tz
		}
	}
	if _, ok := ParseTimeZone(localName); ok {
		return localName
	}
	if name := timeZoneFromPath("/etc/localtime", evalSymlinks, readLink); name != "" {
		return name
	}
	if readFile != nil {
		if data, err := readFile("/etc/timezone"); err == nil {
			if tz := strings.TrimSpace(string(data)); tz != "" {
				if _, ok := ParseTimeZone(tz); ok {
					return tz
				}
			}
		}
	}
	return ""
}

func timeZoneFromPath(
	path string,
	evalSymlinks func(string) (string, error),
	readLink func(string) (string, error),
) string {
	if path == "" {
		return ""
	}
	if evalSymlinks != nil {
		if resolved, err := evalSymlinks(path); err == nil {
			if name := extractZoneinfoName(resolved); name != "" {
				return name
			}
		}
	}
	if readLink != nil {
		if target, err := readLink(path); err == nil {
			if name := extractZoneinfoName(target); name != "" {
				return name
			}
		}
	}
	return extractZoneinfoName(path)
}

func extractZoneinfoName(path string) string {
	normalized := strings.ReplaceAll(path, "\\", "/")
	const marker = "/zoneinfo/"
	idx := strings.LastIndex(normalized, marker)
	if idx < 0 {
		return ""
	}
	candidate := strings.TrimPrefix(normalized[idx+len(marker):], "/")
	if trimmed, ok := strings.CutPrefix(candidate, "posix/"); ok {
		candidate = trimmed
	} else if trimmed, ok := strings.CutPrefix(candidate, "right/"); ok {
		candidate = trimmed
	}
	if _, ok := ParseTimeZone(candidate); !ok {
		return ""
	}
	return candidate
}

func extractTimeZoneFromProfile(resp *mautrix.RespUserProfile) string {
	if resp == nil || resp.Extra == nil {
		return ""
	}
	raw, ok := resp.Extra[msc.ProfileTimeZone.ReadForm()].(string)
	if !ok {
		return ""
	}
	if _, valid := ParseTimeZone(raw); !valid {
		return ""
	}
	return raw
}

// classifyTimeZoneError maps a homeserver that does not implement MSC4133 /
// Matrix v1.16 profile fields to ErrTimeZoneUnsupported, while letting other
// homeserver errors (such as M_FORBIDDEN or M_LIMIT_EXCEEDED) pass through.
func classifyTimeZoneError(err error) error {
	if err == nil {
		return nil
	}
	if mxerr.IsEndpointUnsupported(err, http.StatusMethodNotAllowed) {
		return ErrTimeZoneUnsupported
	}
	return err
}

func (s *Service) cachedUserTimeZone(userID id.UserID) (string, bool) {
	if tz := s.cachedProfile(userID).timeZone; tz != nil {
		return *tz, true
	}
	return "", false
}

// GetUserTimeZone returns the user's validated m.tz, or "" if absent or invalid.
func (s *Service) GetUserTimeZone(ctx context.Context, userID id.UserID) (string, error) {
	if tz, ok := s.cachedUserTimeZone(userID); ok {
		return tz, nil
	}
	return s.fetchUserTimeZone(ctx, userID)
}

func (s *Service) fetchUserTimeZone(ctx context.Context, userID id.UserID) (string, error) {
	profile, err := s.fetchProfile(ctx, userID)
	if err != nil {
		return "", err
	}
	return *profile.timeZone, nil
}

func (s *Service) ownUserID() id.UserID {
	if s == nil {
		return ""
	}
	if s.store != nil {
		if uid := s.selfUserID(); uid != "" {
			return uid
		}
	}
	if s.client != nil && s.client.Client != nil {
		return s.client.Client.UserID
	}
	return ""
}
