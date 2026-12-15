// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

// roomUserTags returns the user-defined tags on roomID, sorted, and tracks
// the store revision.
func (a *App) roomUserTags(roomID id.RoomID) []event.RoomTag {
	_ = a.rev.Get()
	var tags []event.RoomTag
	a.store.WithRLock(func(st *state.Store) {
		if r := st.Rooms[roomID]; r != nil {
			for tag := range r.Tags {
				if tag.IsUserDefined() {
					tags = append(tags, tag)
				}
			}
		}
	})
	slices.Sort(tags)
	return tags
}

func roomTagNames(tags []event.RoomTag) string {
	names := make([]string, len(tags))
	for i, tag := range tags {
		names[i] = tag.Name()
	}
	return strings.Join(names, ", ")
}

func (a *App) setRoomTag(cx *core.Scope, roomID id.RoomID, tag event.RoomTag, on bool) {
	if a.matrix == nil {
		return
	}
	svc := a.matrix
	go func() {
		err := svc.SetRoomTag(context.Background(), roomID, tag, on)
		if err != nil {
			cx.Post(func() {
				a.showErrorToast(err, locales.RoomTagUpdateFailed(cx, formatMatrixError(locales.For(cx), err)))
			})
		}
	}()
}

// roomTagsPage lists every user tag in use with a switch for roomID, and an
// entry that adds a new tag to it.
func (a *App) roomTagsPage(cx *core.Scope, roomID id.RoomID) []core.Node {
	known := core.NewMemoFunc(cx, func() []event.RoomTag {
		_ = a.rev.Get()
		return a.store.UserTags()
	}, slices.Equal)
	newTag := core.NewSignal(cx, "")
	add := func() {
		name := newTag.Get()
		if strings.TrimSpace(name) == "" {
			return
		}
		tag, ok := matrix.UserRoomTag(name)
		if !ok {
			a.showToast(locales.DetailsTagTooLong(cx))
			return
		}
		newTag.Set("")
		a.setRoomTag(cx, roomID, tag, true)
	}
	return []core.Node{
		core.Show{
			When: func() bool { return len(known.Get()) > 0 },
			Then: func(cx *core.Scope) core.Node {
				return a.adwPreferencesGroupFunc(cx, nil, nil, core.Each(known.Get, func(tag event.RoomTag) event.RoomTag { return tag }, func(cx *core.Scope, item func() event.RoomTag, _ func() int) core.Node {
					tag := item()
					return a.adwSwitchRowFunc(cx, tag.Name, nil,
						func() bool { return slices.Contains(a.roomUserTags(roomID), tag) }, nil,
						func(on bool) { a.setRoomTag(cx, roomID, tag, on) })
				}))
			},
		},
		a.adwPreferencesGroupFunc(cx, nil, nil, a.adwEntryRowWithSuffixFunc(cx,
			func() string { return locales.DetailsNewTag(cx) }, nil, newTag, false, add,
			a.adwIconButtonFunc(cx, lucide.Plus, func() string { return locales.DetailsAddTag(cx) }, nil, add),
		)),
	}
}
