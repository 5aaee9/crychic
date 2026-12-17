// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	lksdk "github.com/livekit/server-sdk-go/v2"
	"github.com/nsgo-dev/nsgo/audio/voice"
	"maunium.net/go/mautrix"

	"crychic/internal/connstate"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

// stepError marks the step of joining a call that failed, and the server it failed at.
type stepError struct {
	failure state.CallFailure
	host    string
	err     error
}

func (e *stepError) Error() string { return e.err.Error() }
func (e *stepError) Unwrap() error { return e.err }

func failAt(failure state.CallFailure, host string, err error) error {
	if err == nil {
		return nil
	}
	return &stepError{failure: failure, host: host, err: err}
}

// sfuFailAt tags a failed call server connection with how far it got.
func sfuFailAt(endpoint string, err error) error {
	failure := state.CallFailureCallServer
	if errors.Is(err, lksdk.ErrConnectionTimeout) || errors.Is(err, lksdk.ErrTrackPublishTimeout) {
		failure = state.CallFailureMedia
	}
	return failAt(failure, urlHost(endpoint), err)
}

func urlHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// setFailure ends st as failed because of err.
func setFailure(st *state.ActiveCall, err error) {
	st.Phase = state.CallFailed
	st.Failure, st.FailureCause, st.FailureHost = failureOf(err)
	st.Missing = nil
	var unavailable *matrix.RTCUnavailableError
	if errors.As(err, &unavailable) {
		for _, f := range unavailable.Missing {
			st.Missing = append(st.Missing, FeatureKey(f))
		}
	}
}

func failureOf(err error) (state.CallFailure, state.CallCause, string) {
	var unavailable *matrix.RTCUnavailableError
	var token *matrix.CallTokenError
	var step *stepError
	switch {
	case errors.As(err, &unavailable):
		return state.CallFailureServer, state.CallCauseUnknown, ""
	case errors.Is(err, matrix.ErrNoRTCTransport):
		return state.CallFailureNoSFU, state.CallCauseUnknown, ""
	case errors.Is(err, matrix.ErrDirectCallsDisabled):
		return state.CallFailureDirectDisabled, state.CallCauseUnknown, ""
	case errors.Is(err, matrix.ErrDirectCallRelayUnavailable):
		return state.CallFailureNoRelay, state.CallCauseUnknown, ""
	case errors.Is(err, matrix.ErrCallsNotEnabled):
		return state.CallFailureNotEnabled, state.CallCauseUnknown, ""
	case errors.Is(err, voice.ErrBusy):
		return state.CallFailureAudioBusy, state.CallCauseUnknown, ""
	case errors.Is(err, voice.ErrNoDevice):
		return state.CallFailureAudioDevice, state.CallCauseUnknown, ""
	case errors.Is(err, voice.ErrDenied), errors.Is(err, voice.ErrNoUsageDescription),
		errors.Is(err, voice.ErrUnsupported), errors.Is(err, voice.ErrUnavailable):
		return state.CallFailureAudio, state.CallCauseUnknown, ""
	case errors.As(err, &token):
		return state.CallFailureToken, causeOf(err), token.Issuer
	case errors.As(err, &step):
		return step.failure, causeOf(err), step.host
	default:
		return state.CallFailureJoin, causeOf(err), ""
	}
}

// causeOf names the network trouble behind err, if it shows any.
func causeOf(err error) state.CallCause {
	var httpErr mautrix.HTTPError
	if errors.As(err, &httpErr) && httpErr.Response != nil {
		if cause, ok := statusCause(httpErr.Response.StatusCode); ok {
			return cause
		}
	}
	text := err.Error()
	// The call server's join check reports rejections only as text:
	// "unauthorized: ..." and "unavailable: ...".
	switch {
	case strings.Contains(text, "unauthorized: "):
		return state.CallCauseRefused
	case strings.Contains(text, "unavailable: "):
		return state.CallCauseServerError
	}
	switch _, p := connstate.Classify(text); p {
	case connstate.ProblemNoNetwork:
		return state.CallCauseUnreachable
	case connstate.ProblemTimeout:
		return state.CallCauseTimeout
	case connstate.ProblemCertificate:
		return state.CallCauseCertificate
	case connstate.ProblemProxy:
		return state.CallCauseProxy
	case connstate.ProblemRateLimited:
		return state.CallCauseRateLimited
	case connstate.ProblemServerDown:
		return state.CallCauseServerError
	case connstate.ProblemSessionEnded, connstate.ProblemAccountLocked, connstate.ProblemAccountSuspended:
		return state.CallCauseRefused
	default:
		return state.CallCauseUnknown
	}
}

func statusCause(code int) (state.CallCause, bool) {
	switch {
	case code == http.StatusUnauthorized, code == http.StatusForbidden:
		return state.CallCauseRefused, true
	case code == http.StatusTooManyRequests:
		return state.CallCauseRateLimited, true
	case code >= http.StatusInternalServerError:
		return state.CallCauseServerError, true
	default:
		return state.CallCauseUnknown, false
	}
}
