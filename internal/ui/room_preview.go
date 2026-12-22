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
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/state"
)

const roomPreviewTimeout = 15 * time.Second

// The preview belongs to one selection, never to the account store. Its
// identity also distinguishes late replies after reopening the same room.
type roomPreview struct {
	key     id.RoomID
	details *core.Signal[*matrix.RoomDetails]
	history *core.Signal[*previewHistory]
	join    *roomJoin
	ctx     context.Context
	cancel  context.CancelFunc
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
		old.cancel()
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
	cx := a.chatRootScope()
	ctx, cancel := context.WithCancel(context.Background())
	p := &roomPreview{
		key: key, ctx: ctx, cancel: cancel,
		details: core.NewSignal(cx, d),
		history: core.NewSignal(cx, &previewHistory{}),
		join:    newRoomJoin(cx),
	}
	prev := a.selectedRoom.GetUntracked()
	if a.previewFor(prev) != nil {
		prev = ""
	}
	a.showRoom(key, p)
	if resolve {
		a.resolvePreview(p, prev)
		return
	}
	if d.Membership == "" && matrix.JoinRuleAllowsKnock(d.JoinRule) {
		a.loadUnjoinedMembership(key, d.JoinTarget, d.JoinVia)
	}
	a.loadPreviewPage(p)
}

// Resolve aliases and room types before requesting history. A missing summary
// endpoint need not prevent a direct room-ID preview.
func (a *App) resolvePreview(p *roomPreview, prev id.RoomID) {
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
	go func() {
		ctx, cancel := context.WithTimeout(p.ctx, roomPreviewTimeout)
		defer cancel()
		ch, err := get(ctx, d.JoinTarget, d.JoinVia)
		a.postToRoot(func(cx *core.Scope) {
			if p.ctx.Err() != nil {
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
					ch.Via = slices.Clone(d.JoinVia)
				}
				canNavigate := a.selectedInvite.GetUntracked() == "" && a.pendingRoom.GetUntracked() == ""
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
					a.openUnjoinedRoomDetails(cx, *ch)
					return
				}
				if canNavigate && a.openKnownRoom(ch.ID) {
					return
				}
				next := roomDetailsFromSpaceChild(*ch)
				next.JoinTarget = d.JoinTarget
				p.details.Set(next)
			}
			if !hasMessages {
				p.history.Set(&previewHistory{})
				a.loadPreviewPage(p)
			}
		})
	}()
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
	fetch := a.eventContextPreviewFunc()
	if fetch == nil {
		a.showToast(locales.ChatOrigMsgCannotView(a.chatRootScope()))
		return
	}
	svc := a.matrix
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), roomPreviewTimeout)
		defer cancel()
		page, err := fetch(ctx, roomID, eventID)
		a.postToRoot(func(cx *core.Scope) {
			if a.matrix != svc {
				return
			}
			if err != nil || page == nil || state.MessageIndexInSlice(page.Messages, eventID) < 0 {
				a.showToast(locales.ChatOrigMsgCannotView(cx))
				return
			}
			a.openRoomPreviewAtEvent(roomID, roomName, via, page, eventID)
		})
	}()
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
	cx := a.chatRootScope()
	ctx, cancel := context.WithCancel(context.Background())
	p := &roomPreview{
		key:     key,
		ctx:     ctx,
		cancel:  cancel,
		details: core.NewSignal(cx, d),
		history: core.NewSignal(cx, &previewHistory{
			messages: page.Messages,
			older:    page.Older,
			rev:      1,
		}),
		join: newRoomJoin(cx),
	}
	prev := a.selectedRoom.GetUntracked()
	if a.previewFor(prev) != nil {
		prev = ""
	}
	a.showRoom(key, p)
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
	go func() {
		ctx, cancel := context.WithTimeout(p.ctx, roomPreviewTimeout)
		defer cancel()
		page, err := fetch(ctx, d.ID, h.older)
		a.postToRoot(func(*core.Scope) {
			if p.ctx.Err() != nil {
				return
			}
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
		})
	}()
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
				core.Text{ContentFunc: func() string { return locales.PreviewHistoryLoadFailed(cx) }, StyleFunc: func() core.Style {
					return core.Style{FontSize: uiPt(18), FontWeight: core.FontWeightBold, Color: a.roles().Text}
				}},
				a.adwCompactButton(cx, func() string { return locales.CommonRetry(cx) }, adwButtonRegular, func() {
					if p.details.GetUntracked().ID == "" {
						a.resolvePreview(p, "")
					} else {
						a.loadPreviewPage(p)
					}
				}),
			}}
		case h.loading || h.older != "":
			return core.View{Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: uiPt(10)}, Children: []core.Node{
				nsui.Spinner{Size: uiPt(24), LineWidth: uiPt(2.4), Tint: func() core.Color { return a.roles().Accent }},
				core.Text{ContentFunc: func() string { return locales.PreviewHistoryLoading(cx) }, StyleFunc: func() core.Style { return core.Style{FontSize: uiPt(13), Color: a.roles().TextMuted} }},
			}}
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
		return core.View{TestID: "preview-room-banner", StyleFunc: func() core.Style {
			r := a.roles()
			return core.Style{FlexShrink: core.NoShrink, Gap: uiPt(8), Padding: edgesXY(uiPt(16), uiPt(12)), Background: r.Fill, Borders: core.Edges{Top: 1}, BorderColor: r.Hairline}
		}, Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: uiPt(10)}, Children: []core.Node{
				core.Text{ContentFunc: func() string { return locales.PreviewBannerNotJoined(cx) }, StyleFunc: func() core.Style { return core.Style{FlexGrow: 1, FontSize: uiPt(13.5), Color: a.roles().Text} }},
				a.roomJoinButton(cx, p.join, p.details.Get),
			}},
			core.Show{When: func() bool { return p.join.knockMode(p.details.Get()) }, Then: func(cx *core.Scope) core.Node { return a.knockEntry(cx, p.join, p.details.Get) }},
		}}
	})
}
