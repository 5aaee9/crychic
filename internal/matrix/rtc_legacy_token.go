// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix/rtcwire"
	"crychic/internal/msc"
	"crychic/internal/netproxy"
)

func legacyHTTPClient(transport http.RoundTripper) *http.Client {
	return &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func (s *Service) legacyServices(ctx context.Context) ([]string, error) {
	if s.client == nil || s.client.Client == nil || s.client.Client.UserID == "" {
		return nil, ErrClientUnavailable
	}
	server := s.client.Client.UserID.Homeserver()
	endpoint := "https://" + server + "/.well-known/matrix/client"
	u, err := url.Parse(endpoint)
	if err != nil || u == nil || server == "" || u.Host != server || !validLegacyURL(endpoint, "https") {
		return nil, errors.New("invalid call discovery server")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var doc RTCDiscovery
	client := legacyHTTPClient(s.client.Client.Client.Transport)
	client.Timeout = 5 * time.Second
	wkErr := getWellKnown(ctx, serverInfoEndpoints{httpClient: client}, pendingEndpoint{ServerEndpoint: newServerEndpoint(endpoint), url: endpoint}, &doc)
	var services []string
	if wkErr == nil {
		services = doc.services()
	}
	// Older transport responses carry livekit_service_url; modern WSS URLs are not token services.
	if s.client.Client.SpecVersions != nil {
		endpoints, err := s.rtcEndpoints(ctx)
		if len(services) == 0 && err != nil && !errors.Is(err, ErrRTCUnsupported) && !errors.Is(err, ErrNoRTCTransport) {
			return nil, err
		}
		for _, raw := range endpoints.services {
			if !slices.Contains(services, raw) {
				services = append(services, raw)
			}
		}
	}
	if len(services) != 0 {
		return services, nil
	}
	if wkErr != nil {
		return nil, wkErr
	}
	return nil, ErrNoRTCTransport
}

var (
	cgnatPrefix           = netip.MustParsePrefix("100.64.0.0/10")
	publicDirectTransport = newPublicDirectTransport()
)

func newPublicDirectTransport() *http.Transport {
	direct := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	filtered := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second, Control: publicDialControl}
	t := netproxy.CloneDefaultTransport()
	t.Proxy = func(req *http.Request) (*url.URL, error) {
		return netproxy.Default().Proxy(req)
	}
	t.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if netproxy.Default().IsActiveProxyDialAddr(addr) {
			return direct.DialContext(ctx, network, addr)
		}
		return filtered.DialContext(ctx, network, addr)
	}
	return t
}

func isPublicAddr(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsValid() {
		return false
	}
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() || addr.IsInterfaceLocalMulticast() ||
		addr.IsMulticast() || addr.IsUnspecified() {
		return false
	}
	return !addr.Is4() || !cgnatPrefix.Contains(addr)
}

func isPublicHost(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil || u == nil {
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return false
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		return isPublicAddr(addr)
	}
	return true
}

func publicDialControl(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	addr, err := netip.ParseAddr(host)
	if err != nil || !isPublicAddr(addr) {
		return errors.New("call token service resolved to a non-public address")
	}
	return nil
}

// LegacyLiveKitToken exchanges OpenID for a room-state publisher's WSS URL and JWT.
// trustedServices must come from account discovery or currently joined call members;
// publicOnly rejects non-public addresses for remote member-advertised services.
func (s *Service) LegacyLiveKitToken(ctx context.Context, room id.RoomID, serviceURL string, trustedServices []string, publicOnly bool) (string, string, error) {
	return s.legacyLiveKitToken(ctx, room, serviceURL, trustedServices, publicOnly, nil)
}

func validLegacyURL(raw, scheme string) bool {
	u, err := url.Parse(raw)
	return err == nil && u != nil && u.Scheme == scheme && u.Hostname() != "" && u.User == nil && !strings.ContainsAny(raw, "?#\\")
}

func (s *Service) legacyLiveKitToken(ctx context.Context, room id.RoomID, serviceURL string, trustedServices []string, publicOnly bool, transport http.RoundTripper) (string, string, error) {
	if !slices.Contains(trustedServices, serviceURL) || !validLegacyURL(serviceURL, "https") {
		return "", "", errors.New("untrusted call token service")
	}
	if publicOnly && !isPublicHost(serviceURL) {
		return "", "", errors.New("call token service uses a non-public address")
	}
	if s.client == nil || s.client.Client == nil || s.client.API == nil {
		return "", "", ErrClientUnavailable
	}
	user, device := s.client.Client.UserID, s.client.Client.DeviceID
	if room == "" || user == "" || device == "" {
		return "", "", errors.New("missing call identity")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	token, err := s.client.API.RequestOpenIDToken(ctx)
	if err != nil {
		return "", "", err
	}
	if token == nil || token.AccessToken == "" || token.ExpiresIn <= 0 || !strings.EqualFold(token.TokenType, "Bearer") || token.MatrixServerName != user.Homeserver() {
		return "", "", errors.New("invalid call OpenID token")
	}
	body, err := json.Marshal(struct {
		Room   id.RoomID                `json:"room"`
		Device id.DeviceID              `json:"device_id"`
		Token  *mautrix.RespOpenIDToken `json:"openid_token"`
	}{room, device, token})
	if err != nil {
		return "", "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(serviceURL, "/")+"/sfu/get", bytes.NewReader(body))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if transport == nil {
		if publicOnly {
			transport = publicDirectTransport
		} else {
			transport = http.DefaultTransport
		}
	}
	// Never replay OpenID on a 307/308 or attach Matrix client credentials.
	client := legacyHTTPClient(transport)
	resp, err := client.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("call token service returned HTTP %d", resp.StatusCode)
	}
	const maxResponse = 64 << 10
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return "", "", err
	}
	var result struct {
		URL string `json:"url"`
		JWT string `json:"jwt"`
	}
	if len(data) > maxResponse || json.Unmarshal(data, &result) != nil || !validLegacyURL(result.URL, "wss") || (publicOnly && !isPublicHost(result.URL)) || !matchesLegacyJWT(result.JWT, rtcwire.Identity(string(user), string(device))) {
		return "", "", errors.New("invalid call token response")
	}
	return result.URL, result.JWT, nil
}

// Check the identity assigned by the trusted service. LiveKit verifies the signature.
func matchesLegacyJWT(jwt, subject string) bool {
	parts := strings.SplitN(jwt, ".", 4)
	if len(parts) != 3 || parts[0] == "" || parts[2] == "" {
		return false
	}
	decode := base64.RawURLEncoding.Strict().DecodeString
	header, err := decode(parts[0])
	var h struct {
		Alg string `json:"alg"`
	}
	if err != nil || json.Unmarshal(header, &h) != nil || h.Alg != "HS256" {
		return false
	}
	if sig, err := decode(parts[2]); err != nil || len(sig) != 32 {
		return false
	}
	payload, err := decode(parts[1])
	var claims struct {
		Sub   string `json:"sub"`
		Exp   int64  `json:"exp"`
		Video struct {
			Room     string `json:"room"`
			RoomJoin bool   `json:"roomJoin"`
		} `json:"video"`
	}
	return err == nil && json.Unmarshal(payload, &claims) == nil && claims.Sub == subject && claims.Exp > time.Now().Unix() && claims.Video.RoomJoin && claims.Video.Room != ""
}

// RTCDiscovery is the call service list in .well-known/matrix/client.
type RTCDiscovery struct {
	Foci []rtcwire.Focus
}

func (d *RTCDiscovery) UnmarshalJSON(raw []byte) error {
	for _, key := range msc.RTCFoci.Reads() {
		v := gjson.GetBytes(raw, gjson.Escape(key))
		if !v.Exists() {
			continue
		}
		var foci []rtcwire.Focus
		if err := json.Unmarshal([]byte(v.Raw), &foci); err != nil {
			return err
		}
		d.Foci = append(d.Foci, foci...)
	}
	return nil
}

func (d RTCDiscovery) services() []string {
	var out []string
	for _, f := range d.Foci {
		if (f.Type == rtcwire.LiveKitLegacy || f.Type == rtcwire.LiveKit) && validLegacyURL(f.ServiceURL, "https") && !slices.Contains(out, f.ServiceURL) {
			out = append(out, f.ServiceURL)
		}
	}
	return out
}
