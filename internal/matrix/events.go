// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"slices"
	"time"

	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/matrix/mxerr"

	"crychic/internal/state"
)

func (s *Service) syncDecoder(sr *jsoncmd.SyncRoom) eventDecoder {
	rows := make(map[database.EventRowID]*database.Event, len(sr.Events))
	d := eventDecoder{
		Service:    s,
		rows:       rows,
		byID:       make(map[id.EventID]*database.Event),
		edits:      make(map[database.EventRowID]*database.Event),
		redactions: make(map[id.EventID]*database.Event),
	}
	byID := d.byID
	for _, ev := range sr.Events {
		if ev != nil {
			rows[ev.RowID] = ev
			byID[ev.ID] = ev
		}
	}
	// State events without prev_content are diffed against the event they
	// replaced, when it is in this batch or already cached.
	for _, ev := range sr.Events {
		if ev == nil || prevContent(ev.Unsigned) != nil {
			continue
		}
		if replaced := replacesState(ev); replaced != "" {
			if _, ok := byID[replaced]; !ok {
				byID[replaced] = s.timeline.eventByID(replaced)
			}
		}
	}
	addRow := func(row database.EventRowID) {
		if row == 0 || rows[row] != nil {
			return
		}
		rows[row] = s.timeline.event(row)
	}
	for _, tuple := range sr.Timeline {
		addRow(tuple.Event)
	}
	if sr.Meta != nil {
		addRow(sr.Meta.PreviewEventRowID)
	}
	addEdit := func(ev *database.Event) {
		if ev == nil || ev.LastEditRowID == 0 {
			return
		}
		row := ev.LastEditRowID
		if _, ok := d.edits[row]; ok {
			return
		}
		edit := rows[row]
		if edit == nil {
			edit = s.lastEditOf(ev)
		}
		d.edits[row] = edit
	}
	for _, ev := range rows {
		if ev == nil || ev.StateKey != nil {
			continue
		}
		addEdit(ev)
		if reply := replyTargetOf(ev); reply != "" && byID[reply] == nil {
			target := s.timeline.eventByID(reply)
			byID[reply] = target
			addEdit(target)
		}
		if red := ev.RedactedBy; red != "" && gjson.GetBytes(ev.Unsigned, "redacted_because.sender").Str == "" {
			target := byID[red]
			if target == nil {
				target = s.redactionOf(ev)
			}
			d.redactions[red] = target
		}
	}
	return d
}

// syncTimelines collects what the events of one sync ask of the timelines
// once the store lock is released.
type syncTimelines struct {
	replies     map[id.RoomID][]id.EventID
	reactions   map[id.RoomID]map[id.EventID]struct{}
	polls       map[id.RoomID]map[id.EventID]struct{}
	redactions  map[id.RoomID]map[id.EventID]redactionInfo
	edits       map[id.RoomID][]*database.Event
	previewRows map[database.EventRowID]id.RoomID
	pinned      map[id.RoomID]struct{}
	threads     map[id.RoomID]map[id.EventID]struct{}
	previews    []linkPreviewJob
}

func newSyncTimelines() *syncTimelines {
	return &syncTimelines{
		replies:     make(map[id.RoomID][]id.EventID),
		reactions:   make(map[id.RoomID]map[id.EventID]struct{}),
		polls:       make(map[id.RoomID]map[id.EventID]struct{}),
		redactions:  make(map[id.RoomID]map[id.EventID]redactionInfo),
		edits:       make(map[id.RoomID][]*database.Event),
		previewRows: make(map[database.EventRowID]id.RoomID),
		pinned:      make(map[id.RoomID]struct{}),
		threads:     make(map[id.RoomID]map[id.EventID]struct{}),
	}
}

func addTarget(m map[id.RoomID]map[id.EventID]struct{}, roomID id.RoomID, evtID id.EventID) {
	if roomID == "" || evtID == "" {
		return
	}
	set := m[roomID]
	if set == nil {
		set = make(map[id.EventID]struct{})
		m[roomID] = set
	}
	set[evtID] = struct{}{}
}

// addRedaction notes that by, a redaction, kick or ban, redacted target.
func (u *syncTimelines) addRedaction(roomID id.RoomID, target id.EventID, by *database.Event) {
	if u.redactions[roomID] == nil {
		u.redactions[roomID] = make(map[id.EventID]redactionInfo)
	}
	u.redactions[roomID][target] = redactionInfo{
		eventID: by.ID,
		sender:  by.Sender,
		reason:  gjson.GetBytes(by.Content, "reason").Str,
	}
}

// collect notes which messages the events of roomID change.
func (u *syncTimelines) collect(roomID id.RoomID, evts []*database.Event) {
	members := make(map[id.EventID]*database.Event)
	for _, ev := range evts {
		if ev != nil && ev.Type == event.StateMember.Type {
			members[ev.ID] = ev
		}
	}
	for _, ev := range evts {
		if ev == nil {
			continue
		}
		if removal := members[ev.RedactedBy]; removal != nil {
			u.addRedaction(roomID, ev.ID, removal)
		}
		addTarget(u.threads, roomID, threadRootOf(ev))
		addPollTarget(u.polls, roomID, ev)
		switch ev.GetType() {
		case event.EventReaction:
			if target := ev.RelatesTo; target != "" {
				addTarget(u.reactions, roomID, target)
			} else {
				raw := ev.Content
				if len(ev.Decrypted) > 0 {
					raw = ev.Decrypted
				}
				if t := id.EventID(gjson.GetBytes(raw, "m\\.relates_to.event_id").Str); t != "" {
					addTarget(u.reactions, roomID, t)
				}
			}
		case event.EventRedaction:
			target := ev.RelatesTo
			if target == "" {
				target = id.EventID(gjson.GetBytes(ev.Content, "redacts").Str)
			}
			if target != "" {
				u.addRedaction(roomID, target, ev)
			}
		case event.StatePinnedEvents:
			u.pinned[roomID] = struct{}{}
		case event.EventMessage:
			isReplace := ev.RelationType == event.RelReplace
			if !isReplace {
				raw := ev.Content
				if len(ev.Decrypted) > 0 {
					raw = ev.Decrypted
				}
				isReplace = gjson.GetBytes(raw, "m\\.relates_to.rel_type").Str == string(event.RelReplace)
			}
			if isReplace {
				u.edits[roomID] = append(u.edits[roomID], ev)
			}
		}
	}
}

// applySyncTimelineLocked brings roomID's timelines up to date with sr and
// keeps at most limit messages of the live one.
func (s *Service) applySyncTimelineLocked(st *state.Store, roomID id.RoomID, sr *jsoncmd.SyncRoom, decoder eventDecoder, limit int, u *syncTimelines) {
	if sr.Reset {
		st.Timelines[roomID] = nil
		st.TimelineRev[roomID]++
		if r := st.Rooms[roomID]; r != nil {
			r.HistoryStart = state.HistoryUnknown
		}
		st.MarkRoomDirtyLocked(roomID, state.DomainTimeline)
	}

	// Ingest timeline events
	for _, tuple := range sr.Timeline {
		ev := decoder.rows[tuple.Event]
		if ev == nil {
			continue
		}
		evCopy := *ev
		evCopy.TimelinePos = tuple.Timeline
		if msg := decoder.convertEvent(&evCopy); msg != nil {
			st.UpsertMessageLocked(roomID, msg)
			if j, ok := linkPreviewJobOf(roomID, msg); ok {
				u.previews = append(u.previews, j)
			}
		}
	}

	// Populate room sidebar preview ("who said what") from latest timeline
	// message or hicli's PreviewEventRowID.
	if r := st.Rooms[roomID]; r != nil && !r.IsSpace {
		if !updateRoomPreviewFromTimelineLocked(st, roomID) && sr.Meta != nil && sr.Meta.PreviewEventRowID != 0 {
			ev := decoder.rows[sr.Meta.PreviewEventRowID]
			switch {
			case ev == nil || threadRootOf(ev) != "":
				u.previewRows[sr.Meta.PreviewEventRowID] = roomID
			case st.HideDeletedMessages && ev.RedactedBy != "":
				// refreshUnreadCounts fills empty previews from the main timeline.
				r.Preview = state.MessagePreview{}
			default:
				if msg := decoder.convertEvent(ev); msg != nil && !msg.IsIgnored {
					r.Preview = BuildMessagePreview(msg, st.Account.UserID, r.DMUserID != "")
				}
			}
		}
	}

	// Apply incoming m.replace edits live onto existing timeline messages.
	if edits := u.edits[roomID]; len(edits) > 0 {
		liveChanged := false
		st.ForEachRoomTimelineLocked(roomID, func(msgs []*state.Message) bool {
			changed := false
			for _, editEv := range edits {
				if s.ignored.has(editEv.Sender) {
					continue
				}
				targetID := editEv.RelatesTo
				if targetID == "" {
					raw := editEv.Content
					if len(editEv.Decrypted) > 0 {
						raw = editEv.Decrypted
					}
					targetID = id.EventID(gjson.GetBytes(raw, "m\\.relates_to.event_id").Str)
				}
				if targetID == "" {
					continue
				}
				ec, ok := extractEditNewContent(editEv)
				if !ok {
					continue
				}
				for i, msg := range msgs {
					if msg != nil && msg.EventID == targetID && msg.AcceptsEdits() {
						cp := *msg
						ec.applyTo(&cp)
						cp.IsEdited = true
						if j, ok := linkPreviewJobOf(roomID, &cp); ok {
							u.previews = append(u.previews, j)
						}
						if !editEv.Timestamp.Time.IsZero() {
							cp.EditedAt = editEv.Timestamp.Time
						}
						msgs[i] = &cp
						changed = true
					}
				}
			}
			if changed && len(msgs) > 0 && len(st.Timelines[roomID]) > 0 && &msgs[0] == &st.Timelines[roomID][0] {
				liveChanged = true
			}
			return changed
		})
		if liveChanged {
			updateRoomPreviewFromTimelineLocked(st, roomID)
		}
	}

	// Keep in-memory timelines strictly bounded during long-running sync sessions.
	trimTimelineHeadLocked(st, roomID, limit)

	// Apply read receipts
	if len(sr.Receipts) > 0 {
		s.applyReceiptsLocked(st, roomID, sr.Receipts)
	}

	// Backfill sender names & avatars for any timeline messages whose member
	// state arrived in this sync batch, and resolve reply previews.
	decoder.refreshRepliesToBatchLocked(st, roomID, sr.Events)
	s.backfillTimelineProfilesLocked(st, roomID)
	if missing := s.resolveTimelineRepliesLocked(st, roomID); len(missing) > 0 {
		u.replies[roomID] = append(u.replies[roomID], missing...)
	}
}

// finishSyncTimelines does the work collected in u, which reads the database
// and takes the store lock itself, then recounts the unread messages of rooms.
func (s *Service) finishSyncTimelines(u *syncTimelines, rooms []id.RoomID) {
	if s.unattended {
		return
	}
	s.prefetchURLPreviews(u.previews)
	if len(u.previewRows) > 0 {
		s.resolveMissingRoomPreviews(u.previewRows)
	}
	if len(u.pinned) > 0 {
		pCtx, pCancel := context.WithTimeout(context.Background(), 5*time.Second)
		for rid := range u.pinned {
			s.LoadRoomPinnedMessages(pCtx, rid)
		}
		pCancel()
	}

	threadCtx := context.Background()
	for roomID, edits := range u.edits {
		for _, ev := range edits {
			addTarget(u.threads, roomID, s.threadRootOfEventID(threadCtx, roomID, ev.RelatesTo))
		}
	}
	for roomID, ids := range u.redactions {
		for evtID := range ids {
			addTarget(u.threads, roomID, s.threadRootOfEventID(threadCtx, roomID, evtID))
		}
	}
	s.refreshTouchedThreads(threadCtx, u.threads)

	for roomID, ids := range u.redactions {
		for evtID := range ids {
			s.addRedactedPollTarget(threadCtx, u.polls, roomID, evtID)
		}
	}
	if len(u.reactions) > 0 || len(u.redactions) > 0 {
		s.applySyncReactionAndRedactionUpdates(u.reactions, u.redactions)
	}
	s.refreshPollTargets(threadCtx, u.polls)

	s.refreshUnreadCounts(threadCtx, rooms)

	for roomID, ids := range u.replies {
		s.resolvePendingRepliesAsync(roomID, ids)
	}
}

func (s *Service) resolveMissingRoomPreviews(missingPreviewRows map[database.EventRowID]id.RoomID) {
	if len(missingPreviewRows) == 0 || s.client == nil || s.client.DB == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rowIDs := make([]database.EventRowID, 0, len(missingPreviewRows))
	for rowID := range missingPreviewRows {
		rowIDs = append(rowIDs, rowID)
	}
	evts, err := s.client.DB.Event.GetByRowIDs(ctx, rowIDs...)
	if err != nil || len(evts) == 0 {
		return
	}
	// The room list previews only the main timeline, so a thread event (or a
	// redacted event when deleted messages are hidden) gives way to the newest
	// previewable main timeline message.
	hideDeleted := s.hideDeletedMessages()
	for i, ev := range evts {
		if ev == nil || (threadRootOf(ev) == "" && !(hideDeleted && ev.RedactedBy != "")) {
			continue
		}
		rowID := ev.RowID
		evts[i] = nil
		rid, ok := missingPreviewRows[rowID]
		if !ok {
			continue
		}
		mainRowID, err := latestMainMessageRowID(ctx, s.sqlDB, rid, hideDeleted)
		if err != nil || mainRowID == 0 {
			continue
		}
		if main, err := s.client.DB.Event.GetByRowIDs(ctx, mainRowID); err == nil && len(main) == 1 {
			missingPreviewRows[mainRowID] = rid
			evts[i] = main[0]
		}
	}
	type previewUpdate struct {
		roomID id.RoomID
		msg    *state.Message
	}
	updates := make([]previewUpdate, 0, len(evts))
	for _, ev := range evts {
		if ev == nil {
			continue
		}
		rid, ok := missingPreviewRows[ev.RowID]
		if !ok {
			rid = ev.RoomID
		}
		if msg := s.convertEvent(ev); msg != nil && !msg.IsIgnored {
			updates = append(updates, previewUpdate{roomID: rid, msg: msg})
		}
	}
	if len(updates) == 0 {
		return
	}
	s.store.WithTrackedLock(func(st *state.Store) {
		for _, u := range updates {
			r := st.Rooms[u.roomID]
			if r == nil || r.IsSpace || (st.HideDeletedMessages && u.msg.IsRedacted) {
				continue
			}
			if last := lastPreviewableLocked(st, u.roomID); last != nil && last.Timestamp.After(u.msg.Timestamp) {
				continue
			}
			next := BuildMessagePreview(u.msg, st.Account.UserID, r.DMUserID != "")
			if r.Preview != next {
				r.Preview = next
				st.MarkDirtyLocked(state.DomainRoomList)
			}
		}
	})
}

func (s *Service) applySyncReactionAndRedactionUpdates(
	reactionTargets map[id.RoomID]map[id.EventID]struct{},
	redactionTargets map[id.RoomID]map[id.EventID]redactionInfo,
) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Resolve redactions: if a redacted event was a reaction, refresh its target
	// message's reaction counts; if it was a timeline message, mark it deleted.
	redactedMessages := make(map[id.RoomID]map[id.EventID]redactionInfo)
	for roomID, ids := range redactionTargets {
		for redactedID, info := range ids {
			ev := s.timeline.eventByID(redactedID)
			if ev == nil && s.client != nil && s.client.DB != nil {
				ev, _ = s.client.DB.Event.GetByID(ctx, roomID, redactedID)
			} else if ev != nil && info.eventID != "" && ev.RedactedBy == "" {
				s.timeline.markRedacted(redactedID, info.eventID)
			}
			if ev != nil && ev.GetType() == event.EventReaction {
				target := ev.RelatesTo
				if target == "" {
					raw := ev.Content
					if len(ev.Decrypted) > 0 {
						raw = ev.Decrypted
					}
					target = id.EventID(gjson.GetBytes(raw, "m\\.relates_to.event_id").Str)
				}
				if target != "" {
					set := reactionTargets[roomID]
					if set == nil {
						set = make(map[id.EventID]struct{})
						reactionTargets[roomID] = set
					}
					set[target] = struct{}{}
				}
				continue
			}
			if redactedMessages[roomID] == nil {
				redactedMessages[roomID] = make(map[id.EventID]redactionInfo)
			}
			redactedMessages[roomID][redactedID] = info
		}
	}

	if len(redactedMessages) > 0 {
		s.store.WithTrackedLock(func(st *state.Store) {
			for roomID, ids := range redactedMessages {
				liveChanged := false
				st.ForEachRoomTimelineLocked(roomID, func(msgs []*state.Message) bool {
					changed := false
					for i, msg := range msgs {
						if info, ok := ids[msg.EventID]; ok && !msg.IsIgnored && !msg.IsRedacted {
							redactorName := ""
							if info.sender != "" {
								redactorName = s.roomState.MemberName(roomID, info.sender)
							}
							cp := *msg
							cp.MarkRedacted(info.sender, redactorName, info.reason)
							msgs[i] = &cp
							changed = true
						}
					}
					if changed && len(msgs) > 0 && len(st.Timelines[roomID]) > 0 && &msgs[0] == &st.Timelines[roomID][0] {
						liveChanged = true
					}
					return changed
				})
				if liveChanged {
					updateRoomPreviewFromTimelineLocked(st, roomID)
				}
			}
		})
	}

	for roomID, ids := range reactionTargets {
		targetList := make([]id.EventID, 0, len(ids))
		for evtID := range ids {
			targetList = append(targetList, evtID)
		}
		s.refreshMessageReactions(ctx, roomID, targetList)
	}
}

func (s *Service) refreshMessageReactions(ctx context.Context, roomID id.RoomID, targetIDs []id.EventID) {
	if s.client == nil || s.client.DB == nil || len(targetIDs) == 0 {
		return
	}
	evts := make([]*database.Event, 0, len(targetIDs))
	for _, evtID := range targetIDs {
		ev, err := s.client.DB.Event.GetByID(ctx, roomID, evtID)
		if err == nil && ev != nil {
			evts = append(evts, ev)
		}
	}
	if len(evts) == 0 {
		return
	}
	if err := s.client.DB.Event.FillReactionCounts(ctx, roomID, evts); err != nil {
		return
	}
	byID := make(map[id.EventID][]state.Reaction, len(evts))
	for _, ev := range evts {
		byID[ev.ID] = convertEventReactions(ev)
	}
	s.store.WithTrackedLock(func(st *state.Store) {
		st.ForEachRoomTimelineLocked(roomID, func(msgs []*state.Message) bool {
			changed := false
			for i, msg := range msgs {
				next, ok := byID[msg.EventID]
				if !ok || msg.IsIgnored {
					continue
				}
				if !slices.Equal(msg.Reactions, next) {
					cp := *msg
					cp.Reactions = slices.Clone(next)
					msgs[i] = &cp
					changed = true
				}
			}
			return changed
		})
	})
}

const (
	activeGapBridgeTimeout  = 2 * time.Second
	activeGapBridgeMaxPages = 2
	activeGapBridgePageSize = 100
	activeGapBridgeMaxSpan  = 250
)

// applyTimelineRebalanced updates persisted timeline positions in memory after
// a room's chunk sort_rank values are reassigned in SQLite.
func (s *Service) applyTimelineRebalanced(evt *jsoncmd.TimelineRebalanced) {
	if evt == nil || evt.RoomID == "" || len(evt.RankMap) == 0 {
		return
	}
	s.timeline.remapRanks(evt.RoomID, evt.RankMap)
	changed := false
	s.store.WithTrackedLock(func(st *state.Store) {
		st.ForEachRoomTimelineLocked(evt.RoomID, func(msgs []*state.Message) bool {
			tlChanged := false
			for i, msg := range msgs {
				if msg == nil || msg.TimelinePos.IsZero() {
					continue
				}
				if newRank, ok := evt.RankMap[msg.TimelinePos.Rank]; ok && newRank != msg.TimelinePos.Rank {
					cp := *msg
					cp.TimelinePos.Rank = newRank
					msgs[i] = &cp
					tlChanged = true
				}
			}
			if tlChanged {
				changed = true
			}
			return tlChanged
		})
		if ft := st.FocusedTimelines[evt.RoomID]; ft != nil {
			if !ft.OlderCursor.IsZero() {
				if newRank, ok := evt.RankMap[ft.OlderCursor.Rank]; ok && newRank != ft.OlderCursor.Rank {
					ft.OlderCursor.Rank = newRank
				}
			}
			if !ft.NewerCursor.IsZero() {
				if newRank, ok := evt.RankMap[ft.NewerCursor.Rank]; ok && newRank != ft.NewerCursor.Rank {
					ft.NewerCursor.Rank = newRank
				}
			}
		}
		receiptsRemapped := false
		for uid, rc := range st.ReadReceipts[evt.RoomID] {
			if rc.TimelinePos.IsZero() {
				continue
			}
			if newRank, ok := evt.RankMap[rc.TimelinePos.Rank]; ok && newRank != rc.TimelinePos.Rank {
				rc.TimelinePos.Rank = newRank
				st.ReadReceipts[evt.RoomID][uid] = rc
				receiptsRemapped = true
			}
		}
		if receiptsRemapped {
			if st.ReceiptsRev == nil {
				st.ReceiptsRev = make(map[id.RoomID]uint64)
			}
			st.ReceiptsRev[evt.RoomID]++
			changed = true
		}
	})
	if changed {
		s.notify()
	}
}

// bridgeActiveRoomSyncRoom attempts to close a true sync gap for the currently
// open room before applySyncComplete resets its in-memory timeline. When the
// gap closes within the page and time budget, it returns a shallow SyncRoom
// copy with Reset cleared and the bridged events prepended ahead of sr.Timeline.
func (s *Service) bridgeActiveRoomSyncRoom(roomID id.RoomID, sr *jsoncmd.SyncRoom) *jsoncmd.SyncRoom {
	if sr == nil || !sr.Reset || len(sr.Timeline) == 0 || s.client == nil || s.client.DB == nil || !s.client.IsLoggedIn() {
		return sr
	}
	var memLatest database.TimelinePos
	var hasMemLatest bool
	s.store.WithRLock(func(st *state.Store) {
		memLatest, hasMemLatest = latestTimelinePos(st.Timelines[roomID])
	})
	if !hasMemLatest {
		return sr
	}
	var firstSyncPos database.TimelinePos
	for _, tuple := range sr.Timeline {
		if !tuple.Timeline.IsZero() && (firstSyncPos.IsZero() || tuple.Timeline.Before(firstSyncPos)) {
			firstSyncPos = tuple.Timeline
		}
	}
	if firstSyncPos.IsZero() || !memLatest.Before(firstSyncPos) {
		return sr
	}

	ctx, cancel := context.WithTimeout(context.Background(), activeGapBridgeTimeout)
	defer cancel()
	release, err := s.timeline.acquireTurn(ctx, roomID, true)
	if err != nil {
		return sr
	}
	bridgePage, rankMap, bridged, err := s.client.BridgeLatestGap(
		ctx,
		roomID,
		memLatest,
		firstSyncPos,
		activeGapBridgeMaxPages,
		activeGapBridgePageSize,
		activeGapBridgeMaxSpan,
	)
	release()
	if err != nil {
		s.log.Debug().Err(err).Stringer("room_id", roomID).Msg("Active room gap bridge fell back to reset")
	}

	remapTuples := func(in []database.TimelineRowTuple) []database.TimelineRowTuple {
		if len(rankMap) == 0 {
			return in
		}
		out := make([]database.TimelineRowTuple, len(in))
		for i, t := range in {
			t.Timeline = database.RemapTimelinePos(t.Timeline, rankMap)
			out[i] = t
		}
		return out
	}

	if !bridged || bridgePage == nil {
		if len(rankMap) == 0 {
			return sr
		}
		cp := *sr
		cp.Timeline = remapTuples(sr.Timeline)
		return &cp
	}

	cp := *sr
	cp.Reset = false
	syncTimeline := remapTuples(sr.Timeline)
	mergedTimeline := make([]database.TimelineRowTuple, 0, len(bridgePage.Events)+len(syncTimeline))
	for _, ev := range bridgePage.Events {
		if ev != nil && !ev.TimelinePos.IsZero() {
			mergedTimeline = append(mergedTimeline, database.TimelineRowTuple{
				Timeline: ev.TimelinePos,
				Event:    ev.RowID,
			})
		}
	}
	mergedTimeline = append(mergedTimeline, syncTimeline...)
	cp.Timeline = mergedTimeline

	mergedEvents := make([]*database.Event, 0, len(bridgePage.RelatedEvents)+len(bridgePage.Events)+len(sr.Events))
	mergedEvents = append(mergedEvents, bridgePage.RelatedEvents...)
	mergedEvents = append(mergedEvents, bridgePage.Events...)
	mergedEvents = append(mergedEvents, sr.Events...)
	cp.Events = mergedEvents

	if len(bridgePage.Receipts) > 0 {
		receipts := make(map[id.EventID][]*database.Receipt, len(bridgePage.Receipts)+len(sr.Receipts))
		for eid, list := range bridgePage.Receipts {
			receipts[eid] = append([]*database.Receipt(nil), list...)
		}
		for eid, list := range sr.Receipts {
			receipts[eid] = append(receipts[eid], list...)
		}
		cp.Receipts = receipts
	}
	return &cp
}

func (s *Service) ingestPagination(roomID id.RoomID, resp *jsoncmd.PaginationResponse) bool {
	return s.ingestRoomPage(roomID, resp, nil)
}

func (s *Service) ingestRoomPage(roomID id.RoomID, resp *jsoncmd.PaginationResponse, applyState func(*state.Store)) bool {
	if resp == nil && applyState != nil {
		s.store.WithTrackedLock(applyState)
		return true
	}
	if resp == nil {
		return false
	}
	s.timeline.putEvents(resp.RelatedEvents, resp.Events)

	var messages []*state.Message
	for _, ev := range resp.Events {
		if msg := s.convertEvent(ev); msg != nil {
			messages = append(messages, msg)
		}
	}
	unsent := s.unsentMessages(roomID)
	changed := false
	var missingReplies []id.EventID
	s.store.WithTrackedLock(func(st *state.Store) {
		if applyState != nil {
			applyState(st)
		}
		beforeRev := st.TimelineRev[roomID]
		beforeReceiptsRev := st.ReceiptsRev[roomID]
		for _, msg := range messages {
			st.UpsertMessageLocked(roomID, msg)
		}
		showUnsentLocked(st, roomID, unsent, resp.HasMore)
		if len(resp.Receipts) > 0 {
			s.applyReceiptsLocked(st, roomID, resp.Receipts)
		}
		missingReplies = s.resolveTimelineRepliesLocked(st, roomID)
		historyChanged := false
		if r := st.TimelineRoomLocked(roomID); r != nil {
			next := state.HistoryReached
			if resp.HasMore {
				next = state.HistoryMore
			}
			if r.HistoryStart != next {
				r.HistoryStart = next
				historyChanged = true
				st.MarkRoomDirtyLocked(roomID, state.DomainTimeline)
			}
		}
		changed = historyChanged || st.TimelineRev[roomID] != beforeRev || st.ReceiptsRev[roomID] != beforeReceiptsRev
	})
	if s.refreshThreadSummariesFor(context.Background(), roomID, resp.Events) {
		changed = true
	}

	s.resolvePendingRepliesAsync(roomID, missingReplies)
	return changed
}

func (s *Service) ingestRoomState(roomID id.RoomID, evts []*database.Event) {
	s.store.WithTrackedLock(s.prepareRoomState(roomID, evts))
}

func (s *Service) prepareRoomState(roomID id.RoomID, evts []*database.Event) func(*state.Store) {
	var storeEncrypted bool
	if s.store != nil {
		s.store.WithRLock(func(st *state.Store) {
			if r := st.Rooms[roomID]; r != nil {
				storeEncrypted = r.IsEncrypted
			}
		})
	}
	members := s.roomState.Apply(roomID, evts, storeEncrypted)

	return func(st *state.Store) {
		st.Members[roomID] = members
		st.MembersRev[roomID]++
		if r, ok := st.Rooms[roomID]; ok && len(members) > 0 && r.MemberCount != len(members) {
			r.MemberCount = len(members)
			st.MarkDirtyLocked(state.DomainRoomList)
		}
		// Backfill sender display names and avatars on already-loaded timeline messages.
		s.backfillTimelineProfilesLocked(st, roomID)
		st.MarkRoomDirtyLocked(roomID, state.DomainMembers)
	}
}

// SetNameDisambiguation sets whether a display name that another member of
// the room shares shows the user ID beside it, and relabels the loaded rooms
// where a name is shared. It walks every member of those rooms, so callers on
// the UI thread run it in the background.
func (s *Service) SetNameDisambiguation(on bool) {
	if s == nil {
		return
	}
	rooms := s.roomState.SetNameDisambiguation(on)
	if len(rooms) == 0 {
		return
	}
	s.store.WithTrackedLock(func(st *state.Store) {
		for _, roomID := range rooms {
			r := st.Rooms[roomID]
			st.Members[roomID] = s.roomState.Members(roomID, r != nil && r.IsEncrypted)
			st.MembersRev[roomID]++
			s.backfillTimelineProfilesLocked(st, roomID)
			st.MarkRoomDirtyLocked(roomID, state.DomainMembers)
		}
	})
	s.notify()
}

func (s *Service) hideDeletedMessages() bool {
	if s == nil || s.store == nil {
		return false
	}
	var hide bool
	s.store.WithRLock(func(st *state.Store) { hide = st.HideDeletedMessages })
	return hide
}

// SetPreviewFilters refreshes room previews when message visibility changes.
func (s *Service) SetPreviewFilters(hideJoinLeaves, hideDeleted bool) {
	if s == nil || s.store == nil {
		return
	}
	var reload []id.RoomID
	changed := false
	s.store.WithTrackedLock(func(st *state.Store) {
		if st.HideJoinLeaves == hideJoinLeaves && st.HideDeletedMessages == hideDeleted {
			return
		}
		showDeleted := st.HideDeletedMessages && !hideDeleted
		st.HideJoinLeaves = hideJoinLeaves
		st.HideDeletedMessages = hideDeleted
		changed = true
		for roomID, r := range st.Rooms {
			if r == nil || r.IsSpace {
				continue
			}
			had := r.Preview.Kind != state.PreviewNone
			updateRoomPreviewFromTimelineLocked(st, roomID)
			if (had && r.Preview.Kind == state.PreviewNone) || (showDeleted && len(st.Timelines[roomID]) == 0) {
				reload = append(reload, roomID)
			}
		}
	})
	if !changed {
		return
	}
	s.notify()
	if len(reload) > 0 {
		go s.previewNewestMessages(reload)
	}
}

// previewNewestMessages previews the newest stored main timeline message of
// each room.
func (s *Service) previewNewestMessages(rooms []id.RoomID) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	skipRedacted := s.hideDeletedMessages()
	rows := make(map[database.EventRowID]id.RoomID, len(rooms))
	for _, roomID := range rooms {
		rowID, err := latestMainMessageRowID(ctx, s.sqlDB, roomID, skipRedacted)
		if err != nil {
			s.log.Warn().Err(err).Stringer("room_id", roomID).Msg("Failed to find room preview message")
		} else if rowID != 0 {
			rows[rowID] = roomID
		}
	}
	s.resolveMissingRoomPreviews(rows)
	s.notify()
}

func (s *Service) backfillTimelineProfilesLocked(st *state.Store, roomID id.RoomID) {
	snap := s.roomState.Profiles(roomID)
	if len(snap) == 0 {
		return
	}

	timelineChanged := st.ForEachRoomTimelineLocked(roomID, func(timeline []*state.Message) bool {
		changed := false
		for i, msg := range timeline {
			if msg == nil {
				continue
			}
			update := func() *state.Message {
				if timeline[i] == msg {
					timeline[i] = new(*msg)
					changed = true
				}
				return timeline[i]
			}
			if p, ok := snap[msg.Sender]; ok {
				name := p.Name
				if name == "" {
					name = string(msg.Sender)
				}
				if msg.SenderName != name {
					cp := update()
					cp.SenderName = name
					cp.SenderAbbr = state.AbbrFor(name)
				}
				if msg.SenderAvatarMXC != p.AvatarMXC {
					update().SenderAvatarMXC = p.AvatarMXC
				}
			}
			if ref := msg.ReplyTo; ref != nil && !ref.IsIgnored && ref.Sender != "" {
				if p, ok := snap[ref.Sender]; ok {
					name := p.Name
					if name == "" {
						name = string(ref.Sender)
					}
					if ref.SenderName != name || ref.SenderAvatarMXC != p.AvatarMXC {
						reply := *ref
						reply.SenderName = name
						reply.SenderAbbr = state.AbbrFor(name)
						reply.SenderAvatarMXC = p.AvatarMXC
						update().ReplyTo = &reply
					}
				}
			}
			if msg.IsStatus && msg.StatusTarget != "" && msg.StatusTargetName != "" {
				if p, ok := snap[msg.StatusTarget]; ok && p.Name != "" && msg.StatusTargetName != p.Name {
					update().StatusTargetName = p.Name
				}
			}
			if msg.RedactedBySender != "" && msg.RedactedByName != "" {
				if p, ok := snap[msg.RedactedBySender]; ok && p.Name != "" && msg.RedactedByName != p.Name {
					update().RedactedByName = p.Name
				}
			}
		}
		return changed
	})
	if timelineChanged {
		updateRoomPreviewFromTimelineLocked(st, roomID)
	}
	pins := st.PinnedMessages[roomID]
	for i := range pins {
		if p, ok := snap[pins[i].Sender]; ok && p.Name != "" && pins[i].SenderName != "" && pins[i].SenderName != p.Name {
			pins[i].SenderName = p.Name
		}
	}
	receiptChanged := false
	for uid, rc := range st.ReadReceipts[roomID] {
		p, ok := snap[uid]
		if !ok {
			continue
		}
		updated := false
		name := p.Name
		if name == "" {
			name = string(uid)
		}
		if rc.Display != name {
			rc.Display = name
			rc.Abbr = state.AbbrFor(name)
			updated = true
		}
		if rc.AvatarMXC != p.AvatarMXC {
			rc.AvatarMXC = p.AvatarMXC
			updated = true
		}
		if updated {
			st.ReadReceipts[roomID][uid] = rc
			receiptChanged = true
		}
	}
	if receiptChanged {
		if st.ReceiptsRev == nil {
			st.ReceiptsRev = make(map[id.RoomID]uint64)
		}
		st.ReceiptsRev[roomID]++
	}
}

// ingestDecryptedEvent updates a newly decrypted event in whichever timeline
// already holds it. Detached /context events (TimelinePos.IsZero()) update only
// the focused timeline and never pollute the live timeline.
func (s *Service) ingestDecryptedEvent(roomID id.RoomID, ev *database.Event) {
	if ev == nil {
		return
	}
	msg := s.convertEvent(ev)
	if msg == nil {
		// Drop any stale undecrypted placeholder when decryption reveals a
		// non-timeline event (such as m.call.candidates, reactions, or edits).
		if ev.ID == "" {
			return
		}
		s.store.WithTrackedLock(func(st *state.Store) {
			if ft := st.FocusedTimelines[roomID]; ft != nil {
				if idx := state.MessageIndexInSlice(ft.Messages, ev.ID); idx >= 0 {
					ft.Messages = append(ft.Messages[:idx], ft.Messages[idx+1:]...)
					ft.Rev++
					st.MarkRoomDirtyLocked(roomID, state.DomainTimeline)
				}
			}
			if tt := st.ThreadTimelines[roomID]; tt != nil {
				if idx := state.MessageIndexInSlice(tt.Messages, ev.ID); idx >= 0 {
					tt.Messages = append(tt.Messages[:idx], tt.Messages[idx+1:]...)
					tt.Rev++
					st.MarkRoomDirtyLocked(roomID, state.DomainThreads)
				}
			}
			if idx := st.MessageIndexLocked(roomID, ev.ID); idx >= 0 {
				tl := st.Timelines[roomID]
				st.Timelines[roomID] = append(tl[:idx], tl[idx+1:]...)
				st.TimelineRev[roomID]++
				st.MarkRoomDirtyLocked(roomID, state.DomainTimeline)
				updateRoomPreviewFromTimelineLocked(st, roomID)
			}
		})
		return
	}
	var savePos state.ReadPosition
	var saveRead bool
	var previewJobs []linkPreviewJob
	s.store.WithTrackedLock(func(st *state.Store) {
		if ft := st.FocusedTimelines[roomID]; ft != nil {
			if idx := state.MessageIndexInSlice(ft.Messages, msg.EventID); idx >= 0 {
				cp := cloneMessage(msg)
				state.PreserveResolvedMessageFields(ft.Messages[idx], cp)
				ft.Messages[idx] = cp
				ft.Rev++
				st.MarkRoomDirtyLocked(roomID, state.DomainTimeline)
			}
		}
		if tt := st.ThreadTimelines[roomID]; tt != nil {
			if idx := state.MessageIndexInSlice(tt.Messages, msg.EventID); idx >= 0 {
				cp := cloneMessage(msg)
				state.PreserveResolvedMessageFields(tt.Messages[idx], cp)
				tt.Messages[idx] = cp
				tt.Rev++
				st.MarkRoomDirtyLocked(roomID, state.DomainThreads)
			}
		}
		if ev.TimelinePos.IsZero() && st.MessageIndexLocked(roomID, msg.EventID) < 0 {
			return
		}
		st.UpsertMessageLocked(roomID, msg)
		if j, ok := linkPreviewJobOf(roomID, msg); ok {
			previewJobs = append(previewJobs, j)
		}
		updateRoomPreviewFromTimelineLocked(st, roomID)
		if !msg.IsPending && msg.ThreadRoot == "" && st.Account.UserID != "" && msg.Sender == st.Account.UserID {
			if st.AdvanceReadPositionLocked(roomID, msg) {
				st.SetScrollAnchorLocked(roomID, "", 0)
				savePos = st.ReadPositions[roomID]
				saveRead = true
			}
		}
	})
	s.prefetchURLPreviews(previewJobs)
	if saveRead {
		go func() {
			_ = s.SaveReadPosition(context.Background(), roomID, savePos)
		}()
	}
}

func (s *Service) ingestSingleEvent(roomID id.RoomID, ev *database.Event) {
	if savePos, saveRead := s.upsertSingleEvent(roomID, ev); saveRead {
		s.SaveReadPositionAsync(roomID, savePos)
	}
}

func (s *Service) applyReceiptsLocked(st *state.Store, roomID id.RoomID, receipts map[id.EventID][]*database.Receipt) {
	if len(receipts) == 0 {
		return
	}
	incoming := make([]state.Receipt, 0, len(receipts))
	for evtID, list := range receipts {
		for _, rc := range list {
			if rc == nil || rc.UserID == "" {
				continue
			}
			if rc.ThreadID != "" && rc.ThreadID != event.ReadReceiptThreadMain {
				continue
			}
			if rc.ReceiptType != "" && rc.ReceiptType != event.ReceiptTypeRead && rc.ReceiptType != event.ReceiptTypeReadPrivate {
				continue
			}
			targetEvtID := evtID
			if targetEvtID == "" {
				targetEvtID = rc.EventID
			}
			if targetEvtID == "" {
				continue
			}
			name := s.roomState.MemberName(roomID, rc.UserID)
			incoming = append(incoming, state.Receipt{
				UserID:      rc.UserID,
				EventID:     targetEvtID,
				TimelinePos: state.TimelinePos{Rank: rc.TimelinePos.Rank, Seq: rc.TimelinePos.Seq},
				Timestamp:   rc.Timestamp.Time,
				Display:     name,
				Abbr:        state.AbbrFor(name),
				AvatarMXC:   s.roomState.MemberAvatar(roomID, rc.UserID),
				ColorIndex:  state.ColorIndexFor(string(rc.UserID)),
			})
		}
	}
	st.ApplyReceiptsLocked(roomID, incoming)
}

// resolveTimelineRepliesLocked resolves any unresolved ReplyRef entries against
// messages already in the room's timeline or eventCache, returning event IDs
// that still need lookup via hicli.GetEvent.
func (s *Service) resolveTimelineRepliesLocked(st *state.Store, roomID id.RoomID) []id.EventID {
	var changed bool
	missing := s.resolveSliceRepliesLocked(st.Timelines[roomID], &changed)
	if changed {
		st.TimelineRev[roomID]++
	}
	return missing
}

func (s *Service) resolveSliceRepliesLocked(timeline []*state.Message, changedOut *bool) []id.EventID {
	if len(timeline) == 0 {
		return nil
	}
	byID := make(map[id.EventID]*state.Message, len(timeline))
	for _, m := range timeline {
		if m != nil && m.EventID != "" {
			byID[m.EventID] = m
		}
	}

	var missing []id.EventID
	seenMissing := make(map[id.EventID]struct{})
	changed := false

	for i, m := range timeline {
		if m == nil || m.ReplyTo == nil || m.ReplyTo.Resolved || m.ReplyTo.EventID == "" {
			continue
		}
		targetID := m.ReplyTo.EventID
		if target, ok := byID[targetID]; ok {
			cp := *m
			cp.ReplyTo = state.ReplyRefFromMessage(target)
			timeline[i] = &cp
			changed = true
			continue
		}
		ev, edit := s.timeline.eventWithEdit(targetID)
		if ev != nil && (ev.LastEditRowID == 0 || edit != nil) {
			cp := *m
			cp.ReplyTo = s.replyRefWithEdit(ev, edit)
			timeline[i] = &cp
			changed = true
			continue
		}
		if _, dup := seenMissing[targetID]; !dup {
			seenMissing[targetID] = struct{}{}
			missing = append(missing, targetID)
		}
	}
	if changedOut != nil {
		*changedOut = changed
	}
	return missing
}

// refreshRepliesToBatchLocked rebuilds roomID's reply previews that point at
// an event in batch. hicli resends a message in the sync that edits or redacts
// it, so this keeps replies to messages outside the window current.
func (s eventDecoder) refreshRepliesToBatchLocked(st *state.Store, roomID id.RoomID, batch []*database.Event) {
	targets := make(map[id.EventID]*database.Event, len(batch))
	for _, ev := range batch {
		if ev != nil && ev.StateKey == nil {
			targets[ev.ID] = ev
		}
	}
	if len(targets) == 0 {
		return
	}
	refs := make(map[id.EventID]*state.ReplyRef)
	st.ForEachRoomTimelineLocked(roomID, func(msgs []*state.Message) bool {
		changed := false
		for i, m := range msgs {
			if m == nil || m.ReplyTo == nil {
				continue
			}
			target := targets[m.ReplyTo.EventID]
			if target == nil {
				continue
			}
			ref, ok := refs[target.ID]
			if !ok {
				ref = s.buildReplyRefFromEvent(target)
				refs[target.ID] = ref
			}
			if *ref != *m.ReplyTo {
				cp := *m
				cp.ReplyTo = ref
				msgs[i] = &cp
				changed = true
			}
		}
		return changed
	})
}

// resolvePendingRepliesAsync fetches missing replied-to events via hicli.GetEvent
// (which checks local matrix.db first, then falls back to the homeserver).
func (s *Service) resolvePendingRepliesAsync(roomID id.RoomID, eventIDs []id.EventID) {
	if len(eventIDs) == 0 || s.client == nil || !s.client.IsLoggedIn() {
		return
	}
	toFetch := s.timeline.claimReplies(eventIDs)
	if len(toFetch) == 0 {
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		resolved := make(map[id.EventID]*state.ReplyRef, len(toFetch))
		for _, eid := range toFetch {
			ev, err := s.client.GetEvent(ctx, roomID, eid)
			if sender, ok := mxerr.IgnoredSender(err); ok {
				s.timeline.finishReply(eid, nil)
				resolved[eid] = state.IgnoredReply(eid, sender)
				continue
			}
			if err != nil || ev == nil {
				s.timeline.missReply(eid)
				continue
			}
			s.timeline.finishReply(eid, ev)
			resolved[eid] = s.buildReplyRefFromEvent(ev)
		}
		if len(resolved) == 0 {
			return
		}

		updated := false
		s.store.WithTrackedLock(func(st *state.Store) {
			updated = st.ForEachRoomTimelineLocked(roomID, func(msgs []*state.Message) bool {
				changed := false
				for i, m := range msgs {
					if m != nil && m.ReplyTo != nil && !m.ReplyTo.Resolved {
						if ref, ok := resolved[m.ReplyTo.EventID]; ok {
							if s.ignored.has(ref.Sender) {
								ref = state.IgnoredReply(ref.EventID, ref.Sender)
							}
							cp := *m
							cp.ReplyTo = ref
							msgs[i] = &cp
							changed = true
						}
					}
				}
				return changed
			})
		})
		if updated {
			s.notify()
		}
	}()
}
