// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"slices"
	"strings"
	"sync"
	"time"

	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/matrix/rtcwire"
	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/msc"
)

// StickyEvent is an MSC4354 sticky event that is still sticky: the
// homeserver keeps delivering it to the room's joined members, whatever the
// timeline limit or history visibility, until ExpiresAt.
type StickyEvent struct {
	RoomID  id.RoomID
	EventID id.EventID
	Sender  id.UserID
	// Type is the decrypted type once an encrypted event is decrypted.
	Type      string
	Encrypted bool
	// StickyKey is content.sticky_key, which places the event in an
	// ephemeral map (see CurrentStickyValues). It is empty for events
	// outside one and for encrypted events not yet decrypted.
	StickyKey string
	// Content is the decrypted content, or the plain content when unencrypted.
	Content jsontext.Value
	// MegolmSessionID is the session that encrypted the event.
	MegolmSessionID id.SessionID
	// Timestamp is the event's origin_server_ts.
	Timestamp time.Time
	// Duration is the sticky duration the sender asked for, capped at
	// event.MaxStickyDuration.
	Duration  time.Duration
	ExpiresAt time.Time
}

// stickyDurationOf is the sticky duration evt asked for. A homeserver without
// MSC4354 drops the duration of the events it sends, so a MatrixRTC membership
// that arrives as a plain message event is counted with the duration
// MatrixRTC recommends, and its sender renews it as if it were sticky.
// compat(msc4354)
func stickyDurationOf(evt *database.Event) time.Duration {
	if evt.StickyDuration.Duration > 0 {
		return evt.StickyDuration.Duration
	}
	if evt.StateKey == nil && rtcwire.IsMember(cmp.Or(evt.DecryptedType, evt.Type)) {
		return callMemberSticky
	}
	return 0
}

// stickyUntil reports when evt stops being sticky, or the zero time when it
// is not sticky: it has no sticky duration, is redacted, soft-failed or
// classified as spam, or its homeserver no longer counts it as sticky.
//
// serverSticky says whether the account's homeserver supports MSC4354. When
// it does not, or the event lost its sticky object on the way, no homeserver
// reports a remaining time, and the clock runs from the earlier of its
// origin_server_ts and receivedAt, which bounds a sender that lies about it.
//
// fresh means evt came in the sync handled at receivedAt, whose unsigned
// remaining time MSC4354 makes authoritative for clients: the homeserver
// starts the clock when it received the event, which clients cannot see.
// An event read back from the local database carries the remaining time of
// whenever it arrived, so for it the remaining time only says the homeserver
// counted it as sticky then, and the clock is restarted from the earlier of
// its origin_server_ts and receivedAt, which bounds the homeserver's own.
func stickyUntil(evt *database.Event, receivedAt time.Time, fresh, serverSticky bool) time.Time {
	if evt == nil || evt.RedactedBy != "" {
		return time.Time{}
	}
	duration := stickyDurationOf(evt)
	if duration <= 0 {
		return time.Time{}
	}
	unsigned := gjson.ParseBytes(evt.Unsigned)
	var remaining time.Duration
	for _, key := range msc.StickyRemaining.Reads() {
		if ms := unsigned.Get(gjson.Escape(key)).Int(); ms != 0 {
			remaining = time.Duration(ms) * time.Millisecond
			break
		}
	}
	softFailed := unsigned.Get(gjson.Escape(msc.SoftFailed.Unstable)).Bool()
	spammy := unsigned.Get(gjson.Escape(msc.PolicyServerSpammy.Unstable)).Bool()
	if softFailed || spammy {
		return time.Time{}
	}
	start := evt.Timestamp.Time
	if receivedAt.Before(start) {
		start = receivedAt
	}
	if !serverSticky || evt.StickyDuration.Duration <= 0 {
		return start.Add(min(duration, event.MaxStickyDuration))
	}
	// The homeserver omits the remaining time once the event is no longer
	// sticky, so its absence means expired, not unknown.
	if remaining <= 0 {
		return time.Time{}
	}
	if fresh {
		return receivedAt.Add(min(remaining, event.MaxStickyDuration))
	}
	return start.Add(min(duration, event.MaxStickyDuration))
}

// stickyEventFrom converts evt to a StickyEvent that expires at until.
func stickyEventFrom(evt *database.Event, until time.Time) StickyEvent {
	return StickyEvent{
		RoomID:          evt.RoomID,
		EventID:         evt.ID,
		Sender:          evt.Sender,
		Type:            cmp.Or(evt.DecryptedType, evt.Type),
		Encrypted:       evt.Type == event.EventEncrypted.Type,
		StickyKey:       stickyKeyOf(evt),
		Content:         stickyContentOf(evt),
		MegolmSessionID: evt.MegolmSessionID,
		Timestamp:       evt.Timestamp.Time,
		Duration:        min(stickyDurationOf(evt), event.MaxStickyDuration),
		ExpiresAt:       until,
	}
}

func stickyContentOf(evt *database.Event) jsontext.Value {
	if len(evt.Decrypted) > 0 {
		return evt.Decrypted
	}
	if evt.Type == event.EventEncrypted.Type {
		return nil
	}
	return evt.Content
}

// stickyKeyOf reads the sticky key from the event's decrypted content, or
// its plain content when it was not encrypted, under the stable name or the
// MSC4354 unstable msc4354_sticky_key.
func stickyKeyOf(evt *database.Event) string {
	raw := evt.Content
	if len(evt.Decrypted) > 0 {
		raw = evt.Decrypted
	} else if evt.Type == event.EventEncrypted.Type {
		return ""
	}
	for _, path := range msc.StickyKey.Reads() {
		if key := gjson.GetBytes(raw, path); key.Type == gjson.String && key.Str != "" {
			return key.Str
		}
	}
	return ""
}

// StickyMapKey is a key of the per-room ephemeral map that MSC4354 builds
// from sticky events, such as a MatrixRTC member's device.
type StickyMapKey struct {
	Sender    id.UserID
	Type      string
	StickyKey string
}

// CurrentStickyValues returns, for each ephemeral map key among evts, the
// event that holds its current value. Following MSC4354, that is the one
// its homeserver meant to expire last, origin_server_ts plus sticky
// duration, then the highest event ID; arrival order plays no part, so
// every client settles on the same event. Events without a sticky key are
// not in a map and are left out. The duration is the one capped at an hour,
// as the local database keeps no other.
func CurrentStickyValues(evts []StickyEvent) map[StickyMapKey]StickyEvent {
	current := make(map[StickyMapKey]StickyEvent)
	for _, e := range evts {
		if e.StickyKey == "" {
			continue
		}
		key := StickyMapKey{Sender: e.Sender, Type: e.Type, StickyKey: e.StickyKey}
		if prev, ok := current[key]; !ok || stickyValueNewer(e, prev) {
			current[key] = e
		}
	}
	return current
}

func stickyValueNewer(a, b StickyEvent) bool {
	if c := a.Timestamp.Add(a.Duration).Compare(b.Timestamp.Add(b.Duration)); c != 0 {
		return c > 0
	}
	return a.EventID > b.EventID
}

// stickyTracker holds each room's sticky events. It has its own lock and
// takes no other, so it can be used under the store lock or without it.
type stickyTracker struct {
	mu    sync.Mutex
	rooms map[id.RoomID]map[id.EventID]StickyEvent
	// seeded marks rooms whose sticky events from before this session have
	// been read back from the local database.
	seeded map[id.RoomID]bool
	// gen counts removals per room, so a database read that a redaction
	// overtook does not bring the redacted event back.
	gen map[id.RoomID]uint64
	// now is the clock, time.Now when nil.
	now func() time.Time
}

func (t *stickyTracker) clock() time.Time {
	if t.now != nil {
		return t.now()
	}
	return time.Now()
}

// put stores e, or forgets the event when it is not sticky.
func (t *stickyTracker) put(e StickyEvent) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if e.ExpiresAt.IsZero() {
		t.removeLocked(e.RoomID, e.EventID)
		return
	}
	if t.rooms == nil {
		t.rooms = make(map[id.RoomID]map[id.EventID]StickyEvent)
	}
	room := t.rooms[e.RoomID]
	if room == nil {
		room = make(map[id.EventID]StickyEvent)
		t.rooms[e.RoomID] = room
	}
	room[e.EventID] = e
}

func (t *stickyTracker) remove(roomID id.RoomID, eventID id.EventID) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.removeLocked(roomID, eventID)
}

func (t *stickyTracker) removeLocked(roomID id.RoomID, eventID id.EventID) {
	if t.gen == nil {
		t.gen = make(map[id.RoomID]uint64)
	}
	t.gen[roomID]++
	delete(t.rooms[roomID], eventID)
}

// decrypted fills in the type and sticky key of a tracked encrypted event.
func (t *stickyTracker) decrypted(evt *database.Event) {
	if evt == nil || evt.DecryptedType == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if e, ok := t.rooms[evt.RoomID][evt.ID]; ok {
		e.Type = evt.DecryptedType
		e.StickyKey = stickyKeyOf(evt)
		e.Content = stickyContentOf(evt)
		t.rooms[evt.RoomID][evt.ID] = e
	}
}

// stickyDecrypted updates a tracked event once it is decrypted, and starts
// tracking a membership whose sticky duration only its decrypted type reveals.
func (s *Service) stickyDecrypted(evt *database.Event) {
	if evt == nil {
		return
	}
	s.sticky.decrypted(evt)
	if evt.StickyDuration.Duration <= 0 && stickyDurationOf(evt) > 0 {
		s.sticky.put(stickyEventFrom(evt, stickyUntil(evt, s.sticky.clock(), false, s.serverSticky())))
	}
}

// serverSticky reports whether the account's homeserver supports MSC4354.
// Before /versions is known, it assumes so, which keeps the strict path.
func (s *Service) serverSticky() bool {
	if s.client == nil || s.client.Client == nil || s.client.Client.SpecVersions == nil {
		return true
	}
	return s.client.Client.SpecVersions.Supports(msc.StickyEventsFeature)
}

// dropRoom forgets a room the user is no longer in.
func (t *stickyTracker) dropRoom(roomID id.RoomID) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.rooms, roomID)
	delete(t.seeded, roomID)
	delete(t.gen, roomID)
}

func (t *stickyTracker) clear() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.rooms, t.seeded, t.gen = nil, nil, nil
}

// beginSeed reports whether the room still needs its earlier sticky events
// read back, and the removal count to hand to finishSeed.
func (t *stickyTracker) beginSeed(roomID id.RoomID) (need bool, gen uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return !t.seeded[roomID], t.gen[roomID]
}

// finishSeed adds the events read back for the room, keeping those already
// tracked, which came with an authoritative remaining time. It does nothing
// when an event was removed since beginSeed, so the next read starts over.
func (t *stickyTracker) finishSeed(roomID id.RoomID, gen uint64, evts []StickyEvent) {
	t.mu.Lock()
	if t.gen[roomID] != gen || t.seeded[roomID] {
		t.mu.Unlock()
		return
	}
	if t.seeded == nil {
		t.seeded = make(map[id.RoomID]bool)
	}
	t.seeded[roomID] = true
	var missing []StickyEvent
	for _, e := range evts {
		if _, ok := t.rooms[roomID][e.EventID]; !ok {
			missing = append(missing, e)
		}
	}
	t.mu.Unlock()
	for _, e := range missing {
		t.put(e)
	}
}

// active returns the room's events still sticky at now, oldest first, and
// forgets those that expired.
func (t *stickyTracker) active(roomID id.RoomID, now time.Time) []StickyEvent {
	t.mu.Lock()
	defer t.mu.Unlock()
	room := t.rooms[roomID]
	out := make([]StickyEvent, 0, len(room))
	for evtID, e := range room {
		if !e.ExpiresAt.After(now) {
			delete(room, evtID)
			continue
		}
		out = append(out, e)
	}
	slices.SortFunc(out, func(a, b StickyEvent) int {
		return cmp.Or(a.Timestamp.Compare(b.Timestamp), strings.Compare(string(a.EventID), string(b.EventID)))
	})
	return out
}

// applyStickySync tracks the sticky events a sync delivered, in its sticky
// section or its timeline, and forgets those it redacted or whose room the
// user left.
func (s *Service) applyStickySync(syncEvt *jsoncmd.SyncComplete) {
	if syncEvt.ClearState {
		s.sticky.clear()
	}
	for _, roomID := range syncEvt.LeftRooms {
		s.sticky.dropRoom(roomID)
	}
	receivedAt := s.sticky.clock()
	serverSticky := s.serverSticky()
	for roomID, sr := range syncEvt.Rooms {
		if sr == nil {
			continue
		}
		byRow := make(map[database.EventRowID]*database.Event, len(sr.Events))
		for _, evt := range sr.Events {
			if evt != nil {
				byRow[evt.RowID] = evt
			}
		}
		track := func(rowID database.EventRowID) {
			if evt := byRow[rowID]; evt != nil && stickyDurationOf(evt) > 0 {
				s.sticky.put(stickyEventFrom(evt, stickyUntil(evt, receivedAt, true, serverSticky)))
			}
		}
		for _, rowID := range sr.Sticky {
			track(rowID)
		}
		for _, tuple := range sr.Timeline {
			track(tuple.Event)
		}
		// Redactions strip the sticky object, and with it the stickiness.
		for _, evt := range sr.Events {
			if evt == nil {
				continue
			}
			if evt.RedactedBy != "" {
				s.sticky.remove(roomID, evt.ID)
			}
			if evt.Type == event.EventRedaction.Type {
				target := evt.RelatesTo
				if target == "" {
					target = id.EventID(gjson.GetBytes(evt.Content, "redacts").Str)
				}
				if target != "" {
					s.sticky.remove(roomID, target)
				}
			}
		}
	}
}

// StickyEvents returns the room's sticky events that are still sticky, oldest
// first, leaving out those of ignored users. Events from before this session
// are read back from the local database the first time a room is asked for.
func (s *Service) StickyEvents(ctx context.Context, roomID id.RoomID) ([]StickyEvent, error) {
	if need, gen := s.sticky.beginSeed(roomID); need && s.client != nil && s.client.DB != nil {
		dbEvts, err := s.client.DB.Event.GetActiveSticky(ctx, roomID)
		if err != nil {
			return nil, err
		}
		// compat(msc4354): memberships sent through a homeserver without sticky events.
		plain, err := s.client.DB.Event.GetRecentMessagesOfTypes(ctx, roomID, event.MaxStickyDuration, rtcwire.MemberTypes()...)
		if err != nil {
			return nil, err
		}
		dbEvts = append(dbEvts, plain...)
		now := s.sticky.clock()
		serverSticky := s.serverSticky()
		seeded := make([]StickyEvent, 0, len(dbEvts))
		for _, evt := range dbEvts {
			if until := stickyUntil(evt, now, false, serverSticky); !until.IsZero() {
				seeded = append(seeded, stickyEventFrom(evt, until))
			}
		}
		s.sticky.finishSeed(roomID, gen, seeded)
	}
	evts := s.sticky.active(roomID, s.sticky.clock())
	return slices.DeleteFunc(evts, func(e StickyEvent) bool { return s.isIgnoredSender(e.Sender) }), nil
}
