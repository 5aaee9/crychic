// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/state"

	"crychic/internal/theme"
)

const roomPreviewTimeout = 15 * time.Second

// The preview belongs to one selection, never to the account store. Its
// identity also distinguishes late replies after reopening the same room.
type roomPreview struct {
	key     id.RoomID
	details *core.Signal[*matrix.RoomDetails]
	history *core.Signal[*previewHistory]
	join    *roomJoin
	cx      *core.Scope
	ctx     context.Context
	summary *scopedOp
}

type previewHistory struct {
	messages []*state.Message
	older    string
	loading  bool
	err      error
	rev      uint64
}

func (a *App) previewFor(rid id.RoomID) *roomPreview {
	if a.previewRoom == nil || rid == "" {
		return nil
	}
	p := a.previewRoom.Get()
	if p != nil && (p.key == rid || p.details.Get().ID == rid) {
		return p
	}
	return nil
}

func (a *App) isSelectedRoomPreview() bool {
	return a.selectedRoom != nil && a.previewFor(a.selectedRoom.Get()) != nil
}

func (a *App) isReadOnlyRoom(rid id.RoomID) bool {
	return a.previewFor(rid) != nil || a.isLeftRoom(rid)
}

func (a *App) isSelectedRoomReadOnly() bool {
	return a.isSelectedRoomPreview() || a.isSelectedRoomLeft()
}

func (a *App) setPreview(next *roomPreview) {
	if a.previewRoom == nil {
		return
	}
	if old := a.previewRoom.GetUntracked(); old != nil && old != next {
		old.cx.Dispose()
		if a.detailsRoom.GetUntracked() == old.key {
			a.detailsRoom.Set("")
		}
	}
	a.previewRoom.Set(next)
}

func (a *App) openUnjoinedTarget(cx *core.Scope, target string, via []string) {
	target = strings.TrimSpace(target)
	if ch, ok := a.store.FindSpaceChildRoom(target); ok {
		if len(ch.Via) == 0 {
			ch.Via = via
		}
		a.openUnjoinedRoom(cx, ch)
		return
	}
	ch := state.SpaceChildRoom{Name: target, Via: via}
	switch {
	case strings.HasPrefix(target, "!"):
		ch.ID = id.RoomID(target)
	case strings.HasPrefix(target, "#"):
		ch.CanonicalAlias = id.RoomAlias(target)
	default:
		return
	}
	a.startRoomPreview(ch, true)
}

func (a *App) openUnjoinedRoom(cx *core.Scope, ch state.SpaceChildRoom) {
	if ch.IsSpace {
		a.openUnjoinedRoomDetails(cx, ch)
		return
	}
	a.startRoomPreview(ch, false)
}

func (a *App) isKnownRoom(rid id.RoomID) bool {
	if rid == "" || a.store == nil {
		return false
	}
	var known bool
	a.store.WithRLock(func(st *state.Store) {
		known = st.TimelineRoomLocked(rid) != nil
	})
	return known
}

func (a *App) openKnownRoom(rid id.RoomID) bool {
	if rid == "" {
		return false
	}
	var known, invited bool
	a.store.WithRLock(func(st *state.Store) {
		known = st.TimelineRoomLocked(rid) != nil
		_, invited = st.Invites[rid]
	})
	switch {
	case known:
		a.openRoom(rid)
	case invited:
		a.navigateInvite(rid)
	default:
		return false
	}
	return true
}

func (a *App) showRoomPreview(key id.RoomID, d *matrix.RoomDetails, history *previewHistory) (*roomPreview, id.RoomID) {
	cx := newOpScope(a.chatRootScope())
	if cx == nil {
		return nil, ""
	}
	p := &roomPreview{
		key:     key,
		cx:      cx,
		summary: newScopedOp(cx),
		details: core.NewSignal(cx, d),
		history: core.NewSignal(cx, history),
		join:    newRoomJoin(cx),
	}
	// Membership and join callbacks also check the lifetime of this selection.
	cx.Run(func() { p.ctx = cx.Context() })
	prev := a.selectedRoom.GetUntracked()
	if a.previewFor(prev) != nil {
		prev = ""
	}
	a.showRoom(key, p)
	return p, prev
}

func (a *App) startRoomPreview(ch state.SpaceChildRoom, resolve bool) {
	d := roomDetailsFromSpaceChild(ch)
	if d.JoinTarget == "" || a.openKnownRoom(d.ID) {
		return
	}
	key := d.ID
	if key == "" {
		key = id.RoomID(d.JoinTarget)
	}
	if p := a.previewFor(key); p != nil {
		a.showRoom(p.key, p)
		return
	}
	p, prev := a.showRoomPreview(key, d, &previewHistory{})
	if p == nil {
		return
	}
	if resolve {
		a.resolvePreview(p, prev)
		return
	}
	a.loadUnjoinedMembership(p.summary, key, d)
	a.loadPreviewPage(p)
}

// Resolve aliases and room types before requesting history. A missing summary
// endpoint need not prevent a direct room-ID preview.
func (a *App) resolvePreview(p *roomPreview, prev id.RoomID) {
	if p == nil || p.cx.Disposed() {
		return
	}
	get := a.roomSummaryFunc()
	d := p.details.GetUntracked()
	preloaded := len(p.history.GetUntracked().messages) > 0
	if get == nil {
		if !preloaded {
			a.loadPreviewPage(p)
		}
		return
	}
	if !preloaded {
		p.history.Set(&previewHistory{loading: true})
	}
	current := a.sameMatrix(a.matrix)
	target, via := d.JoinTarget, d.JoinVia
	startScopedOp(p.summary, roomPreviewTimeout, func(ctx context.Context) (*state.SpaceChildRoom, error) {
		return get(ctx, target, via)
	}, func(ch *state.SpaceChildRoom, err error) {
		if !current() {
			return
		}
		hasMessages := len(p.history.GetUntracked().messages) > 0
		if p.details.GetUntracked() != d {
			// A membership request finished before the summary.
			if !hasMessages {
				p.history.Set(&previewHistory{})
				a.loadPreviewPage(p)
			}
			return
		}
		if err != nil || ch == nil || ch.ID == "" {
			if d.ID == "" && !hasMessages {
				if matrix.IsForbidden(err) {
					err = matrix.ErrHistoryPreviewDenied
				} else if err == nil {
					err = mxerr.ErrNotLoggedIn
				}
				p.history.Set(&previewHistory{err: err})
				return
			}
		} else {
			if len(ch.Via) == 0 {
				ch.Via = slices.Clone(via)
			}
			canNavigate := a.selectedInvite.GetUntracked() == "" && a.roomOpen.targetUntracked() == ""
			if ch.IsSpace {
				if !canNavigate {
					if !hasMessages {
						p.history.Set(&previewHistory{err: matrix.ErrHistoryPreviewDenied})
					}
					return
				}
				if prev != "" {
					a.selectRoom(prev)
				} else {
					a.deselectRoom()
				}
				a.openUnjoinedRoomDetails(a.chatRootScope(), *ch)
				return
			}
			if canNavigate && a.openKnownRoom(ch.ID) {
				return
			}
			next := roomDetailsFromSpaceChild(*ch)
			next.JoinTarget = target
			p.details.Set(next)
		}
		if !hasMessages {
			p.history.Set(&previewHistory{})
			a.loadPreviewPage(p)
		}
	})
}

func (a *App) eventContextPreviewFunc() func(context.Context, id.RoomID, id.EventID) (*matrix.HistoryPreview, error) {
	if a.eventContextPreviewFn != nil {
		return a.eventContextPreviewFn
	}
	if a.matrix != nil {
		return a.matrix.PreviewRoomEventContext
	}
	return nil
}

// jumpToForwardMessage navigates to a forward's original message. For rooms the
// user is in (or already previewing), it jumps directly. For unjoined rooms, it
// probes /context first: if the room is world-readable and the event is visible,
// it opens a room preview located at that event (with Join at the bottom);
// otherwise it stays in the current chat and notifies the user.
func (a *App) jumpToForwardMessage(roomID id.RoomID, roomName string, via []string, eventID, fromEventID id.EventID) {
	if roomID == "" || eventID == "" {
		return
	}
	if a.isKnownRoom(roomID) || a.previewFor(roomID) != nil {
		a.jumpToMessageFrom(roomID, eventID, fromEventID)
		return
	}
	cx := a.chatRootScope()
	v := a.chatView
	if cx == nil || cx.Disposed() || v == nil {
		return
	}
	fetch := a.eventContextPreviewFunc()
	if fetch == nil {
		a.showToast(locales.ChatOrigMsgCannotView(cx))
		return
	}
	// A new jump or room reset supersedes the probe even before it opens a preview.
	owner := newOpScope(cx)
	if owner == nil {
		return
	}
	current := a.sameMatrix(a.matrix)
	v.mu.Lock()
	v.cancelJumpLocked()
	v.jumpCancel = owner.Dispose
	v.mu.Unlock()
	v.syncJumpLoading()
	startScopedOp(newScopedOp(owner), roomPreviewTimeout, func(ctx context.Context) (*matrix.HistoryPreview, error) {
		return fetch(ctx, roomID, eventID)
	}, func(page *matrix.HistoryPreview, err error) {
		v.mu.Lock()
		v.jumpCancel = nil
		v.mu.Unlock()
		owner.Dispose()
		if !current() || a.selectedInvite.GetUntracked() != "" || a.roomOpen.targetUntracked() != "" {
			return
		}
		if err != nil || page == nil || state.MessageIndexInSlice(page.Messages, eventID) < 0 {
			a.showToast(locales.ChatOrigMsgCannotView(cx))
			return
		}
		a.openRoomPreviewAtEvent(roomID, roomName, via, page, eventID)
	})
}

func (a *App) openRoomPreviewAtEvent(roomID id.RoomID, roomName string, via []string, page *matrix.HistoryPreview, eventID id.EventID) {
	if a.openKnownRoom(roomID) {
		a.jumpToMessage(roomID, eventID)
		return
	}
	ch := state.SpaceChildRoom{
		ID:                 roomID,
		Name:               roomName,
		Via:                via,
		WorldReadable:      true,
		WorldReadableKnown: true,
	}
	if existing, ok := a.store.FindSpaceChildRoom(string(roomID)); ok {
		ch = existing
		if len(ch.Via) == 0 {
			ch.Via = via
		}
		if ch.Name == "" {
			ch.Name = roomName
		}
		ch.WorldReadable = true
		ch.WorldReadableKnown = true
	}
	d := roomDetailsFromSpaceChild(ch)
	key := d.ID
	if key == "" {
		key = roomID
	}
	p, prev := a.showRoomPreview(key, d, &previewHistory{
		messages: page.Messages,
		older:    page.Older,
		rev:      1,
	})
	if p == nil {
		return
	}
	a.chatView.JumpToMessage(key, eventID)
	a.resolvePreview(p, prev)
}

// prependHistoryOldestFirst prepends page (oldest first) ahead of existing
// (oldest first), skipping messages already listed.
func prependHistoryOldestFirst(existing, page []*state.Message) []*state.Message {
	seen := make(map[id.EventID]struct{}, len(existing)+len(page))
	for _, m := range existing {
		if m != nil {
			seen[m.EventID] = struct{}{}
		}
	}
	out := make([]*state.Message, 0, len(existing)+len(page))
	for _, m := range page {
		if m == nil {
			continue
		}
		if _, dup := seen[m.EventID]; dup {
			continue
		}
		seen[m.EventID] = struct{}{}
		out = append(out, m)
	}
	return append(out, existing...)
}

func (a *App) historyPreviewFunc() func(context.Context, id.RoomID, string) (*matrix.HistoryPreview, error) {
	if a.historyPreviewFn != nil {
		return a.historyPreviewFn
	}
	if a.matrix != nil {
		return a.matrix.PreviewRoomHistory
	}
	return nil
}

func (a *App) loadPreviewPage(p *roomPreview) {
	if p == nil || p.cx.Disposed() {
		return
	}
	h := p.history.GetUntracked()
	if h.loading {
		return
	}
	d := p.details.GetUntracked()
	if !matrix.HistoryPreviewAllowed(d.WorldReadable, d.WorldReadableKnown) {
		next := *h
		next.err = matrix.ErrHistoryPreviewDenied
		p.history.Set(&next)
		return
	}
	fetch := a.historyPreviewFunc()
	if fetch == nil || d.ID == "" {
		next := *h
		next.err = mxerr.ErrNotLoggedIn
		p.history.Set(&next)
		return
	}
	next := *h
	next.loading = true
	next.err = nil
	p.history.Set(&next)
	rid, from := d.ID, h.older
	runScopedOpResult(p.cx, scopedOpResultOptions[*matrix.HistoryPreview]{
		Timeout:         roomPreviewTimeout,
		CancelOnDispose: true,
		Guard:           a.sameMatrix(a.matrix),
		Work: func(ctx context.Context) (*matrix.HistoryPreview, error) {
			return fetch(ctx, rid, from)
		},
		OnDone: func(page *matrix.HistoryPreview, err error) {
			result := *h
			result.err = err
			if err == nil {
				result.older = ""
				if page != nil {
					result.messages = prependHistoryOldestFirst(h.messages, page.Messages)
					if page.Older != h.older {
						result.older = page.Older
					}
				}
				result.rev++
				// A filtered or overlapping page can advance the cursor without
				// changing the first row used by chatView's load trigger.
				if result.older != "" {
					a.chatView.RearmLoadMoreAtStart(p.key)
				}
			}
			p.history.Set(&result)
		},
	})
}

func (a *App) previewTimelineStatus(cx *core.Scope) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		p := a.previewFor(a.selectedRoom.Get())
		if p == nil {
			return nil
		}
		h := p.history.Get()
		blank := func() string { return "" }
		switch {
		case errors.Is(h.err, matrix.ErrHistoryPreviewDenied):
			return a.adwStatusPageFunc(cx, lucide.Lock, func() string { return locales.PreviewHistoryMembersOnly(cx) }, blank)
		case h.err != nil:
			return core.View{Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: uiPt(12)}, Children: []core.Node{
				core.Text{ContentFunc: func() string { return locales.PreviewHistoryLoadFailed(cx) }, Style: core.Style{FontSize: uiPt(18), FontWeight: core.FontWeightBold, Color: theme.ColorText}},
				a.adwCompactButton(cx, func() string { return locales.CommonRetry(cx) }, adwButtonRegular, func() {
					if p.details.GetUntracked().ID == "" {
						a.resolvePreview(p, "")
					} else {
						a.loadPreviewPage(p)
					}
				}),
			}}
		case h.loading || h.older != "":
			return core.View{
				Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
				Children: []core.Node{
					a.floatingLoadingCard(cx, func() string { return locales.PreviewHistoryLoading(cx) }, "preview-history-loading", nil, nil),
				},
			}
		default:
			return a.adwStatusPageFunc(cx, lucide.MessageCircle, func() string { return locales.PreviewHistoryEmpty(cx) }, blank)
		}
	})
}

func (a *App) previewRoomBanner(cx *core.Scope) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		p := a.previewRoom.Get()
		if p == nil {
			return nil
		}
		return core.View{TestID: "preview-room-banner", Style: core.Style{FlexShrink: core.NoShrink, Gap: uiPt(8), Padding: edgesXY(uiPt(16), uiPt(12)), Background: theme.ColorFill, Borders: core.Edges{Top: 1}, BorderColor: theme.ColorHairline}, Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: uiPt(10)}, Children: []core.Node{
				core.Text{ContentFunc: func() string { return locales.PreviewBannerNotJoined(cx) }, Style: core.Style{FlexGrow: 1, FontSize: uiPt(13.5), Color: theme.ColorText}},
				a.roomJoinButton(cx, p.join, p.details.Get),
			}},
			core.Show{When: func() bool { return p.join.knockMode(p.details.Get()) }, Then: func(cx *core.Scope) core.Node { return a.knockEntry(cx, p.join, p.details.Get) }},
		}}
	})
}
