// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"slices"

	"crychic/internal/hicli/database"
	"crychic/internal/matrix/mxerr"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/msc"
	"crychic/internal/state"
)

const spaceOrderKey = "order"

// ErrSpaceNotTopLevel is returned when a reorder names a space that is not on
// the rail, or a position outside it.
var ErrSpaceNotTopLevel = errors.New("space is not a top-level space")

// spaceOrderPrefs holds the valid order each form of msc.SpaceOrder records
// for one space, by event type. The first form read that has one wins. A
// value is never changed in place, so a copy can be kept to undo a write.
type spaceOrderPrefs map[string]string

func (p spaceOrderPrefs) resolve() (string, bool) {
	for _, typ := range msc.SpaceOrder.Reads() {
		if order, ok := p[typ]; ok {
			return order, true
		}
	}
	return "", false
}

func (p spaceOrderPrefs) empty() bool { return len(p) == 0 }

// with returns p with typ's order set, or removed when ok is false.
func (p spaceOrderPrefs) with(typ, order string, ok bool) spaceOrderPrefs {
	out := maps.Clone(p)
	if out == nil {
		out = make(spaceOrderPrefs, 1)
	}
	if ok {
		out[typ] = order
	} else {
		delete(out, typ)
	}
	return out
}

// parseSpaceOrder reads "order". A missing event, an empty object, or an
// order that is not a valid string all mean no order.
func parseSpaceOrder(raw []byte) (string, bool) {
	var obj map[string]jsontext.Value
	if len(raw) == 0 || json.Unmarshal(raw, &obj) != nil {
		return "", false
	}
	rawOrder, ok := obj[spaceOrderKey]
	if !ok {
		return "", false
	}
	var order string
	if json.Unmarshal(rawOrder, &order) != nil || !state.IsValidSpaceOrder(order) {
		return "", false
	}
	return order, true
}

// buildSpaceOrder sets "order", keeping every other field of the existing content.
func buildSpaceOrder(existing []byte, order string) map[string]jsontext.Value {
	content := make(map[string]jsontext.Value)
	if len(existing) > 0 {
		if err := json.Unmarshal(existing, &content); err != nil || content == nil {
			content = make(map[string]jsontext.Value)
		}
	}
	raw, _ := json.Marshal(order)
	content[spaceOrderKey] = raw
	return content
}

// applySpaceOrderLocked takes a room's space orders from a sync batch. The
// prefs outlive the room's entry so an order synced before the room itself
// still applies once it arrives. The caller holds the store lock, which
// guards s.spaceOrders.
func (s *Service) applySpaceOrderLocked(st *state.Store, roomID id.RoomID, accountData map[event.Type]*database.AccountData) {
	for _, form := range msc.SpaceOrder.Reads() {
		ad, ok := accountData[event.Type{Type: form, Class: event.AccountDataEventType}]
		if !ok {
			continue
		}
		var raw []byte
		if ad != nil {
			raw = ad.Content
		}
		order, valid := parseSpaceOrder(raw)
		s.putSpaceOrderLocked(roomID, s.spaceOrders[roomID].with(form, order, valid))
	}
	if r := st.Rooms[roomID]; r != nil {
		r.SpaceOrder, r.HasSpaceOrder = s.spaceOrders[roomID].resolve()
	}
}

func (s *Service) putSpaceOrderLocked(roomID id.RoomID, p spaceOrderPrefs) {
	if p.empty() {
		delete(s.spaceOrders, roomID)
		return
	}
	if s.spaceOrders == nil {
		s.spaceOrders = make(map[id.RoomID]spaceOrderPrefs)
	}
	s.spaceOrders[roomID] = p
}

// spaceOrderUndo is what one optimistic write replaced.
type spaceOrderUndo struct {
	roomID id.RoomID
	prev   spaceOrderPrefs
	// written is the order set optimistically in every written form; a sync
	// that has replaced it since wins over the undo.
	written string
}

// ReorderTopLevelSpace moves a top-level space to toIndex among the rail's
// Matrix spaces, writing the fewest space orders that achieve it. The rail
// updates at once; a failed write puts back every order the server did not
// accept.
func (s *Service) ReorderTopLevelSpace(ctx context.Context, spaceID id.RoomID, toIndex int) error {
	if s.client == nil || s.client.Client == nil {
		return mxerr.ErrClientUnavailable
	}
	s.spaceOrderMu.Lock()
	defer s.spaceOrderMu.Unlock()

	var updates []state.SpaceOrderUpdate
	var undo []spaceOrderUndo
	var planErr error
	s.store.WithTrackedLock(func(st *state.Store) {
		var items []state.SpaceOrderItem
		for _, sp := range st.Spaces {
			if sp.Kind != state.SpaceMatrix {
				continue
			}
			it := state.SpaceOrderItem{RoomID: sp.ID}
			if r := st.Rooms[sp.ID]; r != nil {
				it.Order, it.HasOrder = r.SpaceOrder, r.HasSpaceOrder
			}
			items = append(items, it)
		}
		from := slices.IndexFunc(items, func(it state.SpaceOrderItem) bool { return it.RoomID == spaceID })
		if from < 0 || toIndex < 0 || toIndex >= len(items) {
			planErr = ErrSpaceNotTopLevel
			return
		}
		if from == toIndex {
			return
		}
		updates = state.PlanSpaceOrderMove(items, from, toIndex)
		for _, u := range updates {
			p := s.spaceOrders[u.RoomID]
			undo = append(undo, spaceOrderUndo{roomID: u.RoomID, prev: p, written: u.Order})
			for _, form := range msc.SpaceOrder.Writes() {
				p = p.with(form, u.Order, true)
			}
			s.putSpaceOrderLocked(u.RoomID, p)
			if r := st.Rooms[u.RoomID]; r != nil {
				r.SpaceOrder, r.HasSpaceOrder = p.resolve()
			}
		}
		if len(updates) > 0 {
			st.RebuildSpacesLocked()
		}
	})
	if planErr != nil || len(updates) == 0 {
		return planErr
	}
	s.notify()

	for i, u := range updates {
		for _, form := range msc.SpaceOrder.Writes() {
			err := s.updateRoomAccountData(ctx, u.RoomID, form, func(existing jsontext.Value) (any, bool, error) {
				if order, ok := parseSpaceOrder(existing); ok && order == u.Order {
					return nil, false, nil
				}
				return buildSpaceOrder(existing, u.Order), true, nil
			})
			if err != nil {
				if i < len(undo) {
					s.undoSpaceOrders(undo[i:])
				}
				return fmt.Errorf("set order of %s: %w", u.RoomID, err)
			}
		}
	}
	return nil
}

// undoSpaceOrders restores the orders of writes the server did not accept,
// so the rail matches what other devices will see.
func (s *Service) undoSpaceOrders(undo []spaceOrderUndo) {
	s.store.WithTrackedLock(func(st *state.Store) {
		for _, u := range undo {
			cur := s.spaceOrders[u.roomID]
			next := cur
			for _, form := range msc.SpaceOrder.Writes() {
				if order, ok := cur[form]; ok && order == u.written {
					prev, had := u.prev[form]
					next = next.with(form, prev, had)
				}
			}
			s.putSpaceOrderLocked(u.roomID, next)
			if r := st.Rooms[u.roomID]; r != nil {
				r.SpaceOrder, r.HasSpaceOrder = next.resolve()
			}
		}
		st.RebuildSpacesLocked()
	})
	s.notify()
}
