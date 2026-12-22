// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package sticky tracks and sends MSC4354 sticky events.
package sticky

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"slices"
	"strings"
	"sync"
	"time"

	"crychic/internal/hicli"
	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"

	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/msc"
)

// Event is an MSC4354 sticky event that is still sticky: the
// homeserver keeps delivering it to the room's joined members, whatever the
// timeline limit or history visibility, until ExpiresAt.
type Event struct {
	RoomID  id.RoomID
	EventID id.EventID
	Sender  id.UserID
	// Type is the decrypted type once an encrypted event is decrypted.
	Type      string
	Encrypted bool
	// StickyKey is content.sticky_key, which places the event in an
	// ephemeral map (see Current). It is empty for events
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

// expiresAt reports when evt stops being sticky, or the zero time when it
// is not sticky: it has no sticky duration, is redacted, soft-failed or
// classified as spam, or its homeserver no longer counts it as sticky.
//
// fresh means evt came in the sync handled at receivedAt, whose unsigned
// remaining time MSC4354 makes authoritative for clients: the homeserver
// starts the clock when it received the event, which clients cannot see.
// An event read back from the local database carries the remaining time of
// whenever it arrived, so for it the remaining time only says the homeserver
// counted it as sticky then, and the clock is restarted from the earlier of
// its origin_server_ts and receivedAt, which bounds the homeserver's own.
func expiresAt(evt *database.Event, receivedAt time.Time, fresh bool) time.Time {
	if evt == nil || evt.RedactedBy != "" {
		return time.Time{}
	}
	duration := evt.StickyDuration.Duration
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
	// The homeserver omits the remaining time once the event is no longer
	// sticky, so its absence means expired, not unknown.
	if remaining <= 0 {
		return time.Time{}
	}
	if fresh {
		return receivedAt.Add(min(remaining, event.MaxStickyDuration))
	}
	start := evt.Timestamp.Time
	if receivedAt.Before(start) {
		start = receivedAt
	}
	return start.Add(min(duration, event.MaxStickyDuration))
}

// EventFrom converts evt to a Event that expires at until.
func EventFrom(evt *database.Event, until time.Time) Event {
	return Event{
		RoomID:          evt.RoomID,
		EventID:         evt.ID,
		Sender:          evt.Sender,
		Type:            cmp.Or(evt.DecryptedType, evt.Type),
		Encrypted:       evt.Type == event.EventEncrypted.Type,
		StickyKey:       keyOf(evt),
		Content:         contentOf(evt),
		MegolmSessionID: evt.MegolmSessionID,
		Timestamp:       evt.Timestamp.Time,
		Duration:        min(evt.StickyDuration.Duration, event.MaxStickyDuration),
		ExpiresAt:       until,
	}
}

func contentOf(evt *database.Event) jsontext.Value {
	if len(evt.Decrypted) > 0 {
		return evt.Decrypted
	}
	if evt.Type == event.EventEncrypted.Type {
		return nil
	}
	return evt.Content
}

// keyOf reads the sticky key from the event's decrypted content, or
// its plain content when it was not encrypted, under the stable name or the
// MSC4354 unstable msc4354_sticky_key.
func keyOf(evt *database.Event) string {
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

// MapKey is a key of the per-room ephemeral map that MSC4354 builds
// from sticky events, such as a MatrixRTC member's device.
type MapKey struct {
	Sender    id.UserID
	Type      string
	StickyKey string
}

// Current returns, for each ephemeral map key among evts, the
// event that holds its current value. Following MSC4354, that is the one
// its homeserver meant to expire last, origin_server_ts plus sticky
// duration, then the highest event ID; arrival order plays no part, so
// every client settles on the same event. Events without a sticky key are
// not in a map and are left out. The duration is the one capped at an hour,
// as the local database keeps no other.
func Current(evts []Event) map[MapKey]Event {
	current := make(map[MapKey]Event)
	for _, e := range evts {
		if e.StickyKey == "" {
			continue
		}
		key := MapKey{Sender: e.Sender, Type: e.Type, StickyKey: e.StickyKey}
		if prev, ok := current[key]; !ok || valueNewer(e, prev) {
			current[key] = e
		}
	}
	return current
}

func valueNewer(a, b Event) bool {
	if c := a.Timestamp.Add(a.Duration).Compare(b.Timestamp.Add(b.Duration)); c != 0 {
		return c > 0
	}
	return a.EventID > b.EventID
}

// Tracker holds each room's sticky events. It has its own lock and
// takes no other, so it can be used under the store lock or without it.
type Tracker struct {
	client  func() *hicli.HiClient
	ignored func(id.UserID) bool

	mu    sync.Mutex
	rooms map[id.RoomID]map[id.EventID]Event
	// seeded marks rooms whose sticky events from before this session have
	// been read back from the local database.
	seeded map[id.RoomID]bool
	// gen counts removals per room, so a database read that a redaction
	// overtook does not bring the redacted event back.
	gen map[id.RoomID]uint64
	// now is the clock, time.Now when nil.
	now func() time.Time
}

// New returns a tracker that reads and sends through the current client, nil
// when there is none, and hides the events of ignored senders.
func New(client func() *hicli.HiClient, ignored func(id.UserID) bool) *Tracker {
	return &Tracker{client: client, ignored: ignored}
}

// Now is the time the tracker measures expiry against.
func (t *Tracker) Now() time.Time {
	if t.now != nil {
		return t.now()
	}
	return time.Now()
}

// Put stores e, or forgets the event when it is not sticky.
func (t *Tracker) Put(e Event) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if e.ExpiresAt.IsZero() {
		t.removeLocked(e.RoomID, e.EventID)
		return
	}
	if t.rooms == nil {
		t.rooms = make(map[id.RoomID]map[id.EventID]Event)
	}
	room := t.rooms[e.RoomID]
	if room == nil {
		room = make(map[id.EventID]Event)
		t.rooms[e.RoomID] = room
	}
	room[e.EventID] = e
}

// Has reports whether the room has tracked events, expired ones included.
func (t *Tracker) Has(roomID id.RoomID) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.rooms[roomID]) > 0
}

func (t *Tracker) remove(roomID id.RoomID, eventID id.EventID) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.removeLocked(roomID, eventID)
}

func (t *Tracker) removeLocked(roomID id.RoomID, eventID id.EventID) {
	if t.gen == nil {
		t.gen = make(map[id.RoomID]uint64)
	}
	t.gen[roomID]++
	delete(t.rooms[roomID], eventID)
}

// Decrypted fills in the type and sticky key of a tracked encrypted event.
func (t *Tracker) Decrypted(evt *database.Event) {
	if evt == nil || evt.DecryptedType == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if e, ok := t.rooms[evt.RoomID][evt.ID]; ok {
		e.Type = evt.DecryptedType
		e.StickyKey = keyOf(evt)
		e.Content = contentOf(evt)
		t.rooms[evt.RoomID][evt.ID] = e
	}
}

// Supported reports whether the account's homeserver supports MSC4354.
// Before /versions is known, it assumes so, which keeps the strict path.
func (t *Tracker) Supported() bool {
	client := t.client()
	if client == nil || client.Client == nil || client.Client.SpecVersions == nil {
		return true
	}
	return client.Client.SpecVersions.Supports(msc.StickyEventsFeature)
}

// DropRoom forgets a room the user is no longer in.
func (t *Tracker) DropRoom(roomID id.RoomID) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.rooms, roomID)
	delete(t.seeded, roomID)
	delete(t.gen, roomID)
}

// Clear forgets every room.
func (t *Tracker) Clear() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.rooms, t.seeded, t.gen = nil, nil, nil
}

// beginSeed reports whether the room still needs its earlier sticky events
// read back, and the removal count to hand to finishSeed.
func (t *Tracker) beginSeed(roomID id.RoomID) (need bool, gen uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return !t.seeded[roomID], t.gen[roomID]
}

// finishSeed adds the events read back for the room, keeping those already
// tracked, which came with an authoritative remaining time. It does nothing
// when an event was removed since beginSeed, so the next read starts over.
func (t *Tracker) finishSeed(roomID id.RoomID, gen uint64, evts []Event) {
	t.mu.Lock()
	if t.gen[roomID] != gen || t.seeded[roomID] {
		t.mu.Unlock()
		return
	}
	if t.seeded == nil {
		t.seeded = make(map[id.RoomID]bool)
	}
	t.seeded[roomID] = true
	var missing []Event
	for _, e := range evts {
		if _, ok := t.rooms[roomID][e.EventID]; !ok {
			missing = append(missing, e)
		}
	}
	t.mu.Unlock()
	for _, e := range missing {
		t.Put(e)
	}
}

// Active returns the room's events still sticky at now, oldest first, and
// forgets those that expired.
func (t *Tracker) Active(roomID id.RoomID, now time.Time) []Event {
	t.mu.Lock()
	defer t.mu.Unlock()
	room := t.rooms[roomID]
	out := make([]Event, 0, len(room))
	for evtID, e := range room {
		if !e.ExpiresAt.After(now) {
			delete(room, evtID)
			continue
		}
		out = append(out, e)
	}
	slices.SortFunc(out, func(a, b Event) int {
		return cmp.Or(a.Timestamp.Compare(b.Timestamp), strings.Compare(string(a.EventID), string(b.EventID)))
	})
	return out
}

// ApplySync tracks the sticky events a sync delivered, in its sticky
// section or its timeline, and forgets those it redacted or whose room the
// user left.
func (t *Tracker) ApplySync(syncEvt *jsoncmd.SyncComplete) {
	if syncEvt.ClearState {
		t.Clear()
	}
	for _, roomID := range syncEvt.LeftRooms {
		t.DropRoom(roomID)
	}
	receivedAt := t.Now()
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
			if evt := byRow[rowID]; evt != nil && evt.StickyDuration.Duration > 0 {
				t.Put(EventFrom(evt, expiresAt(evt, receivedAt, true)))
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
				t.remove(roomID, evt.ID)
			}
			if evt.Type == event.EventRedaction.Type {
				target := evt.RelatesTo
				if target == "" {
					target = id.EventID(gjson.GetBytes(evt.Content, "redacts").Str)
				}
				if target != "" {
					t.remove(roomID, target)
				}
			}
		}
	}
}

// Events returns the room's sticky events that are still sticky, oldest
// first, leaving out those of ignored users. Events from before this session
// are read back from the local database the first time a room is asked for.
func (t *Tracker) Events(ctx context.Context, roomID id.RoomID) ([]Event, error) {
	client := t.client()
	if need, gen := t.beginSeed(roomID); need && client != nil && client.DB != nil {
		dbEvts, err := client.DB.Event.GetActiveSticky(ctx, roomID)
		if err != nil {
			return nil, err
		}
		now := t.Now()
		seeded := make([]Event, 0, len(dbEvts))
		for _, evt := range dbEvts {
			if until := expiresAt(evt, now, false); !until.IsZero() {
				seeded = append(seeded, EventFrom(evt, until))
			}
		}
		t.finishSeed(roomID, gen, seeded)
	}
	evts := t.Active(roomID, t.Now())
	return slices.DeleteFunc(evts, func(e Event) bool { return t.ignored(e.Sender) }), nil
}
