// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state

import (
	"cmp"
	"hash/fnv"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

const (
	SpaceIDHome id.RoomID = "__crychic_home__"
	SpaceIDDMs  id.RoomID = "__crychic_dms__"
)

// ChangeDomain identifies one or more reactive state domains mutated under the
// store write lock.
type ChangeDomain uint16

const (
	DomainRoomList ChangeDomain = 1 << iota
	DomainTimeline
	DomainAccount
	DomainMembers
	DomainPresence
	DomainCalls
	DomainThreads
	DomainInvites
	DomainScheduled
	DomainAll = DomainRoomList | DomainTimeline | DomainAccount | DomainMembers | DomainPresence | DomainCalls | DomainThreads | DomainInvites | DomainScheduled
)

const (
	domainIdxRoomList = iota
	domainIdxTimeline
	domainIdxAccount
	domainIdxMembers
	domainIdxPresence
	domainIdxCalls
	domainIdxThreads
	domainIdxInvites
	domainIdxScheduled
	domainCount
)

// Store holds all client UI state guarded by an RWMutex for thread-safe
// background sync ingestion and lock-minimal UI reads.
type Store struct {
	mu       sync.RWMutex
	writeRev uint64
	// Per-domain monotonic write counters bumped in O(1) by MarkDirtyLocked /
	// MarkRoomDirtyLocked so UI domain observers never scan or clone maps.
	domainRev       [domainCount]uint64
	allTimelinesRev uint64
	allThreadsRev   uint64
	roomTimelineRev map[id.RoomID]uint64
	roomThreadRev   map[id.RoomID]uint64
	unattributedRev uint64
	dirtyInLock     bool
	// RoomListRev records list invalidations that may accompany changes to the selected timeline.
	RoomListRev uint64

	Account        AccountState
	IdentityServer IdentityServerState
	Verification   Verification

	Spaces     []Space
	SpaceEdges map[id.RoomID][]id.RoomID
	// SpaceChildOrders holds, per space, the valid orders its children set.
	SpaceChildOrders map[id.RoomID]map[id.RoomID]string
	SpaceHierarchy   map[id.RoomID]SpaceHierarchy
	Rooms            map[id.RoomID]*Room
	LeftRooms        map[id.RoomID]*LeftRoom
	Invites          map[id.RoomID]Invite
	Timelines        map[id.RoomID][]*Message
	TimelineRev      map[id.RoomID]uint64
	FocusedTimelines map[id.RoomID]*FocusedTimeline
	focusedSeq       uint64
	ThreadTimelines  map[id.RoomID]*ThreadTimeline
	threadSeq        uint64
	Members          map[id.RoomID][]Member
	MembersRev       map[id.RoomID]uint64
	Typing           map[id.RoomID][]string
	Presence         map[id.UserID]PresenceState
	StatusMessages   map[id.UserID]string
	// PresenceRev lets a writer announce a presence change. RoomRevisions also
	// compares Presence and StatusMessages, so a plain map write needs no bump.
	PresenceRev uint64

	// Per-room persisted last read position
	ReadPositions map[id.RoomID]ReadPosition

	// Per-room latest read receipt per user (single source of truth; each user
	// can appear on at most one message in a room's main timeline).
	ReadReceipts map[id.RoomID]map[id.UserID]Receipt
	ReceiptsRev  map[id.RoomID]uint64

	// Per-room pinned messages (most recently pinned first).
	PinnedMessages map[id.RoomID][]PinnedMessage

	// Per-room thread summaries keyed by thread root.
	Threads    map[id.RoomID]map[id.EventID]ThreadSummary
	ThreadsRev map[id.RoomID]uint64
	// Per-room unread counts of threads with unread replies, keyed by root.
	ThreadUnread map[id.RoomID]map[id.EventID]UnreadCounts
	// FollowedThreads holds the roots of ThreadUnread whose counts the room's
	// own counts include: threads the user took part in or is mentioned in.
	FollowedThreads map[id.RoomID]map[id.EventID]bool
	// UnreadMentions holds, per room, unread messages that mention, reply to,
	// or highlight the user, in chronological order (oldest first).
	UnreadMentions map[id.RoomID][]UnreadMention

	// Per-room messages the homeserver holds to send later, in send order.
	Scheduled map[id.RoomID][]ScheduledMessage

	// Calls holds call state for rooms with a call slot, or with a call active.
	Calls map[id.RoomID]RoomCall
	// IncomingCalls holds, per room, the invite to its call that this account should answer.
	IncomingCalls map[id.RoomID]IncomingCall
	// CallsRev counts changes to Calls and IncomingCalls.
	CallsRev uint64

	// HomeHidesSpaceRooms leaves rooms listed in a joined space out of Home.
	HomeHidesSpaceRooms bool
	// HideJoinLeaves leaves members joining and leaving out of room previews.
	HideJoinLeaves bool
	// HideDeletedMessages leaves deleted message placeholders out of room previews.
	HideDeletedMessages bool
}

// NewStore creates an initialized empty state store.
func NewStore() *Store {
	s := &Store{
		SpaceEdges:       make(map[id.RoomID][]id.RoomID),
		SpaceChildOrders: make(map[id.RoomID]map[id.RoomID]string),
		SpaceHierarchy:   make(map[id.RoomID]SpaceHierarchy),
		Rooms:            make(map[id.RoomID]*Room),
		LeftRooms:        make(map[id.RoomID]*LeftRoom),
		Invites:          make(map[id.RoomID]Invite),
		Timelines:        make(map[id.RoomID][]*Message),
		TimelineRev:      make(map[id.RoomID]uint64),
		FocusedTimelines: make(map[id.RoomID]*FocusedTimeline),
		ThreadTimelines:  make(map[id.RoomID]*ThreadTimeline),
		Members:          make(map[id.RoomID][]Member),
		MembersRev:       make(map[id.RoomID]uint64),
		Typing:           make(map[id.RoomID][]string),
		Presence:         make(map[id.UserID]PresenceState),
		StatusMessages:   make(map[id.UserID]string),
		ReadPositions:    make(map[id.RoomID]ReadPosition),
		ReadReceipts:     make(map[id.RoomID]map[id.UserID]Receipt),
		ReceiptsRev:      make(map[id.RoomID]uint64),
		PinnedMessages:   make(map[id.RoomID][]PinnedMessage),
		Threads:          make(map[id.RoomID]map[id.EventID]ThreadSummary),
		ThreadsRev:       make(map[id.RoomID]uint64),
		ThreadUnread:     make(map[id.RoomID]map[id.EventID]UnreadCounts),
		FollowedThreads:  make(map[id.RoomID]map[id.EventID]bool),
		UnreadMentions:   make(map[id.RoomID][]UnreadMention),
		Scheduled:        make(map[id.RoomID][]ScheduledMessage),
		Calls:            make(map[id.RoomID]RoomCall),
		IncomingCalls:    make(map[id.RoomID]IncomingCall),
		roomTimelineRev:  make(map[id.RoomID]uint64),
		roomThreadRev:    make(map[id.RoomID]uint64),
	}
	s.RebuildSpacesLocked()
	return s
}

// ColorIndexFor computes a deterministic palette index for any ID/name.
func ColorIndexFor(key string) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	return int(h.Sum32() % 10)
}

// AbbrFor extracts a clean 1-2 rune abbreviation for avatars.
func AbbrFor(name string) string {
	s := strings.TrimSpace(name)
	s = strings.TrimLeft(s, "#@!«「『\"' ")
	if s == "" {
		return "?"
	}
	r, _ := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError {
		return "?"
	}
	return strings.ToUpper(string(r))
}

// WithLock executes fn while holding the write lock. Because raw callers may
// mutate fields directly without tagging domains, WithLock conservatively marks
// the write unattributed so all UI domain observers refresh. Production writers
// should use WithTrackedLock, WithDomainLock, or WithRoomLock.
func (s *Store) WithLock(fn func(st *Store)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dirtyInLock = false
	fn(s)
	s.writeRev++
	s.unattributedRev++
}

// WithTrackedLock executes fn while holding the write lock and publishes only
// the domains explicitly marked by Store mutators, MarkDirtyLocked, or
// MarkRoomDirtyLocked. Returning without marking anything leaves all revisions
// unchanged.
func (s *Store) WithTrackedLock(fn func(st *Store)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dirtyInLock = false
	fn(s)
	if s.dirtyInLock {
		s.writeRev++
	}
}

// WithDomainLock executes fn while holding the write lock and marks domains
// dirty in O(1).
func (s *Store) WithDomainLock(domains ChangeDomain, fn func(st *Store)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dirtyInLock = false
	fn(s)
	s.MarkDirtyLocked(domains)
	if s.dirtyInLock {
		s.writeRev++
	}
}

// WithRoomLock executes fn while holding the write lock and marks roomID dirty
// for domains in O(1).
func (s *Store) WithRoomLock(roomID id.RoomID, domains ChangeDomain, fn func(st *Store)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dirtyInLock = false
	fn(s)
	s.MarkRoomDirtyLocked(roomID, domains)
	if s.dirtyInLock {
		s.writeRev++
	}
}

// MarkDirtyLocked records that global domains changed while holding s.mu.
func (s *Store) MarkDirtyLocked(domains ChangeDomain) {
	if domains == 0 {
		return
	}
	s.dirtyInLock = true
	if domains&DomainRoomList != 0 {
		s.domainRev[domainIdxRoomList]++
	}
	if domains&DomainTimeline != 0 {
		s.domainRev[domainIdxTimeline]++
		s.allTimelinesRev++
	}
	if domains&DomainAccount != 0 {
		s.domainRev[domainIdxAccount]++
	}
	if domains&DomainMembers != 0 {
		s.domainRev[domainIdxMembers]++
		s.allTimelinesRev++
	}
	if domains&DomainPresence != 0 {
		s.domainRev[domainIdxPresence]++
	}
	if domains&DomainCalls != 0 {
		s.domainRev[domainIdxCalls]++
	}
	if domains&DomainThreads != 0 {
		s.domainRev[domainIdxThreads]++
		s.allThreadsRev++
		s.allTimelinesRev++
	}
	if domains&DomainInvites != 0 {
		s.domainRev[domainIdxInvites]++
	}
	if domains&DomainScheduled != 0 {
		s.domainRev[domainIdxScheduled]++
	}
}

// MarkRoomDirtyLocked records that roomID changed for domains while holding
// s.mu. Per-room domains (DomainTimeline, DomainMembers, DomainThreads) update
// only roomID's timeline/thread counters so background rooms do not wake the
// selected room's timeline.
func (s *Store) MarkRoomDirtyLocked(roomID id.RoomID, domains ChangeDomain) {
	if domains == 0 {
		return
	}
	if roomID == "" {
		s.MarkDirtyLocked(domains)
		return
	}
	s.dirtyInLock = true
	if domains&DomainTimeline != 0 {
		if s.roomTimelineRev == nil {
			s.roomTimelineRev = make(map[id.RoomID]uint64)
		}
		s.roomTimelineRev[roomID]++
	}
	if domains&DomainMembers != 0 {
		s.domainRev[domainIdxMembers]++
		if s.roomTimelineRev == nil {
			s.roomTimelineRev = make(map[id.RoomID]uint64)
		}
		s.roomTimelineRev[roomID]++
	}
	if domains&DomainThreads != 0 {
		s.domainRev[domainIdxThreads]++
		if s.roomThreadRev == nil {
			s.roomThreadRev = make(map[id.RoomID]uint64)
		}
		s.roomThreadRev[roomID]++
		if s.roomTimelineRev == nil {
			s.roomTimelineRev = make(map[id.RoomID]uint64)
		}
		s.roomTimelineRev[roomID]++
	}
	if global := domains &^ (DomainTimeline | DomainMembers | DomainThreads); global != 0 {
		s.MarkDirtyLocked(global)
	}
}

// SetTyping publishes through the typing handler alone. A typing update must
// not leave a pending room change for the next notification.
func (s *Store) SetTyping(roomID id.RoomID, names []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Typing[roomID] = names
}

// WithRLock executes fn while holding the read lock.
func (s *Store) WithRLock(fn func(st *Store)) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	fn(s)
}

// RoomChanges names the domains affected by a store update.
type RoomChanges struct {
	// RoomList covers joined and left rooms, spaces, and which rooms the user
	// is invited to, since an invite hides the room from its space's listing.
	RoomList bool
	// ActiveTimeline covers what the selected room's timeline shows.
	ActiveTimeline bool
	// Account covers the account, its identity server and its verification.
	Account bool
	// Members covers the member lists of every room.
	Members bool
	// Presence covers presence and status messages.
	Presence bool
	// Calls covers room calls and incoming calls.
	Calls bool
	// Threads covers the selected room's threads and every room's thread unreads.
	Threads bool
	// Invites covers pending invites and left rooms.
	Invites bool
	// Scheduled covers messages held to send later.
	Scheduled bool
	// BackgroundWrite reports a tracked store write that did not affect any
	// domain observed for the selected room (for example, a message upserted in
	// a non-selected room without changing its summary).
	BackgroundWrite bool
	// Unattributed reports an untagged WithLock write.
	Unattributed bool
}

// AllRoomChanges marks every domain as changed.
func AllRoomChanges() RoomChanges {
	return RoomChanges{
		RoomList: true, ActiveTimeline: true, Account: true, Members: true, Presence: true,
		Calls: true, Threads: true, Invites: true, Scheduled: true,
	}
}

// RoomRevisions is an O(1) cursor over Store's domain and per-room counters.
type RoomRevisions struct {
	store           *Store
	activeRoom      id.RoomID
	writes          uint64
	domainRev       [domainCount]uint64
	activeTimeline  uint64
	activeThread    uint64
	unattributedRev uint64
}

// SameRoomSummary excludes pagination state, which belongs to the timeline.
func SameRoomSummary(a, b Room) bool {
	return a.ID == b.ID && a.Name == b.Name && a.Abbr == b.Abbr && a.CanonicalAlias == b.CanonicalAlias &&
		a.Topic == b.Topic && a.TopicHTML == b.TopicHTML && a.AvatarMXC == b.AvatarMXC &&
		a.DMUserID == b.DMUserID && a.IsSpace == b.IsSpace && a.IsPolicy == b.IsPolicy && a.IsEncrypted == b.IsEncrypted &&
		a.NotifyLevel == b.NotifyLevel && a.Bridge == b.Bridge && a.UnreadMessages == b.UnreadMessages &&
		a.UnreadNotifs == b.UnreadNotifs && a.UnreadHighlights == b.UnreadHighlights && a.UnreadMentions == b.UnreadMentions &&
		a.UnreadMainMessages == b.UnreadMainMessages && a.UnreadLowerBound == b.UnreadLowerBound && a.MarkedUnread == b.MarkedUnread &&
		a.SortingTimestamp == b.SortingTimestamp && a.Preview == b.Preview && a.MemberCount == b.MemberCount &&
		a.ColorIndex == b.ColorIndex && a.SpaceOrder == b.SpaceOrder && a.HasSpaceOrder == b.HasSpaceOrder &&
		a.ReplacedBy == b.ReplacedBy && maps.EqualFunc(a.Tags, b.Tags, func(x, y event.TagMetadata) bool { return x.Order == y.Order })
}

// AdvanceLocked compares Store's O(1) domain and per-room revision counters
// against the last delivery.
func (prev *RoomRevisions) AdvanceLocked(st *Store, rid id.RoomID) RoomChanges {
	curTimeline := st.allTimelinesRev + st.roomTimelineRev[rid]
	curThread := st.allThreadsRev + st.roomThreadRev[rid]
	if prev.store != st {
		*prev = RoomRevisions{
			store:           st,
			activeRoom:      rid,
			writes:          st.writeRev,
			domainRev:       st.domainRev,
			activeTimeline:  curTimeline,
			activeThread:    curThread,
			unattributedRev: st.unattributedRev,
		}
		return AllRoomChanges()
	}

	roomSwitched := prev.activeRoom != rid
	unattributed := prev.unattributedRev != st.unattributedRev
	wrote := prev.writes != st.writeRev

	changes := RoomChanges{
		RoomList:       prev.domainRev[domainIdxRoomList] != st.domainRev[domainIdxRoomList],
		ActiveTimeline: roomSwitched || prev.activeTimeline != curTimeline,
		Account:        prev.domainRev[domainIdxAccount] != st.domainRev[domainIdxAccount],
		Members:        prev.domainRev[domainIdxMembers] != st.domainRev[domainIdxMembers],
		Presence:       prev.domainRev[domainIdxPresence] != st.domainRev[domainIdxPresence],
		Calls:          prev.domainRev[domainIdxCalls] != st.domainRev[domainIdxCalls],
		Threads:        roomSwitched || prev.domainRev[domainIdxThreads] != st.domainRev[domainIdxThreads] || prev.activeThread != curThread,
		Invites:        prev.domainRev[domainIdxInvites] != st.domainRev[domainIdxInvites],
		Scheduled:      prev.domainRev[domainIdxScheduled] != st.domainRev[domainIdxScheduled],
	}

	prev.activeRoom = rid
	prev.writes = st.writeRev
	prev.domainRev = st.domainRev
	prev.activeTimeline = curTimeline
	prev.activeThread = curThread
	prev.unattributedRev = st.unattributedRev

	if unattributed {
		all := AllRoomChanges()
		all.Unattributed = true
		return all
	}
	if wrote && changes == (RoomChanges{}) {
		changes.BackgroundWrite = true
	}
	return changes
}

// MemorySummary counts rooms and timeline messages currently held in RAM.
type MemorySummary struct {
	Rooms    int
	Messages int
}

// MemorySummary returns the number of rooms and timeline messages currently
// loaded in the store.
func (s *Store) MemorySummary() MemorySummary {
	if s == nil {
		return MemorySummary{}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	var msgs int
	for _, tl := range s.Timelines {
		msgs += len(tl)
	}
	return MemorySummary{
		Rooms:    len(s.Rooms),
		Messages: msgs,
	}
}

// Clear resets all Matrix data (e.g. on logout or ClearState sync).
func (s *Store) Clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	hadIdentity := s.IdentityServer != (IdentityServerState{})
	s.IdentityServer = IdentityServerState{}
	s.RoomListRev++
	s.Rooms = make(map[id.RoomID]*Room)
	s.LeftRooms = make(map[id.RoomID]*LeftRoom)
	s.Invites = make(map[id.RoomID]Invite)
	s.Timelines = make(map[id.RoomID][]*Message)
	s.TimelineRev = make(map[id.RoomID]uint64)
	s.FocusedTimelines = make(map[id.RoomID]*FocusedTimeline)
	s.ThreadTimelines = make(map[id.RoomID]*ThreadTimeline)
	s.Members = make(map[id.RoomID][]Member)
	s.MembersRev = make(map[id.RoomID]uint64)
	s.Typing = make(map[id.RoomID][]string)
	s.Presence = make(map[id.UserID]PresenceState)
	s.StatusMessages = make(map[id.UserID]string)
	s.SpaceEdges = make(map[id.RoomID][]id.RoomID)
	s.SpaceChildOrders = make(map[id.RoomID]map[id.RoomID]string)
	s.SpaceHierarchy = make(map[id.RoomID]SpaceHierarchy)
	s.ReadPositions = make(map[id.RoomID]ReadPosition)
	s.ReadReceipts = make(map[id.RoomID]map[id.UserID]Receipt)
	s.ReceiptsRev = make(map[id.RoomID]uint64)
	s.PinnedMessages = make(map[id.RoomID][]PinnedMessage)
	s.Threads = make(map[id.RoomID]map[id.EventID]ThreadSummary)
	s.ThreadsRev = make(map[id.RoomID]uint64)
	s.ThreadUnread = make(map[id.RoomID]map[id.EventID]UnreadCounts)
	s.FollowedThreads = make(map[id.RoomID]map[id.EventID]bool)
	s.UnreadMentions = make(map[id.RoomID][]UnreadMention)
	s.Scheduled = make(map[id.RoomID][]ScheduledMessage)
	s.Calls = make(map[id.RoomID]RoomCall)
	s.IncomingCalls = make(map[id.RoomID]IncomingCall)
	s.roomTimelineRev = make(map[id.RoomID]uint64)
	s.roomThreadRev = make(map[id.RoomID]uint64)
	s.RebuildSpacesLocked()
	domains := DomainAll &^ DomainAccount
	if hadIdentity {
		domains |= DomainAccount
	}
	s.MarkDirtyLocked(domains)
	s.writeRev++
}

// RebuildSpaces recomputes the far-left Space Rail entries from Rooms and SpaceEdges.
func (s *Store) RebuildSpaces() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.RoomListRev++
	s.RebuildSpacesLocked()
	s.writeRev++
}

// SetHomeHidesSpaceRooms sets whether Home leaves out rooms listed in a joined space.
func (s *Store) SetHomeHidesSpaceRooms(hide bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.RoomListRev++
	s.HomeHidesSpaceRooms = hide
	s.RebuildSpacesLocked()
	s.writeRev++
}

// RebuildSpacesLocked recomputes Space Rail entries while the caller holds s.mu.
func (s *Store) RebuildSpacesLocked() {
	s.MarkDirtyLocked(DomainRoomList)
	var spaces []Space

	homeUnread := false
	dmUnread := false
	inAnySpace := s.roomsInAnySpaceLocked()

	for _, r := range s.Rooms {
		if r.IsSpace || !r.IsUnread() || s.HiddenByUpgradeLocked(r) {
			continue
		}
		if s.inHomeLocked(r, inAnySpace) {
			homeUnread = true
		}
		if isDMsRoom(r) {
			dmUnread = true
		}
	}

	for _, inv := range s.Invites {
		if inv.IsSpace {
			continue
		}
		homeUnread = true
		if inv.IsDirect {
			dmUnread = true
		}
	}

	spaces = append(spaces,
		Space{ID: SpaceIDHome, Kind: SpaceHome, HasUnread: homeUnread},
		Space{ID: SpaceIDDMs, Kind: SpaceDMs, HasUnread: dmUnread},
	)

	for _, sp := range s.topLevelSpacesLocked() {
		unread := false
		for cid := range s.spaceRoomsLocked(sp.ID) {
			if cr, ok := s.Rooms[cid]; ok && cr.IsUnread() && !s.HiddenByUpgradeLocked(cr) {
				unread = true
				break
			}
		}
		spaces = append(spaces, Space{
			ID:         sp.ID,
			Kind:       SpaceMatrix,
			Name:       sp.Name,
			Abbr:       sp.Abbr,
			AvatarMXC:  sp.AvatarMXC,
			HasUnread:  unread,
			ColorIndex: sp.ColorIndex,
		})
	}

	if !slices.Equal(s.Spaces, spaces) {
		s.RoomListRev++
		s.Spaces = spaces
	}
}

// inHomeLocked reports whether the non-space room r is listed in Home.
func (s *Store) inHomeLocked(r *Room, inAnySpace map[id.RoomID]struct{}) bool {
	if !s.HomeHidesSpaceRooms {
		return true
	}
	_, inSpace := inAnySpace[r.ID]
	return !inSpace
}

// isDMsRoom reports whether r is listed under Direct Messages.
func isDMsRoom(r *Room) bool {
	return r != nil && r.IsDirect()
}

// HiddenByUpgradeLocked reports whether r was replaced in a room upgrade the
// user has followed: its tombstone names a room the user has joined. Room
// lists and unread counts then leave r out, so the upgrade reads as one room,
// whose details still link back to r.
func (s *Store) HiddenByUpgradeLocked(r *Room) bool {
	if r == nil || r.ReplacedBy == "" || r.ReplacedBy == r.ID {
		return false
	}
	_, joined := s.Rooms[r.ReplacedBy]
	return joined
}

// joinedSpaceLocked reports whether roomID is a space the user has joined.
func (s *Store) joinedSpaceLocked(roomID id.RoomID) bool {
	r, ok := s.Rooms[roomID]
	return ok && r != nil && r.IsSpace
}

// roomsInAnySpaceLocked returns the IDs listed as children of any joined space.
func (s *Store) roomsInAnySpaceLocked() map[id.RoomID]struct{} {
	in := make(map[id.RoomID]struct{})
	for spaceID, children := range s.SpaceEdges {
		if !s.joinedSpaceLocked(spaceID) {
			continue
		}
		for _, cid := range children {
			in[cid] = struct{}{}
		}
	}
	return in
}

// topLevelSpacesLocked returns the joined spaces that no other joined space
// lists as a child, in the user's MSC3230 order. A space reachable only
// through a cycle of sub-spaces is also returned, so every joined space stays
// reachable.
func (s *Store) topLevelSpacesLocked() []*Room {
	var spaces []*Room
	for _, r := range s.Rooms {
		if r.IsSpace && !s.HiddenByUpgradeLocked(r) {
			spaces = append(spaces, r)
		}
	}
	sortSpacesByName(spaces)

	hasParent := make(map[id.RoomID]struct{})
	for spaceID, children := range s.SpaceEdges {
		if !s.joinedSpaceLocked(spaceID) {
			continue
		}
		for _, cid := range children {
			if cid != spaceID && s.joinedSpaceLocked(cid) {
				hasParent[cid] = struct{}{}
			}
		}
	}

	roots := make(map[id.RoomID]struct{})
	reached := make(map[id.RoomID]struct{})
	addRoot := func(sp *Room) {
		roots[sp.ID] = struct{}{}
		reached[sp.ID] = struct{}{}
		stack := []id.RoomID{sp.ID}
		for len(stack) > 0 {
			cur := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			for _, cid := range s.SpaceEdges[cur] {
				if _, seen := reached[cid]; !seen && s.joinedSpaceLocked(cid) {
					reached[cid] = struct{}{}
					stack = append(stack, cid)
				}
			}
		}
	}
	for _, sp := range spaces {
		if _, ok := hasParent[sp.ID]; !ok {
			addRoot(sp)
		}
	}
	for _, sp := range spaces {
		if _, ok := reached[sp.ID]; !ok {
			addRoot(sp)
		}
	}
	// Cycles are broken by name above so the chosen root does not move when
	// the user reorders the rail.
	spaces = slices.DeleteFunc(spaces, func(sp *Room) bool {
		_, ok := roots[sp.ID]
		return !ok
	})
	slices.SortFunc(spaces, func(a, b *Room) int {
		return compareSpaceOrder(a.SpaceOrder, a.HasSpaceOrder, a.ID, b.SpaceOrder, b.HasSpaceOrder, b.ID)
	})
	return spaces
}

func sortSpacesByName(spaces []*Room) {
	slices.SortFunc(spaces, func(a, b *Room) int {
		if c := cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
}

// SpaceRoomIDs returns joined rooms in a space and its joined sub-spaces, sorted by ID.
func (s *Store) SpaceRoomIDs(spaceID id.RoomID) []id.RoomID {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.joinedSpaceLocked(spaceID) {
		return nil
	}
	var ids []id.RoomID
	for cid := range s.spaceRoomsLocked(spaceID) {
		if r := s.Rooms[cid]; r != nil && !r.IsSpace {
			ids = append(ids, cid)
		}
	}
	slices.Sort(ids)
	return ids
}

// spaceRoomsLocked returns the IDs of the non-space children of spaceID and of
// all its sub-spaces, however deeply nested. A sub-space the user has not
// joined is followed through the cached hierarchy. Spaces in skip are not
// descended into, which keeps an ancestor out when sub-spaces form a cycle.
func (s *Store) spaceRoomsLocked(spaceID id.RoomID, skip ...id.RoomID) map[id.RoomID]struct{} {
	rooms := make(map[id.RoomID]struct{})
	visited := map[id.RoomID]struct{}{spaceID: {}}
	for _, sid := range skip {
		visited[sid] = struct{}{}
	}
	stack := []id.RoomID{spaceID}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		children, _ := s.childrenLocked(cur)
		for _, cid := range children {
			if !s.listsChildrenLocked(cid) {
				rooms[cid] = struct{}{}
				continue
			}
			if _, seen := visited[cid]; !seen {
				visited[cid] = struct{}{}
				stack = append(stack, cid)
			}
		}
	}
	return rooms
}

// RoomGroups holds the rooms under the selected rail entry, split the way the
// room sidebar lists them. Every list is sorted by latest activity.
type RoomGroups struct {
	ServerNotices []*Room
	Favourites    []*Room
	// Tags holds one group per user-defined tag, sorted by tag.
	Tags []TagGroup
	// Rooms holds the rooms that are not favourite, low priority, or tagged
	// by the user. In a Matrix space it holds only the rooms the space lists
	// directly.
	Rooms []*Room
	// SubSpaces holds the selected space's first-level sub-spaces. A filter
	// that narrows to activity leaves out those without a kept room.
	SubSpaces []SubSpaceGroup
	// UnjoinedRooms holds rooms from the selected space's hierarchy that the
	// user has neither joined nor been invited to.
	UnjoinedRooms   []SpaceChildRoom
	HierarchyLoaded bool
	LowPriority     []*Room
}

// TagGroup holds the rooms with one user-defined tag, in the tag's order.
type TagGroup struct {
	Tag   event.RoomTag
	Rooms []*Room
}

// SubSpaceGroup holds the rooms of a first-level sub-space, including those of
// its own sub-spaces, that are neither favourite nor low priority.
type SubSpaceGroup struct {
	Space Room
	// Unjoined is the hierarchy entry of a sub-space the user has not joined.
	// Space then holds only what that entry carries.
	Unjoined *SpaceChildRoom
	Rooms    []*Room
}

// DirectParentsWithin returns spaceID and its joined sub-spaces, however deeply
// nested, that list roomID directly, nearest first.
func (s *Store) DirectParentsWithin(spaceID, roomID id.RoomID) []id.RoomID {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var parents []id.RoomID
	visited := map[id.RoomID]struct{}{spaceID: {}}
	queue := []id.RoomID{spaceID}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, cid := range s.SpaceEdges[cur] {
			if cid == roomID {
				parents = append(parents, cur)
			}
			if _, seen := visited[cid]; !seen && s.joinedSpaceLocked(cid) {
				visited[cid] = struct{}{}
				queue = append(queue, cid)
			}
		}
	}
	return parents
}

// RoomGroupsForSpace returns the rooms under spaceID grouped for the room
// sidebar. A room listed in several groups appears in each.
func (s *Store) RoomGroupsForSpace(spaceID id.RoomID, filter RoomFilter, order RoomOrder) RoomGroups {
	s.mu.RLock()
	defer s.mu.RUnlock()

	selected := spaceID
	if selected == "" {
		selected = SpaceIDHome
	}
	favourites, rooms := s.roomsForSpaceLocked(selected, filter, order)
	var g RoomGroups
	for _, r := range favourites {
		if r.IsServerNotice() {
			g.ServerNotices = append(g.ServerNotices, r)
		} else {
			g.Favourites = append(g.Favourites, r)
		}
	}
	var regular []*Room
	for _, r := range rooms {
		switch {
		case r.IsServerNotice():
			g.ServerNotices = append(g.ServerNotices, r)
		case r.IsLowPriority():
			g.LowPriority = append(g.LowPriority, r)
		case !r.hasUserTag():
			regular = append(regular, r)
		}
	}
	if len(g.ServerNotices) > 1 {
		slices.SortFunc(g.ServerNotices, order.compare)
	}
	g.Tags = userTagGroups(slices.Concat(favourites, rooms), order)
	if selected == SpaceIDHome || selected == SpaceIDDMs {
		g.Rooms = regular
		return g
	}

	hierarchy, loaded := s.SpaceHierarchy[selected]
	listed := make(map[id.RoomID]SpaceChildRoom, len(hierarchy.Rooms))
	for _, ch := range hierarchy.Rooms {
		listed[ch.ID] = ch
	}
	direct := make(map[id.RoomID]struct{})
	var subSpaces []SubSpaceGroup
	for _, cid := range s.SpaceEdges[selected] {
		r := s.Rooms[cid]
		switch ch, ok := listed[cid]; {
		case r != nil && r.IsSpace:
			if cid != selected && !s.HiddenByUpgradeLocked(r) {
				subSpaces = append(subSpaces, SubSpaceGroup{Space: *r})
			}
		case ok && ch.IsSpace:
			subSpaces = append(subSpaces, SubSpaceGroup{Space: ch.asRoom(), Unjoined: &ch})
		default:
			direct[cid] = struct{}{}
		}
	}
	slices.SortFunc(subSpaces, func(a, b SubSpaceGroup) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Space.Name), strings.ToLower(b.Space.Name)), cmp.Compare(a.Space.ID, b.Space.ID))
	})
	// The space's order applies on top of activity order, so rooms it does
	// not reach stay in activity order after the rest.
	var ranks map[id.RoomID]int
	rank := func(rid id.RoomID) int {
		if r, ok := ranks[rid]; ok {
			return r
		}
		return len(ranks)
	}
	if order == RoomOrderSpace {
		ranks = s.spaceChildRanksLocked(selected)
		slices.SortStableFunc(subSpaces, func(a, b SubSpaceGroup) int { return cmp.Compare(rank(a.Space.ID), rank(b.Space.ID)) })
		for _, rooms := range [][]*Room{g.Favourites, g.LowPriority, regular} {
			slices.SortStableFunc(rooms, func(a, b *Room) int { return cmp.Compare(rank(a.ID), rank(b.ID)) })
		}
	}

	for _, r := range regular {
		if _, ok := direct[r.ID]; ok {
			g.Rooms = append(g.Rooms, r)
		}
	}
	for _, group := range subSpaces {
		in := s.spaceRoomsLocked(group.Space.ID, selected)
		for _, r := range regular {
			if _, ok := in[r.ID]; ok {
				group.Rooms = append(group.Rooms, r)
			}
		}
		// An empty sub-space keeps its header so it can be opened and left.
		// One the user has not joined is listed under Not Joined instead.
		if len(group.Rooms) > 0 || group.Unjoined == nil && !filter.narrowsToActivity() {
			g.SubSpaces = append(g.SubSpaces, group)
		}
	}
	if !filter.narrowsToActivity() {
		g.HierarchyLoaded = loaded
		for _, ch := range hierarchy.Rooms {
			if _, joined := s.Rooms[ch.ID]; joined || s.LeftRooms[ch.ID] != nil {
				continue
			}
			if _, invited := s.Invites[ch.ID]; invited {
				continue
			}
			g.UnjoinedRooms = append(g.UnjoinedRooms, ch)
		}
		switch order {
		case RoomOrderName:
			slices.SortFunc(g.UnjoinedRooms, func(a, b SpaceChildRoom) int {
				return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.ID, b.ID))
			})
		case RoomOrderSpace:
			slices.SortStableFunc(g.UnjoinedRooms, func(a, b SpaceChildRoom) int { return cmp.Compare(rank(a.ID), rank(b.ID)) })
		}
	}
	return g
}

// FindSpaceChildRoom looks up a cached space hierarchy room by room ID or
// canonical alias.
func (s *Store) FindSpaceChildRoom(target string) (SpaceChildRoom, bool) {
	if target == "" {
		return SpaceChildRoom{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, hierarchy := range s.SpaceHierarchy {
		for _, ch := range hierarchy.Rooms {
			if string(ch.ID) == target || (ch.CanonicalAlias != "" && string(ch.CanonicalAlias) == target) {
				return ch, true
			}
		}
	}
	return SpaceChildRoom{}, false
}

// RoomsForSpace returns favourites and regular rooms under spaceID sorted by
// latest activity. In a Matrix space it includes the rooms of all its sub-spaces.
func (s *Store) RoomsForSpace(spaceID id.RoomID) (favourites []*Room, rooms []*Room) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if spaceID == "" {
		spaceID = SpaceIDHome
	}
	return s.roomsForSpaceLocked(spaceID, RoomFilter{}, RoomOrderActivity)
}

// RoomKind tells direct chats from group rooms.
type RoomKind uint8

const (
	RoomKindAll RoomKind = iota
	RoomKindDirect
	RoomKindGroup
)

func (k RoomKind) matches(direct bool) bool {
	switch k {
	case RoomKindDirect:
		return direct
	case RoomKindGroup:
		return !direct
	}
	return true
}

// RoomFilter narrows the rooms listed in the room sidebar. Kind applies in
// Home only.
type RoomFilter struct {
	UnreadOnly   bool
	MentionsOnly bool
	HideMuted    bool
	Kind         RoomKind
}

// narrowsToActivity reports whether only rooms with something new are kept,
// which leaves out rooms the user has not joined.
func (f RoomFilter) narrowsToActivity() bool {
	return f.UnreadOnly || f.MentionsOnly
}

func (f RoomFilter) keeps(r *Room, spaceID id.RoomID) bool {
	switch {
	case f.UnreadOnly && !r.IsUnread():
		return false
	case f.MentionsOnly && r.UnreadHighlights == 0:
		return false
	case f.HideMuted && r.NotifyLevel == RoomNotifyMute:
		return false
	case spaceID == SpaceIDHome && !f.Kind.matches(isDMsRoom(r)):
		return false
	}
	return true
}

func (s *Store) roomsForSpaceLocked(spaceID id.RoomID, filter RoomFilter, order RoomOrder) (favourites []*Room, rooms []*Room) {
	inAnySpace := s.roomsInAnySpaceLocked()

	var allowed map[id.RoomID]struct{}
	if spaceID != SpaceIDHome && spaceID != SpaceIDDMs {
		allowed = s.spaceRoomsLocked(spaceID)
	}

	for _, r := range s.Rooms {
		if r.IsSpace || s.HiddenByUpgradeLocked(r) {
			continue
		}
		if !filter.keeps(r, spaceID) {
			continue
		}
		switch spaceID {
		case SpaceIDHome:
			if !s.inHomeLocked(r, inAnySpace) {
				continue
			}
		case SpaceIDDMs:
			if !isDMsRoom(r) {
				continue
			}
		default:
			if _, ok := allowed[r.ID]; !ok {
				continue
			}
		}
		cp := *r
		if cp.IsFavourite() {
			favourites = append(favourites, &cp)
		} else {
			rooms = append(rooms, &cp)
		}
	}

	slices.SortFunc(favourites, order.compare)
	slices.SortFunc(rooms, order.compare)
	return favourites, rooms
}

// RoomOrder is the order of rooms within each room sidebar section.
type RoomOrder int

const (
	// RoomOrderActivity puts the latest activity first.
	RoomOrderActivity RoomOrder = iota
	// RoomOrderUnreadFirst puts unread rooms first, each part by latest activity.
	RoomOrderUnreadFirst
	// RoomOrderName sorts by name, ignoring case.
	RoomOrderName
	// RoomOrderSpace follows the selected Matrix space's order of its rooms
	// and sub-spaces. Elsewhere it puts the latest activity first.
	RoomOrderSpace
)

func (o RoomOrder) compare(a, b *Room) int {
	switch o {
	case RoomOrderUnreadFirst:
		if c := compareUnreadFirst(a, b); c != 0 {
			return c
		}
	case RoomOrderName:
		return cmp.Or(compareRoomNames(a, b), compareRoomsByActivity(a, b))
	}
	return compareRoomsByActivity(a, b)
}

func compareUnreadFirst(a, b *Room) int {
	switch au, bu := a.IsUnread(), b.IsUnread(); {
	case au && !bu:
		return -1
	case bu && !au:
		return 1
	}
	return 0
}

func compareRoomNames(a, b *Room) int {
	return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
}

func compareRoomsByActivity(a, b *Room) int {
	return cmp.Or(b.SortingTimestamp.Compare(a.SortingTimestamp), compareRoomNames(a, b), cmp.Compare(a.ID, b.ID))
}

// InvitesForSpace returns the pending room invites listed under spaceID,
// newest first. An invite does not say which space the room belongs to, so
// Home lists every room invite and Direct Messages the direct chat ones.
// Space invites are left out.
func (s *Store) InvitesForSpace(spaceID id.RoomID, kind RoomKind) []Invite {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if spaceID == "" {
		spaceID = SpaceIDHome
	}
	var out []Invite
	for _, inv := range s.Invites {
		if inv.IsSpace {
			continue
		}
		switch spaceID {
		case SpaceIDHome:
			if !kind.matches(inv.IsDirect) {
				continue
			}
		case SpaceIDDMs:
			if !inv.IsDirect {
				continue
			}
		default:
			continue
		}
		out = append(out, inv)
	}
	slices.SortFunc(out, func(a, b Invite) int {
		if c := b.ReceivedAt.Compare(a.ReceivedAt); c != 0 {
			return c
		}
		return cmp.Compare(a.RoomID, b.RoomID)
	})
	return out
}

// SpaceInvites returns pending space invites, newest first.
func (s *Store) SpaceInvites() []Invite {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var out []Invite
	for _, inv := range s.Invites {
		if inv.IsSpace {
			out = append(out, inv)
		}
	}
	slices.SortFunc(out, func(a, b Invite) int {
		if c := b.ReceivedAt.Compare(a.ReceivedAt); c != 0 {
			return c
		}
		return cmp.Compare(a.RoomID, b.RoomID)
	})
	return out
}

// UpsertMessageLocked inserts or updates a message in a room's main timeline, keeping chronological order
// and preserving already-resolved sender profiles, receipts, and reactions so refreshes never flash uncached state.
func (s *Store) UpsertMessageLocked(roomID id.RoomID, msg *Message) {
	if tt := s.ThreadTimelines[roomID]; tt != nil && (msg.ThreadRoot == tt.RootID || (msg.ThreadRoot == "" && msg.EventID == tt.RootID)) {
		s.UpsertThreadMessageLocked(roomID, msg)
	}
	// Thread events live in their thread, never in the main timeline.
	if msg.ThreadRoot != "" {
		return
	}
	s.Timelines[roomID] = upsertSorted(s.Timelines[roomID], msg, compareTimelineMessages)
	s.TimelineRev[roomID]++
	s.MarkRoomDirtyLocked(roomID, DomainTimeline)
}

// RemoveLocalEchoLocked removes the unsent local echo with txnID from the
// room's main and thread timelines.
func (s *Store) RemoveLocalEchoLocked(roomID id.RoomID, txnID string) {
	isEcho := func(m *Message) bool { return m != nil && m.IsPending && m.TransactionID == txnID }
	if tl := s.Timelines[roomID]; slices.ContainsFunc(tl, isEcho) {
		s.Timelines[roomID] = slices.DeleteFunc(slices.Clone(tl), isEcho)
		s.TimelineRev[roomID]++
		s.MarkRoomDirtyLocked(roomID, DomainTimeline)
	}
	if tt := s.ThreadTimelines[roomID]; tt != nil && slices.ContainsFunc(tt.Messages, isEcho) {
		tt.Messages = slices.DeleteFunc(slices.Clone(tt.Messages), isEcho)
		tt.Rev++
		s.MarkRoomDirtyLocked(roomID, DomainThreads)
	}
}

// upsertSorted replaces the message in list with msg's event or transaction
// ID, preserving already-resolved fields, or inserts msg in cmp order.
func upsertSorted(list []*Message, msg *Message, cmpFn func(a, b *Message) int) []*Message {
	// A sync without a transaction ID adds the sent event beside its local
	// echo; the finished send carries both IDs and leaves only the event.
	if msg.EventID != "" && msg.TransactionID != "" && MessageIndexInSlice(list, msg.EventID) >= 0 {
		isEcho := func(m *Message) bool {
			return m != nil && m.TransactionID == msg.TransactionID && m.EventID != msg.EventID
		}
		if slices.ContainsFunc(list, isEcho) {
			list = slices.DeleteFunc(slices.Clone(list), isEcho)
		}
	}
	for i, existing := range list {
		if (msg.EventID != "" && existing.EventID == msg.EventID) ||
			(msg.TransactionID != "" && existing.TransactionID == msg.TransactionID) {
			// A send returns its local echo while the send completes in the
			// background, so the echo can arrive after the sent event.
			if msg.IsPending && msg.SendError == "" && !existing.IsPending {
				return list
			}
			// A finished send does not know the position its sync gave the event.
			if msg.TimelinePos.IsZero() {
				msg.TimelinePos = existing.TimelinePos
			}
			// Preserve already-resolved sender profile if incoming event doesn't have one yet.
			if (msg.SenderName == "" || msg.SenderName == string(msg.Sender)) &&
				existing.SenderName != "" && existing.SenderName != string(existing.Sender) {
				msg.SenderName = existing.SenderName
				msg.SenderAbbr = existing.SenderAbbr
			}
			if msg.SenderAvatarMXC == "" && existing.SenderAvatarMXC != "" {
				msg.SenderAvatarMXC = existing.SenderAvatarMXC
			}
			// Preserve resolved reply preview if the incoming update isn't resolved yet.
			if msg.ReplyTo != nil && !msg.ReplyTo.Resolved &&
				existing.ReplyTo != nil && existing.ReplyTo.Resolved &&
				existing.ReplyTo.EventID == msg.ReplyTo.EventID {
				msg.ReplyTo = existing.ReplyTo
			}
			// Preserve receipts and reactions if the incoming update doesn't carry them.
			if len(msg.Receipts) == 0 && len(existing.Receipts) > 0 {
				msg.Receipts = existing.Receipts
			}
			if len(msg.Reactions) == 0 && len(existing.Reactions) > 0 {
				msg.Reactions = existing.Reactions
			}
			list[i] = msg
			return list
		}
	}
	list = append(list, msg)
	slices.SortFunc(list, cmpFn)
	return list
}

// detachedCopy copies m with its own reaction and receipt slices, so a thread
// root shown in two timelines changes, and bumps the revision of, each.
func detachedCopy(m *Message) *Message {
	cp := *m
	cp.Reactions = slices.Clone(m.Reactions)
	cp.Receipts = slices.Clone(m.Receipts)
	if m.ReplyTo != nil {
		reply := *m.ReplyTo
		cp.ReplyTo = &reply
	}
	return &cp
}

func compareTimelineMessages(a, b *Message) int {
	if !a.TimelinePos.IsZero() && !b.TimelinePos.IsZero() {
		if c := a.TimelinePos.Compare(b.TimelinePos); c != 0 {
			return c
		}
	}
	return compareThreadMessages(a, b)
}

// compareThreadMessages orders by timestamp alone, since thread replies
// fetched from the server have no timeline row to order them by.
func compareThreadMessages(a, b *Message) int {
	if c := a.Timestamp.Compare(b.Timestamp); c != 0 {
		return c
	}
	return cmp.Compare(string(a.EventID), string(b.EventID))
}

// OpenThreadLocked installs an empty thread timeline for rootID in roomID
// with a fresh session ID, seeded with the root when it is loaded.
func (s *Store) OpenThreadLocked(roomID id.RoomID, rootID id.EventID) *ThreadTimeline {
	s.threadSeq++
	tt := &ThreadTimeline{Session: s.threadSeq, RootID: rootID, Rev: 1}
	if msgs := s.Timelines[roomID]; len(msgs) > 0 {
		if idx := MessageIndexInSlice(msgs, rootID); idx >= 0 {
			tt.Messages = []*Message{detachedCopy(msgs[idx])}
		}
	}
	if len(tt.Messages) == 0 {
		if ft := s.FocusedTimelines[roomID]; ft != nil && len(ft.Messages) > 0 {
			if idx := MessageIndexInSlice(ft.Messages, rootID); idx >= 0 {
				tt.Messages = []*Message{detachedCopy(ft.Messages[idx])}
			}
		}
	}
	s.ThreadTimelines[roomID] = tt
	s.MarkRoomDirtyLocked(roomID, DomainThreads)
	return tt
}

// UpsertThreadMessageLocked inserts or updates msg in roomID's open thread
// only, for replies and roots fetched outside the main timeline.
func (s *Store) UpsertThreadMessageLocked(roomID id.RoomID, msg *Message) {
	tt := s.ThreadTimelines[roomID]
	if tt == nil {
		return
	}
	tt.Messages = upsertSorted(tt.Messages, detachedCopy(msg), compareThreadMessages)
	tt.Rev++
	s.MarkRoomDirtyLocked(roomID, DomainThreads)
}

// CloseThreadLocked drops roomID's open thread, returning true if one was open.
func (s *Store) CloseThreadLocked(roomID id.RoomID) bool {
	if _, ok := s.ThreadTimelines[roomID]; !ok {
		return false
	}
	delete(s.ThreadTimelines, roomID)
	s.MarkRoomDirtyLocked(roomID, DomainThreads)
	return true
}

// SetThreadSummariesLocked replaces the summaries of roots in roomID with
// sums; roots missing from sums have no known replies and are removed.
func (s *Store) SetThreadSummariesLocked(roomID id.RoomID, roots []id.EventID, sums map[id.EventID]ThreadSummary) bool {
	byRoot := s.Threads[roomID]
	changed := false
	for _, root := range roots {
		next, ok := sums[root]
		prev, had := byRoot[root]
		switch {
		case ok && (!had || prev != next):
			if byRoot == nil {
				byRoot = make(map[id.EventID]ThreadSummary)
				s.Threads[roomID] = byRoot
			}
			byRoot[root] = next
			changed = true
		case !ok && had:
			delete(byRoot, root)
			changed = true
		}
	}
	if changed {
		s.ThreadsRev[roomID]++
		s.MarkRoomDirtyLocked(roomID, DomainThreads)
	}
	return changed
}

// SetThreadUnreadLocked replaces the unread counts of roomID's threads and
// which of them the room's counts include.
func (s *Store) SetThreadUnreadLocked(roomID id.RoomID, counts map[id.EventID]UnreadCounts, followed map[id.EventID]bool) {
	followedChanged := !maps.Equal(s.FollowedThreads[roomID], followed)
	if len(followed) == 0 {
		delete(s.FollowedThreads, roomID)
	} else {
		s.FollowedThreads[roomID] = followed
	}
	countsChanged := !maps.Equal(s.ThreadUnread[roomID], counts)
	if countsChanged {
		if len(counts) == 0 {
			delete(s.ThreadUnread, roomID)
		} else {
			s.ThreadUnread[roomID] = counts
		}
		s.ThreadsRev[roomID]++
	}
	if followedChanged || countsChanged {
		s.MarkRoomDirtyLocked(roomID, DomainThreads)
	}
}

// FollowedThreadUnreadLocked sums the unread counts of roomID's followed
// threads, the part of the room's counts outside its main timeline.
func (s *Store) FollowedThreadUnreadLocked(roomID id.RoomID) UnreadCounts {
	var sum UnreadCounts
	for root, c := range s.ThreadUnread[roomID] {
		if s.FollowedThreads[roomID][root] {
			sum = sum.Add(c)
		}
	}
	return sum
}

// SetUnreadMentionsLocked replaces the unread mention list of roomID.
func (s *Store) SetUnreadMentionsLocked(roomID id.RoomID, mentions []UnreadMention) {
	if slices.Equal(s.UnreadMentions[roomID], mentions) {
		return
	}
	if len(mentions) == 0 {
		delete(s.UnreadMentions, roomID)
	} else {
		s.UnreadMentions[roomID] = mentions
	}
	s.MarkRoomDirtyLocked(roomID, DomainTimeline)
}

// UnreadMentionsLocked returns roomID's unread mentions in chronological order,
// filtering out main-timeline mentions already at or before the effective read
// position in memory.
func (s *Store) UnreadMentionsLocked(roomID id.RoomID) []UnreadMention {
	raw := s.UnreadMentions[roomID]
	if len(raw) == 0 {
		return nil
	}
	_, lastReadIdx := s.UnreadCountAfterReadLocked(roomID)
	pos := s.ReadPositions[roomID]
	hasTimeline := len(s.Timelines[roomID]) > 0
	var out []UnreadMention
	for _, m := range raw {
		if m.EventID == "" {
			continue
		}
		if m.ThreadRoot == "" {
			if hasTimeline {
				if idx := s.MessageIndexLocked(roomID, m.EventID); idx >= 0 {
					if lastReadIdx >= 0 && idx <= lastReadIdx {
						continue
					}
				} else if !pos.Timestamp.IsZero() && !m.Timestamp.IsZero() && !m.Timestamp.After(pos.Timestamp) {
					continue
				}
			} else if !pos.Timestamp.IsZero() && !m.Timestamp.IsZero() && !m.Timestamp.After(pos.Timestamp) {
				continue
			}
		}
		out = append(out, m)
	}
	return out
}

// ReadMainTimelineLocked clears roomID's marked unread flag and the unread
// counts of its main timeline, keeping its threads' counts, and reports
// whether anything changed.
func (s *Store) ReadMainTimelineLocked(roomID id.RoomID) bool {
	r := s.Rooms[roomID]
	if r == nil {
		return false
	}
	prunedMentions := false
	if existing := s.UnreadMentions[roomID]; len(existing) > 0 {
		kept := existing[:0:0]
		for _, m := range existing {
			if m.ThreadRoot != "" {
				kept = append(kept, m)
			} else {
				prunedMentions = true
			}
		}
		if prunedMentions {
			if len(kept) == 0 {
				delete(s.UnreadMentions, roomID)
			} else {
				s.UnreadMentions[roomID] = kept
			}
		}
	}
	threads := s.FollowedThreadUnreadLocked(roomID)
	if !prunedMentions && !r.MarkedUnread && r.UnreadMainMessages == 0 && !r.UnreadLowerBound &&
		(UnreadCounts{r.UnreadMessages, r.UnreadNotifs, r.UnreadHighlights, r.UnreadMentions}) == threads {
		return false
	}
	r.MarkedUnread = false
	r.UnreadMessages = threads.Messages
	r.UnreadNotifs = threads.Notifications
	r.UnreadHighlights = threads.Highlights
	r.UnreadMentions = threads.Mentions
	r.UnreadMainMessages = 0
	r.UnreadLowerBound = false
	s.MarkDirtyLocked(DomainRoomList)
	if prunedMentions {
		s.MarkRoomDirtyLocked(roomID, DomainTimeline)
	}
	return true
}

// ClearMarkedUnreadLocked clears roomID's marked unread flag without touching
// its unread counts, so messages that arrived after a read receipt stay unread.
func (s *Store) ClearMarkedUnreadLocked(roomID id.RoomID) bool {
	r := s.Rooms[roomID]
	if r == nil || !r.MarkedUnread {
		return false
	}
	r.MarkedUnread = false
	s.MarkDirtyLocked(DomainRoomList)
	return true
}

// DropThreadsLocked forgets every thread summary of roomID.
func (s *Store) DropThreadsLocked(roomID id.RoomID) {
	if _, ok := s.Threads[roomID]; !ok {
		return
	}
	delete(s.Threads, roomID)
	s.ThreadsRev[roomID]++
	s.MarkRoomDirtyLocked(roomID, DomainThreads)
}

// MessageIndexInSlice returns the index of eventID in msgs, or -1 if absent.
func MessageIndexInSlice(msgs []*Message, eventID id.EventID) int {
	if eventID == "" || len(msgs) == 0 {
		return -1
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i] != nil && msgs[i].EventID == eventID {
			return i
		}
	}
	return -1
}

// MessageIndexLocked returns the timeline index of eventID in roomID, or -1 if not loaded.
func (s *Store) MessageIndexLocked(roomID id.RoomID, eventID id.EventID) int {
	return MessageIndexInSlice(s.Timelines[roomID], eventID)
}

// SetFocusedTimelineLocked installs ft as the active detached timeline for roomID
// with a fresh monotonic session ID.
func (s *Store) SetFocusedTimelineLocked(roomID id.RoomID, ft *FocusedTimeline) uint64 {
	if roomID == "" || ft == nil {
		return 0
	}
	if s.FocusedTimelines == nil {
		s.FocusedTimelines = make(map[id.RoomID]*FocusedTimeline)
	}
	s.focusedSeq++
	ft.Session = s.focusedSeq
	if ft.Rev == 0 {
		ft.Rev = 1
	}
	s.FocusedTimelines[roomID] = ft
	s.MarkRoomDirtyLocked(roomID, DomainTimeline)
	return ft.Session
}

// ClearFocusedTimelineLocked exits focused mode for roomID, returning true if one was active.
func (s *Store) ClearFocusedTimelineLocked(roomID id.RoomID) bool {
	if s.FocusedTimelines == nil {
		return false
	}
	if _, ok := s.FocusedTimelines[roomID]; !ok {
		return false
	}
	delete(s.FocusedTimelines, roomID)
	s.MarkRoomDirtyLocked(roomID, DomainTimeline)
	return true
}

// ActiveTimelineLocked returns the room's focused timeline when active, else its live timeline.
func (s *Store) ActiveTimelineLocked(roomID id.RoomID) []*Message {
	if ft := s.FocusedTimelines[roomID]; ft != nil {
		return ft.Messages
	}
	return s.Timelines[roomID]
}

// ForEachRoomTimelineLocked runs fn on roomID's live timeline and, if present,
// its focused and thread timelines, bumping the revision of whichever slice changed.
func (s *Store) ForEachRoomTimelineLocked(roomID id.RoomID, fn func([]*Message) bool) bool {
	anyChanged := false
	if tl := s.Timelines[roomID]; len(tl) > 0 && fn(tl) {
		s.TimelineRev[roomID]++
		s.MarkRoomDirtyLocked(roomID, DomainTimeline)
		anyChanged = true
	}
	if ft := s.FocusedTimelines[roomID]; ft != nil && len(ft.Messages) > 0 && fn(ft.Messages) {
		ft.Rev++
		s.MarkRoomDirtyLocked(roomID, DomainTimeline)
		anyChanged = true
	}
	if tt := s.ThreadTimelines[roomID]; tt != nil && len(tt.Messages) > 0 && fn(tt.Messages) {
		tt.Rev++
		s.MarkRoomDirtyLocked(roomID, DomainThreads)
		anyChanged = true
	}
	return anyChanged
}

// PreserveResolvedMessageFields copies already-resolved sender profile, reply,
// receipt, and reaction fields from existing onto incoming when missing.
func PreserveResolvedMessageFields(existing, incoming *Message) {
	if existing == nil || incoming == nil || incoming.IsIgnored {
		return
	}
	if (incoming.SenderName == "" || incoming.SenderName == string(incoming.Sender)) &&
		existing.SenderName != "" && existing.SenderName != string(existing.Sender) {
		incoming.SenderName = existing.SenderName
		incoming.SenderAbbr = existing.SenderAbbr
	}
	if incoming.SenderAvatarMXC == "" && existing.SenderAvatarMXC != "" {
		incoming.SenderAvatarMXC = existing.SenderAvatarMXC
	}
	if incoming.ReplyTo != nil && !incoming.ReplyTo.Resolved &&
		existing.ReplyTo != nil && existing.ReplyTo.Resolved &&
		existing.ReplyTo.EventID == incoming.ReplyTo.EventID {
		incoming.ReplyTo = existing.ReplyTo
	}
	if len(incoming.Receipts) == 0 && len(existing.Receipts) > 0 {
		incoming.Receipts = existing.Receipts
	}
	if len(incoming.Reactions) == 0 && len(existing.Reactions) > 0 {
		incoming.Reactions = existing.Reactions
	}
}

// UnreadCountAfterReadLocked returns the number of newer messages after the room's
// saved last read position, along with the timeline index of the effective last read
// message (-1 if older than the loaded timeline window). Own messages and pending
// local echoes are never counted as unread.
func (s *Store) UnreadCountAfterReadLocked(roomID id.RoomID) (count int, lastReadIdx int) {
	tl := s.Timelines[roomID]
	if len(tl) == 0 {
		return 0, -1
	}

	selfID := s.Account.UserID
	countAfter := func(idx int) (int, int) {
		effectiveIdx := idx
		for i := idx + 1; i < len(tl); i++ {
			m := tl[i]
			if m == nil {
				continue
			}
			if selfID != "" && m.Sender == selfID {
				effectiveIdx = i
			}
		}
		unread := 0
		for i := effectiveIdx + 1; i < len(tl); i++ {
			m := tl[i]
			if m == nil || m.IsPending {
				continue
			}
			unread++
		}
		return unread, effectiveIdx
	}

	if pos := s.ReadPositions[roomID]; pos.EventID != "" {
		if idx := s.MessageIndexLocked(roomID, pos.EventID); idx >= 0 {
			return countAfter(idx)
		}
		// Saved event is outside the currently loaded timeline window; fall back to timestamp.
		if !pos.Timestamp.IsZero() {
			lastIdx := -1
			for i, m := range tl {
				if m == nil || m.IsPending {
					continue
				}
				if !m.Timestamp.After(pos.Timestamp) {
					lastIdx = i
				}
			}
			unread, effectiveIdx := countAfter(lastIdx)
			if r, ok := s.Rooms[roomID]; ok && effectiveIdx == lastIdx && r.UnreadMainMessages > unread {
				unread = r.UnreadMainMessages
			}
			return unread, effectiveIdx
		}
	}

	// No position that can be placed in the window: trust the server count.
	if r, ok := s.Rooms[roomID]; ok && r.UnreadMainMessages > 0 {
		idx := len(tl) - 1 - r.UnreadMainMessages
		if idx < -1 {
			idx = -1
		}
		return r.UnreadMainMessages, idx
	}
	return 0, len(tl) - 1
}

// UnreadSummaryLocked returns the unread count after the room's effective last
// read message along with that message's EventID (empty if older than the
// currently loaded timeline window).
func (s *Store) UnreadSummaryLocked(roomID id.RoomID) (count int, lastReadEventID id.EventID) {
	count, idx := s.UnreadCountAfterReadLocked(roomID)
	tl := s.Timelines[roomID]
	if idx >= 0 && idx < len(tl) && tl[idx] != nil {
		return count, tl[idx].EventID
	}
	return count, ""
}

// AdvanceReadPositionLocked monotonically moves the room's last read position forward
// to msg. It ignores pending local echoes and never moves backward when scrolling up.
func (s *Store) AdvanceReadPositionLocked(roomID id.RoomID, msg *Message) bool {
	if roomID == "" || msg == nil || msg.EventID == "" || msg.IsPending || strings.HasPrefix(string(msg.EventID), "~") {
		return false
	}
	cur, ok := s.ReadPositions[roomID]
	if ok && cur.EventID != "" {
		if cur.EventID == msg.EventID {
			return false
		}
		curIdx := s.MessageIndexLocked(roomID, cur.EventID)
		msgIdx := s.MessageIndexLocked(roomID, msg.EventID)
		if curIdx >= 0 && msgIdx >= 0 {
			if msgIdx <= curIdx {
				return false
			}
		} else if !cur.Timestamp.IsZero() && !msg.Timestamp.IsZero() && !msg.Timestamp.After(cur.Timestamp) {
			return false
		}
	}
	cur.EventID = msg.EventID
	cur.Timestamp = msg.Timestamp
	s.ReadPositions[roomID] = cur
	s.MarkRoomDirtyLocked(roomID, DomainTimeline)
	return true
}

// AdoptReadMarkerLocked moves the room's read position forward to a read
// marker another client set (m.fully_read), with ts as the marker event's
// timestamp (zero when unknown). A marker that cannot be ordered against the
// local position is ignored. Advancing drops the scroll anchor, because the
// user has read past it elsewhere.
func (s *Store) AdoptReadMarkerLocked(roomID id.RoomID, eventID id.EventID, ts time.Time) bool {
	if roomID == "" || eventID == "" {
		return false
	}
	cur := s.ReadPositions[roomID]
	if cur.EventID != "" {
		if cur.EventID == eventID {
			return false
		}
		curIdx := s.MessageIndexLocked(roomID, cur.EventID)
		markIdx := s.MessageIndexLocked(roomID, eventID)
		switch {
		case curIdx >= 0 && markIdx >= 0:
			if markIdx <= curIdx {
				return false
			}
		case !cur.Timestamp.IsZero() && !ts.IsZero():
			if !ts.After(cur.Timestamp) {
				return false
			}
		default:
			return false
		}
	}
	s.ReadPositions[roomID] = ReadPosition{EventID: eventID, Timestamp: ts}
	s.MarkRoomDirtyLocked(roomID, DomainTimeline)
	return true
}

// SetScrollAnchorLocked updates the room's saved top-visible viewport anchor
// (empty anchorID means at bottom). Pending local echoes are ignored.
// Returns true if the stored anchor changed meaningfully.
func (s *Store) SetScrollAnchorLocked(roomID id.RoomID, anchorID id.EventID, offset float32) bool {
	if roomID == "" {
		return false
	}
	if anchorID != "" && strings.HasPrefix(string(anchorID), "~") {
		return false
	}
	if anchorID == "" {
		offset = 0
	}
	cur := s.ReadPositions[roomID]
	diff := cur.ScrollAnchorOffset - offset
	if diff < 0 {
		diff = -diff
	}
	if cur.ScrollAnchorID == anchorID && diff < 1.0 {
		return false
	}
	cur.ScrollAnchorID = anchorID
	cur.ScrollAnchorOffset = offset
	s.ReadPositions[roomID] = cur
	return true
}

// ApplyReceiptsLocked updates each user's single latest main-timeline read
// receipt in roomID, advancing monotonically by TimelinePos and never letting
// an unresolved zero-position receipt overwrite a resolved one.
func (s *Store) ApplyReceiptsLocked(roomID id.RoomID, incoming []Receipt) {
	if roomID == "" || len(incoming) == 0 {
		return
	}
	if s.ReadReceipts == nil {
		s.ReadReceipts = make(map[id.RoomID]map[id.UserID]Receipt)
	}
	if s.ReceiptsRev == nil {
		s.ReceiptsRev = make(map[id.RoomID]uint64)
	}
	roomMap := s.ReadReceipts[roomID]
	if roomMap == nil {
		roomMap = make(map[id.UserID]Receipt)
		s.ReadReceipts[roomID] = roomMap
	}

	timeline := s.Timelines[roomID]
	eventIdx := make(map[id.EventID]int, len(timeline))
	eventPos := make(map[id.EventID]TimelinePos, len(timeline))
	for i, msg := range timeline {
		if msg != nil && msg.EventID != "" {
			eventIdx[msg.EventID] = i
			if !msg.TimelinePos.IsZero() {
				eventPos[msg.EventID] = msg.TimelinePos
			}
		}
	}

	changed := false
	for _, rc := range incoming {
		if rc.UserID == "" || rc.EventID == "" {
			continue
		}
		if s.Account.UserID != "" && rc.UserID == s.Account.UserID {
			continue
		}
		if rc.TimelinePos.IsZero() {
			if pos, ok := eventPos[rc.EventID]; ok {
				rc.TimelinePos = pos
			}
		}
		if prev, exists := roomMap[rc.UserID]; exists {
			if prev.TimelinePos.IsZero() {
				if pos, ok := eventPos[prev.EventID]; ok {
					prev.TimelinePos = pos
				}
			}
			if rc.EventID == prev.EventID {
				if rc.Timestamp.IsZero() {
					rc.Timestamp = prev.Timestamp
				}
				if rc.TimelinePos.IsZero() {
					rc.TimelinePos = prev.TimelinePos
				}
				if rc != prev {
					roomMap[rc.UserID] = rc
					changed = true
				}
				continue
			}
			newHasPos := !rc.TimelinePos.IsZero()
			prevHasPos := !prev.TimelinePos.IsZero()
			switch {
			case newHasPos && prevHasPos:
				if !rc.TimelinePos.After(prev.TimelinePos) {
					continue
				}
			case newHasPos && !prevHasPos:
				// A resolved timeline position supersedes an unresolved receipt.
			case !newHasPos && prevHasPos:
				// Never let an unknown/unpersisted event hide a resolved receipt.
				continue
			default:
				newIdx, newInTL := eventIdx[rc.EventID]
				prevIdx, prevInTL := eventIdx[prev.EventID]
				switch {
				case newInTL && prevInTL:
					if newIdx <= prevIdx {
						continue
					}
				case newInTL && !prevInTL:
					if !rc.Timestamp.IsZero() && !prev.Timestamp.IsZero() && rc.Timestamp.Before(prev.Timestamp) {
						continue
					}
				default:
					if rc.Timestamp.IsZero() || prev.Timestamp.IsZero() || !rc.Timestamp.After(prev.Timestamp) {
						continue
					}
				}
			}
		}
		roomMap[rc.UserID] = rc
		changed = true
	}
	if changed {
		s.ReceiptsRev[roomID]++
		s.MarkRoomDirtyLocked(roomID, DomainTimeline)
	}
}

// NameBesideUserID is name without the user ID that disambiguation appends,
// for places that show uid next to the name themselves.
func NameBesideUserID(name string, uid id.UserID) string {
	if uid == "" {
		return name
	}
	if trimmed, ok := strings.CutSuffix(name, " ("+string(uid)+")"); ok && trimmed != "" {
		return trimmed
	}
	return name
}
