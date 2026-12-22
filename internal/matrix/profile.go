// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"slices"
	"time"

	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/matrix/lru"
	"crychic/internal/matrix/mxerr"
	"maunium.net/go/mautrix/id"

	"crychic/internal/msc"
	"crychic/internal/state"
)

const (
	userProfileCacheTTL = 5 * time.Minute
	userProfileCacheMax = 512
)

// Nil means unknown; a fetched field may be empty.
type userProfile struct {
	displayName *string
	avatarMXC   *id.ContentURIString
	timeZone    *string
	bio         *UserBio
	banner      *id.ContentURIString
}

func (s *Service) cachedProfile(userID id.UserID) userProfile {
	if s == nil || userID == "" {
		return userProfile{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.userProfiles == nil {
		return userProfile{}
	}
	profile, _ := s.userProfiles.Get(userID)
	return profile
}

func (s *Service) fetchProfile(ctx context.Context, userID id.UserID) (userProfile, error) {
	if s == nil || s.client == nil || s.client.API == nil || s.client.Client == nil || s.client.Account == nil || userID == "" {
		return userProfile{}, mxerr.ErrClientUnavailable
	}
	value, err, _ := s.userProfileGroup.Do(string(userID), func() (any, error) {
		// A slow profile refresh must not overwrite a later local edit.
		if userID == s.ownUserID() {
			s.ownProfileMu.Lock()
			defer s.ownProfileMu.Unlock()
		}
		resp, err := s.client.API.GetProfile(ctx, &jsoncmd.GetProfileParams{UserID: userID})
		if err != nil {
			return nil, err
		}
		var displayName, tz string
		var avatarMXC, banner id.ContentURIString
		var bio UserBio
		if resp != nil && resp.Profile != nil {
			displayName = resp.Profile.DisplayName
			avatarMXC = resp.Profile.AvatarURL.CUString()
			tz = extractTimeZoneFromProfile(resp.Profile)
			banner = extractBannerFromProfile(resp.Profile)
		}
		if resp != nil && resp.Bio != nil {
			bio = userBio(resp.Bio.HTML, resp.Bio.EditSource)
		}
		profile := userProfile{displayName: &displayName, avatarMXC: &avatarMXC, timeZone: &tz, bio: &bio, banner: &banner}
		s.storeProfile(userID, profile)
		return profile, nil
	})
	if err != nil {
		return userProfile{}, err
	}
	profile, _ := value.(userProfile)
	return profile, nil
}

// GetUserProperties returns the user's profile as pretty-printed JSON.
func (s *Service) GetUserProperties(ctx context.Context, userID id.UserID) (string, error) {
	if s == nil || s.client == nil || s.client.API == nil || s.client.Client == nil || s.client.Account == nil || userID == "" {
		return "", mxerr.ErrClientUnavailable
	}
	resp, err := s.client.API.GetProfile(ctx, &jsoncmd.GetProfileParams{UserID: userID})
	if err != nil {
		return "", err
	}
	profile := map[string]any{}
	if resp != nil && resp.Profile != nil {
		for k, v := range resp.Profile.Extra {
			profile[k] = v
		}
		if resp.Profile.DisplayName != "" {
			profile["displayname"] = resp.Profile.DisplayName
		}
		if !resp.Profile.AvatarURL.IsEmpty() {
			profile["avatar_url"] = resp.Profile.AvatarURL.String()
		}
	}
	return marshalPrettyJSON(profile), nil
}

func (s *Service) setOwnProfileField(ctx context.Context, params *jsoncmd.SetProfileFieldParams, update userProfile) error {
	s.ownProfileMu.Lock()
	defer s.ownProfileMu.Unlock()
	if err := s.client.API.SetProfileField(ctx, params); err != nil {
		return err
	}
	s.storeProfile(s.ownUserID(), update)
	return nil
}

// clearUnwrittenProfileForms removes the forms of name that Crychic reads
// but does not write. Readers may prefer one of them, so a stale value there
// would hide the one just written. Only other clients set them, so a missing
// field is fine.
func (s *Service) clearUnwrittenProfileForms(ctx context.Context, name msc.Name) error {
	written := name.Writes()
	for _, field := range name.Reads() {
		if slices.Contains(written, field) {
			continue
		}
		if err := s.client.API.SetProfileField(ctx, &jsoncmd.SetProfileFieldParams{Field: field}); err != nil && !isNotFound(err) {
			return err
		}
	}
	return nil
}

func (s *Service) storeProfile(userID id.UserID, update userProfile) {
	s.mu.Lock()
	if s.userProfiles == nil {
		s.userProfiles = lru.NewTTL[id.UserID, userProfile](userProfileCacheMax, userProfileCacheTTL)
	}
	profile, _ := s.userProfiles.Get(userID)
	if update.displayName != nil {
		profile.displayName = update.displayName
	}
	if update.avatarMXC != nil {
		profile.avatarMXC = update.avatarMXC
	}
	if update.timeZone != nil {
		profile.timeZone = update.timeZone
	}
	if update.bio != nil {
		profile.bio = update.bio
	}
	if update.banner != nil {
		profile.banner = update.banner
		if s.knownBanners == nil {
			s.knownBanners = lru.New[id.UserID, id.ContentURIString](userProfileCacheMax)
		}
		s.knownBanners.Put(userID, *update.banner, 0)
	}
	s.userProfiles.Put(userID, profile, 0)
	s.mu.Unlock()
	if s.store == nil || userID != s.ownUserID() {
		return
	}
	changed := false
	s.store.WithLock(func(st *state.Store) {
		if tz := update.timeZone; tz != nil && st.Account.TimeZone != *tz {
			st.Account.TimeZone = *tz
			changed = true
		}
		if bio := update.bio; bio != nil && (st.Account.Bio != bio.EditSource || st.Account.BioHTML != bio.HTML) {
			st.Account.Bio, st.Account.BioHTML = bio.EditSource, bio.HTML
			changed = true
		}
		if banner := update.banner; banner != nil && st.Account.BannerMXC != *banner {
			st.Account.BannerMXC = *banner
			changed = true
		}
	})
	if changed {
		s.notify()
	}
}

func (s *Service) cachedDirectoryUser(userID id.UserID) (DirectoryUser, bool) {
	p := s.cachedProfile(userID)
	if p.displayName == nil || p.avatarMXC == nil {
		return DirectoryUser{}, false
	}
	return DirectoryUser{UserID: userID, DisplayName: *p.displayName, AvatarMXC: *p.avatarMXC}, true
}

func (s *Service) lookupCachedUser(ctx context.Context, userID id.UserID) (DirectoryUser, error) {
	if u, ok := s.cachedDirectoryUser(userID); ok {
		return u, nil
	}
	p, err := s.fetchProfile(ctx, userID)
	if err != nil {
		return DirectoryUser{}, err
	}
	return DirectoryUser{UserID: userID, DisplayName: *p.displayName, AvatarMXC: *p.avatarMXC}, nil
}
