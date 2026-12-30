// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/state"
	"errors"
	"slices"
	"strings"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

const (
	spaceHierarchyTTL      = 2 * time.Minute
	spaceHierarchyPageSize = 100
)

// EnsureSpaceHierarchy fetches the rooms below a Matrix space in the
// background so unjoined rooms can be listed in the room sidebar. Each page is
// stored as it arrives.
func (s *Service) EnsureSpaceHierarchy(spaceID id.RoomID) {
	if s == nil || spaceID == "" || spaceID == state.SpaceIDHome || spaceID == state.SpaceIDDMs {
		return
	}
	s.mu.Lock()
	if s.spaceHierarchyInflight[spaceID] {
		s.mu.Unlock()
		return
	}
	if last, ok := s.spaceHierarchyFetched[spaceID]; ok && time.Since(last) < spaceHierarchyTTL {
		s.mu.Unlock()
		return
	}
	s.spaceHierarchyInflight[spaceID] = true
	s.mu.Unlock()

	go func() {
		defer func() {
			s.mu.Lock()
			delete(s.spaceHierarchyInflight, spaceID)
			s.spaceHierarchyFetched[spaceID] = time.Now()
			s.mu.Unlock()
		}()

		cli := s.client
		if cli == nil || !cli.IsLoggedIn() || cli.Client == nil || cli.Client.HomeserverURL == nil {
			return
		}
		fetchSpaceHierarchy(cli.Client, spaceID, func(hierarchy state.SpaceHierarchy) {
			s.store.WithDomainLock(state.DomainRoomList, func(st *state.Store) {
				st.SpaceHierarchy[spaceID] = hierarchy
				// Rooms below unjoined sub-spaces now count toward the space.
				st.RebuildSpacesLocked()
			})
			s.notify()
		})
	}()
}

// fetchSpaceHierarchy pages through the hierarchy of spaceID and hands
// onPage everything gathered so far after each page.
func fetchSpaceHierarchy(cli *mautrix.Client, spaceID id.RoomID, onPage func(state.SpaceHierarchy)) {
	var chunks []*mautrix.ChildRoomsChunk
	req := &mautrix.ReqHierarchy{Limit: spaceHierarchyPageSize}
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		resp, err := cli.Hierarchy(ctx, spaceID, req)
		cancel()
		if err != nil || resp == nil {
			return
		}
		chunks = append(chunks, resp.Rooms...)
		onPage(spaceHierarchyFromChunks(spaceID, chunks))
		if resp.NextBatch == "" || resp.NextBatch == req.From {
			return
		}
		req.From = resp.NextBatch
	}
}

// spaceHierarchyFromChunks collects the rooms below spaceID and what each
// listed space lists as children.
func spaceHierarchyFromChunks(spaceID id.RoomID, chunks []*mautrix.ChildRoomsChunk) state.SpaceHierarchy {
	h := state.SpaceHierarchy{
		Children: make(map[id.RoomID][]id.RoomID),
		Orders:   make(map[id.RoomID]map[id.RoomID]string),
	}
	viaByRoom := make(map[id.RoomID][]string)
	parsed := make(map[id.RoomID]struct{}, len(chunks))
	for _, ch := range chunks {
		if ch == nil || ch.RoomID == "" {
			continue
		}
		if _, dup := parsed[ch.RoomID]; dup {
			continue
		}
		parsed[ch.RoomID] = struct{}{}
		var children []id.RoomID
		for _, ce := range ch.ChildrenState {
			if ce == nil || ce.Type != event.StateSpaceChild || ce.StateKey == nil || !strings.HasPrefix(*ce.StateKey, "!") {
				continue
			}
			childID := id.RoomID(*ce.StateKey)
			var via []string
			if rawVia, ok := ce.Content.Raw["via"].([]any); ok {
				for _, v := range rawVia {
					if sv, ok := v.(string); ok && sv != "" {
						via = append(via, sv)
					}
				}
			}
			// A child event without via servers removes the child.
			if len(via) == 0 || slices.Contains(children, childID) {
				continue
			}
			children = append(children, childID)
			if order, _ := ce.Content.Raw["order"].(string); state.IsValidSpaceOrder(order) {
				if h.Orders[ch.RoomID] == nil {
					h.Orders[ch.RoomID] = make(map[id.RoomID]string)
				}
				h.Orders[ch.RoomID][childID] = order
			}
			if _, exists := viaByRoom[childID]; !exists {
				viaByRoom[childID] = via
			}
		}
		if len(children) > 0 {
			h.Children[ch.RoomID] = children
		}
	}

	_, fallbackServer, _ := strings.Cut(string(spaceID), ":")
	listed := make(map[id.RoomID]struct{}, len(chunks))
	for _, ch := range chunks {
		if ch == nil || ch.RoomID == "" || ch.RoomID == spaceID {
			continue
		}
		if _, dup := listed[ch.RoomID]; dup {
			continue
		}
		listed[ch.RoomID] = struct{}{}
		name := strings.TrimSpace(ch.Name)
		if name == "" {
			if ch.CanonicalAlias != "" {
				name = string(ch.CanonicalAlias)
			} else {
				name = string(ch.RoomID)
			}
		}
		via := viaByRoom[ch.RoomID]
		if len(via) == 0 && fallbackServer != "" {
			via = []string{fallbackServer}
		}
		h.Rooms = append(h.Rooms, state.SpaceChildRoom{
			ID:                 ch.RoomID,
			CanonicalAlias:     ch.CanonicalAlias,
			Name:               name,
			Abbr:               state.AbbrFor(name),
			Topic:              strings.TrimSpace(ch.Topic),
			AvatarMXC:          ch.AvatarURL,
			NumJoinedMembers:   ch.NumJoinedMembers,
			IsSpace:            ch.RoomType == event.RoomTypeSpace,
			JoinRule:           ch.JoinRule,
			Encryption:         ch.Encryption,
			RoomVersion:        string(ch.RoomVersion),
			ColorIndex:         state.ColorIndexFor(string(ch.RoomID)),
			Via:                via,
			WorldReadable:      ch.WorldReadable,
			WorldReadableKnown: true,
		})
	}
	return h
}

// GetRoomSummary fetches public metadata for an unjoined room or space
// (name, topic, avatar, canonical alias, member count) via MSC3266 / Matrix
// room summary.
func (s *Service) GetRoomSummary(ctx context.Context, roomIDOrAlias string, via []string) (*state.SpaceChildRoom, error) {
	if s == nil || s.client == nil || !s.client.IsLoggedIn() || s.client.Client == nil || s.client.Client.HomeserverURL == nil {
		return nil, mxerr.ErrNotLoggedIn
	}
	target := strings.TrimSpace(roomIDOrAlias)
	if target == "" {
		return nil, errors.New("empty room target")
	}
	resp, err := s.client.Client.GetRoomSummary(ctx, target, via...)
	if err != nil || resp == nil {
		return nil, err
	}
	name := strings.TrimSpace(resp.Name)
	if name == "" {
		if resp.CanonicalAlias != "" {
			name = string(resp.CanonicalAlias)
		} else if resp.RoomID != "" {
			name = string(resp.RoomID)
		} else {
			name = target
		}
	}
	colorKey := string(resp.RoomID)
	if colorKey == "" {
		colorKey = target
	}
	enc := resp.Encryption
	if enc == "" {
		enc = resp.UnstableEncryption
	}
	ver := resp.RoomVersion
	if ver == "" {
		ver = resp.UnstableRoomVersion
	}
	if ver == "" {
		ver = resp.UnstableRoomVersionOld
	}
	return &state.SpaceChildRoom{
		ID:                 resp.RoomID,
		CanonicalAlias:     resp.CanonicalAlias,
		Name:               name,
		Abbr:               state.AbbrFor(name),
		Topic:              strings.TrimSpace(resp.Topic),
		AvatarMXC:          resp.AvatarURL,
		NumJoinedMembers:   resp.NumJoinedMembers,
		IsSpace:            resp.RoomType == event.RoomTypeSpace,
		JoinRule:           resp.JoinRule,
		Encryption:         enc,
		RoomVersion:        string(ver),
		ColorIndex:         state.ColorIndexFor(colorKey),
		Via:                via,
		Membership:         resp.Membership,
		WorldReadable:      resp.WorldReadable,
		WorldReadableKnown: true,
	}, nil
}
