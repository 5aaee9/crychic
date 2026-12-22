// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/v2"
	"errors"
	"maps"
	"time"

	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli"
	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/matrix/rtcwire"
	"crychic/internal/state"
)

func (s *Service) handleEvent(raw any) {
	switch evt := raw.(type) {
	case *jsoncmd.ClientState:
		chain := s.trust.OwnTrustChain(context.Background(), evt.UserID)
		s.store.WithLock(func(st *state.Store) {
			st.Account.Initialized = evt.Initialized
			st.Account.LoggedIn = evt.IsLoggedIn
			verified := evt.IsVerified
			if !verified && !evt.VerificationState.StateChecked && evt.IsLoggedIn && s.client.Account != nil &&
				(s.client.Account.NextBatch != "" || s.client.HasLocalVerificationSecrets(context.Background())) {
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
		s.trust.SyncPollState()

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
		s.calls.AfterSync(s.log.WithContext(context.Background()), evt)
		s.notify()
		s.dispatchNotifications(evt, addedInvites, removedInvites)
		s.dispatchDeviceNotificationSettings(evt.AccountData)
		ctx := s.log.WithContext(context.Background())
		for _, td := range evt.ToDevice {
			if rtcwire.IsEncryptionKey(td.Type.Type) {
				s.calls.HandleKey(ctx, td)
				continue
			}
			if kind, ok := rtcwire.MeshKindOf(td.Type.Type); ok {
				s.calls.HandleMesh(ctx, td, kind)
				continue
			}
			s.trust.RouteToDevice(ctx, td.Sender, td.Type, td.Content)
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
		s.calls.AfterDecrypt(context.Background(), evt.RoomID, evt.Events)
		s.notify()
		s.releaseDecryptedNotifications(evt.RoomID, evt.Events)

	case *jsoncmd.Typing:
		var names []string
		selfID := s.selfUserID()
		for _, uid := range evt.UserIDs {
			if uid == selfID {
				continue
			}
			names = append(names, s.roomState.MemberName(evt.RoomID, uid))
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
			s.identity.Clear()
			s.setRecentEmojiSyncedLocked(st, nil)
			st.Account.MediaPreview = state.MediaPreviewConfig{}
			s.trust.ResetKeyBackupLocked(st)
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
			s.timeline.leave(syncEvt.LeftRooms)
			s.roomState.Drop(syncEvt.LeftRooms)
			s.mediaPreviews.dropRooms(syncEvt.LeftRooms)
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
			enc := st.Rooms[roomID] != nil && st.Rooms[roomID].IsEncrypted
			members, membersChanged := s.roomState.ApplySync(roomID, sr, enc)
			// A gappy sync unloads the room, so older history can be paginated
			// again from the new gap.
			isLoaded := s.timeline.applySync(roomID, sr.Events, sr.Reset)
			for _, ev := range sr.Events {
				if ev == nil {
					continue
				}
				addTarget(threadRoots, roomID, threadRootOf(ev))
				addPollTarget(pollTargets, roomID, ev)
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

			if membersChanged {
				st.Members[roomID] = members
				st.MembersRev[roomID]++
				if r, ok := st.Rooms[roomID]; ok && len(members) > 0 {
					r.MemberCount = len(members)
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
				s.mediaPreviews.setRoom(roomID, cfg)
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
		s.identity.ApplyLocked(st, syncEvt.AccountData)
		s.applyRecentEmojiLocked(st, syncEvt.AccountData)
		if hasGlobalPreview {
			st.Account.MediaPreview = globalPreview
		}
		s.trust.ApplyKeyBackupLocked(st, syncEvt.AccountData)
		addedInvites, removedInvites = applyInvitesLocked(st, syncEvt)
		st.RebuildSpacesLocked()
	})

	if len(syncEvt.LeftRooms) > 0 {
		s.presence.LeaveRooms(syncEvt.LeftRooms)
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
