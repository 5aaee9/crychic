// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/v2"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/rs/zerolog"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli"
	"crychic/internal/matrix/delayed"
	"crychic/internal/msc"
)

const serverCapabilitiesTimeout = 30 * time.Second

// ServerCapabilities summarizes what the homeserver lets this account do,
// from /capabilities and the media /config endpoint.
type ServerCapabilities struct {
	ForgetForcedUponLeave bool
	Loaded                bool
	CanSetDisplayName     bool
	CanSetAvatar          bool
	CanSetTimeZone        bool
	CanSetBio             bool
	CanSetBanner          bool
	CanSetPronouns        bool
	// CanChangePassword is m.change_password, which defaults to true.
	CanChangePassword bool
	// CanChangeThreePIDs is m.3pid_changes, which defaults to true.
	CanChangeThreePIDs bool
	// CanGetLoginToken is m.get_login_token: the account may create tokens
	// that sign another device in. Unlike the other booleans it defaults to
	// false, as the spec says clients assume it is off when not listed.
	CanGetLoginToken bool
	// DefaultRoomVersion is empty when the server does not advertise
	// m.room_versions. The spec fallback ("1" as the only stable version)
	// would turn every upgrade offer into a downgrade, so none is offered.
	DefaultRoomVersion id.RoomVersion
	StableRoomVersions []id.RoomVersion
	// UploadSizeLimit is the server's m.upload.size in bytes, or 0 when unknown.
	UploadSizeLimit int64
	// PreviewURLEnabled is MSC4452's m.preview_url; servers that do not
	// advertise it are assumed to serve previews.
	PreviewURLEnabled bool
	// DelayedEvents is MSC4140 support for sending events later.
	DelayedEvents delayed.Support
}

func defaultServerCapabilities() ServerCapabilities {
	return ServerCapabilities{CanSetDisplayName: true, CanSetAvatar: true, CanChangePassword: true, CanChangeThreePIDs: true, PreviewURLEnabled: true}
}

// RoomUpgradeTarget returns the room version to offer when upgrading a room
// currently at version current, following the m.room_versions rules.
func (c ServerCapabilities) RoomUpgradeTarget(current string) (id.RoomVersion, bool) {
	if current == "" {
		current = "1"
	}
	def := c.DefaultRoomVersion
	if def == "" || string(def) == current {
		return "", false
	}
	if !slices.Contains(c.StableRoomVersions, id.RoomVersion(current)) {
		return def, true
	}
	// A stable room is only offered the default when it is a newer numbered version.
	cur, curErr := strconv.Atoi(current)
	next, nextErr := strconv.Atoi(string(def))
	return def, curErr == nil && nextErr == nil && next > cur
}

type capProfileFields struct {
	Enabled    bool     `json:"enabled"`
	Allowed    []string `json:"allowed"`
	Disallowed []string `json:"disallowed"`
}

func (p *capProfileFields) canSet(field string) bool {
	if !p.Enabled {
		return false
	}
	if p.Allowed != nil {
		return slices.Contains(p.Allowed, field)
	}
	return !slices.Contains(p.Disallowed, field)
}

func parseServerCapabilities(caps *mautrix.RespCapabilities, media *mautrix.RespMediaConfig, versions *mautrix.RespVersions) ServerCapabilities {
	out := defaultServerCapabilities()
	out.Loaded = true
	if media != nil && media.UploadSize > 0 {
		out.UploadSizeLimit = media.UploadSize
	}
	if caps == nil || caps.Capabilities == nil {
		out.DelayedEvents = delayed.ParseSupport(nil, versions)
		return out
	}
	c := caps.Capabilities
	out.CanChangePassword = c.ChangePassword.IsEnabled()
	out.CanChangeThreePIDs = c.ThreePIDChanges.IsEnabled()
	// Not IsEnabled: mautrix treats an absent capability as enabled.
	out.CanGetLoginToken = c.GetLoginToken != nil && c.GetLoginToken.Enabled
	out.DelayedEvents = delayed.ParseSupport(c.Custom, versions)
	// m.profile_fields supersedes the deprecated m.set_displayname and m.set_avatar_url.
	if pf, ok := parseProfileFields(customCapability(c.Custom, msc.ProfileFieldsCapability)); ok {
		out.CanSetDisplayName = pf.canSet("displayname")
		out.CanSetAvatar = pf.canSet("avatar_url")
		out.CanSetTimeZone = pf.canSet(msc.ProfileTimeZone.ReadForm())
		out.CanSetBio = pf.canSet(msc.Biography.Unstable)
		out.CanSetBanner = pf.canSet(msc.ProfileBanner.Unstable)
		out.CanSetPronouns = pf.canSet(msc.Pronouns.WriteForm())
	} else {
		out.CanSetDisplayName = c.SetDisplayname.IsEnabled()
		out.CanSetAvatar = c.SetAvatarURL.IsEnabled()
		// Per Matrix v1.16, when m.profile_fields is absent, custom profile fields are
		// supported if /versions advertises v1.16+ or MSC4133.
		out.CanSetTimeZone = versions.Supports(msc.ProfileFieldsStableFeature) ||
			versions.Supports(msc.ProfileFieldsFeature)
		out.CanSetBio = out.CanSetTimeZone
		out.CanSetBanner = out.CanSetTimeZone
		out.CanSetPronouns = out.CanSetTimeZone
	}
	if raw, ok := c.Custom[msc.ForgetForcedUponLeave.ReadForm()].(map[string]any); ok {
		out.ForgetForcedUponLeave, _ = raw["enabled"].(bool)
	}
	if preview, ok := customCapability(c.Custom, msc.PreviewURLCapability).(map[string]any); ok {
		if enabled, ok := preview["enabled"].(bool); ok {
			out.PreviewURLEnabled = enabled
		}
	}
	if rv := c.RoomVersions; rv != nil && rv.Default != "" {
		out.DefaultRoomVersion = id.RoomVersion(rv.Default)
		out.StableRoomVersions = append(out.StableRoomVersions, out.DefaultRoomVersion)
		for v, stability := range rv.Available {
			if stability == mautrix.CapRoomVersionStable && v != rv.Default {
				out.StableRoomVersions = append(out.StableRoomVersions, id.RoomVersion(v))
			}
		}
	}
	return out
}

// customCapability returns the first of name's forms the server advertises.
func customCapability(custom map[string]any, name msc.Name) any {
	for _, key := range name.Reads() {
		if raw := custom[key]; raw != nil {
			return raw
		}
	}
	return nil
}

func parseProfileFields(raw any) (capProfileFields, bool) {
	var pf capProfileFields
	if raw == nil {
		return pf, false
	}
	data, err := json.Marshal(raw)
	if err != nil || json.Unmarshal(data, &pf) != nil {
		return pf, false
	}
	return pf, true
}

// ServerCapabilities returns the homeserver capabilities for the current
// account, or permissive defaults before they have been fetched.
func (s *Service) ServerCapabilities() ServerCapabilities { return s.caps.Get() }

type capabilities struct {
	mu             sync.Mutex
	value          ServerCapabilities
	stopped        bool
	fetching       bool
	cancel         context.CancelFunc
	wg             sync.WaitGroup
	client         func() *hicli.HiClient
	log            zerolog.Logger
	onForcedForget func(context.Context)
	onChanged      func(ServerCapabilities)
}

func (s *capabilities) Get() ServerCapabilities {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.value
}

func (s *capabilities) Fetch(ctx context.Context) {
	s.mu.Lock()
	if s.stopped || s.value.Loaded || s.fetching {
		s.mu.Unlock()
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), serverCapabilitiesTimeout)
	s.fetching = true
	s.cancel = cancel
	s.wg.Add(1)
	s.mu.Unlock()
	defer func() {
		cancel()
		s.mu.Lock()
		s.fetching = false
		s.cancel = nil
		s.mu.Unlock()
		s.wg.Done()
	}()

	client := s.client()
	if client == nil || client.Client == nil || !client.IsLoggedIn() {
		return
	}
	caps, err := client.Client.Capabilities(ctx)
	if err != nil {
		if ctx.Err() != context.Canceled {
			s.log.Warn().Err(err).Msg("Failed to fetch server capabilities")
		}
		return
	}
	// Apply the retention policy before waiting for unrelated media and version requests.
	forced := parseServerCapabilities(caps, nil, nil).ForgetForcedUponLeave
	client.ForgetForcedUponLeave.Store(forced)
	if forced {
		s.mu.Lock()
		s.value.ForgetForcedUponLeave = true
		s.mu.Unlock()
		s.onForcedForget(ctx)
	}
	if client.Client.SpecVersions == nil {
		if err := client.CheckServerVersions(ctx); err != nil {
			if ctx.Err() != context.Canceled {
				s.log.Warn().Err(err).Msg("Failed to fetch server versions")
			}
		}
	}
	var media *mautrix.RespMediaConfig
	if !client.IsGuest() {
		media, err = client.Client.GetMediaConfig(ctx)
		if err != nil {
			if ctx.Err() != context.Canceled {
				s.log.Warn().Err(err).Msg("Failed to fetch media config, upload limit unknown")
			}
		}
	}
	if ctx.Err() != nil {
		return
	}
	sc := parseServerCapabilities(caps, media, client.Client.SpecVersions)
	s.mu.Lock()
	s.value = sc
	s.mu.Unlock()
	s.onChanged(sc)
}

func (s *capabilities) Stop() {
	s.mu.Lock()
	s.stopped = true
	cancel := s.cancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.wg.Wait()
}

func (s *capabilities) Reset() {
	s.mu.Lock()
	cancel := s.cancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.wg.Wait()

	client := s.client()
	s.mu.Lock()
	defaults := defaultServerCapabilities()
	s.value = defaults
	if client != nil {
		client.ForgetForcedUponLeave.Store(false)
	}
	s.mu.Unlock()
	s.onChanged(defaults)
}
