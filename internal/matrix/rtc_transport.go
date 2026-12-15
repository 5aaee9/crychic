// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"maunium.net/go/mautrix"

	"crychic/internal/hicli"
	"crychic/internal/hicli/jsoncmd"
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
	Delayed DelayedEventsSupport
	// Missing lists the absent features, in RTCFeature order.
	Missing []RTCFeature
}

// Available reports whether nothing a call needs is missing, apart from an SFU.
func (r RTCSupport) Available() bool { return len(r.Missing) == 0 }

func parseRTCSupport(versions *mautrix.RespVersions, delayed DelayedEventsSupport) RTCSupport {
	out := RTCSupport{Delayed: delayed}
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
	if !delayed.Available() {
		out.Missing = append(out.Missing, RTCFeatureDelayedEvents)
	}
	return out
}

// RTCSupport returns the homeserver's MatrixRTC support for the account.
func (s *Service) RTCSupport() RTCSupport {
	caps := s.ServerCapabilities()
	var versions *mautrix.RespVersions
	if s.client != nil && s.client.Client != nil {
		versions = s.client.Client.SpecVersions
	}
	return parseRTCSupport(versions, caps.DelayedEvents)
}

// ErrRTCUnsupported means the homeserver lacks a feature calls need.
var ErrRTCUnsupported = errors.New("this homeserver does not support calls")

// ErrNoRTCTransport means the homeserver offers no SFU to publish on.
var ErrNoRTCTransport = errors.New("this homeserver does not offer a call server")

type callEndpoints struct{ media, services []string }

func liveKitEndpoints(transports []jsoncmd.RTCTransport) callEndpoints {
	var out callEndpoints
	for _, t := range transports {
		if t.Type != rtcwire.LiveKit {
			continue
		}
		if (validLegacyURL(t.URL, "wss") || validLegacyURL(t.URL, "ws")) && !slices.Contains(out.media, t.URL) {
			out.media = append(out.media, t.URL)
		}
		if validLegacyURL(t.ServiceURL, "https") && !slices.Contains(out.services, t.ServiceURL) {
			out.services = append(out.services, t.ServiceURL)
		}
	}
	return out
}
func (s *Service) rtcEndpoints(ctx context.Context) (callEndpoints, error) {
	if s.client == nil || s.client.API == nil {
		return callEndpoints{}, ErrClientUnavailable
	}
	resp, err := s.client.API.GetRTCTransports(ctx)
	switch {
	case errors.Is(err, hicli.ErrMatrixRTCUnsupported):
		return callEndpoints{}, ErrRTCUnsupported
	case errors.Is(err, mautrix.MUnrecognized) || isHTTPStatus(err, http.StatusNotFound):
		return callEndpoints{}, ErrNoRTCTransport
	case err != nil:
		return callEndpoints{}, err
	}
	return liveKitEndpoints(resp.Transports), nil
}
func (s *Service) RTCTransports(ctx context.Context) ([]string, error) {
	endpoints, err := s.rtcEndpoints(ctx)
	if err == nil && len(endpoints.media) == 0 {
		return nil, ErrNoRTCTransport
	}
	return endpoints.media, err
}

// LiveKitToken returns a LiveKit JWT for the SFU at req.URL.
func (s *Service) LiveKitToken(ctx context.Context, req *mautrix.ReqRTCLivekitGetToken) (string, error) {
	if s.client == nil || s.client.API == nil {
		return "", ErrClientUnavailable
	}
	resp, err := s.client.API.RTCLivekitGetToken(ctx, req)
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
func (s *Service) delegateDelayedLeave(ctx context.Context, req *mautrix.ReqRTCLivekitDelegateDelayedLeave) error {
	if s.client == nil || s.client.API == nil {
		return ErrClientUnavailable
	}
	_, err := s.client.API.RTCLivekitDelegateDelayedLeave(ctx, req)
	return err
}
