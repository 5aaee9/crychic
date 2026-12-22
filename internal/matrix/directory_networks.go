// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"cmp"
	"context"
	"net/http"
	"slices"

	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix/mxerr"
	"crychic/internal/state"
)

// DirectoryNetwork is one network bridged into the homeserver, whose rooms
// its room directory can list.
type DirectoryNetwork struct {
	Protocol   string
	InstanceID string
	Desc       string
	IconMXC    id.ContentURIString
}

// DirectoryNetworkFilter picks the networks a room directory search lists:
// Matrix rooms alone when zero, every network with All, or the one bridged
// network InstanceID names.
type DirectoryNetworkFilter struct {
	All        bool
	InstanceID string
	// Protocol is the bridge behind InstanceID, which can look up remote
	// rooms by name.
	Protocol string
}

type thirdPartyInstance struct {
	Desc       string              `json:"desc"`
	Icon       id.ContentURIString `json:"icon"`
	InstanceID string              `json:"instance_id"`
}

type thirdPartyProtocol struct {
	Icon      id.ContentURIString  `json:"icon"`
	Instances []thirdPartyInstance `json:"instances"`
}

// DirectoryNetworks lists the networks bridged into the user's homeserver,
// or none when it bridges none or does not offer the list.
func (s *Service) DirectoryNetworks(ctx context.Context) ([]DirectoryNetwork, error) {
	if s.client == nil || s.client.Client == nil {
		return nil, mxerr.ErrClientUnavailable
	}
	cli := s.client.Client
	var resp map[string]thirdPartyProtocol
	if _, err := cli.MakeRequest(ctx, http.MethodGet, cli.BuildClientURL("v3", "thirdparty", "protocols"), nil, &resp); err != nil {
		if mxerr.IsEndpointUnsupported(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []DirectoryNetwork
	for protocol, p := range resp {
		for _, in := range p.Instances {
			if in.InstanceID == "" {
				continue
			}
			n := DirectoryNetwork{Protocol: protocol, InstanceID: in.InstanceID, Desc: in.Desc, IconMXC: in.Icon}
			if n.Desc == "" {
				n.Desc = protocol
			}
			if n.IconMXC == "" {
				n.IconMXC = p.Icon
			}
			out = append(out, n)
		}
	}
	slices.SortFunc(out, func(a, b DirectoryNetwork) int {
		return cmp.Or(cmp.Compare(a.Protocol, b.Protocol), cmp.Compare(a.Desc, b.Desc), cmp.Compare(a.InstanceID, b.InstanceID))
	})
	return out, nil
}

// SearchBridgedRooms asks the bridge behind a network for the remote rooms
// matching query, such as a channel by its name, and returns the Matrix
// rooms they map to. Bridges often create such a room on demand, so it can
// be missing from the room directory until someone looks it up.
func (s *Service) SearchBridgedRooms(ctx context.Context, network DirectoryNetworkFilter, query string) ([]DirectoryRoom, error) {
	if network.Protocol == "" || network.InstanceID == "" || query == "" {
		return nil, nil
	}
	if s.client == nil || s.client.Client == nil {
		return nil, mxerr.ErrClientUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, thirdPartyTimeout)
	defer cancel()
	cli := s.client.Client
	info, err := fetchThirdPartyProtocol(ctx, cli, network.Protocol)
	if err != nil {
		if mxerr.IsEndpointUnsupported(err) {
			return nil, nil
		}
		return nil, err
	}
	fields, _ := lookupFields(info.LocationFields, info.FieldTypes, info.instance(network.InstanceID), query, false)
	if fields == nil {
		return nil, nil
	}
	locs, err := thirdPartyLookup[thirdPartyLocation](ctx, cli, "location", network.Protocol, fields)
	if err != nil {
		if mxerr.IsEndpointUnsupported(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []DirectoryRoom
	for _, loc := range locs {
		if len(out) == thirdPartyLookupLimit {
			break
		}
		if loc.Alias == "" || slices.ContainsFunc(out, func(r DirectoryRoom) bool { return r.Alias == loc.Alias }) {
			continue
		}
		// An alias the bridge cannot back with a room is left out.
		res, err := cli.ResolveAlias(ctx, loc.Alias)
		if err != nil || res == nil || res.RoomID == "" {
			continue
		}
		out = append(out, DirectoryRoom{RoomID: res.RoomID, Alias: loc.Alias, Name: loc.Alias.String()})
	}
	s.store.WithRLock(func(st *state.Store) {
		for i := range out {
			_, out[i].Joined = st.Rooms[out[i].RoomID]
		}
	})
	return out, nil
}
