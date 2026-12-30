// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"context"
	"crychic/internal/locales"
	"crychic/internal/mxrich"
	"crychic/internal/state"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/mobile"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

// Message row geometry shared by the row and the sticky avatar layer, which
// places each group's avatar over the row gutter.
const (
	messageRowPadLeft      = core.Points(20)
	messageRowPadTop       = core.Points(4)
	messageRowPadBottom    = core.Points(2)
	messageAvatarSize      = core.Points(36)
	messageAvatarMarginTop = core.Points(2)
)

// messageRowHeadSpacing splits a group's configured top spacing into outer
// margin (outside the row's hover/selection highlight) and balanced inner top
// padding inside the head row.
func messageRowHeadSpacing(gap core.Points) (marginTop, padTop core.Points) {
	if gap < 0 {
		gap = 0
	}
	padTop = min(uiPt(messageRowPadTop), gap)
	marginTop = gap - padTop
	return marginTop, padTop
}

type memberPowerIndex struct {
	rev    uint64
	levels map[id.UserID]int
}

// Only the UI's sender-power memos access this cache. Published indexes are immutable.
type memberPowerCache struct {
	store *state.Store
	rooms map[id.RoomID]*memberPowerIndex
}

// The caller holds st's read lock so members and their revision agree.
func (cache *memberPowerCache) room(st *state.Store, roomID id.RoomID) *memberPowerIndex {
	if cache.store != st {
		cache.store = st
		cache.rooms = make(map[id.RoomID]*memberPowerIndex)
	}
	if room := st.TimelineRoomLocked(roomID); room == nil || room.DMUserID != "" {
		delete(cache.rooms, roomID)
		return nil
	}
	rev := st.MembersRev[roomID]
	if index := cache.rooms[roomID]; index != nil && index.rev == rev {
		return index
	}
	levels := make(map[id.UserID]int)
	for _, member := range st.Members[roomID] {
		if member.PowerLevel != 0 {
			levels[member.UserID] = member.PowerLevel
		}
	}
	index := &memberPowerIndex{rev: rev, levels: levels}
	cache.rooms[roomID] = index
	return index
}

var rowMemberPowers = core.NewKey[func(id.RoomID) *memberPowerIndex]("rowMemberPowers", nil)

func (a *App) rowSenderPowerLevel(cx *core.Scope, msgAt func() *state.Message) *core.Memo[int] {
	powers := rowMemberPowers.Use(cx)
	if powers == nil {
		// Share one subscription across the timeline and thread, independent of
		// which recycled cell first needed the index. Exports can show other rooms.
		a.rootCx.Run(func() {
			var cache memberPowerCache
			read := func(roomID id.RoomID) *memberPowerIndex {
				a.observeRoomList() // DM status can change independently of the members.
				return readActiveTimeline(a, func(st *state.Store) *memberPowerIndex {
					return cache.room(st, roomID)
				})
			}
			active := core.NewMemo(a.rootCx, func() *memberPowerIndex { return read(a.selectedRoom.Get()) })
			powers = func(roomID id.RoomID) *memberPowerIndex {
				if roomID == a.selectedRoom.Get() {
					return active.Get()
				}
				return read(roomID)
			}
			rowMemberPowers.Provide(a.rootCx, powers)
		})
	}
	return core.NewMemo(cx, func() int {
		m := msgAt()
		if m == nil || m.RoomID == "" || m.Sender == "" {
			return 0
		}
		if index := powers(m.RoomID); index != nil {
			return index.levels[m.Sender]
		}
		return 0
	})
}

func (a *App) selfUserID() id.UserID {
	return a.ownUserID()
}

func loggedInUserIDLocked(st *state.Store) id.UserID {
	if !st.Account.LoggedIn {
		return ""
	}
	return st.Account.UserID
}

func (a *App) canEditMessage(m *state.Message) bool {
	if m != nil && !a.canComposeIn(m.RoomID) {
		return false
	}
	return messageEditableBy(m, a.selfUserID())
}

func messageEditableBy(m *state.Message, uid id.UserID) bool {
	if m == nil || m.IsStatus || !m.AcceptsEdits() || m.IsPending || m.EventID == "" || m.DecryptionError != "" || m.IsSticker {
		return false
	}
	if uid == "" || m.Sender != uid {
		return false
	}
	if isLocationMessage(m) {
		return false
	}
	if _, ok := mediaCaptionOf(m); ok {
		return true
	}
	if isMediaMessageType(m.MsgType) {
		return false
	}
	return true
}

// lastEditableMessage returns a copy of the newest loaded message in roomID's
// main timeline, or in its open thread at thread, that the user can edit.
func (a *App) lastEditableMessage(roomID id.RoomID, thread id.EventID) *state.Message {
	var found *state.Message
	a.store.WithRLock(func(st *state.Store) {
		uid := st.Account.UserID
		tl := st.Timelines[roomID]
		if thread != "" {
			tl = nil
			if tt := st.ThreadTimelines[roomID]; tt != nil && tt.RootID == thread {
				tl = tt.Messages
			}
		}
		for i := len(tl) - 1; i >= 0; i-- {
			if messageEditableBy(tl[i], uid) {
				cp := *tl[i]
				found = &cp
				return
			}
		}
	})
	return found
}

func (a *App) canDeleteMessage(m *state.Message) bool {
	if m == nil || m.IsIgnored || m.IsRedacted || m.IsPending || m.EventID == "" || a.isReadOnlyRoom(m.RoomID) {
		return false
	}
	uid := a.selfUserID()
	if uid != "" && m.Sender == uid {
		return true
	}
	return a.matrix != nil && a.matrix.CanRedactMessage(context.Background(), m.RoomID, m.Sender)
}

func (a *App) startReplyToMessage(cs *composerState, m *state.Message) {
	if m == nil || m.IsIgnored {
		return
	}
	snippet := ""
	switch {
	case m.IsRedacted:
	case m.Location != nil:
		snippet = state.PreviewPlainText(m.Location.Description, "")
	default:
		snippet = formatRoomSubtitle(state.PreviewPlainText(m.Body, m.FormattedBody))
		if runes := []rune(snippet); len(runes) > 80 {
			snippet = string(runes[:80]) + "…"
		}
	}
	cs.editing.Set(nil)
	unsupportedType := m.UnsupportedType
	if m.IsRedacted {
		unsupportedType = ""
	}
	unrenderable := m.Unrenderable && !m.IsRedacted
	formattedBody := ""
	if !m.IsRedacted && m.Location == nil && unsupportedType == "" && !unrenderable {
		formattedBody = strings.TrimSpace(event.TrimReplyFallbackHTML(m.FormattedBody))
	}
	thumbs, thumbCount := state.PreviewThumbsFromMessage(m)
	previewURL := ""
	if thumbCount == 0 && !m.IsRedacted && unsupportedType == "" && !unrenderable {
		previewURL = m.PreviewURL
	}
	cs.replyTo.Set(&state.ReplyRef{
		EventID:         m.EventID,
		Sender:          m.Sender,
		SenderName:      m.SenderName,
		SenderAbbr:      m.SenderAbbr,
		SenderAvatarMXC: m.SenderAvatarMXC,
		Snippet:         snippet,
		FormattedBody:   formattedBody,
		PreviewURL:      previewURL,
		Thumbs:          thumbs,
		ThumbCount:      thumbCount,
		MsgType:         m.MsgType,
		IsSticker:       m.IsSticker,
		IsRedacted:      m.IsRedacted,
		UnsupportedType: unsupportedType,
		Unrenderable:    unrenderable,
		ColorIndex:      m.ColorIndex(),
		Resolved:        true,
	})
}

func (a *App) startEditMessage(cs *composerState, m *state.Message) {
	if !a.canEditMessage(m) {
		return
	}
	body, isMediaCaption := mediaCaptionOf(m)
	origFormatted := ""
	if !isMediaCaption {
		body = m.Body
		origFormatted = strings.TrimSpace(event.TrimReplyFallbackHTML(m.FormattedBody))
	} else if strings.TrimSpace(body) != "" {
		origFormatted = strings.TrimSpace(event.TrimReplyFallbackHTML(m.FormattedBody))
	}
	var origDraft mxrich.Draft
	if !isMediaCaption || strings.TrimSpace(body) != "" {
		if doc, err := mxrich.DecodeMatrix(mxrich.MessageSchema(), body, origFormatted); err == nil && doc != nil {
			origDraft = mxrich.RichDraft(doc)
		} else {
			origDraft = mxrich.MarkdownDraft(body)
		}
	}
	mediaName := ""
	if isMediaCaption {
		if state.IsGalleryType(m.MsgType) {
			if len(m.Gallery) > 0 {
				mediaName = cmp.Or(m.Gallery[0].Filename, m.Gallery[0].Body)
			}
		} else {
			mediaName = cmp.Or(m.MediaFilename, m.Body)
		}
	}
	cs.replyTo.Set(nil)
	cs.clearDraftTranslation()
	thumbs, thumbCount := state.PreviewThumbsFromMessage(m)
	previewURL := ""
	if thumbCount == 0 {
		previewURL = m.PreviewURL
	}
	cs.editOrigDraft = origDraft
	cs.editing.Set(&state.EditRef{
		EventID:           m.EventID,
		RoomID:            m.RoomID,
		OrigBody:          body,
		OrigFormattedBody: origFormatted,
		PreviewURL:        previewURL,
		Thumbs:            thumbs,
		ThumbCount:        thumbCount,
		MediaName:         mediaName,
		IsMediaCaption:    isMediaCaption,
	})
	cs.setDraft(origDraft)
}

// composerForMessage is the composer that replies to or edits m: the thread
// composer for thread events, else the main one.
func (a *App) composerForMessage(m *state.Message) *composerState {
	if m != nil && m.ThreadRoot != "" {
		return a.threadComposer
	}
	return a.composer
}

func (a *App) startDeleteMessage(m *state.Message) {
	if !a.canDeleteMessage(m) {
		return
	}
	cp := *m
	a.openDeleteMessage(&cp)
}

// messageOp names one in-flight change to a message: a pin, a resend, or a
// reaction toggle keyed by its reaction key.
type messageOp struct {
	event id.EventID
	kind  string
}

func pinOp(evt id.EventID) messageOp                  { return messageOp{evt, "pin"} }
func editOp(evt id.EventID) messageOp                 { return messageOp{evt, "edit"} }
func resendOp(evt id.EventID) messageOp               { return messageOp{evt, "resend"} }
func rerequestKeyOp(evt id.EventID) messageOp         { return messageOp{evt, "rerequest-key"} }
func reactionOp(evt id.EventID, key string) messageOp { return messageOp{evt, "reaction:" + key} }

// beginMessageOp marks op running until the returned func runs, both on the UI thread.
func (a *App) beginMessageOp(op messageOp) func() {
	a.messageOps.Update(op, func(n int) int { return n + 1 })
	return func() { a.messageOps.Update(op, func(n int) int { return n - 1 }) }
}

func (a *App) messageOpRunning(op messageOp) bool {
	return a.messageOps.Get(op) > 0
}

func (a *App) rowReactions(cx *core.Scope, msgAt func() *state.Message) *core.Memo[[]state.Reaction] {
	return core.NewMemoFunc(cx, func() []state.Reaction {
		m := msgAt()
		if m == nil || m.IsIgnored {
			return nil
		}
		return a.withPendingReactions(m.EventID, m.Reactions)
	}, slices.Equal)
}

// withPendingReactions appends a placeholder for each reaction being added
// to evt that the server has not echoed yet, so its chip can spin.
func (a *App) withPendingReactions(evt id.EventID, reactions []state.Reaction) []state.Reaction {
	var pending []string
	for _, op := range a.messageOps.Keys() {
		key, ok := strings.CutPrefix(op.kind, "reaction:")
		if op.event == evt && ok && !slices.ContainsFunc(reactions, func(r state.Reaction) bool { return r.Key == key }) {
			pending = append(pending, key)
		}
	}
	if len(pending) == 0 {
		return reactions
	}
	slices.Sort(pending)
	out := slices.Clone(reactions)
	for _, key := range pending {
		out = append(out, state.Reaction{Key: key, Reacted: true})
	}
	return out
}

func (a *App) toggleMessageReaction(m *state.Message, key string) {
	if m == nil || m.IsIgnored || key == "" || a.isReadOnlyRoom(m.RoomID) {
		return
	}
	a.scopeMu.RLock()
	rootCx := a.rootCx
	a.scopeMu.RUnlock()
	if rootCx != nil {
		mobile.PlayHaptic(rootCx, mobile.HapticSelection)
	}
	if !messageHasOwnReaction(m, key) {
		a.recordRecentReaction(key)
		a.recordEmojiUse(key)
	}
	if a.matrix != nil {
		roomID, evtID := m.RoomID, m.EventID
		end := a.beginMessageOp(reactionOp(evtID, key))
		svc := a.matrix
		go func() {
			err := svc.ToggleReaction(context.Background(), roomID, evtID, key)
			a.postToRoot(func(rootCx *core.Scope) {
				end()
				if svc != a.matrix {
					return
				}
				if err != nil {
					a.showErrorToast(err, locales.MsgReactionUpdateFailed(rootCx, formatMatrixError(locales.For(rootCx), err)))
				}
			})
		}()
	}
}

func replyTargetLocked(st *state.Store, roomID id.RoomID, eventID id.EventID) *state.Message {
	if roomID == "" {
		return nil
	}
	if ft := st.FocusedTimelines[roomID]; ft != nil {
		if i := state.MessageIndexInSlice(ft.Messages, eventID); i >= 0 {
			return ft.Messages[i]
		}
	}
	if timeline := st.Timelines[roomID]; timeline != nil {
		if i := state.MessageIndexInSlice(timeline, eventID); i >= 0 {
			return timeline[i]
		}
	}
	return nil
}

func (a *App) composerReplyRef(roomID id.RoomID, ref *state.ReplyRef) *state.ReplyRef {
	if ref == nil || ref.EventID == "" {
		return ref
	}
	withActiveTimelineStore(a, func(st *state.Store) {
		if target := replyTargetLocked(st, roomID, ref.EventID); target != nil {
			ref = state.ReplyRefFromMessage(target)
		}
	})
	return ref
}

// resolveReplyTargetMessage resolves the replied-to message from the room's
// timeline when loaded, or synthesizes a lightweight fallback from ref.
// The second return value reports whether the full timeline message was found.
func (a *App) resolveReplyTargetMessage(roomID id.RoomID, ref *state.ReplyRef) (*state.Message, bool) {
	if ref == nil || ref.EventID == "" {
		return nil, false
	}
	var selected id.RoomID
	if a.selectedRoom != nil {
		selected = a.selectedRoom.Get()
	}
	if roomID == "" {
		roomID = selected
	}
	var found *state.Message
	lookup := func(st *state.Store) {
		found = cloneMessageSnapshot(replyTargetLocked(st, roomID, ref.EventID))
	}
	if roomID == selected {
		withActiveTimelineStore(a, lookup)
	} else {
		withStore(a, a.observeService, lookup)
	}
	if found != nil {
		return found, true
	}
	return &state.Message{
		EventID:         ref.EventID,
		IsIgnored:       ref.IsIgnored,
		RoomID:          roomID,
		Sender:          ref.Sender,
		SenderName:      ref.SenderName,
		SenderAbbr:      ref.SenderAbbr,
		SenderAvatarMXC: ref.SenderAvatarMXC,
		SenderColorIdx:  ref.ColorIndex,
		Body:            ref.Snippet,
		UnsupportedType: ref.UnsupportedType,
		Unrenderable:    ref.Unrenderable,
	}, false
}

// adwReplySnippetContextMenu wraps a reply snippet control with a message
// context menu bound to the replied-to message's context.
func (a *App) adwReplySnippetContextMenu(
	cx *core.Scope,
	style core.Style,
	onOpenChange func(bool, base.Reason),
	trigger core.Node,
	resolveTarget func() (*state.Message, bool),
	fromEventID func() id.EventID,
) core.Node {
	targetMsgAt := func() *state.Message {
		m, _ := resolveTarget()
		return m
	}
	return a.adwUnifiedMessageContextMenu(cx, style, onOpenChange, trigger, messageMenuTarget{
		Kind:             messageMenuReplySnippet,
		Message:          targetMsgAt,
		ReplyTargetFull:  func() bool { _, full := resolveTarget(); return full },
		ReplyFromEventID: fromEventID,
	})
}
