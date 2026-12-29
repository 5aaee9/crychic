// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix/mxerr"
	"crychic/internal/state"
)

const (
	roomDirectoryPageSize = 30
	// roomDirectoryTimeout bounds a directory search: the homeserver relays
	// one of another server over federation and may wait long on a server
	// that does not answer.
	roomDirectoryTimeout = 30 * time.Second
	userDirectoryLimit   = 20
	// Bound the combined directory and bridge lookups for an interactive search.
	directorySearchTimeout = 15 * time.Second
)

// DirectoryRoom is one public room listed by a room directory.
type DirectoryRoom struct {
	RoomID        id.RoomID
	Alias         id.RoomAlias
	Name          string
	Topic         string
	AvatarMXC     id.ContentURIString
	Members       int
	JoinRule      event.JoinRule
	IsSpace       bool
	WorldReadable bool
	Joined        bool
	// Via names the server that listed the room when searched through a
	// remote directory, empty for the user's own homeserver.
	Via string
}

// DirectoryPage is one page of a room directory search. NextBatch is empty on
// the last page.
type DirectoryPage struct {
	Rooms     []DirectoryRoom
	NextBatch string
	Total     int
}

// DirectoryKind picks whether a room directory search lists rooms, spaces or
// both.
type DirectoryKind int

const (
	DirectoryAnyKind DirectoryKind = iota
	DirectoryRoomsOnly
	DirectorySpacesOnly
)

// roomTypes is the spec's filter.room_types for k, where null stands for
// rooms of no type.
func (k DirectoryKind) roomTypes() []*event.RoomType {
	switch k {
	case DirectoryRoomsOnly:
		return []*event.RoomType{nil}
	case DirectorySpacesOnly:
		space := event.RoomTypeSpace
		return []*event.RoomType{&space}
	}
	return nil
}

// publicRoomsFilter is mautrix.PublicRoomsFilter with room types that may be
// null, which mautrix's cannot send.
type publicRoomsFilter struct {
	GenericSearchTerm string            `json:"generic_search_term,omitempty"`
	RoomTypes         []*event.RoomType `json:"room_types,omitempty"`
}

type publicRoomsRequest struct {
	mautrix.ReqPublicRooms
	Filter *publicRoomsFilter `json:"filter,omitempty"`
}

// SearchRoomDirectory searches the public room directory of server, or of the
// user's homeserver when server is empty, for rooms of kind and of the
// networks network picks, continuing from since.
func (s *Service) SearchRoomDirectory(ctx context.Context, query, server string, network DirectoryNetworkFilter, kind DirectoryKind, since string) (*DirectoryPage, error) {
	if s.client == nil || s.client.Client == nil {
		return nil, mxerr.ErrClientUnavailable
	}
	req := mautrix.ReqPublicRooms{
		Limit: roomDirectoryPageSize,
		Since: since,
	}
	if network.InstanceID != "" {
		req.ThirdPartyInstanceID = network.InstanceID
	} else {
		req.IncludeAllNetworks = network.All
	}
	ctx, cancel := context.WithTimeout(ctx, roomDirectoryTimeout)
	defer cancel()
	cli := s.client.Client
	srv := s.directoryServer(server)
	var resp *mautrix.RespPublicRooms
	var err error
	if q, types := strings.TrimSpace(query), kind.roomTypes(); q != "" || types != nil {
		// Only the POST form takes a filter, with the server in the query.
		var params map[string]string
		if srv != "" {
			params = map[string]string{"server": srv}
		}
		body := publicRoomsRequest{ReqPublicRooms: req, Filter: &publicRoomsFilter{GenericSearchTerm: q, RoomTypes: types}}
		_, err = cli.MakeRequest(ctx, http.MethodPost, cli.BuildURLWithQuery(mautrix.ClientURLPath{"v3", "publicRooms"}, params), body, &resp)
	} else {
		req.Server = srv
		resp, err = cli.PublicRooms(ctx, &req)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, ErrDirectoryTimeout
	}
	if err != nil {
		return nil, err
	}
	if resp == nil {
		return &DirectoryPage{}, nil
	}
	page := &DirectoryPage{Total: resp.TotalRoomCountEstimate}
	// A server that repeats the token it was given would page forever.
	if resp.NextBatch != since {
		page.NextBatch = resp.NextBatch
	}
	page.Rooms = make([]DirectoryRoom, 0, len(resp.Chunk))
	s.store.WithRLock(func(st *state.Store) {
		for _, r := range resp.Chunk {
			if r == nil || r.RoomID == "" {
				continue
			}
			_, joined := st.Rooms[r.RoomID]
			page.Rooms = append(page.Rooms, DirectoryRoom{
				RoomID:        r.RoomID,
				Alias:         r.CanonicalAlias,
				Name:          r.Name,
				Topic:         r.Topic,
				AvatarMXC:     r.AvatarURL,
				Members:       r.NumJoinedMembers,
				JoinRule:      r.JoinRule,
				IsSpace:       r.RoomType == event.RoomTypeSpace,
				WorldReadable: r.WorldReadable,
				Joined:        joined,
				Via:           srv,
			})
		}
	})
	return page, nil
}

// SearchDirectoryPage searches the homeserver and configured directories.
// Only a single directory has a native continuation token. In a combined
// result, server order breaks ties regardless of which request arrived first.
func (s *Service) SearchDirectoryPage(ctx context.Context, query string, servers []string, network DirectoryNetworkFilter, previous DirectoryPage) (DirectoryPage, error) {
	if s.client == nil || s.client.Client == nil {
		return DirectoryPage{}, mxerr.ErrClientUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, directorySearchTimeout)
	defer cancel()
	query = strings.TrimSpace(query)
	if previous.NextBatch != "" {
		page, err := s.SearchRoomDirectory(ctx, query, "", network, DirectoryAnyKind, previous.NextBatch)
		if err != nil {
			return DirectoryPage{}, err
		}
		page.Rooms = MergeDirectoryRooms(previous.Rooms, page.Rooms)
		return *page, nil
	}

	const maxRemoteDirectories = 8
	targets := []string{""}
	for _, raw := range servers {
		server := strings.ToLower(strings.TrimSpace(raw))
		if len(server) > 255 || strings.Contains(server, "..") || !id.ValidateServerName(server) {
			continue
		}
		server = s.directoryServer(server)
		if !slices.Contains(targets, server) {
			targets = append(targets, server)
			if len(targets) == 1+maxRemoteDirectories {
				break
			}
		}
	}

	var group sync.WaitGroup
	remote := make([]*DirectoryPage, len(targets)-1)
	for i, server := range targets[1:] {
		group.Go(func() {
			remote[i], _ = s.SearchRoomDirectory(ctx, query, server, DirectoryNetworkFilter{}, DirectoryAnyKind, "")
		})
	}
	home, err := s.SearchRoomDirectory(ctx, query, "", network, DirectoryAnyKind, "")
	var bridged []DirectoryRoom
	if err == nil {
		bridged, _ = s.SearchBridgedRooms(ctx, network, query)
	}
	group.Wait()

	lists := make([][]DirectoryRoom, len(targets))
	if home != nil {
		lists[0] = home.Rooms
	}
	for i, page := range remote {
		if page != nil {
			lists[i+1] = page.Rooms
			err = nil
		}
	}
	if err != nil {
		return DirectoryPage{}, err
	}
	result := DirectoryPage{Rooms: MergeDirectoryRooms(bridged, lists...)}
	if len(remote) == 0 && home != nil {
		result.NextBatch, result.Total = home.NextBatch, home.Total
	}
	return result, nil
}

// MergeDirectoryRooms keeps bridge results or earlier pages ahead of new
// listings. Multiple directories are ranked by membership, with ties in
// server order. Keep membership and routing even from a discarded duplicate.
func MergeDirectoryRooms(priority []DirectoryRoom, listings ...[]DirectoryRoom) []DirectoryRoom {
	rooms := make([]DirectoryRoom, 0)
	index := make(map[id.RoomID]int)
	add := func(list []DirectoryRoom, fixed int) {
		for _, room := range list {
			if room.RoomID == "" {
				continue
			}
			pos, ok := index[room.RoomID]
			if !ok {
				index[room.RoomID] = len(rooms)
				rooms = append(rooms, room)
				continue
			}
			prev := rooms[pos]
			if pos >= fixed && (room.Members > prev.Members || prev.Name == "" && room.Name != "") {
				prev, room = room, prev
			}
			prev.Joined = prev.Joined || room.Joined
			prev.Via = cmp.Or(prev.Via, room.Via)
			rooms[pos] = prev
		}
	}
	add(priority, len(priority))
	fixed := len(rooms)
	for _, list := range listings {
		add(list, fixed)
	}
	if len(listings) > 1 && len(rooms) > fixed {
		slices.SortStableFunc(rooms[fixed:], func(x, y DirectoryRoom) int { return cmp.Compare(y.Members, x.Members) })
	}
	return rooms
}

// directoryServer normalizes a server name typed by the user, leaving it
// empty for the user's own homeserver so the request stays local.
func (s *Service) directoryServer(server string) string {
	server = strings.TrimSpace(server)
	server = strings.TrimPrefix(server, "https://")
	server = strings.TrimPrefix(server, "http://")
	server = strings.TrimSuffix(server, "/")
	if server == "" {
		return ""
	}
	if _, own, err := s.client.Client.UserID.Parse(); err == nil && strings.EqualFold(server, own) {
		return ""
	}
	return server
}

// UserDirectoryResult holds a user directory search. Limited reports that the
// homeserver had more matches than it returned.
type UserDirectoryResult struct {
	Users   []DirectoryUser
	Limited bool
}

// SearchUserDirectory searches the homeserver's user directory.
func (s *Service) SearchUserDirectory(ctx context.Context, query string) (*UserDirectoryResult, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return &UserDirectoryResult{}, nil
	}
	if s.client == nil || s.client.Client == nil {
		return nil, mxerr.ErrClientUnavailable
	}
	resp, err := s.client.Client.SearchUserDirectory(ctx, query, userDirectoryLimit)
	if err != nil {
		return nil, err
	}
	if resp == nil {
		return &UserDirectoryResult{}, nil
	}
	res := &UserDirectoryResult{Limited: resp.Limited, Users: make([]DirectoryUser, 0, len(resp.Results))}
	for _, u := range resp.Results {
		if u == nil || u.UserID == "" {
			continue
		}
		res.Users = append(res.Users, DirectoryUser{
			UserID:      u.UserID,
			DisplayName: u.DisplayName,
			AvatarMXC:   u.AvatarURL.CUString(),
		})
	}
	return res, nil
}

// SearchDirectoryUsers supplements homeserver results with bridged users.
func (s *Service) SearchDirectoryUsers(ctx context.Context, query string) ([]DirectoryUser, error) {
	ctx, cancel := context.WithTimeout(ctx, directorySearchTimeout)
	defer cancel()
	query = strings.TrimSpace(query)
	result, err := s.SearchUserDirectory(ctx, query)
	if err != nil {
		return nil, err
	}
	bridged, _ := s.SearchBridgedUsers(ctx, query)
	return MergeDirectoryUsers(result.Users, bridged), nil
}

// MergeDirectoryUsers keeps the first profile for each user ID.
func MergeDirectoryUsers(listed, bridged []DirectoryUser) []DirectoryUser {
	seen := make(map[id.UserID]bool, len(listed)+len(bridged))
	var users []DirectoryUser
	for _, list := range [][]DirectoryUser{listed, bridged} {
		for _, user := range list {
			if user.UserID != "" && !seen[user.UserID] {
				seen[user.UserID] = true
				users = append(users, user)
			}
		}
	}
	return users
}

// LookupUser fetches the profile of userID, who may share no room with the
// user and so be missing from the user directory.
func (s *Service) LookupUser(ctx context.Context, userID id.UserID) (DirectoryUser, error) {
	if s == nil || userID == "" || s.client == nil || s.client.API == nil || s.client.Client == nil || s.client.Account == nil {
		return DirectoryUser{}, mxerr.ErrClientUnavailable
	}
	return s.lookupCachedUser(ctx, userID)
}
