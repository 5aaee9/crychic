// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/federation"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix/mxerr"
	"crychic/internal/msc"
	"crychic/internal/netproxy"
)

// Errors of setting a room's policy server that the UI localizes.
var (
	// ErrPolicyServerName is a server name that is not valid.
	ErrPolicyServerName = errors.New("not a valid server name")
	// ErrPolicyServerNoKey is a server that publishes no usable signing key.
	ErrPolicyServerNoKey = errors.New("the server publishes no policy server key")
)

// RoomPolicyServer is the policy server a room names in its MSC4284
// m.room.policy state, which checks every event sent to the room.
type RoomPolicyServer struct {
	// Server is the policy server's server name.
	Server string
	// Key is the policy server's ed25519 signing key.
	Key id.Ed25519
}

// parseRoomPolicy reads m.room.policy content. It reports false for content
// that names no server, which turns the room's policy server off.
func parseRoomPolicy(raw []byte) (RoomPolicyServer, bool) {
	var c event.RoomPolicyEventContent
	if len(raw) == 0 || json.Unmarshal(raw, &c) != nil {
		return RoomPolicyServer{}, false
	}
	server := strings.TrimSpace(c.Via)
	if server == "" {
		return RoomPolicyServer{}, false
	}
	key := c.PublicKey
	if c.PublicKeys != nil && c.PublicKeys.Ed25519 != "" {
		key = c.PublicKeys.Ed25519
	}
	return RoomPolicyServer{Server: server, Key: key}, true
}

// RoomPolicyServer reads roomID's policy server from local state. The stable
// state event wins over the unstable one, even when it turns the policy
// server off.
func (s *Service) RoomPolicyServer(ctx context.Context, roomID id.RoomID) (RoomPolicyServer, bool) {
	if s.client == nil || s.client.DB == nil || roomID == "" {
		return RoomPolicyServer{}, false
	}
	for _, typ := range msc.RoomPolicy.Reads() {
		evt, err := s.client.DB.CurrentState.Get(ctx, roomID, event.Type{Type: typ, Class: event.StateEventType}, "")
		if err != nil || evt == nil || evt.RedactedBy != "" {
			continue
		}
		return parseRoomPolicy(evt.Content)
	}
	return RoomPolicyServer{}, false
}

// normalizePolicyServerName checks a server name typed by the user, which
// may carry a scheme or a trailing slash.
func normalizePolicyServerName(raw string) (string, error) {
	server := strings.TrimSpace(raw)
	server = strings.TrimPrefix(server, "https://")
	server = strings.TrimSuffix(server, "/")
	if _, _, ok := federation.ParseServerName(server); !ok || strings.ContainsAny(server, "/?#@") {
		return "", ErrPolicyServerName
	}
	return strings.ToLower(server), nil
}

// policyServerDiscovery fetches a policy server's signing key from its
// well-known document. Servers that only implement the unstable path are
// tried after the stable one answers 404.
type policyServerDiscovery struct {
	httpClient *http.Client
	url        func(server, suffix string) string
}

func policyServerURL(server, suffix string) string {
	return "https://" + server + "/" + suffix
}

func (d policyServerDiscovery) key(ctx context.Context, server string) (id.Ed25519, error) {
	var lastErr error
	for _, suffix := range msc.PolicyServerDiscovery.Reads() {
		key, found, err := d.fetch(ctx, d.url(server, suffix))
		switch {
		case err != nil:
			return "", err
		case found:
			return key, nil
		}
		lastErr = ErrPolicyServerNoKey
	}
	return "", lastErr
}

// fetch reports found false when the document is missing, so the next path
// can be tried.
func (d policyServerDiscovery) fetch(ctx context.Context, endpoint string) (id.Ed25519, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", false, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := d.httpClient.Do(req)
	if err != nil {
		return "", false, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, mautrix.WellKnownMaxSize))
	switch {
	case err != nil:
		return "", false, err
	case resp.StatusCode == http.StatusNotFound:
		return "", false, nil
	case resp.StatusCode != http.StatusOK:
		return "", false, fmt.Errorf("%w (HTTP %d)", ErrPolicyServerNoKey, resp.StatusCode)
	}
	var doc struct {
		PublicKeys struct {
			Ed25519 string `json:"ed25519"`
		} `json:"public_keys"`
	}
	if json.Unmarshal(body, &doc) != nil {
		return "", false, ErrPolicyServerNoKey
	}
	key, ok := parseEd25519Key(doc.PublicKeys.Ed25519)
	if !ok {
		return "", false, ErrPolicyServerNoKey
	}
	return key, true, nil
}

// parseEd25519Key accepts a 32-byte key in unpadded base64, as the spec
// writes keys, or padded.
func parseEd25519Key(raw string) (id.Ed25519, bool) {
	raw = strings.TrimSpace(raw)
	unpadded := strings.TrimRight(raw, "=")
	decoded, err := base64.RawStdEncoding.DecodeString(unpadded)
	if err != nil || len(decoded) != 32 {
		return "", false
	}
	return id.Ed25519(unpadded), true
}

func (s *Service) policyServerDiscovery() policyServerDiscovery {
	if s.policyDiscovery != nil {
		return *s.policyDiscovery
	}
	// Anyone can be named as a policy server, so the lookup reaches only
	// public addresses.
	client := netproxy.NewPublicHTTPClient(netproxy.Default())
	client.Timeout = 20 * time.Second
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" {
			return errors.New("redirected to a non-https address")
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	return policyServerDiscovery{httpClient: client, url: policyServerURL}
}

// DiscoverPolicyServer looks up the signing key a policy server publishes,
// as rooms need it to name the server.
func (s *Service) DiscoverPolicyServer(ctx context.Context, server string) (RoomPolicyServer, error) {
	name, err := normalizePolicyServerName(server)
	if err != nil {
		return RoomPolicyServer{}, err
	}
	key, err := s.policyServerDiscovery().key(ctx, name)
	if err != nil {
		return RoomPolicyServer{}, err
	}
	return RoomPolicyServer{Server: name, Key: key}, nil
}

// SetRoomPolicyServer makes server roomID's policy server, with the signing
// key the server publishes. It returns the server as written.
func (s *Service) SetRoomPolicyServer(ctx context.Context, roomID id.RoomID, server string) (RoomPolicyServer, error) {
	if s.client == nil || s.client.Client == nil || roomID == "" {
		return RoomPolicyServer{}, mxerr.ErrClientUnavailable
	}
	policy, err := s.DiscoverPolicyServer(ctx, server)
	if err != nil {
		return RoomPolicyServer{}, err
	}
	content := &event.RoomPolicyEventContent{
		Via:        policy.Server,
		PublicKeys: &event.PolicyServerPublicKeys{Ed25519: policy.Key},
	}
	if _, err := s.client.Client.SendStateEvent(ctx, roomID, roomPolicyType(), "", content); err != nil {
		return RoomPolicyServer{}, err
	}
	return policy, nil
}

// RemoveRoomPolicyServer turns roomID's policy server off with empty
// m.room.policy content.
func (s *Service) RemoveRoomPolicyServer(ctx context.Context, roomID id.RoomID) error {
	if s.client == nil || s.client.Client == nil || roomID == "" {
		return mxerr.ErrClientUnavailable
	}
	_, err := s.client.Client.SendStateEvent(ctx, roomID, roomPolicyType(), "", &event.RoomPolicyEventContent{})
	return err
}

func roomPolicyType() event.Type {
	return event.Type{Type: msc.RoomPolicy.WriteForm(), Class: event.StateEventType}
}
