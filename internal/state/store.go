// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state

import (
	"cmp"
	"hash/fnv"
	"maps"
	"reflect"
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

// Store holds all client UI state guarded by an RWMutex for thread-safe
// background sync ingestion and lock-minimal UI reads.
type Store struct {
	mu       sync.RWMutex
	writeRev uint64
	// RoomListRev records list invalidations that may accompany changes to the selected timeline.
	RoomListRev uint64

	Account        AccountState
	IdentityServer IdentityServerState
	Verification   Verification

	Spaces     []Space
	SpaceEdges map[id.RoomID][]id.RoomID
	// SpaceChildOrders holds, per space, the valid orders its children set.
	SpaceChildOrders map[id.RoomID]map[id.RoomID]string
	SpaceHierarchy   map[id.RoomID][]SpaceChildRoom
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
		SpaceHierarchy:   make(map[id.RoomID][]SpaceChildRoom),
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

// WithLock executes fn while holding the write lock.
func (s *Store) WithLock(fn func(st *Store)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(s)
	s.writeRev++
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
	// Unattributed reports a write that no domain accounts for. RoomList is
	// set with it.
	Unattributed bool
}

// AllRoomChanges marks every domain as changed.
func AllRoomChanges() RoomChanges {
	return RoomChanges{
		RoomList: true, ActiveTimeline: true, Account: true, Members: true, Presence: true,
		Calls: true, Threads: true, Invites: true, Scheduled: true,
	}
}

// RoomRevisions is a reader's cursor. It keeps a snapshot of each domain, so
// writers that change the store without bumping a revision are still seen.
type RoomRevisions struct {
	store    *Store
	writes   uint64
	roomList uint64
	self     id.UserID
	room     Room

	homeHidesSpaceRooms bool
	rooms               map[id.RoomID]Room
	leftRooms           map[id.RoomID]LeftRoom
	spaces              []Space
	spaceEdges          map[id.RoomID][]id.RoomID
	spaceChildOrders    map[id.RoomID]map[id.RoomID]string
	spaceHierarchy      map[id.RoomID]listMark[SpaceChildRoom]

	timeline timelineRevision
	pins     []PinnedMessage
	mentions []UnreadMention

	account        AccountState
	identityServer IdentityServerState
	verification   Verification

	members    map[id.RoomID]listMark[Member]
	membersRev map[id.RoomID]uint64

	presenceRev    uint64
	presence       map[id.UserID]PresenceState
	statusMessages map[id.UserID]string

	callsRev      uint64
	calls         map[id.RoomID]RoomCall
	incomingCalls map[id.RoomID]IncomingCall

	thread          threadRevision
	threadUnread    map[id.RoomID]map[id.EventID]UnreadCounts
	followedThreads map[id.RoomID]map[id.EventID]bool

	invites   map[id.RoomID]Invite
	scheduled map[id.RoomID][]ScheduledMessage
}

// listMark identifies a stored list without copying it. Holding the first
// element keeps the list alive, so a replacement never reuses its address.
type listMark[E any] struct {
	first *E
	n     int
}

func markList[E any](list []E) listMark[E] {
	if len(list) == 0 {
		return listMark[E]{}
	}
	return listMark[E]{&list[0], len(list)}
}

// track replaces the snapshot *prev when next differs from it and reports
// whether it did.
func track[K comparable, P, V any](prev *map[K]P, next map[K]V, same func(P, V) bool, keep func(V) P) bool {
	if maps.EqualFunc(*prev, next, same) {
		return false
	}
	snapshot := make(map[K]P, len(next))
	for k, v := range next {
		snapshot[k] = keep(v)
	}
	*prev = snapshot
	return true
}

func trackValues[K, V comparable](prev *map[K]V, next map[K]V) bool {
	if maps.Equal(*prev, next) {
		return false
	}
	*prev = maps.Clone(next)
	return true
}

func trackLists[K, E comparable](prev *map[K][]E, next map[K][]E) bool {
	return track(prev, next, slices.Equal[[]E], slices.Clone[[]E])
}

func trackMaps[K, K2, V comparable](prev *map[K]map[K2]V, next map[K]map[K2]V) bool {
	return track(prev, next, maps.Equal[map[K2]V, map[K2]V], maps.Clone[map[K2]V])
}

func trackMarks[K comparable, E any](prev *map[K]listMark[E], next map[K][]E) bool {
	return track(prev, next, func(mark listMark[E], list []E) bool { return mark == markList(list) }, markList[E])
}

func valueOf[T any](p *T) T {
	if p == nil {
		var zero T
		return zero
	}
	return *p
}

func sameLeftRoom(a LeftRoom, b *LeftRoom) bool {
	next := valueOf(b)
	return SameRoomSummary(a.Room, next.Room) && a.Membership == next.Membership &&
		a.Sender == next.Sender && a.Reason == next.Reason && a.LeftAt.Equal(next.LeftAt)
}

func sameCall(a, b RoomCall) bool {
	return a.Slot == b.Slot && a.Ringing == b.Ringing &&
		slices.Equal(a.Participants, b.Participants) && slices.Equal(a.DeclinedBy, b.DeclinedBy)
}

func cloneCall(c RoomCall) RoomCall {
	c.Participants = slices.Clone(c.Participants)
	c.DeclinedBy = slices.Clone(c.DeclinedBy)
	return c
}

type threadRevision struct {
	roomID                    id.RoomID
	rev, session, timelineRev uint64
	messages                  int
	history                   HistoryStart
	loading                   bool
}

func (s *Store) threadRevisionLocked(rid id.RoomID) threadRevision {
	rev := threadRevision{roomID: rid, rev: s.ThreadsRev[rid]}
	if thread := s.ThreadTimelines[rid]; thread != nil {
		rev.session, rev.timelineRev = thread.Session, thread.Rev
		rev.messages, rev.history, rev.loading = len(thread.Messages), thread.HistoryStart, thread.LoadingOlder
	}
	return rev
}

type timelineRevision struct {
	roomID                     id.RoomID
	self                       id.UserID
	live, receipts, threads    uint64
	members                    uint64
	memberList                 listMark[Member]
	messages, receiptCount     int
	read                       id.EventID
	readTime                   time.Time
	history                    HistoryStart
	loading                    bool
	focusSession, focusRev     uint64
	focusMessages              int
	focusStart, focusEnd       HistoryStart
	loadingOlder, loadingNewer bool
	threadSession, threadRev   uint64
}

func (s *Store) timelineRevisionLocked(rid id.RoomID) timelineRevision {
	pos := s.ReadPositions[rid]
	rev := timelineRevision{
		roomID: rid, self: s.Account.UserID,
		live: s.TimelineRev[rid], receipts: s.ReceiptsRev[rid], threads: s.ThreadsRev[rid],
		members: s.MembersRev[rid], memberList: markList(s.Members[rid]),
		messages: len(s.Timelines[rid]), receiptCount: len(s.ReadReceipts[rid]),
		read: pos.EventID, readTime: pos.Timestamp,
	}
	if room := s.TimelineRoomLocked(rid); room != nil {
		rev.history, rev.loading = room.HistoryStart, room.LoadingOlder
	}
	if focus := s.FocusedTimelines[rid]; focus != nil {
		rev.focusSession, rev.focusRev = focus.Session, focus.Rev
		rev.focusMessages = len(focus.Messages)
		rev.focusStart, rev.focusEnd = focus.HistoryStart, focus.HistoryEnd
		rev.loadingOlder, rev.loadingNewer = focus.LoadingOlder, focus.LoadingNewer
	}
	if thread := s.ThreadTimelines[rid]; thread != nil {
		rev.threadSession, rev.threadRev = thread.Session, thread.Rev
	}
	return rev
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

// AdvanceLocked compares one coherent store snapshot with the last delivery.
func (prev *RoomRevisions) AdvanceLocked(st *Store, rid id.RoomID) RoomChanges {
	reset := prev.store != st
	if reset {
		*prev = RoomRevisions{store: st}
	}
	leftRooms := track(&prev.leftRooms, st.LeftRooms, sameLeftRoom, valueOf[LeftRoom])
	sameInvited := maps.EqualFunc(prev.invites, st.Invites, func(Invite, Invite) bool { return true })
	changes := RoomChanges{
		RoomList:       prev.advanceRoomList(st, rid) || leftRooms || !sameInvited,
		ActiveTimeline: prev.advanceTimeline(st, rid),
		Account:        prev.advanceAccount(st),
		Members:        prev.advanceMembers(st),
		Presence:       prev.advancePresence(st),
		Calls:          prev.advanceCalls(st),
		Threads:        prev.advanceThreads(st, rid),
		Invites:        trackValues(&prev.invites, st.Invites) || leftRooms,
		Scheduled:      trackLists(&prev.scheduled, st.Scheduled),
	}
	wrote := prev.writes != st.writeRev
	prev.writes = st.writeRev
	switch {
	case reset:
		return AllRoomChanges()
	case wrote && changes == (RoomChanges{}):
		// Such as another room's timeline. It must not wake the selected one.
		changes.RoomList, changes.Unattributed = true, true
	}
	return changes
}

// The advance methods refresh every snapshot they compare, so a change is
// reported once even when several arrive together.

func (prev *RoomRevisions) advanceRoomList(st *Store, rid id.RoomID) bool {
	room := valueOf(st.TimelineRoomLocked(rid))
	changed := prev.roomList != st.RoomListRev || prev.self != st.Account.UserID ||
		prev.homeHidesSpaceRooms != st.HomeHidesSpaceRooms || !SameRoomSummary(prev.room, room)
	prev.roomList, prev.self, prev.homeHidesSpaceRooms, prev.room = st.RoomListRev, st.Account.UserID, st.HomeHidesSpaceRooms, room
	sameRoom := func(a Room, b *Room) bool { return SameRoomSummary(a, valueOf(b)) }
	changed = track(&prev.rooms, st.Rooms, sameRoom, valueOf[Room]) || changed
	changed = trackLists(&prev.spaceEdges, st.SpaceEdges) || changed
	changed = trackMaps(&prev.spaceChildOrders, st.SpaceChildOrders) || changed
	changed = trackMarks(&prev.spaceHierarchy, st.SpaceHierarchy) || changed
	if !slices.Equal(prev.spaces, st.Spaces) {
		prev.spaces = slices.Clone(st.Spaces)
		changed = true
	}
	return changed
}

func (prev *RoomRevisions) advanceTimeline(st *Store, rid id.RoomID) bool {
	current := st.timelineRevisionLocked(rid)
	changed := prev.timeline != current
	prev.timeline = current
	if pins := st.PinnedMessages[rid]; !slices.Equal(prev.pins, pins) {
		prev.pins = slices.Clone(pins)
		changed = true
	}
	if mentions := st.UnreadMentions[rid]; !slices.Equal(prev.mentions, mentions) {
		prev.mentions = slices.Clone(mentions)
		changed = true
	}
	return changed
}

func (prev *RoomRevisions) advanceAccount(st *Store) bool {
	// DeepEqual keeps fields added to AccountState covered.
	if reflect.DeepEqual(prev.account, st.Account) && prev.identityServer == st.IdentityServer &&
		prev.verification.Equal(st.Verification) {
		return false
	}
	prev.account, prev.identityServer, prev.verification = st.Account, st.IdentityServer, st.Verification
	prev.account.IgnoredUsers = slices.Clone(st.Account.IgnoredUsers)
	prev.account.RecentEmoji = slices.Clone(st.Account.RecentEmoji)
	return true
}

func (prev *RoomRevisions) advanceMembers(st *Store) bool {
	changed := trackMarks(&prev.members, st.Members)
	return trackValues(&prev.membersRev, st.MembersRev) || changed
}

func (prev *RoomRevisions) advancePresence(st *Store) bool {
	changed := prev.presenceRev != st.PresenceRev
	prev.presenceRev = st.PresenceRev
	changed = trackValues(&prev.presence, st.Presence) || changed
	return trackValues(&prev.statusMessages, st.StatusMessages) || changed
}

func (prev *RoomRevisions) advanceCalls(st *Store) bool {
	changed := prev.callsRev != st.CallsRev
	prev.callsRev = st.CallsRev
	changed = track(&prev.calls, st.Calls, sameCall, cloneCall) || changed
	return trackValues(&prev.incomingCalls, st.IncomingCalls) || changed
}

func (prev *RoomRevisions) advanceThreads(st *Store, rid id.RoomID) bool {
	current := st.threadRevisionLocked(rid)
	changed := prev.thread != current
	prev.thread = current
	changed = trackMaps(&prev.threadUnread, st.ThreadUnread) || changed
	return trackMaps(&prev.followedThreads, st.FollowedThreads) || changed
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
	s.IdentityServer = IdentityServerState{}
	defer s.mu.Unlock()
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
	s.SpaceHierarchy = make(map[id.RoomID][]SpaceChildRoom)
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
	s.RebuildSpacesLocked()
}

// RebuildSpaces recomputes the far-left Space Rail entries from Rooms and SpaceEdges.
func (s *Store) RebuildSpaces() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.RoomListRev++
	s.RebuildSpacesLocked()
}

// SetHomeHidesSpaceRooms sets whether Home leaves out rooms listed in a joined space.
func (s *Store) SetHomeHidesSpaceRooms(hide bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.RoomListRev++
	s.HomeHidesSpaceRooms = hide
	s.RebuildSpacesLocked()
}

// RebuildSpacesLocked recomputes Space Rail entries while the caller holds s.mu.
func (s *Store) RebuildSpacesLocked() {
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
// all its joined sub-spaces, however deeply nested. Spaces in skip are not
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
		for _, cid := range s.SpaceEdges[cur] {
			if !s.joinedSpaceLocked(cid) {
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
	Rooms []*Room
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

	direct := make(map[id.RoomID]struct{})
	var subSpaces []*Room
	for _, cid := range s.SpaceEdges[selected] {
		if !s.joinedSpaceLocked(cid) {
			direct[cid] = struct{}{}
		} else if cid != selected && !s.HiddenByUpgradeLocked(s.Rooms[cid]) {
			subSpaces = append(subSpaces, s.Rooms[cid])
		}
	}
	sortSpacesByName(subSpaces)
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
		for _, rooms := range [][]*Room{subSpaces, g.Favourites, g.LowPriority, regular} {
			slices.SortStableFunc(rooms, func(a, b *Room) int { return cmp.Compare(rank(a.ID), rank(b.ID)) })
		}
	}

	for _, r := range regular {
		if _, ok := direct[r.ID]; ok {
			g.Rooms = append(g.Rooms, r)
		}
	}
	for _, sp := range subSpaces {
		in := s.spaceRoomsLocked(sp.ID, selected)
		group := SubSpaceGroup{Space: *sp}
		for _, r := range regular {
			if _, ok := in[r.ID]; ok {
				group.Rooms = append(group.Rooms, r)
			}
		}
		// An empty sub-space keeps its header so it can be opened and left.
		if len(group.Rooms) > 0 || !filter.narrowsToActivity() {
			g.SubSpaces = append(g.SubSpaces, group)
		}
	}
	if !filter.narrowsToActivity() {
		list, loaded := s.SpaceHierarchy[selected]
		g.HierarchyLoaded = loaded
		for _, ch := range list {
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
	for _, list := range s.SpaceHierarchy {
		for _, ch := range list {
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
}

// RemoveLocalEchoLocked removes the unsent local echo with txnID from the
// room's main and thread timelines.
func (s *Store) RemoveLocalEchoLocked(roomID id.RoomID, txnID string) {
	isEcho := func(m *Message) bool { return m != nil && m.IsPending && m.TransactionID == txnID }
	if tl := s.Timelines[roomID]; slices.ContainsFunc(tl, isEcho) {
		s.Timelines[roomID] = slices.DeleteFunc(slices.Clone(tl), isEcho)
		s.TimelineRev[roomID]++
	}
	if tt := s.ThreadTimelines[roomID]; tt != nil && slices.ContainsFunc(tt.Messages, isEcho) {
		tt.Messages = slices.DeleteFunc(slices.Clone(tt.Messages), isEcho)
		tt.Rev++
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
}

// CloseThreadLocked drops roomID's open thread, returning true if one was open.
func (s *Store) CloseThreadLocked(roomID id.RoomID) bool {
	if _, ok := s.ThreadTimelines[roomID]; !ok {
		return false
	}
	delete(s.ThreadTimelines, roomID)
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
	}
	return changed
}

// SetThreadUnreadLocked replaces the unread counts of roomID's threads and
// which of them the room's counts include.
func (s *Store) SetThreadUnreadLocked(roomID id.RoomID, counts map[id.EventID]UnreadCounts, followed map[id.EventID]bool) {
	if len(followed) == 0 {
		delete(s.FollowedThreads, roomID)
	} else {
		s.FollowedThreads[roomID] = followed
	}
	if maps.Equal(s.ThreadUnread[roomID], counts) {
		return
	}
	if len(counts) == 0 {
		delete(s.ThreadUnread, roomID)
	} else {
		s.ThreadUnread[roomID] = counts
	}
	s.ThreadsRev[roomID]++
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
	if len(mentions) == 0 {
		delete(s.UnreadMentions, roomID)
		return
	}
	s.UnreadMentions[roomID] = mentions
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
	return true
}

// DropThreadsLocked forgets every thread summary of roomID.
func (s *Store) DropThreadsLocked(roomID id.RoomID) {
	if _, ok := s.Threads[roomID]; !ok {
		return
	}
	delete(s.Threads, roomID)
	s.ThreadsRev[roomID]++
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
		anyChanged = true
	}
	if ft := s.FocusedTimelines[roomID]; ft != nil && len(ft.Messages) > 0 && fn(ft.Messages) {
		ft.Rev++
		anyChanged = true
	}
	if tt := s.ThreadTimelines[roomID]; tt != nil && len(tt.Messages) > 0 && fn(tt.Messages) {
		tt.Rev++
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
