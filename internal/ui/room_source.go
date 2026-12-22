// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/matrix/sticky"
)

type roomSourceKind uint8

const (
	roomSourceServers roomSourceKind = iota + 1
	roomSourceState
	roomSourceSticky
)

// roomSourceTarget is the room and the list of it that developer mode shows.
type roomSourceTarget struct {
	RoomID id.RoomID
	Kind   roomSourceKind
}

func (a *App) openRoomSource(roomID id.RoomID, kind roomSourceKind) {
	a.roomSourceTarget.Set(&roomSourceTarget{RoomID: roomID, Kind: kind})
}

func (a *App) getRoomSource(ctx context.Context, svc *matrix.Service, roomID id.RoomID) (*matrix.RoomSource, error) {
	if a.getRoomSourceFn != nil {
		return a.getRoomSourceFn(ctx, roomID)
	}
	if svc == nil {
		return nil, mxerr.ErrClientUnavailable
	}
	return svc.GetRoomSource(ctx, roomID)
}

// roomSourceRows renders the developer rows of the room details dialog.
func (a *App) roomSourceRows(cx *core.Scope, roomID id.RoomID) core.Node {
	row := func(title func(*core.Scope) string, onPress func()) core.Node {
		return a.adwActionRowFunc(cx, func() string { return title(cx) }, nil,
			adwRowTrailingIcon(core.Icon{
				SVG: lucide.ChevronRight(),
				StyleFunc: func() core.Style {
					return core.Style{FontSize: uiPt(15), Color: a.roles().TextSecondary}
				},
			}),
			onPress,
		)
	}
	return a.adwPreferencesGroupFunc(cx, nil, nil,
		row(locales.DetailsServers, func() { a.openRoomSource(roomID, roomSourceServers) }),
		row(locales.DetailsRoomState, func() { a.openRoomSource(roomID, roomSourceState) }),
		row(locales.DetailsRoomAccountData, func() { a.openRoomAccountDataSource(roomID) }),
		row(locales.DetailsStickyEvents, func() { a.openRoomSource(roomID, roomSourceSticky) }),
	)
}

func (a *App) roomSourceItems(cx *core.Scope, target *roomSourceTarget, src *matrix.RoomSource) []sourceListItem {
	if target == nil || src == nil {
		return nil
	}
	var items []sourceListItem
	if target.Kind == roomSourceServers {
		for _, srv := range src.Servers {
			var facts []string
			if srv.Joined > 0 {
				facts = append(facts, locales.DetailsServerJoined(cx, srv.Joined))
			}
			if srv.Alias {
				facts = append(facts, locales.DetailsServerAlias(cx))
			}
			name := srv.Name
			items = append(items, sourceListItem{
				Key:      name,
				Title:    name,
				Subtitle: strings.Join(facts, " · "),
				Open:     func() { a.openServerDetails(name) },
			})
		}
		return items
	}
	if target.Kind == roomSourceSticky {
		return a.stickySourceItems(cx, target.RoomID, src.Sticky)
	}
	// Memberships are counted rather than listed, in their sorted place.
	membersPending := src.Members > 0
	members := sourceListItem{Key: event.StateMember.Type, Title: event.StateMember.Type, Subtitle: locales.DetailsStateEvents(cx, src.Members)}
	for _, entry := range src.State {
		if membersPending && entry.Type > event.StateMember.Type {
			items = append(items, members)
			membersPending = false
		}
		eventID := entry.EventID
		items = append(items, sourceListItem{
			Key:      entry.Type + "\x00" + entry.StateKey,
			Title:    entry.Type,
			Subtitle: entry.StateKey,
			Open:     func() { a.openStateSource(target.RoomID, eventID) },
		})
	}
	if membersPending {
		items = append(items, members)
	}
	return items
}

// stickySourceItems lists sticky events oldest first. Each row tells who sent
// it, its sticky key, how long it stays sticky, and whether a newer event
// with the same sender, type and key has taken its place.
func (a *App) stickySourceItems(cx *core.Scope, roomID id.RoomID, evts []sticky.Event) []sourceListItem {
	current := sticky.Current(evts)
	now := a.now()
	items := make([]sourceListItem, 0, len(evts))
	for _, evt := range evts {
		facts := []string{string(evt.Sender)}
		if evt.StickyKey != "" {
			facts = append(facts, evt.StickyKey)
		}
		facts = append(facts, locales.DetailsStickyExpires(cx, stickyMinutesLeft(evt.ExpiresAt, now)))
		if evt.StickyKey != "" {
			key := sticky.MapKey{Sender: evt.Sender, Type: evt.Type, StickyKey: evt.StickyKey}
			if winner, ok := current[key]; ok && winner.EventID != evt.EventID {
				facts = append(facts, locales.DetailsStickyReplaced(cx))
			}
		}
		eventID := evt.EventID
		items = append(items, sourceListItem{
			Key:      string(eventID),
			Title:    evt.Type,
			Subtitle: strings.Join(facts, " · "),
			Open:     func() { a.openStateSource(roomID, eventID) },
		})
	}
	return items
}

// stickyMinutesLeft rounds the time left up to whole minutes, so an event
// that is still sticky never reads as zero.
func stickyMinutesLeft(expiresAt, now time.Time) int {
	return max(1, int(math.Ceil(expiresAt.Sub(now).Minutes())))
}

func (a *App) openStateSource(roomID id.RoomID, eventID id.EventID) {
	if a.matrix == nil {
		return
	}
	if src := a.matrix.GetMessageSource(context.Background(), roomID, eventID); src != nil {
		a.msgPropsData.Set(src)
	}
}

func (a *App) roomSourceDialog(cx *core.Scope) core.Node {
	return sourceListDialog(a, cx, sourceListDialogSpec[roomSourceTarget, matrix.RoomSource]{
		TestID: "room-source-list",
		Target: a.roomSourceTarget.Get,
		Title: func(target *roomSourceTarget) string {
			switch target.Kind {
			case roomSourceState:
				return locales.DetailsRoomState(cx)
			case roomSourceSticky:
				return locales.DetailsStickyEvents(cx)
			default:
				return locales.DetailsServers(cx)
			}
		},
		Close: func() { a.roomSourceTarget.Set(nil) },
		Loader: func(target *roomSourceTarget) func(context.Context) (*matrix.RoomSource, error) {
			svc := a.matrix
			return func(ctx context.Context) (*matrix.RoomSource, error) {
				return a.getRoomSource(ctx, svc, target.RoomID)
			}
		},
		Items: func(target *roomSourceTarget, src *matrix.RoomSource) []sourceListItem {
			return a.roomSourceItems(cx, target, src)
		},
		Empty: func(target *roomSourceTarget) string {
			if target.Kind == roomSourceSticky {
				return locales.DetailsStickyNone(cx)
			}
			return ""
		},
	})
}
