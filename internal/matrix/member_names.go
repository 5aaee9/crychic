package matrix

import (
	"strings"
	"unicode"

	"crychic/internal/state"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

// A member's display name is shown with their user ID beside it when it is
// not unique among the room's joined and invited members, so that no one can
// pass for another member (Matrix spec, "Calculating the display name for a
// user"). Names are compared after folding away case, accents, invisible
// characters and width variants, so look-alikes clash too. s.memberNameKeys
// counts the joined and invited members of each room by folded name.

// countsTowardNameClash reports whether a member with this membership takes
// part in the uniqueness check: the spec counts joined and invited members.
func countsTowardNameClash(membership string) bool {
	return membership == string(event.MembershipJoin) || membership == string(event.MembershipInvite)
}

var nameFolder = cases.Fold()

// memberNameKey folds name for clash checks. It is "" for a name that shows
// nothing, which counts as no name at all.
func memberNameKey(name string) string {
	if name == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range norm.NFKD.String(name) {
		if isHiddenNameRune(r) {
			continue
		}
		b.WriteRune(r)
	}
	if b.Len() == 0 {
		return ""
	}
	return nameFolder.String(b.String())
}

// isHiddenNameRune reports runes that change nothing a reader can see in a
// name: spaces, combining marks, format and control characters, and blank
// fillers.
func isHiddenNameRune(r rune) bool {
	switch {
	case unicode.IsSpace(r),
		unicode.Is(unicode.Mn, r),
		unicode.Is(unicode.Me, r),
		unicode.Is(unicode.Cf, r),
		unicode.Is(unicode.Cc, r),
		unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r),
		r == '\u2800': // braille pattern blank
		return true
	}
	return false
}

// isBidiControl reports the marks and explicit embeddings, overrides and
// isolates that change the direction text is shown in.
func isBidiControl(r rune) bool {
	switch {
	case r == '\u061c', r == '\u200e', r == '\u200f':
		return true
	case r >= '\u202a' && r <= '\u202e':
		return true
	case r >= '\u2066' && r <= '\u2069':
		return true
	}
	return false
}

// leaksDirection reports the bidi controls whose effect runs past the name
// into whatever is shown after it.
func leaksDirection(r rune) bool {
	return (r >= '\u202a' && r <= '\u202e') || (r >= '\u2066' && r <= '\u2069')
}

// nameAlwaysNeedsUserID reports a name that needs the user ID beside it even
// when no one else has it: one that looks like a user ID, or that reorders
// its own text so it can mimic another name.
func nameAlwaysNeedsUserID(name string) bool {
	if strings.IndexFunc(name, isBidiControl) >= 0 {
		return true
	}
	key := memberNameKey(name)
	at := strings.IndexByte(key, '@')
	if at < 0 {
		return false
	}
	rest := key[at+1:]
	colon := strings.IndexByte(rest, ':')
	return colon > 0 && colon < len(rest)-1
}

// memberLabel is the name to show for uid: their display name, with their
// user ID beside it when the name is ambiguous, or the user ID when they have
// no name. others is how many other joined or invited members have a name that
// folds the same; pass 0 to ignore clashes. A name that can pass for a user ID
// or reorders itself keeps the user ID regardless.
func memberLabel(uid id.UserID, name string, others int) string {
	if memberNameKey(name) == "" {
		return string(uid)
	}
	shown := strings.Map(func(r rune) rune {
		if leaksDirection(r) {
			return -1
		}
		return r
	}, name)
	if shown == string(uid) {
		return shown
	}
	if others > 0 || nameAlwaysNeedsUserID(name) {
		return shown + " (" + string(uid) + ")"
	}
	return shown
}

// setMemberMetaLocked records uid's member state in roomID and keeps the
// clash counts in step. s.mu must be held.
func (s *Service) setMemberMetaLocked(roomID id.RoomID, uid id.UserID, meta memberMeta) {
	if s.memberNames == nil {
		s.memberNames = make(map[id.RoomID]map[id.UserID]memberMeta)
	}
	members := s.memberNames[roomID]
	if members == nil {
		members = make(map[id.UserID]memberMeta)
		s.memberNames[roomID] = members
	}
	if prev, ok := members[uid]; ok {
		s.countMemberNameLocked(roomID, prev, -1)
	}
	members[uid] = meta
	s.countMemberNameLocked(roomID, meta, 1)
}

func (s *Service) countMemberNameLocked(roomID id.RoomID, meta memberMeta, delta int) {
	if !countsTowardNameClash(meta.Membership) {
		return
	}
	key := memberNameKey(meta.DisplayName)
	if key == "" {
		return
	}
	if s.memberNameKeys == nil {
		s.memberNameKeys = make(map[id.RoomID]map[string]int)
	}
	counts := s.memberNameKeys[roomID]
	if counts == nil {
		if delta < 0 {
			return
		}
		counts = make(map[string]int)
		s.memberNameKeys[roomID] = counts
	}
	if n := counts[key] + delta; n > 0 {
		counts[key] = n
	} else {
		delete(counts, key)
	}
}

// dropMemberNamesLocked forgets roomID's member state. s.mu must be held.
func (s *Service) dropMemberNamesLocked(roomID id.RoomID) {
	delete(s.memberNames, roomID)
	delete(s.memberNameKeys, roomID)
}

// clearMemberNamesLocked forgets the member state of every room. s.mu must be
// held.
func (s *Service) clearMemberNamesLocked() {
	clear(s.memberNames)
	clear(s.memberNameKeys)
}

// memberLabelLocked is memberLabel for a member whose state roomID holds.
// s.mu must be held.
func (s *Service) memberLabelLocked(roomID id.RoomID, uid id.UserID, meta memberMeta) string {
	others := 0
	if key := memberNameKey(meta.DisplayName); key != "" && !s.noNameDisambiguation.Load() {
		others = s.memberNameKeys[roomID][key]
		if countsTowardNameClash(meta.Membership) {
			others--
		}
	}
	return memberLabel(uid, meta.DisplayName, max(others, 0))
}

// hasNameClash reports whether two members of a room share a folded name,
// the only case the disambiguation setting changes a label.
func hasNameClash(counts map[string]int) bool {
	for _, n := range counts {
		if n > 1 {
			return true
		}
	}
	return false
}

// SetNameDisambiguation sets whether a display name that another member of
// the room shares shows the user ID beside it, and relabels the loaded rooms
// where a name is shared. It walks every member of those rooms, so callers on
// the UI thread run it in the background.
func (s *Service) SetNameDisambiguation(on bool) {
	if s == nil || s.noNameDisambiguation.Swap(!on) == !on || s.store == nil {
		return
	}
	s.mu.Lock()
	var rooms []id.RoomID
	for roomID, counts := range s.memberNameKeys {
		if hasNameClash(counts) {
			rooms = append(rooms, roomID)
		}
	}
	s.mu.Unlock()
	if len(rooms) == 0 {
		return
	}
	s.store.WithLock(func(st *state.Store) {
		for _, roomID := range rooms {
			encrypted := false
			if r := st.Rooms[roomID]; r != nil {
				encrypted = r.IsEncrypted
			}
			s.mu.Lock()
			members := s.buildMembersWithEncryptionLocked(roomID, encrypted)
			s.mu.Unlock()
			st.Members[roomID] = members
			st.MembersRev[roomID]++
			s.backfillTimelineProfilesLocked(st, roomID)
		}
	})
	s.notify()
}
