// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	lksdk "github.com/livekit/server-sdk-go/v2"
	"github.com/nsgo-dev/nsgo/audio/voice"
	"maunium.net/go/mautrix"

	"crychic/internal/matrix/calls"
	"crychic/internal/state"
)

func httpError(status int, code string) error {
	return mautrix.HTTPError{
		Response:  &http.Response{StatusCode: status},
		RespError: &mautrix.RespError{ErrCode: code, Err: "nope", StatusCode: status},
	}
}

func TestFailureOfNamesStepCauseAndHost(t *testing.T) {
	for _, tc := range []struct {
		name    string
		err     error
		failure state.CallFailure
		cause   state.CallCause
		host    string
	}{
		{"known reason wins over its step", failAt(state.CallFailureHomeserver, "", calls.ErrNoRTCTransport), state.CallFailureNoSFU, state.CallCauseUnknown, ""},
		{"homeserver down", failAt(state.CallFailureHomeserver, "", httpError(http.StatusBadGateway, "M_UNKNOWN")), state.CallFailureHomeserver, state.CallCauseServerError, ""},
		{"homeserver refuses token", &calls.CallTokenError{Issuer: "example.org", Err: httpError(http.StatusForbidden, "M_FORBIDDEN")}, state.CallFailureToken, state.CallCauseRefused, "example.org"},
		{"homeserver token rate limited", &calls.CallTokenError{Issuer: "example.org", Err: httpError(http.StatusTooManyRequests, "M_LIMIT_EXCEEDED")}, state.CallFailureToken, state.CallCauseRateLimited, "example.org"},
		{"call server unknown host", sfuFailAt("wss://sfu.example.org/", &net.DNSError{Err: "no such host", Name: "sfu.example.org", IsNotFound: true}), state.CallFailureCallServer, state.CallCauseUnreachable, "sfu.example.org"},
		{"signal closed", sfuFailAt("wss://sfu.example.org", &websocket.CloseError{Code: websocket.CloseAbnormalClosure, Text: "unexpected EOF"}), state.CallFailureCallServer, state.CallCauseUnreachable, "sfu.example.org"},
		{"call server silent", sfuFailAt("wss://sfu.example.org", context.DeadlineExceeded), state.CallFailureCallServer, state.CallCauseTimeout, "sfu.example.org"},
		{"no media path", sfuFailAt("wss://sfu.example.org", lksdk.ErrConnectionTimeout), state.CallFailureMedia, state.CallCauseUnknown, "sfu.example.org"},
		{"track never published", sfuFailAt("wss://10.0.0.2:7880", lksdk.ErrTrackPublishTimeout), state.CallFailureMedia, state.CallCauseUnknown, "10.0.0.2"},
		{"membership forbidden", failAt(state.CallFailureAnnounce, "", httpError(http.StatusForbidden, "M_FORBIDDEN")), state.CallFailureAnnounce, state.CallCauseRefused, ""},
		{"announce and connect both fail", errors.Join(sfuFailAt("wss://sfu.example.org", errors.New("boom")), failAt(state.CallFailureAnnounce, "", errors.New("boom"))), state.CallFailureCallServer, state.CallCauseUnknown, "sfu.example.org"},
		{"microphone busy", voice.ErrBusy, state.CallFailureAudioBusy, state.CallCauseUnknown, ""},
		{"device unplugged", voice.ErrNoDevice, state.CallFailureAudioDevice, state.CallCauseUnknown, ""},
		{"microphone unavailable", voice.ErrUnavailable, state.CallFailureAudio, state.CallCauseUnknown, ""},
		{"unexplained", errors.New("boom"), state.CallFailureJoin, state.CallCauseUnknown, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			failure, cause, host := failureOf(tc.err)
			if failure != tc.failure || cause != tc.cause || host != tc.host {
				t.Fatalf("failureOf = (%v, %v, %q), want (%v, %v, %q)", failure, cause, host, tc.failure, tc.cause, tc.host)
			}
		})
	}
}

func TestSetFailureClearsStaleDetails(t *testing.T) {
	st := state.ActiveCall{Phase: state.CallConnecting, Missing: []string{"sticky"}, FailureHost: "old.example.org"}
	setFailure(&st, failAt(state.CallFailureHomeserver, "", errors.New("boom")))
	if st.Phase != state.CallFailed || st.Failure != state.CallFailureHomeserver || st.Missing != nil || st.FailureHost != "" {
		t.Fatalf("state = %+v", st)
	}
	setFailure(&st, &calls.RTCUnavailableError{Missing: []calls.RTCFeature{calls.RTCFeatureStickyEvents}})
	if st.Failure != state.CallFailureServer || len(st.Missing) != 1 || st.Missing[0] != "sticky" {
		t.Fatalf("state = %+v", st)
	}
}

// The LiveKit SDK reports a rejected or failing call server only through the
// text of its join check; these pin the version Crychic builds with.
func TestConnectSFUReportsCallServerRejection(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		cause  state.CallCause
	}{
		{http.StatusUnauthorized, "no", state.CallCauseRefused},
		{http.StatusServiceUnavailable, "no", state.CallCauseServerError},
		{http.StatusBadGateway, "dial tcp: connection refused", state.CallCauseUnreachable},
		{http.StatusBadGateway, "upstream: i/o timeout", state.CallCauseTimeout},
		{http.StatusBadGateway, "tls: bad certificate", state.CallCauseCertificate},
		{http.StatusBadGateway, "upstream HTTP 500", state.CallCauseServerError},
	} {
		t.Run(http.StatusText(tc.status)+"/"+tc.body, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, tc.body, tc.status)
			}))
			defer srv.Close()
			endpoint := "ws" + strings.TrimPrefix(srv.URL, "http")
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			conn, err := connectSFU(ctx, endpoint, endpoint, "token", sfuEvents{})
			if err == nil {
				conn.close()
				t.Fatal("connectSFU succeeded against a rejecting server")
			}
			failure, cause, host := failureOf(sfuFailAt(endpoint, err))
			if failure != state.CallFailureCallServer || cause != tc.cause || host != "127.0.0.1" {
				t.Fatalf("failureOf(%v) = (%v, %v, %q), want (%v, %v, 127.0.0.1)", err, failure, cause, host, state.CallFailureCallServer, tc.cause)
			}
		})
	}
}
