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

// roomTagsGroup lists every user tag in use with a switch for roomID, followed
// by an entry that adds a new tag to it.
func (a *App) roomTagsGroup(cx *core.Scope, roomID id.RoomID) core.Node {
	known := core.NewMemoFunc(cx, func() []event.RoomTag {
		a.observeRoomList()
		if a.store == nil {
			return nil
		}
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
	return core.Dynamic(func(cx *core.Scope) core.Node {
		tags := known.Get()
		rows := make([]core.Node, 0, len(tags)+1)
		for _, t := range tags {
			tag := t
			rows = append(rows, a.adwSwitchRowFunc(cx, tag.Name, nil,
				func() bool {
					return readRoom(a, roomID, func(r *state.Room) bool { return r.HasTag(tag) })
				}, nil,
				func(on bool) { a.setRoomTag(cx, roomID, tag, on) }))
		}
		rows = append(rows, a.adwEntryRowWithSuffixFunc(cx,
			func() string { return locales.DetailsNewTag(cx) }, nil, newTag, false, add,
			a.adwIconButtonFunc(cx, lucide.Plus, func() string { return locales.DetailsAddTag(cx) }, nil, add),
		))
		return a.adwPreferencesGroupFunc(cx, func() string { return locales.DetailsTags(cx) }, nil, rows...)
	})
}
