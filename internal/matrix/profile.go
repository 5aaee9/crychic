// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"slices"
	"sync"
	"time"

	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/matrix/lru"
	"crychic/internal/matrix/mxerr"

	"golang.org/x/sync/singleflight"
	"maunium.net/go/mautrix/id"

	"crychic/internal/msc"
	"crychic/internal/state"
)

const (
	userProfileCacheTTL = 5 * time.Minute
	userProfileCacheMax = 512
)

// UserProfile holds the remote profile fields resolved for a user.
type UserProfile struct {
	DisplayName string
	AvatarMXC   id.ContentURIString
	BannerMXC   id.ContentURIString
	TimeZone    string
	Bio         UserBio
	Pronouns    string
}

// Nil means unknown; a fetched field may be empty.
type userProfile struct {
	displayName *string
	avatarMXC   *id.ContentURIString
	timeZone    *string
	bio         *UserBio
	banner      *id.ContentURIString
	pronouns    *string
}

// profileCache holds the profiles of users seen lately.
type profileCache struct {
	// ownMu serializes changes to the own profile with fetches of it.
	ownMu    sync.Mutex
	group    singleflight.Group
	mu       sync.Mutex
	profiles *lru.Cache[id.UserID, userProfile]
	// banners keeps each user's last fetched banner past the profile TTL, so
	// a profile shows it at once while it is fetched again.
	banners *lru.Cache[id.UserID, id.ContentURIString]
}

func (c *profileCache) get(userID id.UserID) userProfile {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.profiles == nil {
		return userProfile{}
	}
	profile, _ := c.profiles.Get(userID)
	return profile
}

func (c *profileCache) banner(userID id.UserID) (id.ContentURIString, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.banners == nil {
		return "", false
	}
	return c.banners.Get(userID)
}

// merge stores the known fields of update.
func (c *profileCache) merge(userID id.UserID, update userProfile) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.profiles == nil {
		c.profiles = lru.NewTTL[id.UserID, userProfile](userProfileCacheMax, userProfileCacheTTL)
	}
	profile, _ := c.profiles.Get(userID)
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
		if c.banners == nil {
			c.banners = lru.New[id.UserID, id.ContentURIString](userProfileCacheMax)
		}
		c.banners.Put(userID, *update.banner, 0)
	}
	if update.pronouns != nil {
		profile.pronouns = update.pronouns
	}
	c.profiles.Put(userID, profile, 0)
}

// clear drops the profiles but keeps the banners.
func (c *profileCache) clear() {
	c.mu.Lock()
	if c.profiles != nil {
		c.profiles.Clear()
	}
	c.mu.Unlock()
}

func (s *Service) cachedProfile(userID id.UserID) userProfile {
	if s == nil || userID == "" {
		return userProfile{}
	}
	return s.profiles.get(userID)
}

func (s *Service) buildUserProfile(userID id.UserID, roomID id.RoomID, p userProfile) (UserProfile, bool) {
	var out UserProfile
	if p.displayName != nil {
		out.DisplayName = *p.displayName
	}
	if p.avatarMXC != nil {
		out.AvatarMXC = *p.avatarMXC
	}
	if p.banner != nil {
		out.BannerMXC = *p.banner
	} else if b, ok := s.KnownUserBanner(userID); ok {
		out.BannerMXC = b
	}
	if p.timeZone != nil {
		out.TimeZone = *p.timeZone
	}
	if p.bio != nil {
		out.Bio = *p.bio
	}
	if rp := s.roomMemberPronouns(roomID, userID); rp != "" {
		out.Pronouns = rp
	} else if p.pronouns != nil {
		out.Pronouns = *p.pronouns
	}
	fresh := p.displayName != nil &&
		p.avatarMXC != nil &&
		p.banner != nil &&
		p.timeZone != nil &&
		p.bio != nil &&
		p.pronouns != nil
	return out, fresh
}

// CachedUserProfile returns whatever profile fields are already known in memory
// for userID (combining the TTL profile cache, long-lived banner cache, and
// room-level pronouns). fresh reports whether a full profile fetch is still
// within TTL and no network request is needed.
func (s *Service) CachedUserProfile(userID id.UserID, roomID id.RoomID) (UserProfile, bool) {
	if s == nil || userID == "" {
		return UserProfile{}, false
	}
	return s.buildUserProfile(userID, roomID, s.cachedProfile(userID))
}

// GetUserProfile returns the user's combined profile fields, using the in-memory
// TTL cache when fresh and otherwise issuing a single deduplicated profile fetch.
func (s *Service) GetUserProfile(ctx context.Context, userID id.UserID, roomID id.RoomID) (UserProfile, error) {
	if s == nil || userID == "" {
		return UserProfile{}, mxerr.ErrClientUnavailable
	}
	if cached, fresh := s.CachedUserProfile(userID, roomID); fresh {
		return cached, nil
	}
	p, err := s.fetchProfile(ctx, userID)
	if err != nil {
		return UserProfile{}, err
	}
	out, _ := s.buildUserProfile(userID, roomID, p)
	return out, nil
}

func (s *Service) fetchProfile(ctx context.Context, userID id.UserID) (userProfile, error) {
	if s == nil || s.client == nil || s.client.API == nil || s.client.Client == nil || s.client.Account == nil || userID == "" {
		return userProfile{}, mxerr.ErrClientUnavailable
	}
	value, err, _ := s.profiles.group.Do(string(userID), func() (any, error) {
		// A slow profile refresh must not overwrite a later local edit.
		if userID == s.ownUserID() {
			s.profiles.ownMu.Lock()
			defer s.profiles.ownMu.Unlock()
		}
		resp, err := s.client.API.GetProfile(ctx, &jsoncmd.GetProfileParams{UserID: userID})
		if err != nil {
			return nil, err
		}
		var displayName, tz string
		var avatarMXC, banner id.ContentURIString
		var bio UserBio
		var userPronouns string
		if resp != nil && resp.Profile != nil {
			displayName = resp.Profile.DisplayName
			avatarMXC = resp.Profile.AvatarURL.CUString()
			tz = extractTimeZoneFromProfile(resp.Profile)
			banner = extractBannerFromProfile(resp.Profile)
			userPronouns = extractPronounsFromProfile(resp.Profile)
		}
		if resp != nil && resp.Bio != nil {
			bio = userBio(resp.Bio.HTML, resp.Bio.EditSource)
		}
		profile := userProfile{
			displayName: &displayName,
			avatarMXC:   &avatarMXC,
			timeZone:    &tz,
			bio:         &bio,
			banner:      &banner,
			pronouns:    &userPronouns,
		}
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
	s.profiles.ownMu.Lock()
	defer s.profiles.ownMu.Unlock()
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
	s.profiles.merge(userID, update)
	if s.store == nil || userID != s.ownUserID() {
		return
	}
	changed := false
	s.store.WithTrackedLock(func(st *state.Store) {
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
		if p := update.pronouns; p != nil && st.Account.Pronouns != *p {
			st.Account.Pronouns = *p
			changed = true
		}
		if changed {
			st.MarkDirtyLocked(state.DomainAccount)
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

// DirectoryUser is one user found in the homeserver's user directory.
type DirectoryUser struct {
	UserID      id.UserID
	DisplayName string
	AvatarMXC   id.ContentURIString
}
