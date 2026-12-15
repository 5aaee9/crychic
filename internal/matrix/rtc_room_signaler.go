// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli"
	"crychic/internal/matrix/rtcwire"

	"crychic/internal/msc"
)

// userScopedStateVersion reports room versions in which state keys starting
// with a user ID belong to that user.
func userScopedStateVersion(version string) bool {
	for _, prefix := range []string{msc.OwnedStateRoomVersion.Unstable, msc.UserStateRoomVersion.Unstable} {
		if version == prefix || strings.HasPrefix(version, prefix+".") {
			return true
		}
	}
	return false
}

func roomMemberKey(c *CallSession, version string) string {
	key := rtcwire.StateKey(string(c.UserID), string(c.DeviceID))
	if userScopedStateVersion(version) {
		return strings.TrimPrefix(key, "_")
	}
	return key
}

// CallSession.mu serializes membership writes and replacement of the leave timer.
type roomSignaler struct {
	cli       *mautrix.Client
	c         *CallSession
	delayed   DelayedEventsAPI
	key       string
	createdMS int64
	delay     time.Duration
}

func newRoomSignaler(s *Service, c *CallSession, delayed DelayedEventsAPI) callSignaler {
	var version string
	if r, err := s.client.DB.Room.Get(context.Background(), c.RoomID); err == nil && r != nil && r.CreationContent != nil {
		version = string(r.CreationContent.RoomVersion)
	}
	return &roomSignaler{cli: s.client.Client, c: c, delayed: delayed, key: roomMemberKey(c, version)}
}

func (g *roomSignaler) sendMember(ctx context.Context, roomID id.RoomID, content rtcwire.Membership) error {
	typ := event.Type{Type: rtcwire.RoomStateEvent, Class: event.StateEventType}
	if content.LeaveReason != nil {
		_, err := g.cli.SendStateEvent(ctx, roomID, typ, g.key, rtcwire.EncodeLeave())
		return err
	}
	if g.delayed == DelayedEventsUnsupported {
		return ErrDelayedEventsUnsupported
	}
	c := g.c
	now := c.now().UnixMilli()
	ttl := rtcwire.DefaultExpiresMS
	if g.createdMS != 0 {
		ttl += max(0, now-g.createdMS)
	}
	raw, err := rtcwire.EncodeJoin(string(c.UserID), string(c.DeviceID), string(roomID), c.SFU.ServiceURL, cmp.Or(c.publishURL, c.SFU.URL), c.roomFocusSelection, g.createdMS, ttl)
	if err != nil {
		return err
	}
	resp, err := g.cli.SendStateEvent(ctx, roomID, typ, g.key, raw)
	if err != nil {
		return err
	}
	c.memberEvent = resp.EventID
	if g.createdMS == 0 {
		g.createdMS = now
	}

	// A write to this state tuple can cancel its pending leave, including on renewal.
	err = g.updateLeave(ctx, c.delayID, event.DelayActionRestart)
	if errors.Is(err, ErrDelayedEventNotFound) || errors.Is(err, ErrDelayedEventFinalised) {
		var next id.DelayID
		next, err = g.scheduleLeave(ctx, roomID, c.leaveContent(LeaveReasonDelayedLeave), g.delay)
		if err == nil {
			c.delayID = next
		}
	}
	if err != nil {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), callLeaveOnExitTimeout)
		defer cancel()
		_, leaveErr := g.cli.SendStateEvent(cleanup, roomID, typ, g.key, rtcwire.EncodeLeave())
		return errors.Join(fmt.Errorf("restart room call leave: %w", err), leaveErr)
	}
	return nil
}

func (g *roomSignaler) scheduleLeave(ctx context.Context, roomID id.RoomID, _ rtcwire.Membership, delay time.Duration) (id.DelayID, error) {
	if delay <= 0 {
		return "", ErrDelayTooLarge
	}
	ctx = mautrix.WithMaxRetries(ctx, 0)
	var resp respScheduleDelayedEvent
	var err error
	switch g.delayed {
	case DelayedEventsLegacy:
		path := mautrix.ClientURLPath{"v3", "rooms", roomID, "state", rtcwire.RoomStateEvent, g.key}
		url := g.cli.BuildURLWithQuery(path, hicli.StickyQuery(0, delay))
		_, err = g.cli.MakeRequest(ctx, http.MethodPut, url, rtcwire.EncodeLeave(), &resp)
	case DelayedEventsStable, DelayedEventsUnstable:
		path := append(delayedEventsPrefix(g.delayed, true), "rooms", roomID, "delayed_event", rtcwire.RoomStateEvent, "crychic-rtc-"+g.cli.TxnID())
		body := struct {
			reqScheduleDelayedEvent
			StateKey string `json:"state_key"`
		}{reqScheduleDelayedEvent{DelayMS: delay.Milliseconds(), Content: rtcwire.EncodeLeave()}, g.key}
		_, err = g.cli.MakeRequest(ctx, http.MethodPut, g.cli.BuildClientURL(path...), &body, &resp)
	default:
		return "", ErrDelayedEventsUnsupported
	}
	if err != nil {
		return "", classifyDelayedEventError(err)
	}
	if resp.DelayID == "" {
		return "", fmt.Errorf("no delay ID for room call leave: %w", ErrDelayedEventsUnsupported)
	}
	g.delay = delay
	return resp.DelayID, nil
}

func (g *roomSignaler) updateLeave(ctx context.Context, delayID id.DelayID, action event.DelayAction) error {
	return updateDelayedEvent(ctx, g.cli, g.delayed, delayID, action)
}

func (*roomSignaler) delegateLeave(context.Context, *mautrix.ReqRTCLivekitDelegateDelayedLeave) error {
	return ErrRTCUnsupported
}
