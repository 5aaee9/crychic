// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package calls

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"maunium.net/go/mautrix"

	"crychic/internal/hicli"
	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/matrix/delayed"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/matrix/rtcwire"

	"crychic/internal/msc"
)

// RTCAPI is the MatrixRTC dialect the homeserver speaks.
type RTCAPI uint8

const (
	RTCUnsupported RTCAPI = iota
	// RTCUnstable is MSC4143 under its unstable identifiers.
	RTCUnstable
	// RTCStable is MSC4143 under its stable identifiers.
	RTCStable
)

// RTCFeature is a homeserver feature that calls depend on.
type RTCFeature uint8

const (
	RTCFeatureMatrixRTC RTCFeature = iota + 1
	RTCFeatureStickyEvents
	RTCFeatureDelayedEvents
)

// RTCSupport says whether calls work on this account and what is missing.
type RTCSupport struct {
	API     RTCAPI
	Delayed delayed.Support
	// Missing lists the absent features, in RTCFeature order.
	Missing []RTCFeature
}

// Available reports whether nothing a call needs is missing, apart from an SFU.
func (r RTCSupport) Available() bool { return len(r.Missing) == 0 }

// ParseRTCSupport reads calling support from /versions and the delayed events support.
func ParseRTCSupport(versions *mautrix.RespVersions, support delayed.Support) RTCSupport {
	out := RTCSupport{Delayed: support}
	switch {
	case versions.Supports(msc.MatrixRTCStableFeature):
		out.API = RTCStable
	case versions.Supports(msc.MatrixRTCFeature):
		out.API = RTCUnstable
	default:
		out.Missing = append(out.Missing, RTCFeatureMatrixRTC)
	}
	if !versions.Supports(msc.StickyEventsFeature) {
		out.Missing = append(out.Missing, RTCFeatureStickyEvents)
	}
	if !support.Available() {
		out.Missing = append(out.Missing, RTCFeatureDelayedEvents)
	}
	return out
}

// RTCSupport returns the homeserver's MatrixRTC support for the account.
func (s *Calls) RTCSupport() RTCSupport {
	delayedEvents := s.host.DelayedEvents()
	var versions *mautrix.RespVersions
	if s.client() != nil && s.client().Client != nil {
		versions = s.client().Client.SpecVersions
	}
	return ParseRTCSupport(versions, delayedEvents)
}

// ErrRTCUnsupported means the homeserver lacks a feature calls need.
var ErrRTCUnsupported = errors.New("this homeserver does not support calls")

// ErrNoRTCTransport means the homeserver offers no SFU to publish on.
var ErrNoRTCTransport = errors.New("this homeserver does not offer a call server")

// LiveKitURLs lists the WebSocket URLs of the m.livekit transports.
func LiveKitURLs(transports []jsoncmd.RTCTransport) []string {
	var out []string
	for _, t := range transports {
		if t.Type == rtcwire.LiveKit && (validURL(t.URL, "wss") || validURL(t.URL, "ws")) && !slices.Contains(out, t.URL) {
			out = append(out, t.URL)
		}
	}
	return out
}

func validURL(raw, scheme string) bool {
	u, err := url.Parse(raw)
	return err == nil && u != nil && u.Scheme == scheme && u.Hostname() != "" && u.User == nil && !strings.ContainsAny(raw, "?#\\")
}

// RTCTransports returns the LiveKit SFU URLs the homeserver offers.
func (s *Calls) RTCTransports(ctx context.Context) ([]string, error) {
	if s.client() == nil || s.client().API == nil {
		return nil, mxerr.ErrClientUnavailable
	}
	resp, err := s.client().API.GetRTCTransports(ctx)
	switch {
	case errors.Is(err, hicli.ErrMatrixRTCUnsupported):
		return nil, ErrRTCUnsupported
	case errors.Is(err, mautrix.MUnrecognized) || mxerr.IsHTTPStatus(err, http.StatusNotFound):
		return nil, ErrNoRTCTransport
	case err != nil:
		return nil, err
	}
	urls := LiveKitURLs(resp.Transports)
	if len(urls) == 0 {
		return nil, ErrNoRTCTransport
	}
	return urls, nil
}

// LiveKitToken returns a LiveKit JWT for the SFU at req.URL.
func (s *Calls) LiveKitToken(ctx context.Context, req *mautrix.ReqRTCLivekitGetToken) (string, error) {
	if s.client() == nil || s.client().API == nil {
		return "", mxerr.ErrClientUnavailable
	}
	resp, err := s.client().API.RTCLivekitGetToken(ctx, req)
	if errors.Is(err, hicli.ErrMatrixRTCUnsupported) {
		return "", ErrRTCUnsupported
	} else if err != nil {
		return "", err
	}
	if resp.JWT == "" {
		return "", errors.New("homeserver returned no call token")
	}
	return resp.JWT, nil
}

// delegateDelayedLeave hands a scheduled leave to the homeserver for the SFU at req.URL.
func (s *Calls) delegateDelayedLeave(ctx context.Context, req *mautrix.ReqRTCLivekitDelegateDelayedLeave) error {
	if s.client() == nil || s.client().API == nil {
		return mxerr.ErrClientUnavailable
	}
	_, err := s.client().API.RTCLivekitDelegateDelayedLeave(ctx, req)
	return err
}
