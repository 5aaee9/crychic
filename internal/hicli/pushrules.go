// Copyright (c) 2024 Tulir Asokan
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at http://mozilla.org/MPL/2.0/.

package hicli

import (
	"context"
	"encoding/json/v2"
	"fmt"

	"github.com/rs/zerolog"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
	"maunium.net/go/mautrix/pushrules"

	"crychic/internal/hicli/database"
)

type pushRoom struct {
	ctx    context.Context
	roomID id.RoomID
	h      *HiClient
	ll     *mautrix.LazyLoadSummary
	pl     *event.PowerLevelsEventContent
}

func (p *pushRoom) GetOwnDisplayname() string {
	// TODO implement
	return ""
}

func (p *pushRoom) GetMemberCount() int {
	if p.ll == nil {
		room, err := p.h.DB.Room.Get(p.ctx, p.roomID)
		if err != nil {
			zerolog.Ctx(p.ctx).Err(err).
				Stringer("room_id", p.roomID).
				Msg("Failed to get room by ID in push rule evaluator")
		} else if room != nil {
			p.ll = room.LazyLoadSummary
		}
	}
	if p.ll != nil && p.ll.JoinedMemberCount != nil {
		return *p.ll.JoinedMemberCount
	}
	// TODO query db?
	return 0
}

func (p *pushRoom) GetEvent(id id.EventID) *event.Event {
	evt, err := p.h.DB.Event.GetByID(p.ctx, p.roomID, id)
	if err != nil {
		zerolog.Ctx(p.ctx).Err(err).
			Stringer("event_id", id).
			Msg("Failed to get event by ID in push rule evaluator")
	}
	return evt.AsRawMautrix()
}

func (p *pushRoom) GetPowerLevels() *event.PowerLevelsEventContent {
	if p.pl != nil {
		return p.pl
	}
	evt, err := p.h.DB.CurrentState.Get(p.ctx, p.roomID, event.StatePowerLevels, "")
	if err != nil {
		zerolog.Ctx(p.ctx).Err(err).
			Stringer("room_id", p.roomID).
			Msg("Failed to get power levels in push rule evaluator")
		return nil
	} else if evt == nil {
		zerolog.Ctx(p.ctx).Warn().
			Stringer("room_id", p.roomID).
			Msg("Power level event not found in push rule evaluator")
		return nil
	}
	err = json.Unmarshal(evt.Content, &p.pl)
	if err != nil {
		zerolog.Ctx(p.ctx).Err(err).
			Stringer("room_id", p.roomID).
			Msg("Failed to unmarshal power levels in push rule evaluator")
		return nil
	}
	createEvt, err := p.h.DB.CurrentState.Get(p.ctx, p.roomID, event.StateCreate, "")
	if err != nil {
		zerolog.Ctx(p.ctx).Err(err).
			Stringer("room_id", p.roomID).
			Msg("Failed to get creation content in push rule evaluator")
		return nil
	} else if createEvt == nil {
		zerolog.Ctx(p.ctx).Warn().
			Stringer("room_id", p.roomID).
			Msg("Create event not found in push rule evaluator")
		return nil
	} else if raw := createEvt.AsRawMautrix(); raw != nil {
		p.pl.CreateEvent = raw
		_ = p.pl.CreateEvent.Content.ParseRaw(event.StateCreate)
	}
	return p.pl
}

var (
	_ pushrules.EventfulRoom      = (*pushRoom)(nil)
	_ pushrules.PowerLevelfulRoom = (*pushRoom)(nil)
)

func (h *HiClient) evaluatePushRules(ctx context.Context, llSummary *mautrix.LazyLoadSummary, baseType database.UnreadType, evt *event.Event) (database.UnreadType, string) {
	if !h.firstSyncReceived && baseType == database.UnreadTypeNone {
		// Skip evaluating push rules that are unlikely to match for the initial sync
		return baseType, ""
	}
	rule := h.PushRules.Load().GetMatchingRule(&pushRoom{
		ctx:    ctx,
		roomID: evt.RoomID,
		h:      h,
		ll:     llSummary,
	}, evt)
	if rule == nil {
		return baseType, ""
	}
	combinedRuleID := fmt.Sprintf("%s:%s", rule.Type, rule.RuleID)
	should := rule.GetActions().Should()
	if should.Highlight {
		msg, ok := evt.Content.Parsed.(*event.MessageEventContent)
		// TODO make the number configurable and/or consider room settings?
		if ok && msg.Mentions != nil && len(msg.Mentions.UserIDs) > 15 {
			return baseType, "gomuks:suppress_mention_spam"
		}
	}
	if should.Notify {
		baseType |= database.UnreadTypeNotify
	}
	if should.Highlight {
		baseType |= database.UnreadTypeHighlight
	}
	if should.PlaySound {
		baseType |= database.UnreadTypeSound
	}
	return baseType, combinedRuleID
}

func (h *HiClient) LoadPushRules(ctx context.Context) {
	rules, err := h.Client.GetPushRules(ctx)
	if err != nil {
		zerolog.Ctx(ctx).Err(err).Msg("Failed to load push rules")
		return
	}
	h.receiveNewPushRules(ctx, rules)
	zerolog.Ctx(ctx).Debug().Msg("Updated push rules from fetch")
}

func (h *HiClient) loadStoredPushRules(ctx context.Context) {
	pushRules, err := h.DB.AccountData.GetGlobal(ctx, h.Account.UserID, event.AccountDataPushRules)
	if err != nil {
		zerolog.Ctx(ctx).Err(err).Msg("Failed to load stored push rules")
	} else if pushRules != nil {
		var rs pushrules.EventContent
		err = json.Unmarshal(pushRules.Content, &rs)
		if err != nil {
			zerolog.Ctx(ctx).Err(err).Msg("Failed to unmarshal stored push rules")
		} else {
			h.receiveNewPushRules(ctx, rs.Ruleset)
			zerolog.Ctx(ctx).Debug().Msg("Loaded push rules from database")
		}
	}
}

func (h *HiClient) receiveNewPushRules(ctx context.Context, rules *pushrules.PushRuleset) {
	h.PushRules.Store(rules)
	// TODO set mute flag in rooms
}

// FetchPushEvent retrieves a single event from the homeserver, decrypts it in
// memory if local Megolm keys are available, and evaluates the account's stored
// push rules without writing to matrix.db. Callers fall back to sync on error
// (for example, missing room keys or unjoined invite rooms).
func (h *HiClient) FetchPushEvent(ctx context.Context, roomID id.RoomID, eventID id.EventID) (*database.Event, database.UnreadType, error) {
	if h.Client == nil || h.Account == nil {
		return nil, database.UnreadTypeNone, fmt.Errorf("client not loaded")
	}
	rules := h.PushRules.Load()
	if rules == nil {
		return nil, database.UnreadTypeNone, fmt.Errorf("push rules not loaded")
	}
	serverEvt, err := h.Client.GetEvent(ctx, roomID, eventID)
	if err != nil {
		return nil, database.UnreadTypeNone, err
	}
	if serverEvt == nil || serverEvt.Type.Type == "" {
		return nil, database.UnreadTypeNone, fmt.Errorf("empty event response")
	}
	if serverEvt.RoomID == "" {
		serverEvt.RoomID = roomID
	}
	dbEvt := database.MautrixToEvent(serverEvt)
	evalEvt := serverEvt
	if h.syncCryptoEnabled() && serverEvt.Type == event.EventEncrypted && (dbEvt.RedactedBy == "" || len(dbEvt.Content) > 2) {
		decryptedEvt, decErr := h.decryptEventInto(ctx, serverEvt, dbEvt)
		if decErr != nil {
			return dbEvt, database.UnreadTypeNone, decErr
		}
		evalEvt = decryptedEvt
	} else {
		_ = serverEvt.Content.ParseRaw(serverEvt.Type)
	}
	if evalEvt.Sender == h.Account.UserID || evalEvt.Unsigned.ElementSoftFailed || dbEvt.RedactedBy != "" {
		return dbEvt, database.UnreadTypeNone, nil
	}
	rule := rules.GetMatchingRule(&pushRoom{
		ctx:    ctx,
		roomID: roomID,
		h:      h,
	}, evalEvt)
	if rule == nil {
		return dbEvt, database.UnreadTypeNone, nil
	}
	should := rule.GetActions().Should()
	var unread database.UnreadType
	if should.Highlight {
		msg, ok := evalEvt.Content.Parsed.(*event.MessageEventContent)
		if ok && msg.Mentions != nil && len(msg.Mentions.UserIDs) > 15 {
			return dbEvt, database.UnreadTypeNone, nil
		}
		unread |= database.UnreadTypeHighlight
	}
	if should.Notify {
		unread |= database.UnreadTypeNotify
	}
	if should.PlaySound {
		unread |= database.UnreadTypeSound
	}
	return dbEvt, unread, nil
}
