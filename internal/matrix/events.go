// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"crychic/internal/matrix/rtcwire"

	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli"
	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/matrix/mxerr"

	"crychic/internal/state"
)

func (s *Service) handleEvent(raw any) {
	switch evt := raw.(type) {
	case *jsoncmd.ClientState:
		chain := s.ownTrustChain(context.Background(), s.client, evt.UserID)
		s.store.WithLock(func(st *state.Store) {
			st.Account.Initialized = evt.Initialized
			st.Account.LoggedIn = evt.IsLoggedIn
			verified := evt.IsVerified
			if !verified && !evt.VerificationState.StateChecked && evt.IsLoggedIn && s.client.Account != nil &&
				(s.client.Account.NextBatch != "" || s.hasLocalVerificationSecrets(context.Background())) {
				// Already-synced or locally-verified session: keep workspace mounted while startup verification check runs.
				verified = true
			}
			st.Account.Verified = verified
			st.Account.VerificationChecked = evt.VerificationState.StateChecked
			st.Account.HasCrossSigning = evt.VerificationState.HasCrossSigning
			st.Account.TrustChain = chain
			st.Account.HasSSSS = evt.VerificationState.HasSSSS
			st.Account.UserID = evt.UserID
			st.Account.IsGuest = evt.IsGuest
			st.Account.DeviceID = evt.DeviceID
			st.Account.HomeserverURL = evt.HomeserverURL
			if evt.Displayname != "" {
				st.Account.DisplayName = evt.Displayname
			} else if evt.UserID != "" {
				st.Account.DisplayName = string(evt.UserID)
			}
			st.Account.AvatarMXC = evt.AvatarURL
		})
		if evt.UserID != "" && (evt.Displayname != "" || evt.AvatarURL != "") {
			var upd userProfile
			if name := evt.Displayname; name != "" {
				upd.displayName = &name
			}
			if avatar := evt.AvatarURL; avatar != "" {
				upd.avatarMXC = &avatar
			}
			s.storeProfile(evt.UserID, upd)
		}
		s.notify()
		s.syncToDevicePollState()

	case *jsoncmd.SyncStatus:
		s.store.WithLock(func(st *state.Store) {
			st.Account.SyncStatus = syncStatus(evt.Type)
			st.Account.SyncError = evt.Error
			st.Account.SyncFailure = evt.Failure
		})
		s.notify()

	case *jsoncmd.SyncComplete:
		s.sticky.ApplySync(evt)
		addedInvites, removedInvites := s.applySyncComplete(evt)
		s.refreshCallsAfterSync(s.log.WithContext(context.Background()), evt)
		s.notify()
		s.dispatchNotifications(evt, addedInvites, removedInvites)
		s.dispatchDeviceNotificationSettings(evt.AccountData)
		ctx := s.log.WithContext(context.Background())
		for _, td := range evt.ToDevice {
			if rtcwire.IsEncryptionKey(td.Type.Type) {
				s.handleCallKey(ctx, td)
				continue
			}
			if kind, ok := rtcwire.MeshKindOf(td.Type.Type); ok {
				s.handleMeshSignal(ctx, td, kind)
				continue
			}
			s.routeToDevice(ctx, td.Sender, td.Type, td.Content)
		}

	case *jsoncmd.EventsDecrypted:
		roots := make(map[id.EventID]struct{})
		polls := make(map[id.RoomID]map[id.EventID]struct{})
		for _, dbEvt := range evt.Events {
			s.ingestDecryptedEvent(evt.RoomID, dbEvt)
			s.sticky.Decrypted(dbEvt)
			if root := threadRootOf(dbEvt); root != "" {
				roots[root] = struct{}{}
			}
			addPollTarget(polls, evt.RoomID, dbEvt)
		}
		s.refreshTouchedThreads(context.Background(), map[id.RoomID]map[id.EventID]struct{}{evt.RoomID: roots})
		s.refreshPollTargets(context.Background(), polls)
		s.refreshCallsAfterDecrypt(context.Background(), evt.RoomID, evt.Events)
		s.notify()
		s.releaseDecryptedNotifications(evt.RoomID, evt.Events)

	case *jsoncmd.Typing:
		var names []string
		selfID := s.selfUserID()
		for _, uid := range evt.UserIDs {
			if uid == selfID {
				continue
			}
			names = append(names, s.resolveMemberName(evt.RoomID, uid))
		}
		s.store.WithLock(func(st *state.Store) {
			st.Typing[evt.RoomID] = names
		})
		s.notify()

	case *jsoncmd.SendComplete:
		if evt.Event != nil && errors.Is(evt.Error, hicli.ErrSendCanceled) {
			s.store.WithLock(func(st *state.Store) {
				st.RemoveLocalEchoLocked(evt.Event.RoomID, evt.Event.TransactionID)
			})
			s.notify()
		} else if evt.Event != nil {
			evCopy := *evt.Event
			if evt.Error != nil && (evCopy.SendError == "" || evCopy.SendError == "not sent") {
				evCopy.SendError = evt.Error.Error()
			}
			s.ingestSingleEvent(evCopy.RoomID, &evCopy)
			if pollID := pollTargetOf(&evCopy); pollID != "" {
				s.refreshPolls(context.Background(), evCopy.RoomID, []id.EventID{pollID})
			}
			s.notify()
		}
	}
}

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
				s.mu.Lock()
				byID[replaced] = s.eventCache.GetByID(replaced)
				s.mu.Unlock()
			}
		}
	}
	addRow := func(row database.EventRowID) {
		if row == 0 || rows[row] != nil {
			return
		}
		s.mu.Lock()
		rows[row] = s.eventCache.Get(row)
		s.mu.Unlock()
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
			s.mu.Lock()
			target := s.eventCache.GetByID(reply)
			s.mu.Unlock()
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

func (s *Service) applySyncComplete(syncEvt *jsoncmd.SyncComplete) (addedInvites []state.Invite, removedInvites []id.RoomID) {
	if syncEvt == nil {
		return nil, nil
	}
	if syncEvt.ClearState {
		// ClearState reloads room state without carrying m.presence events under
		// sliding sync, so preserve known presence across the reset (logout clears
		// the store separately).
		var savedPresence map[id.UserID]state.PresenceState
		var savedStatuses map[id.UserID]string
		s.store.WithRLock(func(st *state.Store) {
			savedPresence = maps.Clone(st.Presence)
			savedStatuses = maps.Clone(st.StatusMessages)
		})
		s.clearMemoryCaches()
		if s.media != nil {
			s.media.Clear()
		}
		s.store.Clear()
		s.store.WithLock(func(st *state.Store) {
			maps.Copy(st.Presence, savedPresence)
			maps.Copy(st.StatusMessages, savedStatuses)
			st.Account.BlockInvites = false
			s.clearIdentitySession()
			s.setRecentEmojiSyncedLocked(st, nil)
			st.Account.MediaPreview = state.MediaPreviewConfig{}
			s.keyBackupPrefs = keyBackupPrefs{}
			st.Account.KeyBackup = state.KeyBackupUnset
			s.spaceOrders = nil
		})
		s.loadReadPositions(context.Background())
		s.loadRevealedMedia(context.Background())
		s.loadURLPreviews(context.Background())
		s.loadScheduledMessages(context.Background())
	}

	pendingReplies := make(map[id.RoomID][]id.EventID)
	reactionTargets := make(map[id.RoomID]map[id.EventID]struct{})
	pollTargets := make(map[id.RoomID]map[id.EventID]struct{})
	redactionTargets := make(map[id.RoomID]map[id.EventID]redactionInfo)
	editUpdates := make(map[id.RoomID][]*database.Event)
	missingPreviewRows := make(map[database.EventRowID]id.RoomID)
	pinnedUpdateRooms := make(map[id.RoomID]struct{})
	readMarkers := make(map[id.RoomID]id.EventID)
	threadRoots := make(map[id.RoomID]map[id.EventID]struct{})
	var previewJobs []linkPreviewJob
	var unignored []id.UserID
	addTarget := func(m map[id.RoomID]map[id.EventID]struct{}, roomID id.RoomID, evtID id.EventID) {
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

	globalPreview, hasGlobalPreview := s.syncedMediaPreview("", syncEvt.AccountData)
	roomPreviews := make(map[id.RoomID]state.MediaPreviewConfig)
	decoders := make(map[id.RoomID]eventDecoder, len(syncEvt.Rooms))
	for roomID, sr := range syncEvt.Rooms {
		if sr != nil {
			decoders[roomID] = s.syncDecoder(sr)
			if cfg, ok := s.syncedMediaPreview(roomID, sr.AccountData); ok {
				roomPreviews[roomID] = cfg
			}
		}
	}
	activeRoom := s.ActiveRoom()
	var forgotten []id.RoomID
	var scheduled []state.ScheduledMessage
	s.store.WithLock(func(st *state.Store) {
		unignored = applyIgnoredUserListLocked(s, st, syncEvt.AccountData)
		archived := make(map[id.RoomID]bool, len(syncEvt.ArchivedRooms))
		for _, r := range syncEvt.ArchivedRooms {
			archived[r.ID] = true
			info := r.Leave
			left := &state.LeftRoom{
				Room:       *s.convertRoom(r, nil),
				Membership: info.Membership,
				Sender:     info.Sender,
				Reason:     info.Reason,
			}
			if info.Timestamp > 0 {
				left.LeftAt = time.UnixMilli(info.Timestamp)
			}
			st.LeftRooms[r.ID] = left
			scheduled = append(scheduled, st.Scheduled[r.ID]...)
			delete(st.Scheduled, r.ID)
		}
		// 1. Update space edges
		for spaceID, edges := range syncEvt.SpaceEdges {
			children := make([]id.RoomID, 0, len(edges))
			orders := make(map[id.RoomID]string)
			for _, edge := range edges {
				if edge != nil && edge.ChildID != "" {
					children = append(children, edge.ChildID)
					if state.IsValidSpaceOrder(edge.Order) {
						orders[edge.ChildID] = edge.Order
					}
				}
			}
			st.SpaceEdges[spaceID] = children
			st.SpaceChildOrders[spaceID] = orders
		}

		// 2. Remove left rooms from state and in-memory caches
		if len(syncEvt.LeftRooms) > 0 {
			s.mu.Lock()
			for _, rid := range syncEvt.LeftRooms {
				delete(s.loadedRooms, rid)
				s.roomLRU.Remove(rid)
				s.dropMemberNamesLocked(rid)
				delete(s.thirdPartyInvites, rid)
				delete(s.exchangedThirdPartyTokens, rid)
				delete(s.powerLevels, rid)
				delete(s.createEvents, rid)
				delete(s.botCommands, rid)
				delete(s.joinRules, rid)
				delete(s.roomJoinRules, rid)
				delete(s.historyVisibility, rid)
				delete(s.roomMediaPreview, rid)
				delete(s.canonicalAliases, rid)
			}
			s.mu.Unlock()
			for _, rid := range syncEvt.LeftRooms {
				delete(st.Rooms, rid)
				delete(st.SpaceEdges, rid)
				delete(st.SpaceChildOrders, rid)
				delete(st.SpaceHierarchy, rid)
				delete(st.Timelines, rid)
				delete(st.TimelineRev, rid)
				delete(st.FocusedTimelines, rid)
				delete(st.ThreadTimelines, rid)
				delete(st.Members, rid)
				delete(st.MembersRev, rid)
				delete(st.Typing, rid)
				delete(st.ReadReceipts, rid)
				if !archived[rid] {
					delete(st.LeftRooms, rid)
					delete(st.ReadPositions, rid)
					forgotten = append(forgotten, rid)
					scheduled = append(scheduled, st.Scheduled[rid]...)
					delete(st.Scheduled, rid)
				}
				st.DropThreadsLocked(rid)
				delete(s.spaceOrders, rid)
			}
		}

		// 3. Apply room updates
		for roomID, sr := range syncEvt.Rooms {
			if sr == nil {
				continue
			}
			if sr.Meta != nil {
				delete(st.LeftRooms, roomID)
				st.Rooms[roomID] = s.convertRoom(sr.Meta, st.Rooms[roomID])
			}
			decoder := decoders[roomID]
			memberStateChanged := false
			s.mu.Lock()
			for _, ev := range sr.Events {
				if ev == nil {
					continue
				}
				s.eventCache.Put(ev.RowID, ev)
				currentState := false
				if ev.StateKey != nil {
					rowID, ok := sr.State[ev.GetType()][*ev.StateKey]
					currentState = ok && rowID == ev.RowID
				}
				if currentState {
					s.cacheStateEventLocked(roomID, ev)
				}
				if ev.Type == event.StateMSC4391BotCommand.Type && ev.RedactedBy != "" {
					s.botCommands.redact(roomID, ev.ID)
				}
				addTarget(threadRoots, roomID, threadRootOf(ev))
				addPollTarget(pollTargets, roomID, ev)
				if currentState {
					switch ev.Type {
					case event.StateMember.Type, event.StatePowerLevels.Type, event.StateCreate.Type, event.StateEncryption.Type:
						memberStateChanged = true
					}
				}
				switch ev.GetType() {
				case event.EventReaction:
					if target := ev.RelatesTo; target != "" {
						addTarget(reactionTargets, roomID, target)
					} else {
						raw := ev.Content
						if len(ev.Decrypted) > 0 {
							raw = ev.Decrypted
						}
						if t := id.EventID(gjson.GetBytes(raw, "m\\.relates_to.event_id").Str); t != "" {
							addTarget(reactionTargets, roomID, t)
						}
					}
				case event.EventRedaction:
					target := ev.RelatesTo
					if target == "" {
						target = id.EventID(gjson.GetBytes(ev.Content, "redacts").Str)
					}
					if target != "" {
						if redactionTargets[roomID] == nil {
							redactionTargets[roomID] = make(map[id.EventID]redactionInfo)
						}
						redactionTargets[roomID][target] = redactionInfo{
							eventID: ev.ID,
							sender:  ev.Sender,
							reason:  gjson.GetBytes(ev.Content, "reason").Str,
						}
					}
				case event.StatePinnedEvents:
					pinnedUpdateRooms[roomID] = struct{}{}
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
						editUpdates[roomID] = append(editUpdates[roomID], ev)
					}
				}
			}
			if sr.Reset {
				// Gappy / limited Matrix sync: invalidate cached loaded marker so
				// older history can be re-paginated cleanly from the new sync gap.
				delete(s.loadedRooms, roomID)
			}
			isLoaded := s.loadedRooms[roomID]
			var updatedMembers []state.Member
			if memberStateChanged {
				enc := st.Rooms[roomID] != nil && st.Rooms[roomID].IsEncrypted
				updatedMembers = s.buildMembersWithEncryptionLocked(roomID, enc)
			}
			s.mu.Unlock()

			if memberStateChanged {
				st.Members[roomID] = updatedMembers
				st.MembersRev[roomID]++
				if r, ok := st.Rooms[roomID]; ok && len(updatedMembers) > 0 {
					r.MemberCount = len(updatedMembers)
				}
				s.backfillTimelineProfilesLocked(st, roomID)
			}

			if tagData, ok := sr.AccountData[event.AccountDataRoomTags]; ok && tagData != nil {
				var tags event.TagEventContent
				if err := json.Unmarshal(tagData.Content, &tags); err == nil {
					if r, exists := st.Rooms[roomID]; exists {
						r.Tags = tags.Tags
					}
				}
			}
			s.applySpaceOrderLocked(st, roomID, sr.AccountData)
			if cfg, ok := roomPreviews[roomID]; ok {
				s.mu.Lock()
				s.setRoomMediaPreviewLocked(roomID, cfg)
				s.mu.Unlock()
			}
			if unreadData, ok := sr.AccountData[event.AccountDataMarkedUnread]; ok && unreadData != nil {
				var mu event.MarkedUnreadEventContent
				if err := json.Unmarshal(unreadData.Content, &mu); err == nil {
					if r, exists := st.Rooms[roomID]; exists {
						r.MarkedUnread = mu.Unread
					}
				}
			}
			if fr, ok := sr.AccountData[event.AccountDataFullyRead]; ok && fr != nil {
				var c event.FullyReadEventContent
				if err := json.Unmarshal(fr.Content, &c); err == nil && c.EventID != "" {
					readMarkers[roomID] = c.EventID
				}
			}
			if s.client != nil {
				if rs := s.client.PushRules.Load(); rs != nil {
					if r, exists := st.Rooms[roomID]; exists {
						r.NotifyLevel = roomNotifyLevel(rs, roomID)
					}
				}
			}

			if sr.Reset {
				st.Timelines[roomID] = nil
				st.TimelineRev[roomID]++
				if r := st.Rooms[roomID]; r != nil {
					r.HistoryStart = state.HistoryUnknown
				}
			}

			// Ingest timeline events
			for _, tuple := range sr.Timeline {
				ev := decoder.rows[tuple.Event]
				if ev == nil {
					continue
				}
				evCopy := *ev
				evCopy.TimelineRowID = tuple.Timeline
				if msg := decoder.convertEvent(&evCopy); msg != nil {
					st.UpsertMessageLocked(roomID, msg)
					if j, ok := linkPreviewJobOf(roomID, msg); ok {
						previewJobs = append(previewJobs, j)
					}
				}
			}

			// Populate room sidebar preview ("who said what") from latest timeline
			// message or hicli's PreviewEventRowID.
			if r := st.Rooms[roomID]; r != nil && !r.IsSpace {
				if !updateRoomPreviewFromTimelineLocked(st, roomID) && sr.Meta != nil && sr.Meta.PreviewEventRowID != 0 {
					ev := decoder.rows[sr.Meta.PreviewEventRowID]
					if ev != nil && threadRootOf(ev) == "" {
						if msg := decoder.convertEvent(ev); msg != nil && !msg.IsIgnored {
							r.Preview = BuildMessagePreview(msg, st.Account.UserID, r.DMUserID != "")
						}
					} else {
						missingPreviewRows[sr.Meta.PreviewEventRowID] = roomID
					}
				}
			}

			// Apply incoming m.replace edits live onto existing timeline messages.
			if edits := editUpdates[roomID]; len(edits) > 0 {
				liveChanged := false
				st.ForEachRoomTimelineLocked(roomID, func(msgs []*state.Message) bool {
					changed := false
					for _, editEv := range edits {
						if s.isIgnoredSender(editEv.Sender) {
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
						for _, msg := range msgs {
							if msg != nil && msg.EventID == targetID && msg.AcceptsEdits() {
								ec.applyTo(msg)
								msg.IsEdited = true
								if j, ok := linkPreviewJobOf(roomID, msg); ok {
									previewJobs = append(previewJobs, j)
								}
								if !editEv.Timestamp.Time.IsZero() {
									msg.EditedAt = editEv.Timestamp.Time
								}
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
			limit := maxInactiveTimelineMsgs
			if roomID == activeRoom || isLoaded {
				limit = maxActiveTimelineMsgs
			}
			trimTimelineHeadLocked(st, roomID, limit)

			// Apply read receipts
			if len(sr.Receipts) > 0 {
				s.applyReceiptsLocked(st, roomID, sr.Receipts)
			} else if len(st.ReadReceipts[roomID]) > 0 {
				st.SyncTimelineReceiptsLocked(roomID)
			}

			// Backfill sender names & avatars for any timeline messages whose member
			// state arrived in this sync batch, and resolve reply previews.
			decoder.refreshRepliesToBatchLocked(st, roomID, sr.Events)
			s.backfillTimelineProfilesLocked(st, roomID)
			if missing := s.resolveTimelineRepliesLocked(st, roomID); len(missing) > 0 {
				pendingReplies[roomID] = append(pendingReplies[roomID], missing...)
			}
		}

		// A push rule change can move the level of rooms outside this batch.
		if _, ok := syncEvt.AccountData[event.AccountDataPushRules]; ok && s.client != nil {
			rs := s.client.PushRules.Load()
			for roomID, r := range st.Rooms {
				r.NotifyLevel = roomNotifyLevel(rs, roomID)
			}
		}

		applyInvitePermissionConfigLocked(st, syncEvt.AccountData)
		applyIdentityServerAccountDataLocked(s, st, syncEvt.AccountData)
		s.applyRecentEmojiLocked(st, syncEvt.AccountData)
		if hasGlobalPreview {
			st.Account.MediaPreview = globalPreview
		}
		s.applyKeyBackupPrefLocked(st, syncEvt.AccountData)
		addedInvites, removedInvites = applyInvitesLocked(st, syncEvt)
		st.RebuildSpacesLocked()
	})

	if len(syncEvt.LeftRooms) > 0 {
		s.typingMu.Lock()
		if slices.Contains(syncEvt.LeftRooms, s.typingRoom) {
			s.typingRoom = ""
			s.typingUntil = time.Time{}
		}
		s.typingMu.Unlock()
	}
	for _, rid := range forgotten {
		s.forgetRoomData(rid)
	}
	for _, msg := range scheduled {
		s.cancelLeftScheduled(msg)
	}
	if len(readMarkers) > 0 {
		s.adoptReadMarkers(readMarkers)
	}
	if len(unignored) > 0 {
		go s.revealUsers(context.Background(), unignored)
	}
	s.prefetchURLPreviews(previewJobs)
	if len(missingPreviewRows) > 0 {
		s.resolveMissingRoomPreviews(missingPreviewRows)
	}
	if len(pinnedUpdateRooms) > 0 {
		pCtx, pCancel := context.WithTimeout(context.Background(), 5*time.Second)
		for rid := range pinnedUpdateRooms {
			s.LoadRoomPinnedMessages(pCtx, rid)
		}
		pCancel()
	}

	threadCtx := context.Background()
	for roomID, edits := range editUpdates {
		for _, ev := range edits {
			addTarget(threadRoots, roomID, s.threadRootOfEventID(threadCtx, roomID, ev.RelatesTo))
		}
	}
	for roomID, ids := range redactionTargets {
		for evtID := range ids {
			addTarget(threadRoots, roomID, s.threadRootOfEventID(threadCtx, roomID, evtID))
		}
	}
	s.refreshTouchedThreads(threadCtx, threadRoots)

	for roomID, ids := range redactionTargets {
		for evtID := range ids {
			s.addRedactedPollTarget(threadCtx, pollTargets, roomID, evtID)
		}
	}
	if len(reactionTargets) > 0 || len(redactionTargets) > 0 {
		s.applySyncReactionAndRedactionUpdates(reactionTargets, redactionTargets)
	}
	s.refreshPollTargets(threadCtx, pollTargets)

	unreadRooms := make([]id.RoomID, 0, len(syncEvt.Rooms))
	for roomID := range syncEvt.Rooms {
		unreadRooms = append(unreadRooms, roomID)
	}
	s.refreshUnreadCounts(threadCtx, unreadRooms)

	for roomID, ids := range pendingReplies {
		s.resolvePendingRepliesAsync(roomID, ids)
	}
	return addedInvites, removedInvites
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
	// The room list previews only the main timeline, so a thread event gives
	// way to the newest main timeline message.
	for i, ev := range evts {
		if ev == nil || threadRootOf(ev) == "" {
			continue
		}
		rowID := ev.RowID
		evts[i] = nil
		rid, ok := missingPreviewRows[rowID]
		if !ok {
			continue
		}
		mainRowID, err := latestMainMessageRowID(ctx, s.sqlDB, rid)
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
	s.store.WithLock(func(st *state.Store) {
		for _, u := range updates {
			r := st.Rooms[u.roomID]
			if r == nil || r.IsSpace {
				continue
			}
			if tl := st.Timelines[u.roomID]; len(tl) > 0 {
				if last := tl[len(tl)-1]; last != nil && last.Timestamp.After(u.msg.Timestamp) {
					continue
				}
			}
			r.Preview = BuildMessagePreview(u.msg, st.Account.UserID, r.DMUserID != "")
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
			s.mu.Lock()
			ev := s.eventCache.GetByID(redactedID)
			s.mu.Unlock()
			if ev == nil && s.client != nil && s.client.DB != nil {
				ev, _ = s.client.DB.Event.GetByID(ctx, roomID, redactedID)
			} else if ev != nil && info.eventID != "" && ev.RedactedBy == "" {
				s.markCachedEventRedacted(redactedID, info.eventID)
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
		s.store.WithLock(func(st *state.Store) {
			for roomID, ids := range redactedMessages {
				liveChanged := false
				st.ForEachRoomTimelineLocked(roomID, func(msgs []*state.Message) bool {
					changed := false
					for _, msg := range msgs {
						if info, ok := ids[msg.EventID]; ok && !msg.IsIgnored && !msg.IsRedacted {
							redactorName := ""
							if info.sender != "" {
								redactorName = s.resolveMemberName(roomID, info.sender)
							}
							msg.MarkRedacted(info.sender, redactorName, info.reason)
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
	s.store.WithLock(func(st *state.Store) {
		st.ForEachRoomTimelineLocked(roomID, func(msgs []*state.Message) bool {
			changed := false
			for _, msg := range msgs {
				next, ok := byID[msg.EventID]
				if !ok || msg.IsIgnored {
					continue
				}
				if !slices.Equal(msg.Reactions, next) {
					msg.Reactions = append([]state.Reaction(nil), next...)
					changed = true
				}
			}
			return changed
		})
	})
}

func (s *Service) ingestPagination(roomID id.RoomID, resp *jsoncmd.PaginationResponse) bool {
	return s.ingestRoomPage(roomID, resp, nil)
}

func (s *Service) ingestRoomPage(roomID id.RoomID, resp *jsoncmd.PaginationResponse, applyState func(*state.Store)) bool {
	if resp == nil && applyState != nil {
		s.store.WithLock(applyState)
		return true
	}
	if resp == nil {
		return false
	}
	s.mu.Lock()
	for _, ev := range resp.RelatedEvents {
		if ev != nil {
			s.eventCache.Put(ev.RowID, ev)
		}
	}
	for _, ev := range resp.Events {
		if ev != nil {
			s.eventCache.Put(ev.RowID, ev)
		}
	}
	s.mu.Unlock()

	var messages []*state.Message
	for _, ev := range resp.Events {
		if msg := s.convertEvent(ev); msg != nil {
			messages = append(messages, msg)
		}
	}
	changed := false
	var missingReplies []id.EventID
	s.store.WithLock(func(st *state.Store) {
		if applyState != nil {
			applyState(st)
		}
		beforeRev := st.TimelineRev[roomID]
		for _, msg := range messages {
			st.UpsertMessageLocked(roomID, msg)
		}
		if len(resp.Receipts) > 0 {
			s.applyReceiptsLocked(st, roomID, resp.Receipts)
		} else if len(st.ReadReceipts[roomID]) > 0 {
			st.SyncTimelineReceiptsLocked(roomID)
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
			}
		}
		changed = historyChanged || st.TimelineRev[roomID] != beforeRev
	})
	if s.refreshThreadSummariesFor(context.Background(), roomID, resp.Events) {
		changed = true
	}

	s.resolvePendingRepliesAsync(roomID, missingReplies)
	return changed
}

func sortMembers(members []state.Member) {
	slices.SortFunc(members, func(a, b state.Member) int {
		if a.PowerLevel != b.PowerLevel {
			return cmp.Compare(b.PowerLevel, a.PowerLevel)
		}
		return cmp.Compare(strings.ToLower(a.DisplayName), strings.ToLower(b.DisplayName))
	})
}

func (s *Service) buildMembersLocked(roomID id.RoomID) []state.Member {
	return s.buildMembersWithEncryptionLocked(roomID, false)
}

func (s *Service) buildMembersWithEncryptionLocked(roomID id.RoomID, encrypted bool) []state.Member {
	pl := s.powerLevels[roomID]
	metaMap := s.memberNames[roomID]
	members := make([]state.Member, 0, len(metaMap))
	for uid, meta := range metaMap {
		// A knocking user asks to join and is not a member yet.
		if meta.Membership == "leave" || meta.Membership == "ban" || meta.Membership == "knock" {
			continue
		}
		name := s.memberLabelLocked(roomID, uid, meta)
		level := 0
		if pl != nil {
			level = pl.GetUserLevel(uid)
		}
		members = append(members, state.Member{
			UserID:      uid,
			DisplayName: name,
			Abbr:        state.AbbrFor(name),
			AvatarMXC:   meta.AvatarMXC,
			PowerLevel:  level,
			IsCreator:   isRoomCreator(pl, uid),
			IsMuted:     isPowerLevelMuted(pl, encrypted, uid),
			ColorIndex:  state.ColorIndexFor(string(uid)),
		})
	}
	sortMembers(members)
	return members
}

func (s *Service) ingestRoomState(roomID id.RoomID, evts []*database.Event) {
	s.store.WithLock(s.prepareRoomState(roomID, evts))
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
	s.mu.Lock()
	for _, ev := range evts {
		if ev == nil {
			continue
		}
		s.cacheStateEventLocked(roomID, ev)
	}
	members := s.buildMembersWithEncryptionLocked(roomID, storeEncrypted)
	s.mu.Unlock()

	return func(st *state.Store) {
		st.Members[roomID] = members
		st.MembersRev[roomID]++
		if r, ok := st.Rooms[roomID]; ok && len(members) > 0 {
			r.MemberCount = len(members)
		}
		// Backfill sender display names and avatars on already-loaded timeline messages.
		s.backfillTimelineProfilesLocked(st, roomID)
	}
}

func (s *Service) backfillTimelineProfilesLocked(st *state.Store, roomID id.RoomID) {
	s.mu.Lock()
	metaMap := s.memberNames[roomID]
	if len(metaMap) == 0 {
		s.mu.Unlock()
		return
	}
	// Snapshot to avoid holding s.mu while mutating timeline. A name is the
	// member's label, so a clash that another member's join, leave or rename
	// starts or ends shows on every message they sent.
	type profile struct {
		name   string
		avatar id.ContentURIString
	}
	snap := make(map[id.UserID]profile, len(metaMap))
	for uid, meta := range metaMap {
		p := profile{avatar: meta.AvatarMXC}
		if meta.DisplayName != "" {
			p.name = s.memberLabelLocked(roomID, uid, meta)
		}
		snap[uid] = p
	}
	s.mu.Unlock()

	timelineChanged := st.ForEachRoomTimelineLocked(roomID, func(timeline []*state.Message) bool {
		changed := false
		for _, msg := range timeline {
			if msg == nil {
				continue
			}
			if p, ok := snap[msg.Sender]; ok {
				name := p.name
				if name == "" {
					name = string(msg.Sender)
				}
				if msg.SenderName != name {
					msg.SenderName = name
					msg.SenderAbbr = state.AbbrFor(name)
					changed = true
				}
				if msg.SenderAvatarMXC != p.avatar {
					msg.SenderAvatarMXC = p.avatar
					changed = true
				}
			}
			if msg.ReplyTo != nil && !msg.ReplyTo.IsIgnored && msg.ReplyTo.Sender != "" {
				if p, ok := snap[msg.ReplyTo.Sender]; ok {
					name := p.name
					if name == "" {
						name = string(msg.ReplyTo.Sender)
					}
					if msg.ReplyTo.SenderName != name {
						msg.ReplyTo.SenderName = name
						msg.ReplyTo.SenderAbbr = state.AbbrFor(name)
						changed = true
					}
					if msg.ReplyTo.SenderAvatarMXC != p.avatar {
						msg.ReplyTo.SenderAvatarMXC = p.avatar
						changed = true
					}
				}
			}
			if msg.IsStatus && msg.StatusTarget != "" && msg.StatusTargetName != "" {
				if p, ok := snap[msg.StatusTarget]; ok && p.name != "" && msg.StatusTargetName != p.name {
					msg.StatusTargetName = p.name
					changed = true
				}
			}
			if msg.RedactedBySender != "" && msg.RedactedByName != "" {
				if p, ok := snap[msg.RedactedBySender]; ok && p.name != "" && msg.RedactedByName != p.name {
					msg.RedactedByName = p.name
					changed = true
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
		if p, ok := snap[pins[i].Sender]; ok && p.name != "" && pins[i].SenderName != "" && pins[i].SenderName != p.name {
			pins[i].SenderName = p.name
		}
	}
	receiptChanged := false
	for uid, rc := range st.ReadReceipts[roomID] {
		p, ok := snap[uid]
		if !ok {
			continue
		}
		updated := false
		name := p.name
		if name == "" {
			name = string(uid)
		}
		if rc.Display != name {
			rc.Display = name
			rc.Abbr = state.AbbrFor(name)
			updated = true
		}
		if rc.AvatarMXC != p.avatar {
			rc.AvatarMXC = p.avatar
			updated = true
		}
		if updated {
			st.ReadReceipts[roomID][uid] = rc
			receiptChanged = true
		}
	}
	if receiptChanged {
		st.SyncTimelineReceiptsLocked(roomID)
	}
}

// ingestDecryptedEvent updates a newly decrypted event in whichever timeline
// already holds it. Detached /context events (TimelineRowID == 0) update only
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
		s.store.WithLock(func(st *state.Store) {
			if ft := st.FocusedTimelines[roomID]; ft != nil {
				if idx := state.MessageIndexInSlice(ft.Messages, ev.ID); idx >= 0 {
					ft.Messages = append(ft.Messages[:idx], ft.Messages[idx+1:]...)
					ft.Rev++
				}
			}
			if tt := st.ThreadTimelines[roomID]; tt != nil {
				if idx := state.MessageIndexInSlice(tt.Messages, ev.ID); idx >= 0 {
					tt.Messages = append(tt.Messages[:idx], tt.Messages[idx+1:]...)
					tt.Rev++
				}
			}
			if idx := st.MessageIndexLocked(roomID, ev.ID); idx >= 0 {
				tl := st.Timelines[roomID]
				st.Timelines[roomID] = append(tl[:idx], tl[idx+1:]...)
				st.TimelineRev[roomID]++
				updateRoomPreviewFromTimelineLocked(st, roomID)
			}
		})
		return
	}
	var savePos state.ReadPosition
	var saveRead bool
	var previewJobs []linkPreviewJob
	s.store.WithLock(func(st *state.Store) {
		if ft := st.FocusedTimelines[roomID]; ft != nil {
			if idx := state.MessageIndexInSlice(ft.Messages, msg.EventID); idx >= 0 {
				cp := cloneMessage(msg)
				state.PreserveResolvedMessageFields(ft.Messages[idx], cp)
				ft.Messages[idx] = cp
				ft.Rev++
			}
		}
		if tt := st.ThreadTimelines[roomID]; tt != nil {
			if idx := state.MessageIndexInSlice(tt.Messages, msg.EventID); idx >= 0 {
				cp := cloneMessage(msg)
				state.PreserveResolvedMessageFields(tt.Messages[idx], cp)
				tt.Messages[idx] = cp
				tt.Rev++
			}
		}
		if ev.TimelineRowID == 0 && st.MessageIndexLocked(roomID, msg.EventID) < 0 {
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
			name := s.resolveMemberName(roomID, rc.UserID)
			incoming = append(incoming, state.Receipt{
				UserID:     rc.UserID,
				EventID:    targetEvtID,
				Timestamp:  rc.Timestamp.Time,
				Display:    name,
				Abbr:       state.AbbrFor(name),
				AvatarMXC:  s.resolveMemberAvatar(roomID, rc.UserID),
				ColorIndex: state.ColorIndexFor(string(rc.UserID)),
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

	for _, m := range timeline {
		if m == nil || m.ReplyTo == nil || m.ReplyTo.Resolved || m.ReplyTo.EventID == "" {
			continue
		}
		targetID := m.ReplyTo.EventID
		if target, ok := byID[targetID]; ok {
			m.ReplyTo = state.ReplyRefFromMessage(target)
			changed = true
			continue
		}
		s.mu.Lock()
		ev := s.eventCache.GetByID(targetID)
		var edit *database.Event
		if ev != nil && ev.LastEditRowID != 0 {
			edit = s.eventCache.Get(ev.LastEditRowID)
		}
		s.mu.Unlock()
		if ev != nil && (ev.LastEditRowID == 0 || edit != nil) {
			m.ReplyTo = s.replyRefWithEdit(ev, edit)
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
		for _, m := range msgs {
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
				cp := *ref
				m.ReplyTo = &cp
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
	var toFetch []id.EventID
	s.mu.Lock()
	for _, eid := range eventIDs {
		if eid == "" || s.replyFetching[eid] || s.replyMisses[eid] {
			continue
		}
		s.replyFetching[eid] = true
		toFetch = append(toFetch, eid)
	}
	s.mu.Unlock()
	if len(toFetch) == 0 {
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		resolved := make(map[id.EventID]*state.ReplyRef, len(toFetch))
		for _, eid := range toFetch {
			ev, err := s.client.GetEvent(ctx, roomID, eid)
			s.mu.Lock()
			delete(s.replyFetching, eid)
			if sender, ok := mxerr.IgnoredSender(err); ok {
				s.mu.Unlock()
				resolved[eid] = state.IgnoredReply(eid, sender)
				continue
			}
			if err != nil || ev == nil {
				if len(s.replyMisses) >= 512 {
					clear(s.replyMisses)
				}
				s.replyMisses[eid] = true
				s.mu.Unlock()
				continue
			}
			s.eventCache.Put(ev.RowID, ev)
			s.mu.Unlock()
			resolved[eid] = s.buildReplyRefFromEvent(ev)
		}
		if len(resolved) == 0 {
			return
		}

		updated := false
		s.store.WithLock(func(st *state.Store) {
			updated = st.ForEachRoomTimelineLocked(roomID, func(msgs []*state.Message) bool {
				changed := false
				for _, m := range msgs {
					if m != nil && m.ReplyTo != nil && !m.ReplyTo.Resolved {
						if ref, ok := resolved[m.ReplyTo.EventID]; ok {
							if s.isIgnoredSender(ref.Sender) {
								m.ReplyTo = state.IgnoredReply(ref.EventID, ref.Sender)
							} else {
								cp := *ref
								m.ReplyTo = &cp
							}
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

func syncStatus(t jsoncmd.SyncStatusType) state.SyncStatus {
	switch t {
	case jsoncmd.SyncStatusOK:
		return state.SyncOK
	case jsoncmd.SyncStatusErroring:
		return state.SyncErroring
	case jsoncmd.SyncStatusFailed:
		return state.SyncFailed
	default:
		return state.SyncWaiting
	}
}
