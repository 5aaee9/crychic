// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"crychic/internal/matrix/uia"

	"go.mau.fi/util/exhttp"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/federation"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli"
	"crychic/internal/matrix/calls"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/msc"
	"crychic/internal/netproxy"
)

const serverInfoPartTimeout = 10 * time.Second

// ServerInfo describes a homeserver. A nil part means the server did not
// answer that query, which the UI shows as unknown rather than absent.
type ServerInfo struct {
	ServerName    string
	HomeserverURL string
	// Remote marks a server the account is not on. It answers only requests
	// that need no account, so Capabilities stays nil.
	Remote bool
	// FederationHost is where other servers reach this one after delegation,
	// or "" when it could not be resolved.
	FederationHost string
	Discovery      *ServerDiscovery
	Software       *ServerSoftware
	Versions       *ServerVersions
	Capabilities   *ServerCapabilityInfo
	RTC            ServerRTC
	Auth           *ServerAuth
	Support        *ServerSupport
	// Endpoints lists every response the parts above came from, in a fixed order.
	Endpoints []ServerEndpoint
}

// ServerEndpoint is one response behind ServerInfo, kept as the server sent it.
type ServerEndpoint struct {
	Path string
	// Status is the HTTP status, or 0 when the request got no response.
	Status int
	// Body is the response body, indented when it is JSON.
	Body string
	Err  string
}

func newServerEndpoint(rawURL string) *ServerEndpoint {
	e := &ServerEndpoint{Path: rawURL}
	if u, err := url.Parse(rawURL); err == nil {
		e.Path = u.Path
	}
	return e
}

func (e *ServerEndpoint) record(resp *http.Response, body []byte, err error) {
	if resp != nil {
		e.Status = resp.StatusCode
	}
	var httpErr mautrix.HTTPError
	if len(body) == 0 && errors.As(err, &httpErr) {
		body = []byte(httpErr.ResponseBody)
	}
	body = bytes.TrimSpace(body)
	pretty := jsontext.Value(bytes.Clone(body))
	if pretty.Indent(jsontext.WithIndent("  ")) == nil {
		e.Body = string(pretty)
	} else {
		e.Body = string(body)
	}
	if err != nil {
		e.Err = err.Error()
	}
}

type ServerRTC struct {
	Support      calls.RTCSupport
	Media        []string
	MediaChecked bool
}

// ServerDiscovery is the server name's .well-known/matrix/client document.
type ServerDiscovery struct {
	IdentityServer string
}

// ServerSoftware is the implementation reported by the federation API.
type ServerSoftware struct {
	Name    string
	Version string
}

// ServerVersions lists the spec versions, newest first, and the enabled
// unstable features, sorted by name.
type ServerVersions struct {
	Spec             []string
	UnstableFeatures []string
	// SlidingSync says whether hicli syncs with MSC4186 on this server.
	SlidingSync bool
}

type ServerRoomVersion struct {
	Version string
	Stable  bool
}

// ServerCapabilityInfo is what /capabilities and the media config allow this account.
type ServerCapabilityInfo struct {
	ForgetForcedUponLeave bool
	DefaultRoomVersion    string
	// RoomVersions is sorted with numbered versions first, in numeric order.
	RoomVersions    []ServerRoomVersion
	ChangePassword  bool
	SetDisplayName  bool
	SetAvatar       bool
	ThreePIDChanges bool
	// UploadSizeLimit is in bytes, or 0 when unknown.
	UploadSizeLimit int64
}

type ServerAuth struct {
	OAuth    bool
	SSO      bool
	Password bool
	// AccountManagementURL is the OAuth 2.0 server's account page, if any.
	AccountManagementURL string
}

// ServerSupport is the server name's .well-known/matrix/support document.
type ServerSupport struct {
	Contacts    []ServerContact
	SupportPage string
}

type ServerContact struct {
	MatrixID id.UserID
	Email    string
	// Role is m.role.admin, m.role.security, or a custom namespaced role.
	Role string
}

const (
	ServerContactRoleAdmin    = "m.role.admin"
	ServerContactRoleSecurity = "m.role.security"
)

// serverInfoEndpoints reaches the endpoints addressed by server name rather
// than homeserver URL, so tests can point them at a local server.
type serverInfoEndpoints struct {
	httpClient    *http.Client
	wellKnownURL  func(serverName, name string) string
	federationGet func(ctx context.Context, serverName string, path mautrix.PrefixableURLPath, dst any) ([]byte, *http.Response, error)
	resolve       func(ctx context.Context, serverName string) (*federation.ResolvedServerName, error)
}

func wellKnownURL(serverName, name string) string {
	return "https://" + serverName + "/.well-known/matrix/" + name
}

var (
	errDirectDNSBlocked  = errors.New("direct DNS lookup disabled while proxy is active")
	errDirectDialBlocked = errors.New("direct connection blocked while proxy is active")
	disabledDNSResolver  = &net.Resolver{
		PreferGo: true,
		Dial: func(context.Context, string, string) (net.Conn, error) {
			return nil, errDirectDNSBlocked
		},
	}
)

type federationDialAddrKey struct{}

// ownServerInfoEndpoints may reach private addresses, where the user's own
// homeserver often lives.
func ownServerInfoEndpoints(r *netproxy.Router) serverInfoEndpoints {
	return federationServerInfoEndpoints(r, netproxy.NewPolicyHTTPClient(r, nil), nil)
}

// remoteServerInfoEndpoints reach only public addresses, so a server name
// someone else chose cannot steer requests into the local network.
func remoteServerInfoEndpoints(r *netproxy.Router) serverInfoEndpoints {
	return federationServerInfoEndpoints(r, netproxy.NewPublicHTTPClient(r), federation.DefaultAllowIP)
}

func proxyActiveForHost(r *netproxy.Router, hostname string) bool {
	if r == nil || hostname == "" {
		return false
	}
	host := hostname
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		host = "[" + host + "]"
	}
	u, err := r.Proxy(&http.Request{URL: &url.URL{Scheme: "https", Host: host}})
	return err == nil && u != nil
}

func resolveFederationServer(ctx context.Context, r *netproxy.Router, extHTTP *http.Client, serverName string) (*federation.ResolvedServerName, error) {
	hostname, _, ok := federation.ParseServerName(serverName)
	if !ok {
		return nil, federation.ErrInvalidServerName
	}
	opts := &federation.ResolveServerNameOpts{HTTPClient: extHTTP}
	// Skip local SRV DNS lookups when this host routes through a proxy so the
	// server name never leaks to the local DNS resolver.
	if proxyActiveForHost(r, hostname) {
		opts.DNSClient = disabledDNSResolver
	}
	return federation.ResolveServerName(ctx, serverName, opts)
}

func newFederationExtHTTPClient(r *netproxy.Router, allowIP func(net.IP) bool) *http.Client {
	c := netproxy.NewPolicyHTTPClient(r, allowIP)
	c.Timeout = exhttp.SensibleClientSettings.GlobalTimeout
	if tp, ok := c.Transport.(*http.Transport); ok {
		tp.TLSHandshakeTimeout = exhttp.SensibleClientSettings.TLSHandshakeTimeout
		tp.ResponseHeaderTimeout = exhttp.SensibleClientSettings.ResponseHeaderTimeout
		tp.IdleConnTimeout = exhttp.SensibleClientSettings.IdleConnTimeout
	}
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" {
			return fmt.Errorf("attempted to redirect to non-https URL")
		}
		return nil
	}
	return c
}

// federationProxyTransport replaces mautrix's ServerResolvingTransport so
// federation requests honor netproxy without leaking direct connections or DNS.
type federationProxyTransport struct {
	router          *netproxy.Router
	extHTTP         *http.Client
	proxyTransport  *http.Transport
	directTransport *http.Transport

	mu    sync.Mutex
	cache map[string]*federation.ResolvedServerName
}

func newFederationProxyTransport(r *netproxy.Router, extHTTP *http.Client, allowIP func(net.IP) bool) *federationProxyTransport {
	if r == nil {
		r = netproxy.Default()
	}
	directDialer := &net.Dialer{Timeout: exhttp.SensibleClientSettings.DialTimeout, KeepAlive: 30 * time.Second}
	proxyTP := netproxy.CloneDefaultTransport()
	proxyTP.Proxy = r.Proxy
	proxyTP.TLSHandshakeTimeout = exhttp.SensibleClientSettings.TLSHandshakeTimeout
	proxyTP.ResponseHeaderTimeout = exhttp.SensibleClientSettings.ResponseHeaderTimeout
	proxyTP.IdleConnTimeout = exhttp.SensibleClientSettings.IdleConnTimeout
	proxyTP.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if !r.IsActiveProxyDialAddr(addr) {
			return nil, errDirectDialBlocked
		}
		return directDialer.DialContext(ctx, network, addr)
	}

	directTP := netproxy.CloneDefaultTransport()
	directTP.Proxy = nil
	directTP.TLSHandshakeTimeout = exhttp.SensibleClientSettings.TLSHandshakeTimeout
	directTP.ResponseHeaderTimeout = exhttp.SensibleClientSettings.ResponseHeaderTimeout
	directTP.IdleConnTimeout = exhttp.SensibleClientSettings.IdleConnTimeout
	targetDialer := directDialer
	if allowIP != nil {
		targetDialer = &net.Dialer{
			Timeout:   exhttp.SensibleClientSettings.DialTimeout,
			KeepAlive: 30 * time.Second,
			Control:   netproxy.IPFilterControl(allowIP),
		}
	}
	directTP.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if dialAddr, ok := ctx.Value(federationDialAddrKey{}).(string); ok && dialAddr != "" {
			addr = dialAddr
		}
		return targetDialer.DialContext(ctx, network, addr)
	}

	return &federationProxyTransport{
		router:          r,
		extHTTP:         extHTTP,
		proxyTransport:  proxyTP,
		directTransport: directTP,
		cache:           make(map[string]*federation.ResolvedServerName),
	}
}

func (t *federationProxyTransport) resolve(ctx context.Context, serverName string) (*federation.ResolvedServerName, error) {
	t.mu.Lock()
	if cached := t.cache[serverName]; cached != nil {
		t.mu.Unlock()
		return cached, nil
	}
	t.mu.Unlock()

	resolved, err := resolveFederationServer(ctx, t.router, t.extHTTP, serverName)
	if err != nil {
		return nil, err
	}
	t.mu.Lock()
	t.cache[serverName] = resolved
	t.mu.Unlock()
	return resolved, nil
}

func (t *federationProxyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "matrix-federation" {
		return nil, fmt.Errorf("unsupported scheme: %s", req.URL.Scheme)
	}
	resolved, err := t.resolve(req.Context(), req.URL.Host)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve server name: %w", err)
	}
	if len(resolved.IPPort) == 0 {
		return nil, errors.New("failed to resolve server name: empty target")
	}
	dialAddr := resolved.IPPort[0]
	hostHeader := resolved.HostHeader

	probeReq := req.Clone(req.Context())
	probeReq.URL = &url.URL{Scheme: "https", Host: dialAddr}
	proxyURL, err := t.router.Proxy(probeReq)
	if err != nil {
		return nil, err
	}
	if proxyURL != nil {
		outReq := req.Clone(req.Context())
		outReq.URL.Scheme = "https"
		outReq.URL.Host = dialAddr
		outReq.Host = hostHeader
		sni := (&url.URL{Scheme: "https", Host: hostHeader}).Hostname()
		if sni != "" && !strings.EqualFold(sni, outReq.URL.Hostname()) {
			tp := t.proxyTransport.Clone()
			tp.DisableKeepAlives = true
			tlsConfig := tp.TLSClientConfig.Clone()
			if tlsConfig == nil {
				tlsConfig = &tls.Config{}
			}
			tlsConfig.ServerName = sni
			tp.TLSClientConfig = tlsConfig
			defer tp.CloseIdleConnections()
			return tp.RoundTrip(outReq)
		}
		return t.proxyTransport.RoundTrip(outReq)
	}

	outReq := req.Clone(context.WithValue(req.Context(), federationDialAddrKey{}, dialAddr))
	outReq.URL.Scheme = "https"
	outReq.URL.Host = hostHeader
	outReq.Host = hostHeader
	return t.directTransport.RoundTrip(outReq)
}

func (t *federationProxyTransport) CloseIdleConnections() {
	t.proxyTransport.CloseIdleConnections()
	t.directTransport.CloseIdleConnections()
	t.extHTTP.CloseIdleConnections()
}

func federationServerInfoEndpoints(r *netproxy.Router, httpClient *http.Client, allowIP func(net.IP) bool) serverInfoEndpoints {
	if r == nil {
		r = netproxy.Default()
	}
	newClient := func() *federation.Client {
		cli := federation.NewClient("", nil, nil, exhttp.SensibleClientSettings)
		cli.AllowIP = allowIP
		extHTTP := newFederationExtHTTPClient(r, allowIP)
		cli.ExtHTTP = extHTTP
		cli.HTTP.Transport = newFederationProxyTransport(r, extHTTP, allowIP)
		return cli
	}
	return serverInfoEndpoints{
		httpClient:   httpClient,
		wellKnownURL: wellKnownURL,
		federationGet: func(ctx context.Context, serverName string, path mautrix.PrefixableURLPath, dst any) ([]byte, *http.Response, error) {
			cli := newClient()
			defer cli.HTTP.CloseIdleConnections()
			return cli.MakeFullRequest(ctx, federation.RequestParams{ServerName: serverName, Method: http.MethodGet, Path: path, ResponseJSON: dst})
		},
		resolve: func(ctx context.Context, serverName string) (*federation.ResolvedServerName, error) {
			extHTTP := newFederationExtHTTPClient(r, allowIP)
			defer extHTTP.CloseIdleConnections()
			return resolveFederationServer(ctx, r, extHTTP, serverName)
		},
	}
}

// pendingEndpoint is a reserved ServerEndpoint slot and the URL that fills it.
type pendingEndpoint struct {
	*ServerEndpoint
	url string
}

func getClientJSON(ctx context.Context, cli *mautrix.Client, p pendingEndpoint, dst any) error {
	body, resp, err := cli.MakeFullRequestWithResp(ctx, mautrix.FullRequest{Method: http.MethodGet, URL: p.url, ResponseJSON: dst})
	p.record(resp, body, err)
	return err
}

// FetchServerInfo queries the account's homeserver. Each part is fetched
// independently, so a failing endpoint only leaves its own part unknown.
func (s *Service) FetchServerInfo(ctx context.Context) (ServerInfo, error) {
	ep := ownServerInfoEndpoints(netproxy.Default())
	defer ep.httpClient.CloseIdleConnections()
	return s.fetchServerInfo(ctx, ep)
}

func (s *Service) fetchServerInfo(ctx context.Context, ep serverInfoEndpoints) (ServerInfo, error) {
	if s.client == nil || s.client.Client == nil || s.client.Client.HomeserverURL == nil {
		return ServerInfo{}, mxerr.ErrClientUnavailable
	}
	cli := s.client.Client
	return s.collectServerInfo(ctx, ep, cli.UserID.Homeserver(), cli), nil
}

// FetchRemoteServerInfo queries another homeserver, directly from this
// device, through the requests that need no account there.
func (s *Service) FetchRemoteServerInfo(ctx context.Context, serverName string) (ServerInfo, error) {
	ep := remoteServerInfoEndpoints(netproxy.Default())
	defer ep.httpClient.CloseIdleConnections()
	return s.fetchRemoteServerInfo(ctx, ep, serverName)
}

func (s *Service) fetchRemoteServerInfo(ctx context.Context, ep serverInfoEndpoints, serverName string) (ServerInfo, error) {
	if !id.ValidateServerName(serverName) {
		return ServerInfo{}, federation.ErrInvalidServerName
	}
	return s.collectServerInfo(ctx, ep, serverName, nil), nil
}

// collectServerInfo queries serverName through cli, its account's client.
// Without one the server is remote: its client API is found through its
// discovery document and only answers requests that need no account.
func (s *Service) collectServerInfo(ctx context.Context, ep serverInfoEndpoints, serverName string, cli *mautrix.Client) ServerInfo {
	info := ServerInfo{ServerName: serverName, Remote: cli == nil}
	var (
		wg sync.WaitGroup
		// Each group keeps its slots in call order, so the list stays stable
		// although the requests finish in any order.
		clientEPs, rtcEPs, wellKnownEPs, federationEPs []*ServerEndpoint

		versions   *mautrix.RespVersions
		caps       *mautrix.RespCapabilities
		media      *mautrix.RespMediaConfig
		fedVersion *federation.RespServerVersion
		wkClient   mautrix.ClientWellKnown
		wkSupport  wellKnownSupport
	)
	reserve := func(group *[]*ServerEndpoint, rawURL string) pendingEndpoint {
		p := pendingEndpoint{ServerEndpoint: newServerEndpoint(rawURL), url: rawURL}
		*group = append(*group, p.ServerEndpoint)
		return p
	}
	run := func(part string, fn func(context.Context) error) {
		wg.Go(func() {
			partCtx, cancel := context.WithTimeout(ctx, serverInfoPartTimeout)
			defer cancel()
			if err := fn(partCtx); err != nil {
				s.log.Debug().Err(err).Str("server", serverName).Str("part", part).Msg("Failed to fetch server info")
			}
		})
	}
	wellKnown := func(name string, dst any, parsed func()) func(context.Context) error {
		p := reserve(&wellKnownEPs, ep.wellKnownURL(serverName, name))
		return func(ctx context.Context) error {
			err := getWellKnown(ctx, ep, p, dst)
			if err == nil && parsed != nil {
				parsed()
			}
			return err
		}
	}
	if serverName != "" {
		clientDiscovery := wellKnown("client", &wkClient, func() {
			info.Discovery = &ServerDiscovery{IdentityServer: strings.TrimRight(wkClient.IdentityServer.BaseURL, "/")}
		})
		if cli == nil {
			partCtx, cancel := context.WithTimeout(ctx, serverInfoPartTimeout)
			if err := clientDiscovery(partCtx); err != nil {
				s.log.Debug().Err(err).Str("server", serverName).Str("part", "well_known_client").Msg("Failed to fetch server info")
			}
			cancel()
			cli = anonymousClient(ep, serverName, wkClient.Homeserver.BaseURL)
		} else {
			run("well_known_client", clientDiscovery)
		}
		run("well_known_support", wellKnown("support", &wkSupport, func() {
			info.Support = serverSupportFrom(&wkSupport)
		}))
		run("well_known_server", wellKnown("server", nil, nil))
		run("federation_resolve", func(ctx context.Context) error {
			resolved, err := ep.resolve(ctx, serverName)
			if err == nil {
				info.FederationHost = resolved.HostHeader
			}
			return err
		})
		federationPart := func(part string, path mautrix.PrefixableURLPath, dst any) {
			p := reserve(&federationEPs, mautrix.BuildURL(&url.URL{}, path.FullPath()...).String())
			run(part, func(ctx context.Context) error {
				body, resp, err := ep.federationGet(ctx, serverName, path, dst)
				p.record(resp, body, err)
				return err
			})
		}
		federationPart("federation_version", federation.URLPath{"v1", "version"}, &fedVersion)
		federationPart("server_keys", federation.KeyURLPath{"v2", "server"}, nil)
	}
	if cli != nil {
		info.HomeserverURL = strings.TrimRight(cli.HomeserverURL.String(), "/")
		clientPart := func(part string, dst any, path ...any) {
			p := reserve(&clientEPs, cli.BuildClientURL(path...))
			run(part, func(ctx context.Context) error { return getClientJSON(ctx, cli, p, dst) })
		}
		versionEP := reserve(&clientEPs, cli.BuildClientURL("versions"))
		// The transport route depends on the fresh version response, not on the
		// cached account. Share its deadline while other server probes run.
		run("versions", func(ctx context.Context) error {
			if err := getClientJSON(ctx, cli, versionEP, &versions); err != nil {
				versions = nil
				return err
			}
			if info.Remote || versions == nil {
				return nil
			}
			endpoint, err := hicli.RTCTransportsURL(cli, versions)
			if errors.Is(err, hicli.ErrMatrixRTCUnsupported) {
				return nil
			}
			if err != nil {
				return err
			}
			var resp hicli.RTCTransportsResponse
			if err := getClientJSON(ctx, cli, reserve(&rtcEPs, endpoint), &resp); err != nil {
				return err
			}
			info.RTC.MediaChecked = resp.Transports != nil || resp.Legacy != nil
			info.RTC.Media = calls.LiveKitURLs(resp.Parsed())
			return nil
		})
		if !info.Remote {
			clientPart("capabilities", &caps, "v3", "capabilities")
			clientPart("media_config", &media, "v1", "media", "config")
		}
		login, oauth := reserve(&clientEPs, cli.BuildClientURL("v3", "login")), reserve(&clientEPs, cli.BuildClientURL("v1", "auth_metadata"))
		run("auth", func(ctx context.Context) (err error) {
			info.Auth, err = fetchServerAuth(ctx, cli, login, oauth)
			return err
		})
	}
	wg.Wait()
	parsed := parseServerCapabilities(caps, media, versions)
	if versions != nil {
		info.RTC.Support = calls.ParseRTCSupport(versions, parsed.DelayedEvents)
		if !info.Remote && cli != nil {
			// Keep the client's view current, as mautrix's Versions call does.
			cli.SpecVersions = versions
		}
		info.Versions = serverVersionsFrom(versions)
	}
	if caps != nil {
		info.Capabilities = serverCapabilityInfoFrom(caps, parsed)
	}
	if fedVersion != nil && fedVersion.Server.Name != "" {
		info.Software = &ServerSoftware{Name: fedVersion.Server.Name, Version: fedVersion.Server.Version}
	}
	for _, group := range [][]*ServerEndpoint{clientEPs, rtcEPs, wellKnownEPs, federationEPs} {
		for _, e := range group {
			info.Endpoints = append(info.Endpoints, *e)
		}
	}
	return info
}

// anonymousClient reaches a remote server's client API at the base URL its
// discovery document names, or at the server name when it names none.
func anonymousClient(ep serverInfoEndpoints, serverName, baseURL string) *mautrix.Client {
	if baseURL == "" {
		baseURL = "https://" + serverName
	}
	cli, err := mautrix.NewClient(baseURL, "", "")
	if err != nil {
		return nil
	}
	cli.Client = ep.httpClient
	return cli
}

func serverVersionsFrom(resp *mautrix.RespVersions) *ServerVersions {
	spec := slices.Clone(resp.Versions)
	slices.SortFunc(spec, func(a, b mautrix.SpecVersion) int {
		switch {
		case a.GreaterThan(b):
			return -1
		case b.GreaterThan(a):
			return 1
		}
		return 0
	})
	out := &ServerVersions{Spec: make([]string, 0, len(spec)), SlidingSync: resp.Supports(msc.SlidingSyncFeature)}
	for _, v := range spec {
		out.Spec = append(out.Spec, v.String())
	}
	for feature, enabled := range resp.UnstableFeatures {
		if enabled {
			out.UnstableFeatures = append(out.UnstableFeatures, feature)
		}
	}
	slices.Sort(out.UnstableFeatures)
	return out
}

func serverCapabilityInfoFrom(caps *mautrix.RespCapabilities, parsed ServerCapabilities) *ServerCapabilityInfo {
	var c mautrix.Capabilities
	if caps != nil && caps.Capabilities != nil {
		c = *caps.Capabilities
	}
	out := &ServerCapabilityInfo{
		ForgetForcedUponLeave: parsed.ForgetForcedUponLeave,
		ChangePassword:        c.ChangePassword.IsEnabled(),
		SetDisplayName:        parsed.CanSetDisplayName,
		SetAvatar:             parsed.CanSetAvatar,
		ThreePIDChanges:       c.ThreePIDChanges.IsEnabled(),
		UploadSizeLimit:       parsed.UploadSizeLimit,
	}
	if rv := c.RoomVersions; rv != nil {
		out.DefaultRoomVersion = rv.Default
		for v, stability := range rv.Available {
			out.RoomVersions = append(out.RoomVersions, ServerRoomVersion{Version: v, Stable: stability == mautrix.CapRoomVersionStable})
		}
		slices.SortFunc(out.RoomVersions, func(a, b ServerRoomVersion) int {
			return compareRoomVersions(a.Version, b.Version)
		})
	}
	return out
}

// compareRoomVersions orders numbered versions numerically before the
// namespaced experimental ones, which sort by name.
func compareRoomVersions(a, b string) int {
	an, aNum := roomVersionNumber(a)
	bn, bNum := roomVersionNumber(b)
	switch {
	case aNum && bNum:
		return cmp.Compare(an, bn)
	case aNum:
		return -1
	case bNum:
		return 1
	}
	return strings.Compare(a, b)
}

func roomVersionNumber(v string) (int, bool) {
	var n int
	if _, err := fmt.Sscanf(v, "%d", &n); err != nil || fmt.Sprint(n) != v {
		return 0, false
	}
	return n, true
}

// fetchServerAuth reports the login methods. The OAuth 2.0 metadata endpoint
// answering at all means the server delegates authentication to it.
func fetchServerAuth(ctx context.Context, cli *mautrix.Client, login, oauth pendingEndpoint) (*ServerAuth, error) {
	var (
		wg       sync.WaitGroup
		flows    *mautrix.RespLoginFlows
		flowsErr error
		meta     struct {
			AccountManagementURI string `json:"account_management_uri"`
		}
		oauthErr error
	)
	wg.Go(func() { flowsErr = getClientJSON(ctx, cli, login, &flows) })
	wg.Go(func() { oauthErr = getClientJSON(ctx, cli, oauth, &meta) })
	wg.Wait()
	oauthOK := oauthErr == nil
	if flowsErr != nil && !oauthOK {
		return nil, flowsErr
	}
	out := &ServerAuth{OAuth: oauthOK}
	if oauthOK {
		out.AccountManagementURL = webURLOrEmpty(meta.AccountManagementURI)
	}
	if flows != nil {
		for _, f := range flows.Flows {
			switch f.Type {
			case mautrix.AuthTypeOAuth:
				out.OAuth = true
			case mautrix.AuthTypeSSO:
				out.SSO = true
			case mautrix.AuthTypePassword:
				out.Password = true
			}
		}
	}
	return out, nil
}

// getWellKnown decodes a .well-known/matrix document into dst, or only
// records it when dst is nil. A server without one answers 404, which leaves
// dst untouched without error.
func getWellKnown(ctx context.Context, ep serverInfoEndpoints, p pendingEndpoint, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.url, nil)
	if err != nil {
		p.record(nil, nil, err)
		return err
	}
	req.Header.Set("Accept", "application/json")
	// Client discovery follows redirects via the HTTP client.
	// compat(msc4402)
	resp, err := ep.httpClient.Do(req)
	if err != nil {
		p.record(nil, nil, err)
		return err
	}
	if resp == nil {
		err = errors.New("empty response")
		p.record(nil, nil, err)
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, mautrix.WellKnownMaxSize))
	switch {
	case err != nil:
	case resp.StatusCode == http.StatusNotFound:
	case resp.StatusCode != http.StatusOK:
		err = fmt.Errorf("unexpected status %d", resp.StatusCode)
	case dst != nil:
		err = json.Unmarshal(body, dst)
	}
	p.record(resp, body, err)
	return err
}

type wellKnownSupport struct {
	Contacts []struct {
		MatrixID id.UserID `json:"matrix_id"`
		Email    string    `json:"email_address"`
		Role     string    `json:"role"`
	} `json:"contacts"`
	SupportPage string `json:"support_page"`
}

func serverSupportFrom(wk *wellKnownSupport) *ServerSupport {
	out := &ServerSupport{SupportPage: webURLOrEmpty(strings.TrimSpace(wk.SupportPage))}
	for _, c := range wk.Contacts {
		// The spec requires at least one way to reach each contact.
		if c.MatrixID == "" && c.Email == "" {
			continue
		}
		out.Contacts = append(out.Contacts, ServerContact{MatrixID: c.MatrixID, Email: c.Email, Role: c.Role})
	}
	return out
}

// UIAPageURL returns the page where the user completes e's next stage.
func (s *Service) UIAPageURL(e *uia.RequiredError) string {
	if e == nil {
		return ""
	} else if IsWebURL(e.ApprovalURL) {
		return e.ApprovalURL
	} else if s.client == nil || s.client.Client == nil {
		return ""
	}
	return webURLOrEmpty(s.client.Client.BuildURLWithQuery(mautrix.ClientURLPath{"v3", "auth", e.NextStage, "fallback", "web"}, map[string]string{"session": e.Session}))
}
