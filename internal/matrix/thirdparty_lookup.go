// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"net/http"
	"regexp"
	"slices"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix/mxerr"
)

const (
	// thirdPartyLookupLimit caps the bridges asked, and the rooms they name,
	// per search, so one keystroke never fans out to every network.
	thirdPartyLookupLimit = 5
	thirdPartyTimeout     = 8 * time.Second
)

type thirdPartyFieldType struct {
	Regexp      string `json:"regexp"`
	Placeholder string `json:"placeholder"`
}

type thirdPartyProtocolInstance struct {
	InstanceID string            `json:"instance_id"`
	Fields     map[string]string `json:"fields"`
}

// thirdPartyProtocolInfo is what a bridge says it needs to look up remote
// users and rooms.
type thirdPartyProtocolInfo struct {
	UserFields     []string                       `json:"user_fields"`
	LocationFields []string                       `json:"location_fields"`
	FieldTypes     map[string]thirdPartyFieldType `json:"field_types"`
	Instances      []thirdPartyProtocolInstance   `json:"instances"`
}

func (p *thirdPartyProtocolInfo) instance(instanceID string) map[string]string {
	for _, in := range p.Instances {
		if in.InstanceID == instanceID {
			return in.Fields
		}
	}
	return nil
}

// lookupFields fills a lookup's fields: those the network itself fixes come
// from the instance, and the query goes into the first remaining field that
// accepts it. With strict, a field accepts the query only when the bridge
// gave a pattern for it, so a search is not sent to bridges that cannot use
// it. The name of the field holding the query is returned with them.
func lookupFields(fields []string, types map[string]thirdPartyFieldType, fixed map[string]string, query string, strict bool) (map[string]string, string) {
	out := make(map[string]string, len(fields))
	for _, f := range fields {
		if v := fixed[f]; v != "" {
			out[f] = v
		}
	}
	for _, f := range fields {
		if _, ok := out[f]; ok {
			continue
		}
		pattern := types[f].Regexp
		if pattern == "" {
			if strict {
				continue
			}
		} else if re, err := regexp.Compile(`^(?:` + pattern + `)$`); err != nil || !re.MatchString(query) {
			continue
		}
		out[f] = query
		return out, f
	}
	return nil, ""
}

func fetchThirdPartyProtocol(ctx context.Context, cli *mautrix.Client, protocol string) (*thirdPartyProtocolInfo, error) {
	var resp thirdPartyProtocolInfo
	if _, err := cli.MakeRequest(ctx, http.MethodGet, cli.BuildClientURL("v3", "thirdparty", "protocol", protocol), nil, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

type thirdPartyLocation struct {
	Alias  id.RoomAlias      `json:"alias"`
	Fields map[string]string `json:"fields"`
}

type thirdPartyUser struct {
	UserID id.UserID         `json:"userid"`
	Fields map[string]string `json:"fields"`
}

func thirdPartyLookup[T any](ctx context.Context, cli *mautrix.Client, kind, protocol string, fields map[string]string) ([]T, error) {
	var resp []T
	u := cli.BuildURLWithQuery(mautrix.ClientURLPath{"v3", "thirdparty", kind, protocol}, fields)
	if _, err := cli.MakeRequest(ctx, http.MethodGet, u, nil, &resp); err != nil {
		return nil, err
	}
	return resp, nil
}

// SearchBridgedUsers asks the bridges on the homeserver for remote users
// matching query, such as a nickname on a bridged chat network, and returns
// the Matrix users that stand for them.
func (s *Service) SearchBridgedUsers(ctx context.Context, query string) ([]DirectoryUser, error) {
	if query == "" {
		return nil, nil
	}
	if s.client == nil || s.client.Client == nil {
		return nil, mxerr.ErrClientUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, thirdPartyTimeout)
	defer cancel()
	cli := s.client.Client
	var protocols map[string]thirdPartyProtocolInfo
	if _, err := cli.MakeRequest(ctx, http.MethodGet, cli.BuildClientURL("v3", "thirdparty", "protocols"), nil, &protocols); err != nil {
		if mxerr.IsEndpointUnsupported(err) {
			return nil, nil
		}
		return nil, err
	}
	names := make([]string, 0, len(protocols))
	for name := range protocols {
		names = append(names, name)
	}
	slices.Sort(names)
	var out []DirectoryUser
	asked := 0
	for _, name := range names {
		info := protocols[name]
		instances := info.Instances
		if len(instances) == 0 {
			instances = []thirdPartyProtocolInstance{{}}
		}
		for _, in := range instances {
			if asked == thirdPartyLookupLimit {
				return out, nil
			}
			fields, field := lookupFields(info.UserFields, info.FieldTypes, in.Fields, query, true)
			if fields == nil {
				continue
			}
			asked++
			// One bridge failing leaves the others' answers.
			users, err := thirdPartyLookup[thirdPartyUser](ctx, cli, "user", name, fields)
			if err != nil {
				continue
			}
			for _, u := range users {
				if u.UserID == "" || s.isSelfUserID(u.UserID) || slices.ContainsFunc(out, func(d DirectoryUser) bool { return d.UserID == u.UserID }) {
					continue
				}
				out = append(out, DirectoryUser{UserID: u.UserID, DisplayName: u.Fields[field]})
			}
		}
	}
	return out, nil
}
