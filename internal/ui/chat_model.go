// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

const (
	// chatGroupWindow is the maximum interval between two consecutive messages
	// from the same sender to visually collapse into one group.
	chatGroupWindow = 2 * time.Minute

	// chatStatusGroupThreshold is the maximum number of consecutive room status
	// events rendered individually; longer runs collapse into one expandable row.
	chatStatusGroupThreshold = 3

	chatStatusKeyPrefix      = "status:"
	chatStatusGroupKeyPrefix = "status-group:"
	chatIgnoredKeyPrefix     = "ignored:"
	chatUnreadDividerKey     = "unread-divider"
	chatDayDividerKeyPrefix  = "day:"
)

// chatRowKind classifies a compiled display row in a chat timeline.
type chatRowKind uint8

const (
	chatRowMessage chatRowKind = iota
	chatRowStatus
	chatRowStatusGroup
	chatRowIgnored
	chatRowUnreadDivider
	chatRowDayDivider
)

// A pool describes a cell's fixed layout. Event identity belongs to Key.
type chatRowPool struct {
	kind    chatRowPoolKind
	compact bool
}

type chatRowPoolKind uint8

const (
	chatRowPoolPlainText chatRowPoolKind = iota
	chatRowPoolRichText
	chatRowPoolVisualMedia
	chatRowPoolGallery
	chatRowPoolFile
	chatRowPoolVoiceAudio
	chatRowPoolLocation
	chatRowPoolPoll
	chatRowPoolNotice
	chatRowPoolStatus
	chatRowPoolCallStatus
	chatRowPoolVerificationStatus
	chatRowPoolStatusGroup
	chatRowPoolIgnored
	chatRowPoolUnreadDivider
	chatRowPoolDayDivider
)

func chatRowPoolType(r chatRow) chatRowPool {
	switch r.Kind {
	case chatRowStatus:
		if r.Msg != nil {
			if r.Msg.StatusKind.IsCall() {
				return chatRowPool{kind: chatRowPoolCallStatus}
			}
			if r.Msg.StatusKind == state.StatusVerificationRequest {
				return chatRowPool{kind: chatRowPoolVerificationStatus}
			}
		}
		return chatRowPool{kind: chatRowPoolStatus}
	case chatRowStatusGroup:
		return chatRowPool{kind: chatRowPoolStatusGroup}
	case chatRowIgnored:
		return chatRowPool{kind: chatRowPoolIgnored}
	case chatRowUnreadDivider:
		return chatRowPool{kind: chatRowPoolUnreadDivider}
	case chatRowDayDivider:
		return chatRowPool{kind: chatRowPoolDayDivider}
	default:
		return chatRowPool{kind: messageBodyKind(r.Msg), compact: r.Compact}
	}
}

func (s chatRowSnapshot) pool() chatRowPool {
	return chatRowPoolType(chatRow{Kind: s.Kind, Msg: s.Msg, Compact: s.Compact})
}

func messageBodyKind(m *state.Message) chatRowPoolKind {
	switch {
	case m == nil:
		return chatRowPoolPlainText
	case m.IsIgnored || m.IsRedacted || m.ServerNotice != nil:
		return chatRowPoolNotice
	case len(m.Gallery) > 0:
		return chatRowPoolGallery
	case isLocationMessage(m):
		return chatRowPoolLocation
	case isPollMessage(m):
		return chatRowPoolPoll
	case isImageMessage(m) || isVideoMessage(m):
		return chatRowPoolVisualMedia
	case isInlineAudioMessage(m):
		return chatRowPoolVoiceAudio
	case isAttachmentMessage(m):
		return chatRowPoolFile
	case m.MsgType == string(event.MsgNotice):
		return chatRowPoolNotice
	case usesRichMessageBody(m):
		return chatRowPoolRichText
	default:
		return chatRowPoolPlainText
	}
}

// chatUnreadDivider marks where the room's unread messages began when the
// user entered it: after AfterID, or, when AfterID is outside the loaded
// window, after the last message sent at or before AfterTS.
type chatUnreadDivider struct {
	AfterID id.EventID
	AfterTS time.Time
}

// chatTimelineSource is the raw store snapshot fed into buildChatTimelineModel.
type chatTimelineSource struct {
	IgnoredMode         config.IgnoredMessageMode
	HideJoinLeaves      bool
	HideDeletedMessages bool
	ThreadRootID        id.EventID
	RoomID              id.RoomID
	FocusedSession      uint64
	FocusTargetID       id.EventID
	Rev                 uint64
	HasMoreOlder        bool
	HasEndFooter        bool
	Raw                 []*state.Message
	UnreadDivider       chatUnreadDivider
	ThreadsRev          uint64
	// Threads holds the summaries of thread roots, keyed by root event ID.
	Threads map[id.EventID]state.ThreadSummary
	// ThreadUnread holds the unread counts of threads, keyed by root event ID.
	ThreadUnread map[id.EventID]state.UnreadCounts
	// ReadReceipts holds the room's latest main-timeline receipt per user when
	// HasReadReceipts is true.
	HasReadReceipts bool
	ReceiptsRev     uint64
	ReadReceipts    map[id.UserID]state.Receipt
	// Loc is the time zone days are split in; time.Local when nil.
	Loc *time.Location
}

// chatRow is a single immutable display entry inside a chatTimelineModel.
type chatRow struct {
	Key           string
	Kind          chatRowKind
	Msg           *state.Message
	StatusItems   []*state.Message
	Compact       bool
	CompactNext   bool
	PrevEventID   id.EventID // previous compact-joined message in the same group
	NextEventID   id.EventID // next compact-joined message in the same group
	GroupHead     int        // row index of the group head, or -1 for status/status-group rows
	AnchorEventID id.EventID // real persistable Matrix event ID for scroll anchors
	ReadEventID   id.EventID // real persistable Matrix event ID for read-position watermarks
	ReadMsg       *state.Message
	Thread        *state.ThreadSummary // non-nil on thread roots with known replies
	ThreadUnread  state.UnreadCounts
	// Reply summarizes the replied-to message when it is in the window, so
	// its edits and redactions show without rewriting the reply.
	Reply *state.ReplyRef
	// HasReceipts marks rows whose Receipts slice replaces Msg.Receipts on snapshot.
	HasReceipts bool
	Receipts    []state.Receipt
}

// chatTimelineModel is the single immutable display projection shared by
// core.List virtualization, sticky avatar spans, scrolling, and row rendering.
type chatTimelineModel struct {
	Source           chatTimelineSource
	Rows             []chatRow
	AvatarSpans      []core.ListSpan
	EventToRow       map[id.EventID]int
	LatestReal       *state.Message
	UnreadDividerRow int // -1 when the window shows no unread divider
}

// chatRowSnapshot is an immutable value snapshot delivered to one mounted row's
// reactive signal. Copying rendered fields isolates the UI from in-place
// mutations in state.Store and enables exact O(1) per-row change detection.
type chatRowSnapshot struct {
	Key          string
	Kind         chatRowKind
	Compact      bool
	CompactNext  bool
	PrevEventID  id.EventID
	NextEventID  id.EventID
	Msg          *state.Message
	StatusItems  []*state.Message
	Day          int64
	Thread       *state.ThreadSummary
	ThreadUnread state.UnreadCounts
}

// chatHeadSnapshot is the comparable sender-avatar snapshot for a mounted
// message group's sticky avatar.
type chatHeadSnapshot struct {
	HeadKey          string
	RoomID           id.RoomID
	Sender           id.UserID
	Abbr             string
	AvatarMXC        id.ContentURIString
	ColorIdx         int
	ProfileBadge     bool
	AccountAbbr      string
	AccountAvatarMXC id.ContentURIString
	AccountColorIdx  int
}

// chatGroupItem is the plain-value descriptor fed to the outer core.Each of
// mounted message groups so NSGo skips untouched groups on window updates.
type chatGroupItem struct {
	Key       string
	HasAvatar bool
}

func chatMessageKey(m *state.Message) string {
	if m == nil {
		return ""
	}
	if m.TransactionID != "" {
		return "txn:" + m.TransactionID
	}
	return string(m.EventID)
}

func isRealPersistableEvent(m *state.Message) bool {
	return m != nil && !m.IsPending && m.EventID != "" && !strings.HasPrefix(string(m.EventID), "~")
}

func chatProfileID(m *state.Message) string {
	if m == nil || m.PerMessageProfile == nil {
		return ""
	}
	return m.PerMessageProfile.ID
}

// canCompactChatMessage reports whether cur can visually collapse under a
// preceding same-sender, same-profile message (prevSender, prevProfile, prevTS).
// Replies never compact.
func canCompactChatMessage(cur *state.Message, prevSender id.UserID, prevProfile string, prevTS time.Time) bool {
	if cur == nil || cur.IsStatus || cur.ReplyTo != nil || cur.Sender == "" || prevSender == "" || cur.Sender != prevSender || chatProfileID(cur) != prevProfile {
		return false
	}
	if prevTS.IsZero() || cur.Timestamp.IsZero() {
		return false
	}
	d := cur.Timestamp.Sub(prevTS)
	return d >= 0 && d < chatGroupWindow
}

// buildChatTimelineModel compiles raw Matrix messages into a single immutable
// display model with status-run collapsing, 2-minute sender compaction, and
// bidirectional real EventID lookup.
func buildChatTimelineModel(src chatTimelineSource) *chatTimelineModel {
	m := &chatTimelineModel{
		Source:           src,
		UnreadDividerRow: -1,
	}
	hideIgnored := !src.IgnoredMode.ShowsPlaceholder()
	hidden := func(m *state.Message) bool {
		if m == nil {
			return false
		}
		return hideIgnored && m.IsIgnored ||
			src.HideJoinLeaves && m.StatusKind.IsJoinLeave() ||
			src.HideDeletedMessages && m.IsRedacted && m.EventID != src.ThreadRootID && src.Threads[m.EventID].Count == 0
	}
	rawUnfiltered := src.Raw
	if slices.ContainsFunc(src.Raw, hidden) {
		src.Raw = slices.DeleteFunc(slices.Clone(src.Raw), hidden)
	}
	raw := src.Raw
	if len(raw) == 0 {
		m.EventToRow = make(map[id.EventID]int)
		return m
	}

	// Track latest real message across raw events (even if the tail is inside a
	// collapsed status group).
	for i := len(raw) - 1; i >= 0; i-- {
		if raw[i] != nil {
			m.LatestReal = raw[i]
			break
		}
	}

	rows := make([]chatRow, 0, len(raw))
	eventToRow := make(map[id.EventID]int, len(raw))
	replyTargets := loadedReplyTargets(m.Source.Raw)

	var prevSender id.UserID
	var prevProfile string
	var prevTS time.Time
	headIdx := -1
	dividerAt := unreadDividerRawIndex(src)
	dayMarks := dayDividerMarks(src)
	nextDay := func() int {
		if len(dayMarks) == 0 {
			return -1
		}
		return dayMarks[0].Raw
	}

	for i := 0; i < len(raw); {
		if len(dayMarks) > 0 && dayMarks[0].Raw == i {
			day := time.Unix(dayMarks[0].Day, 0)
			dayMarks = dayMarks[1:]
			key := chatDayDividerKeyPrefix + strconv.FormatInt(day.Unix(), 10)
			rows = append(rows, chatRow{Key: key, Kind: chatRowDayDivider, GroupHead: -1})
			prevSender, prevProfile, prevTS, headIdx = "", "", time.Time{}, -1
		}
		if i == dividerAt && m.UnreadDividerRow < 0 {
			m.UnreadDividerRow = len(rows)
			rows = append(rows, chatRow{Key: chatUnreadDividerKey, Kind: chatRowUnreadDivider, GroupHead: -1})
			prevSender, prevProfile, prevTS, headIdx = "", "", time.Time{}, -1
		}
		cur := raw[i]
		if cur == nil {
			i++
			continue
		}
		if cur.IsStatus {
			prevSender = ""
			prevProfile = ""
			prevTS = time.Time{}
			headIdx = -1

			// Calls and verification requests stay individually visible so they
			// are never buried inside a collapsed "room updates" group.
			if cur.StatusKind.IsUserEvent() {
				rowIdx := len(rows)
				var realID id.EventID
				var readMsg *state.Message
				if isRealPersistableEvent(cur) {
					realID = cur.EventID
					readMsg = cur
				}
				key := chatMessageKey(cur)
				if key != "" {
					key = chatStatusKeyPrefix + key
				}
				row := chatRow{
					Key:           key,
					Kind:          chatRowStatus,
					Msg:           cur,
					GroupHead:     -1,
					AnchorEventID: realID,
					ReadEventID:   realID,
					ReadMsg:       readMsg,
				}
				rows = append(rows, row)
				if cur.EventID != "" {
					eventToRow[cur.EventID] = rowIdx
				}
				i++
				continue
			}

			j := i + 1
			for j < len(raw) && j != dividerAt && j != nextDay() && raw[j] != nil && raw[j].IsStatus && !raw[j].StatusKind.IsUserEvent() {
				j++
			}
			run := raw[i:j]

			if len(run) > chatStatusGroupThreshold {
				items := append([]*state.Message(nil), run...)
				keySuffix := string(run[0].EventID)
				if keySuffix == "" {
					keySuffix = chatMessageKey(run[0])
				}
				var anchorID id.EventID
				for _, it := range items {
					if isRealPersistableEvent(it) {
						anchorID = it.EventID
						break
					}
				}
				var readID id.EventID
				var readMsg *state.Message
				for k := len(items) - 1; k >= 0; k-- {
					if isRealPersistableEvent(items[k]) {
						readID = items[k].EventID
						readMsg = items[k]
						break
					}
				}
				rowIdx := len(rows)
				row := chatRow{
					Key:           chatStatusGroupKeyPrefix + keySuffix,
					Kind:          chatRowStatusGroup,
					StatusItems:   items,
					GroupHead:     -1,
					AnchorEventID: anchorID,
					ReadEventID:   readID,
					ReadMsg:       readMsg,
				}
				rows = append(rows, row)
				for _, it := range items {
					if it != nil && it.EventID != "" {
						eventToRow[it.EventID] = rowIdx
					}
				}
			} else {
				for _, it := range run {
					rowIdx := len(rows)
					var realID id.EventID
					var readMsg *state.Message
					if isRealPersistableEvent(it) {
						realID = it.EventID
						readMsg = it
					}
					key := chatMessageKey(it)
					if key != "" {
						key = chatStatusKeyPrefix + key
					}
					row := chatRow{
						Key:           key,
						Kind:          chatRowStatus,
						Msg:           it,
						GroupHead:     -1,
						AnchorEventID: realID,
						ReadEventID:   realID,
						ReadMsg:       readMsg,
					}
					rows = append(rows, row)
					if it.EventID != "" {
						eventToRow[it.EventID] = rowIdx
					}
				}
			}
			i = j
			continue
		}

		if cur.IsIgnored && !src.IgnoredMode.ShowsSender() {
			prevSender, prevProfile, prevTS, headIdx = "", "", time.Time{}, -1
			rowIdx := len(rows)
			var realID id.EventID
			var readMsg *state.Message
			if isRealPersistableEvent(cur) {
				realID = cur.EventID
				readMsg = cur
			}
			key := chatMessageKey(cur)
			if key != "" {
				key = chatIgnoredKeyPrefix + key
			}
			row := chatRow{
				Key:           key,
				Kind:          chatRowIgnored,
				Msg:           cur,
				GroupHead:     -1,
				AnchorEventID: realID,
				ReadEventID:   realID,
				ReadMsg:       readMsg,
			}
			rows = append(rows, row)
			if cur.EventID != "" {
				eventToRow[cur.EventID] = rowIdx
			}
			i++
			continue
		}

		rowIdx := len(rows)
		compact := false
		groupHead := rowIdx
		if cur.Sender != "" && !cur.Timestamp.IsZero() {
			compact = canCompactChatMessage(cur, prevSender, prevProfile, prevTS)
			if compact {
				groupHead = headIdx
				prevTS = cur.Timestamp
			} else {
				prevSender = cur.Sender
				prevProfile = chatProfileID(cur)
				prevTS = cur.Timestamp
				headIdx = rowIdx
				groupHead = rowIdx
				// An emote head that names its sender shows no header, so follow-ups start
				// their own group to keep the sender name visible.
				if emoteReplacesHeader(cur) {
					prevSender = ""
					prevProfile = ""
				}
			}
		} else {
			prevSender = ""
			prevProfile = ""
			prevTS = time.Time{}
			headIdx = -1
		}

		var realID id.EventID
		var readMsg *state.Message
		if isRealPersistableEvent(cur) {
			realID = cur.EventID
			readMsg = cur
		}
		row := chatRow{
			Key:           chatMessageKey(cur),
			Kind:          chatRowMessage,
			Msg:           cur,
			Compact:       compact,
			GroupHead:     groupHead,
			AnchorEventID: realID,
			ReadEventID:   realID,
			ReadMsg:       readMsg,
		}
		if cur.ReplyTo != nil {
			if target := replyTargets[cur.ReplyTo.EventID]; target != nil {
				row.Reply = state.ReplyRefFromMessage(target)
			}
		}
		if sum, ok := src.Threads[cur.EventID]; ok && cur.EventID != "" && !cur.IsIgnored {
			row.Thread = &sum
			row.ThreadUnread = src.ThreadUnread[cur.EventID]
			// The summary sits under the root, so the next message starts a new group.
			prevSender, prevProfile, prevTS, headIdx = "", "", time.Time{}, -1
		}
		if compact && len(rows) > 0 && rows[len(rows)-1].Kind == chatRowMessage {
			prev := &rows[len(rows)-1]
			prev.CompactNext = true
			prev.NextEventID = cur.EventID
			if prev.Msg != nil {
				row.PrevEventID = prev.Msg.EventID
			}
		}
		rows = append(rows, row)
		if cur.EventID != "" {
			eventToRow[cur.EventID] = rowIdx
		}
		i++
	}

	projectChatReceipts(src, rawUnfiltered, rows)
	m.Rows = rows
	m.EventToRow = eventToRow
	m.AvatarSpans = buildChatAvatarSpans(rows)
	return m
}

// projectChatReceipts attaches each user's latest main-timeline read receipt
// onto the furthest visible message row at or before the receipt's TimelinePos
// (falling back to exact EventID match for detached /context rows).
func projectChatReceipts(src chatTimelineSource, rawUnfiltered []*state.Message, rows []chatRow) {
	if !src.HasReadReceipts || src.ThreadRootID != "" {
		return
	}
	type msgAnchor struct {
		rowIdx int
		pos    state.TimelinePos
	}
	anchors := make([]msgAnchor, 0, len(rows))
	var detachedByEvent map[id.EventID]int
	for i := range rows {
		if rows[i].Kind != chatRowMessage || rows[i].Msg == nil {
			continue
		}
		rows[i].HasReceipts = true
		m := rows[i].Msg
		if !m.TimelinePos.IsZero() {
			anchors = append(anchors, msgAnchor{rowIdx: i, pos: m.TimelinePos})
		} else if !m.IsPending && m.EventID != "" {
			if detachedByEvent == nil {
				detachedByEvent = make(map[id.EventID]int)
			}
			detachedByEvent[m.EventID] = i
		}
	}
	if len(src.ReadReceipts) == 0 || (len(anchors) == 0 && len(detachedByEvent) == 0) {
		return
	}
	var maxWindowPos state.TimelinePos
	if src.HasEndFooter {
		for i := len(rawUnfiltered) - 1; i >= 0; i-- {
			if m := rawUnfiltered[i]; m != nil && !m.TimelinePos.IsZero() {
				maxWindowPos = m.TimelinePos
				break
			}
		}
	}
	for _, rc := range src.ReadReceipts {
		if rc.UserID == "" || rc.EventID == "" {
			continue
		}
		targetRow := -1
		if !rc.TimelinePos.IsZero() && len(anchors) > 0 {
			if src.HasEndFooter && !maxWindowPos.IsZero() && rc.TimelinePos.After(maxWindowPos) {
				continue
			}
			lo, hi := 0, len(anchors)
			for lo < hi {
				mid := lo + (hi-lo)/2
				if anchors[mid].pos.After(rc.TimelinePos) {
					hi = mid
				} else {
					lo = mid + 1
				}
			}
			if lo > 0 {
				targetRow = anchors[lo-1].rowIdx
			}
		} else if detachedByEvent != nil {
			if idx, ok := detachedByEvent[rc.EventID]; ok {
				targetRow = idx
			}
		}
		if targetRow >= 0 {
			rows[targetRow].Receipts = append(rows[targetRow].Receipts, rc)
		}
	}
	for i := range rows {
		if len(rows[i].Receipts) > 1 {
			slices.SortFunc(rows[i].Receipts, func(a, b state.Receipt) int {
				return cmp.Compare(string(a.UserID), string(b.UserID))
			})
		}
	}
}

func buildChatAvatarSpans(rows []chatRow) []core.ListSpan {
	if len(rows) == 0 {
		return nil
	}
	spans := make([]core.ListSpan, 0, len(rows)/2+1)
	for i, row := range rows {
		if row.Kind != chatRowMessage || row.GroupHead < 0 {
			continue
		}
		if n := len(spans); n > 0 && spans[n-1].Start == row.GroupHead {
			spans[n-1].End = i
			continue
		}
		spans = append(spans, core.ListSpan{Start: row.GroupHead, End: i})
	}
	return spans
}

// loadedReplyTargets indexes raw by event ID when some message in it is a reply.
func loadedReplyTargets(raw []*state.Message) map[id.EventID]*state.Message {
	if !slices.ContainsFunc(raw, func(m *state.Message) bool { return m != nil && m.ReplyTo != nil }) {
		return nil
	}
	byID := make(map[id.EventID]*state.Message, len(raw))
	for _, m := range raw {
		if m != nil && m.EventID != "" {
			byID[m.EventID] = m
		}
	}
	return byID
}

// chatDayMark is where a day divider goes: before raw index Raw, for the
// local day starting at Unix seconds Day.
type chatDayMark struct {
	Raw int
	Day int64
}

// dayDividerMarks lists, in raw order, the first event of each new local day
// that has at least one user message: a day of only room updates gets no
// divider, so dividers never stand alone above status noise. The window's
// first day gets none, since nothing above it needs separating. It converts a
// timestamp to a local date only when it leaves the current day, so a window
// costs one comparison per event and one date lookup per day.
func dayDividerMarks(src chatTimelineSource) []chatDayMark {
	loc := src.Loc
	if loc == nil {
		loc = time.Local
	}
	var out []chatDayMark
	var dayStart, dayEnd time.Time
	start := -1
	seenDay, hasUser := false, false
	flush := func() {
		if start >= 0 && hasUser && seenDay {
			out = append(out, chatDayMark{Raw: start, Day: dayStart.Unix()})
		}
	}
	for i, msg := range src.Raw {
		if msg == nil || msg.Timestamp.IsZero() {
			continue
		}
		ts := msg.Timestamp
		if start < 0 || ts.Before(dayStart) || !ts.Before(dayEnd) {
			flush()
			seenDay = start >= 0
			y, mo, d := ts.In(loc).Date()
			dayStart = time.Date(y, mo, d, 0, 0, 0, 0, loc)
			dayEnd = dayStart.AddDate(0, 0, 1)
			start, hasUser = i, false
		}
		if !msg.IsStatus {
			hasUser = true
		}
	}
	flush()
	return out
}

// unreadDividerRawIndex returns the index of the first raw message below
// src's unread divider, or -1 when the divider falls outside the window or
// has nothing below it.
func unreadDividerRawIndex(src chatTimelineSource) int {
	d, raw := src.UnreadDivider, src.Raw
	after := -1
	if d.AfterID != "" {
		after = state.MessageIndexInSlice(raw, d.AfterID)
	}
	if after < 0 {
		if d.AfterTS.IsZero() {
			return -1
		}
		for i, m := range raw {
			if m != nil && !m.IsPending && !m.Timestamp.After(d.AfterTS) {
				after = i
			}
		}
		// Every loaded message is newer: the divider sits above the window
		// unless the window already starts at the beginning of the room.
		if after < 0 && src.HasMoreOlder {
			return -1
		}
	}
	if after+1 >= len(raw) {
		return -1
	}
	return after + 1
}

// Len returns the number of compiled display rows.
func (m *chatTimelineModel) Len() int {
	if m == nil {
		return 0
	}
	return len(m.Rows)
}

func (m *chatTimelineModel) lastReadMessage(first, last int) *state.Message {
	for i := last; i >= first; i-- {
		if msg := m.Rows[i].ReadMsg; msg != nil {
			return msg
		}
	}
	return nil
}

// normalizeAnchorEventID strips any legacy persisted "status-group:" prefix so
// saved read positions from older builds still resolve to real Matrix events.
func normalizeAnchorEventID(evID id.EventID) id.EventID {
	s := string(evID)
	if strings.HasPrefix(s, chatStatusGroupKeyPrefix) {
		return id.EventID(strings.TrimPrefix(s, chatStatusGroupKeyPrefix))
	}
	if strings.HasPrefix(s, chatStatusKeyPrefix) {
		return id.EventID(strings.TrimPrefix(s, chatStatusKeyPrefix))
	}
	return evID
}

// IndexByEventID returns the display row index containing eventID (including
// events collapsed inside a status group and legacy "status-group:" IDs), or -1.
func (m *chatTimelineModel) IndexByEventID(eventID id.EventID) int {
	if m == nil || eventID == "" {
		return -1
	}
	if idx, ok := m.EventToRow[eventID]; ok {
		return idx
	}
	if norm := normalizeAnchorEventID(eventID); norm != eventID {
		if idx, ok := m.EventToRow[norm]; ok {
			return idx
		}
	}
	return -1
}

func cloneSnapshotField[T any](src *T) *T {
	if src == nil {
		return nil
	}
	return new(*src)
}

// Some store writers update messages and reactions in place. Detach changed
// rows under the read lock and share unchanged snapshots across revisions.
func snapshotMessagesLocked(messages []*state.Message, prev *chatTimelineModel) []*state.Message {
	out := slices.Clone(messages)
	for i, msg := range messages {
		if msg == nil {
			continue
		}
		var old *state.Message
		if prev != nil {
			if i < len(prev.Source.Raw) && prev.Source.Raw[i] != nil && prev.Source.Raw[i].EventID == msg.EventID {
				old = prev.Source.Raw[i]
			} else if row := prev.IndexByEventID(msg.EventID); row >= 0 {
				old = prev.Rows[row].Msg
			}
		}
		if messageSnapshotsEqual(old, msg) {
			out[i] = old
		} else {
			out[i] = cloneMessageSnapshot(msg)
		}
	}
	return out
}

func cloneMessageSnapshot(src *state.Message) *state.Message {
	if src == nil {
		return nil
	}
	cp := *src
	cp.MediaAnimated = cloneSnapshotField(src.MediaAnimated)
	cp.Location = cloneSnapshotField(src.Location)
	cp.LinkPreview = cloneSnapshotField(src.LinkPreview)
	cp.ServerNotice = cloneSnapshotField(src.ServerNotice)
	cp.ReplyTo = cloneSnapshotField(src.ReplyTo)
	if len(src.Reactions) > 0 {
		cp.Reactions = slices.Clone(src.Reactions)
	} else {
		cp.Reactions = nil
	}
	if len(src.Receipts) > 0 {
		cp.Receipts = slices.Clone(src.Receipts)
	} else {
		cp.Receipts = nil
	}
	return &cp
}

func snapshotChatRow(r chatRow) chatRowSnapshot {
	snap := chatRowSnapshot{
		Key:         r.Key,
		Kind:        r.Kind,
		Compact:     r.Compact,
		CompactNext: r.CompactNext,
		PrevEventID: r.PrevEventID,
		NextEventID: r.NextEventID,
		Day:         dayDividerUnix(r),
	}
	if r.Thread != nil {
		sum := *r.Thread
		snap.Thread = &sum
		snap.ThreadUnread = r.ThreadUnread
	}
	if r.Msg != nil {
		snap.Msg = cloneMessageSnapshot(r.Msg)
		if r.Reply != nil {
			reply := *r.Reply
			snap.Msg.ReplyTo = &reply
		}
		if r.HasReceipts {
			if len(r.Receipts) > 0 {
				snap.Msg.Receipts = slices.Clone(r.Receipts)
			} else {
				snap.Msg.Receipts = nil
			}
		}
	}
	if len(r.StatusItems) > 0 {
		snap.StatusItems = make([]*state.Message, len(r.StatusItems))
		for i, it := range r.StatusItems {
			snap.StatusItems[i] = cloneMessageSnapshot(it)
		}
	}
	return snap
}

func snapshotChatHead(r chatRow) chatHeadSnapshot {
	h := chatHeadSnapshot{HeadKey: r.Key}
	if m := r.Msg; m != nil {
		h.RoomID = m.RoomID
		h.Sender = m.Sender
		meta := m.DisplayAccount()
		h.Abbr = meta.Abbr()
		h.AvatarMXC = meta.Avatar()
		h.ColorIdx = meta.ColorIndex()
		h.ProfileBadge = perMessageProfileOverridden(m)
		if h.ProfileBadge {
			h.AccountAbbr = m.Abbr()
			h.AccountAvatarMXC = m.Avatar()
			h.AccountColorIdx = m.ColorIndex()
		}
	} else {
		h.Abbr = "?"
	}
	return h
}

func snapshotFieldEqual[T comparable](a, b *T) bool {
	return a == b || a != nil && b != nil && *a == *b
}

func messageSnapshotsEqual(a, b *state.Message) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	if a.EventID != b.EventID ||
		a.RowID != b.RowID ||
		a.TimelinePos != b.TimelinePos ||
		a.TransactionID != b.TransactionID ||
		a.RoomID != b.RoomID ||
		a.Sender != b.Sender ||
		a.SenderName != b.SenderName ||
		a.SenderAbbr != b.SenderAbbr ||
		a.SenderAvatarMXC != b.SenderAvatarMXC ||
		a.SenderColorIdx != b.SenderColorIdx ||
		!snapshotFieldEqual(a.PerMessageProfile, b.PerMessageProfile) ||
		!a.Timestamp.Equal(b.Timestamp) ||
		a.SenderTrustWarning != b.SenderTrustWarning || a.KeySharedBy != b.KeySharedBy ||
		a.Body != b.Body ||
		a.FormattedBody != b.FormattedBody ||
		a.MsgType != b.MsgType ||
		!slices.Equal(a.Gallery, b.Gallery) ||
		a.MediaMXC != b.MediaMXC ||
		a.MediaMime != b.MediaMime ||
		a.MediaFilename != b.MediaFilename ||
		a.MediaWidth != b.MediaWidth ||
		a.MediaHeight != b.MediaHeight ||
		a.MediaSize != b.MediaSize ||
		a.MediaFile != b.MediaFile ||
		!snapshotFieldEqual(a.MediaAnimated, b.MediaAnimated) ||
		!snapshotFieldEqual(a.Location, b.Location) ||
		!snapshotFieldEqual(a.LinkPreview, b.LinkPreview) ||
		!snapshotFieldEqual(a.ServerNotice, b.ServerNotice) ||
		a.MediaThumbMXC != b.MediaThumbMXC ||
		a.MediaThumbFile != b.MediaThumbFile ||
		a.MediaThumbMime != b.MediaThumbMime ||
		a.MediaDuration != b.MediaDuration ||
		a.IsVoice != b.IsVoice ||
		!slices.Equal(a.MediaWaveform, b.MediaWaveform) ||
		a.IsSticker != b.IsSticker ||
		a.IsEdited != b.IsEdited ||
		!a.EditedAt.Equal(b.EditedAt) ||
		a.IsIgnored != b.IsIgnored ||
		a.IsRedacted != b.IsRedacted ||
		a.RedactedBySender != b.RedactedBySender ||
		a.RedactedByName != b.RedactedByName ||
		a.RedactedReason != b.RedactedReason ||
		a.UnsupportedType != b.UnsupportedType ||
		a.Unrenderable != b.Unrenderable ||
		a.Poll != b.Poll ||
		a.IsPending != b.IsPending ||
		a.SendError != b.SendError ||
		a.SendAborted != b.SendAborted ||
		a.DecryptionError != b.DecryptionError ||
		a.MegolmSessionID != b.MegolmSessionID ||
		a.IsStatus != b.IsStatus ||
		a.StatusKind != b.StatusKind ||
		a.StatusTarget != b.StatusTarget ||
		a.StatusTargetName != b.StatusTargetName ||
		a.StatusValue != b.StatusValue ||
		a.StatusPrevValue != b.StatusPrevValue ||
		a.StatusReason != b.StatusReason ||
		!a.ServerACLChange.Equal(b.ServerACLChange) ||
		!a.PowerLevelChange.Equal(b.PowerLevelChange) ||
		!a.PolicyRule.Equal(b.PolicyRule) {
		return false
	}
	if !snapshotFieldEqual(a.Forward, b.Forward) || !snapshotFieldEqual(a.ReplyTo, b.ReplyTo) {
		return false
	}
	if !slices.Equal(a.Reactions, b.Reactions) {
		return false
	}
	if !slices.Equal(a.Receipts, b.Receipts) {
		return false
	}
	return true
}

func chatRowSnapshotEqual(a, b chatRowSnapshot) bool {
	if a.Key != b.Key || a.Kind != b.Kind || a.Compact != b.Compact || a.CompactNext != b.CompactNext || a.PrevEventID != b.PrevEventID || a.NextEventID != b.NextEventID || a.Day != b.Day {
		return false
	}
	if (a.Thread == nil) != (b.Thread == nil) || (a.Thread != nil && *a.Thread != *b.Thread) || a.ThreadUnread != b.ThreadUnread {
		return false
	}
	if !messageSnapshotsEqual(a.Msg, b.Msg) {
		return false
	}
	if len(a.StatusItems) != len(b.StatusItems) {
		return false
	}
	for i := range a.StatusItems {
		if !messageSnapshotsEqual(a.StatusItems[i], b.StatusItems[i]) {
			return false
		}
	}
	return true
}

func chatRowTimestamp(r chatRow) time.Time {
	if r.Msg != nil {
		return r.Msg.Timestamp
	}
	if r.ReadMsg != nil {
		return r.ReadMsg.Timestamp
	}
	if len(r.StatusItems) > 0 && r.StatusItems[0] != nil {
		return r.StatusItems[0].Timestamp
	}
	return time.Time{}
}

// dayDividerUnix is a day divider row's local midnight in Unix seconds, read
// from its key so ordinary rows carry no extra field; 0 for other rows.
func dayDividerUnix(r chatRow) int64 {
	if r.Kind != chatRowDayDivider {
		return 0
	}
	v, _ := strconv.ParseInt(strings.TrimPrefix(r.Key, chatDayDividerKeyPrefix), 10, 64)
	return v
}
