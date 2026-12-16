// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli"
	"crychic/internal/msc"
)

// This file speaks MSC4140 to the homeserver and nothing else: it knows the
// endpoints of each dialect, not what is scheduled or why.

var (
	mDelayTooLarge         = mautrix.RespError{ErrCode: msc.DelayTooLarge.Stable}
	mDelayTooLargeUnstable = mautrix.RespError{ErrCode: msc.DelayTooLarge.Unstable}
	// mMaxDelayExceeded is what servers on the pre-acceptance draft return.
	mMaxDelayExceeded = mautrix.RespError{ErrCode: "M_MAX_DELAY_EXCEEDED"}
)

// DelayedEventOutcome is what has become of a delayed event.
type DelayedEventOutcome uint8

const (
	// DelayedEventScheduled is still waiting for its send time.
	DelayedEventScheduled DelayedEventOutcome = iota
	// DelayedEventSent was sent into the room.
	DelayedEventSent
	// DelayedEventCancelled was cancelled by a client.
	DelayedEventCancelled
	// DelayedEventFailed was cancelled because sending it failed.
	DelayedEventFailed
)

// DelayedEventStatus is a delayed event as the homeserver reports it.
type DelayedEventStatus struct {
	Outcome DelayedEventOutcome
	// SendAt is when a scheduled event is due; zero when unknown.
	SendAt time.Time
	// EventID is the sent event's ID, when the server reports it.
	EventID id.EventID
	// Err is why sending failed, for DelayedEventFailed.
	Err error
}

// delayedEventsPrefix is the path in front of the endpoints of api. The
// scheduling endpoint is under v3 and the others under v1 once stable.
func delayedEventsPrefix(api DelayedEventsAPI, scheduling bool) []any {
	switch {
	case api == DelayedEventsUnstable:
		return []any{"unstable", msc.DelayedEventsEndpoint.Unstable}
	case scheduling:
		return []any{"v3"}
	default:
		return []any{"v1"}
	}
}

type reqScheduleDelayedEvent struct {
	DelayMS int64 `json:"delay_ms"`
	Content any   `json:"content"`
}

type respScheduleDelayedEvent struct {
	DelayID id.DelayID `json:"delay_id"`
}

// scheduleDelayedEvent asks the homeserver to send a message event of
// evtType with content into roomID after delay, and returns its delay ID.
// A positive sticky keeps the sent event sticky that long; txnID makes retries idempotent.
func scheduleDelayedEvent(
	ctx context.Context,
	cli *mautrix.Client,
	api DelayedEventsAPI,
	roomID id.RoomID,
	evtType event.Type,
	content any,
	delay, sticky time.Duration,
	txnID string,
) (id.DelayID, error) {
	if delay <= 0 {
		return "", ErrDelayTooLarge
	}
	// A 429 here usually means the scheduled-event limit, whose Retry-After
	// is the next scheduled send time; waiting that out would freeze the send.
	ctx = mautrix.WithMaxRetries(ctx, 0)
	var delayID id.DelayID
	var err error
	switch api {
	case DelayedEventsLegacy:
		// mautrix's sender always sends MSC4354's parameter, so the query is built here.
		var resp mautrix.RespSendEvent
		url := cli.BuildURLWithQuery(mautrix.ClientURLPath{"v3", "rooms", roomID, "send", evtType.String(), txnID}, hicli.StickyQuery(sticky, delay))
		_, err = cli.MakeRequest(ctx, http.MethodPut, url, content, &resp)
		delayID = resp.UnstableDelayID
	case DelayedEventsUnstable, DelayedEventsStable:
		path := append(delayedEventsPrefix(api, true), "rooms", roomID, "delayed_event", evtType.String(), txnID)
		var resp respScheduleDelayedEvent
		_, err = cli.MakeRequest(ctx, http.MethodPut, cli.BuildURLWithQuery(mautrix.ClientURLPath(path), hicli.StickyQuery(sticky, 0)), &reqScheduleDelayedEvent{
			DelayMS: delay.Milliseconds(),
			Content: content,
		}, &resp)
		delayID = resp.DelayID
	default:
		return "", ErrDelayedEventsUnsupported
	}
	if err != nil {
		return "", classifyDelayedEventError(err)
	}
	if delayID == "" {
		return "", errors.New("homeserver did not return a delay ID")
	}
	return delayID, nil
}

// updateDelayedEvent sends, cancels or restarts a scheduled delayed event.
// Repeating an action that already happened succeeds, per MSC4140.
func updateDelayedEvent(ctx context.Context, cli *mautrix.Client, api DelayedEventsAPI, delayID id.DelayID, action event.DelayAction) error {
	if delayID == "" {
		return ErrDelayedEventNotFound
	}
	var err error
	switch api {
	case DelayedEventsLegacy:
		_, err = cli.UpdateDelayedEvent(ctx, &mautrix.ReqUpdateDelayedEvent{DelayID: delayID, Action: action})
	case DelayedEventsUnstable, DelayedEventsStable:
		path := append(delayedEventsPrefix(api, false), "delayed_events", delayID, string(action))
		_, err = cli.MakeRequest(ctx, http.MethodPost, cli.BuildClientURL(path...), struct{}{}, nil)
	default:
		return ErrDelayedEventsUnsupported
	}
	if err != nil {
		return classifyDelayedEventError(err)
	}
	return nil
}

type delayedEventError struct {
	ErrCode string `json:"errcode"`
	Err     string `json:"error"`
}

type respDelayedEvent struct {
	DelayMS        int64 `json:"delay_ms"`
	DelayedSinceTS int64 `json:"delayed_since_ts"`
	Finalised      *struct {
		Error   *delayedEventError `json:"error"`
		EventID id.EventID         `json:"event_id"`
	} `json:"finalised"`
}

// lookupDelayedEvent reports what has become of a delayed event.
func lookupDelayedEvent(ctx context.Context, cli *mautrix.Client, api DelayedEventsAPI, delayID id.DelayID) (DelayedEventStatus, error) {
	if delayID == "" {
		return DelayedEventStatus{}, ErrDelayedEventNotFound
	}
	switch api {
	case DelayedEventsLegacy:
		resp, err := cli.DelayedEvents(ctx, &mautrix.ReqDelayedEvents{DelayID: delayID})
		if err != nil {
			return DelayedEventStatus{}, classifyDelayedEventError(err)
		}
		return legacyDelayedEventStatus(resp, delayID)
	case DelayedEventsUnstable, DelayedEventsStable:
		path := append(delayedEventsPrefix(api, false), "delayed_events", delayID)
		var resp respDelayedEvent
		if _, err := cli.MakeRequest(ctx, http.MethodGet, cli.BuildClientURL(path...), nil, &resp); err != nil {
			return DelayedEventStatus{}, classifyDelayedEventError(err)
		}
		return resp.status(), nil
	default:
		return DelayedEventStatus{}, ErrDelayedEventsUnsupported
	}
}

func (r respDelayedEvent) status() DelayedEventStatus {
	f := r.Finalised
	switch {
	case f == nil:
		var sendAt time.Time
		if r.DelayedSinceTS > 0 {
			sendAt = time.UnixMilli(r.DelayedSinceTS + r.DelayMS)
		}
		return DelayedEventStatus{Outcome: DelayedEventScheduled, SendAt: sendAt}
	case f.Error != nil:
		return DelayedEventStatus{Outcome: DelayedEventFailed, Err: mautrix.RespError{ErrCode: f.Error.ErrCode, Err: f.Error.Err}}
	case f.EventID != "":
		return DelayedEventStatus{Outcome: DelayedEventSent, EventID: f.EventID}
	default:
		return DelayedEventStatus{Outcome: DelayedEventCancelled}
	}
}

func legacyDelayedEventStatus(resp *mautrix.RespDelayedEvents, delayID id.DelayID) (DelayedEventStatus, error) {
	if resp == nil {
		return DelayedEventStatus{}, ErrDelayedEventNotFound
	}
	for _, e := range resp.Scheduled {
		if e != nil && e.DelayID == delayID {
			var sendAt time.Time
			if since := e.RunningSince.UnixMilli(); since > 0 {
				sendAt = time.UnixMilli(since + e.Delay)
			}
			return DelayedEventStatus{Outcome: DelayedEventScheduled, SendAt: sendAt}, nil
		}
	}
	for _, f := range resp.Finalised {
		if f == nil || f.DelayedEvent == nil || f.DelayedEvent.DelayID != delayID {
			continue
		}
		switch {
		case f.Outcome == event.DelayOutcomeSend:
			return DelayedEventStatus{Outcome: DelayedEventSent, EventID: f.EventID}, nil
		case f.Reason == event.DelayReasonError:
			var e delayedEventError
			if len(f.Error) > 0 {
				_ = json.Unmarshal(f.Error, &e)
			}
			return DelayedEventStatus{Outcome: DelayedEventFailed, Err: mautrix.RespError{ErrCode: e.ErrCode, Err: e.Err}}, nil
		default:
			return DelayedEventStatus{Outcome: DelayedEventCancelled}, nil
		}
	}
	return DelayedEventStatus{}, ErrDelayedEventNotFound
}

// classifyDelayedEventError maps MSC4140's error responses to sentinels the
// UI can explain, keeping the original error in the chain.
func classifyDelayedEventError(err error) error {
	var sentinel error
	switch {
	case errors.Is(err, mDelayTooLarge), errors.Is(err, mDelayTooLargeUnstable), errors.Is(err, mMaxDelayExceeded):
		sentinel = ErrDelayTooLarge
	case errors.Is(err, mautrix.MLimitExceeded):
		sentinel = ErrTooManyScheduled
	case errors.Is(err, mautrix.MNotFound):
		sentinel = ErrDelayedEventNotFound
	case isHTTPStatus(err, http.StatusConflict):
		sentinel = ErrDelayedEventFinalised
	case isEndpointUnsupported(err):
		sentinel = ErrDelayedEventsUnsupported
	default:
		return err
	}
	return errors.Join(sentinel, err)
}

func isHTTPStatus(err error, status int) bool {
	var httpErr mautrix.HTTPError
	return errors.As(err, &httpErr) && httpErr.IsStatus(status)
}
