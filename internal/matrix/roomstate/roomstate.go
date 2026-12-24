// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package roomstate keeps what the current state of an account's rooms says:
// members and the names to show for them, power levels, join rules, bot
// commands and pending invites.
package roomstate

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli"
	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/matrix/pronouns"
	"crychic/internal/state"
)

type Member struct {
	DisplayName string
	AvatarMXC   id.ContentURIString
	Pronouns    string
	Membership  string
}

// Profile is how a member shows in a room. Name is empty when they set
// no display name there.
type Profile struct {
	Name      string
	AvatarMXC id.ContentURIString
}

// HistoryVisibility is a room's current m.room.history_visibility.
type HistoryVisibility struct {
	Value   event.HistoryVisibility
	EventID id.EventID
}

// Cache keeps what the current state events of the rooms say. Its
// lock may be taken inside the store lock, so nothing that takes the store
// lock may run while it is held.
type Cache struct {
	client func() *hicli.HiClient

	mu          sync.Mutex
	memberNames map[id.RoomID]map[id.UserID]Member
	// memberNameKeys counts joined and invited members by folded display
	// name, for the clash check in member_names.go.
	memberNameKeys map[id.RoomID]map[string]int
	// noNameDisambiguation drops the user ID that a shared display name
	// would otherwise get.
	noNameDisambiguation      bool
	thirdPartyInvites         map[id.RoomID]map[string]ThirdPartyInvite
	exchangedThirdPartyTokens map[id.RoomID]map[string]struct{}
	powerLevels               map[id.RoomID]*event.PowerLevelsEventContent
	createEvents              map[id.RoomID]*event.Event
	botCommands               botCommandCache
	// joinRules and canonicalAliases hold what this device just set, until
	// sync reports the room's new state.
	joinRules         map[id.RoomID]event.JoinRule
	canonicalAliases  map[id.RoomID]event.CanonicalAliasEventContent
	roomJoinRules     map[id.RoomID]event.JoinRule
	historyVisibility map[id.RoomID]HistoryVisibility
}

func New(client func() *hicli.HiClient) *Cache {
	return &Cache{
		client:                    client,
		memberNames:               make(map[id.RoomID]map[id.UserID]Member),
		memberNameKeys:            make(map[id.RoomID]map[string]int),
		thirdPartyInvites:         make(map[id.RoomID]map[string]ThirdPartyInvite),
		exchangedThirdPartyTokens: make(map[id.RoomID]map[string]struct{}),
		powerLevels:               make(map[id.RoomID]*event.PowerLevelsEventContent),
		createEvents:              make(map[id.RoomID]*event.Event),
		botCommands:               make(botCommandCache),
		joinRules:                 make(map[id.RoomID]event.JoinRule),
		canonicalAliases:          make(map[id.RoomID]event.CanonicalAliasEventContent),
		roomJoinRules:             make(map[id.RoomID]event.JoinRule),
		historyVisibility:         make(map[id.RoomID]HistoryVisibility),
	}
}

// Put records one current state event of roomID.
func (c *Cache) Put(roomID id.RoomID, ev *database.Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.putLocked(roomID, ev)
}

// Apply records current state events of roomID and returns its members.
func (c *Cache) Apply(roomID id.RoomID, evts []*database.Event, encrypted bool) []state.Member {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, ev := range evts {
		c.putLocked(roomID, ev)
	}
	return c.membersLocked(roomID, encrypted)
}

// ApplySync records the events of a sync batch that are current state. When
// they change who is in the room or what members may do, it returns the new
// member list and true.
func (c *Cache) ApplySync(roomID id.RoomID, sr *jsoncmd.SyncRoom, encrypted bool) ([]state.Member, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	changed := false
	for _, ev := range sr.Events {
		if ev == nil {
			continue
		}
		if ev.StateKey != nil {
			if rowID, ok := sr.State[ev.GetType()][*ev.StateKey]; ok && rowID == ev.RowID {
				c.putLocked(roomID, ev)
				switch ev.Type {
				case event.StateMember.Type, event.StatePowerLevels.Type, event.StateCreate.Type, event.StateEncryption.Type:
					changed = true
				}
			}
		}
		if ev.Type == event.StateMSC4391BotCommand.Type && ev.RedactedBy != "" {
			c.botCommands.redact(roomID, ev.ID)
		}
	}
	if !changed {
		return nil, false
	}
	return c.membersLocked(roomID, encrypted), true
}

// Evict forgets what is read back from the database when a room is loaded
// again.
func (c *Cache) Evict(roomIDs []id.RoomID) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, rid := range roomIDs {
		c.evictLocked(rid)
	}
}

func (c *Cache) evictLocked(roomID id.RoomID) {
	delete(c.memberNames, roomID)
	delete(c.memberNameKeys, roomID)
	delete(c.thirdPartyInvites, roomID)
	delete(c.exchangedThirdPartyTokens, roomID)
	delete(c.powerLevels, roomID)
	delete(c.createEvents, roomID)
	delete(c.botCommands, roomID)
}

// Drop forgets rooms the user left.
func (c *Cache) Drop(roomIDs []id.RoomID) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, rid := range roomIDs {
		c.evictLocked(rid)
		delete(c.joinRules, rid)
		delete(c.roomJoinRules, rid)
		delete(c.historyVisibility, rid)
		delete(c.canonicalAliases, rid)
	}
}

func (c *Cache) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.memberNames)
	clear(c.memberNameKeys)
	clear(c.thirdPartyInvites)
	clear(c.exchangedThirdPartyTokens)
	clear(c.powerLevels)
	clear(c.createEvents)
	clear(c.botCommands)
	clear(c.joinRules)
	clear(c.roomJoinRules)
	clear(c.historyVisibility)
	clear(c.canonicalAliases)
}

func (c *Cache) putLocked(roomID id.RoomID, ev *database.Event) {
	if ev == nil || ev.StateKey == nil {
		return
	}
	switch ev.Type {
	case event.StateThirdPartyInvite.Type:
		c.putThirdPartyInviteLocked(roomID, ev)
	case event.StateMember.Type:
		if tok := exchangedThirdPartyToken(ev); tok != "" {
			if c.exchangedThirdPartyTokens[roomID] == nil {
				c.exchangedThirdPartyTokens[roomID] = make(map[string]struct{})
			}
			c.exchangedThirdPartyTokens[roomID][tok] = struct{}{}
			delete(c.thirdPartyInvites[roomID], tok)
		}
		uid := id.UserID(*ev.StateKey)
		var content map[string]any
		if err := json.Unmarshal(ev.Content, &content); err != nil {
			content = nil
		}
		membership, _ := content["membership"].(string)
		displayName, _ := content["displayname"].(string)
		avatarURL, _ := content["avatar_url"].(string)
		prev := c.memberNames[roomID][uid]
		meta := Member{
			DisplayName: displayName,
			AvatarMXC:   id.ContentURIString(avatarURL),
			Pronouns:    pronouns.FromMap(content),
			Membership:  membership,
		}
		// Preserve previous display name and avatar unless an active join event
		// explicitly replaces the member's profile (so clearing a display name
		// or avatar takes effect while leave/ban/invite keep historical info).
		if membership != string(event.MembershipJoin) {
			if meta.DisplayName == "" {
				meta.DisplayName = prev.DisplayName
			}
			if meta.AvatarMXC == "" {
				meta.AvatarMXC = prev.AvatarMXC
			}
			if meta.Pronouns == "" {
				meta.Pronouns = prev.Pronouns
			}
		}
		c.setMemberLocked(roomID, uid, meta)
	case event.StateCreate.Type:
		if createEvt := parseCreateEvent(roomID, ev); createEvt != nil {
			c.createEvents[roomID] = createEvt
			if pl := c.powerLevels[roomID]; pl != nil {
				pl.CreateEvent = createEvt
			}
		}
	case event.StateMSC4391BotCommand.Type:
		c.botCommands.apply(roomID, ev)
	case event.StatePowerLevels.Type:
		var pl event.PowerLevelsEventContent
		if err := json.Unmarshal(ev.Content, &pl); err == nil {
			pl.CreateEvent = c.createEvents[roomID]
			c.powerLevels[roomID] = &pl
		}
	case event.StateJoinRules.Type:
		delete(c.joinRules, roomID)
		c.roomJoinRules[roomID] = event.JoinRule(gjson.GetBytes(ev.Content, "join_rule").Str)
	case event.StateHistoryVisibility.Type:
		c.historyVisibility[roomID] = parseHistoryVisibility(ev)
	case event.StateCanonicalAlias.Type:
		delete(c.canonicalAliases, roomID)
	}
}

// Members lists the joined and invited members of roomID.
func (c *Cache) Members(roomID id.RoomID, encrypted bool) []state.Member {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.membersLocked(roomID, encrypted)
}

func (c *Cache) membersLocked(roomID id.RoomID, encrypted bool) []state.Member {
	pl := c.powerLevels[roomID]
	metaMap := c.memberNames[roomID]
	members := make([]state.Member, 0, len(metaMap))
	for uid, meta := range metaMap {
		// A knocking user asks to join and is not a member yet.
		if meta.Membership == "leave" || meta.Membership == "ban" || meta.Membership == "knock" {
			continue
		}
		name := c.memberLabelLocked(roomID, uid, meta)
		level := 0
		if pl != nil {
			level = pl.GetUserLevel(uid)
		}
		members = append(members, state.Member{
			UserID:      uid,
			DisplayName: name,
			Abbr:        state.AbbrFor(name),
			AvatarMXC:   meta.AvatarMXC,
			PowerLevel:  level,
			IsCreator:   IsCreator(pl, uid),
			IsMuted:     IsMuted(pl, encrypted, uid),
			ColorIndex:  state.ColorIndexFor(string(uid)),
		})
	}
	SortMembers(members)
	return members
}

func SortMembers(members []state.Member) {
	slices.SortFunc(members, func(a, b state.Member) int {
		if a.PowerLevel != b.PowerLevel {
			return cmp.Compare(b.PowerLevel, a.PowerLevel)
		}
		return cmp.Compare(strings.ToLower(a.DisplayName), strings.ToLower(b.DisplayName))
	})
}

// Member returns uid's member state in roomID as the room has it, without the
// user ID an ambiguous name is shown with.
func (c *Cache) Member(roomID id.RoomID, uid id.UserID) (Member, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	meta, ok := c.memberNames[roomID][uid]
	return meta, ok
}

// Membership returns uid's membership in roomID, or "" when they have none.
// known is false when no members of the room are loaded.
func (c *Cache) Membership(roomID id.RoomID, uid id.UserID) (membership event.Membership, known bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	members := c.memberNames[roomID]
	return event.Membership(members[uid].Membership), len(members) > 0
}

// KnockCount counts the loaded pending requests to join roomID.
func (c *Cache) KnockCount(roomID id.RoomID) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, meta := range c.memberNames[roomID] {
		if meta.Membership == string(event.MembershipKnock) {
			n++
		}
	}
	return n
}

// MemberName returns the name to show for uid in roomID.
func (c *Cache) MemberName(roomID id.RoomID, uid id.UserID) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if meta, ok := c.memberNames[roomID][uid]; ok {
		return c.memberLabelLocked(roomID, uid, meta)
	}
	return string(uid)
}

func (c *Cache) MemberAvatar(roomID id.RoomID, uid id.UserID) id.ContentURIString {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.memberNames[roomID][uid].AvatarMXC
}

// Profiles returns how every known member of roomID shows, those who left
// included. A name is the member's label, so a clash that another member's
// join, leave or rename starts or ends changes it.
func (c *Cache) Profiles(roomID id.RoomID) map[id.UserID]Profile {
	c.mu.Lock()
	defer c.mu.Unlock()
	members := c.memberNames[roomID]
	out := make(map[id.UserID]Profile, len(members))
	for uid, meta := range members {
		p := Profile{AvatarMXC: meta.AvatarMXC}
		if meta.DisplayName != "" {
			p.Name = c.memberLabelLocked(roomID, uid, meta)
		}
		out[uid] = p
	}
	return out
}

// SetMember records uid's member state ahead of sync. known reports whether
// members of the room were loaded before; only then is the new list returned.
func (c *Cache) SetMember(roomID id.RoomID, uid id.UserID, meta Member, encrypted bool) (members []state.Member, known bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	known = len(c.memberNames[roomID]) > 0
	c.setMemberLocked(roomID, uid, meta)
	if known {
		members = c.membersLocked(roomID, encrypted)
	}
	return members, known
}

// SetPowerLevels records power levels ahead of sync and returns the new
// member list. known reports whether members of the room are loaded.
func (c *Cache) SetPowerLevels(roomID id.RoomID, pl *event.PowerLevelsEventContent, encrypted bool) (members []state.Member, known bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.powerLevels[roomID] = pl
	return c.membersLocked(roomID, encrypted), len(c.memberNames[roomID]) > 0
}

func (c *Cache) CreateEvent(ctx context.Context, roomID id.RoomID) *event.Event {
	if roomID == "" {
		return nil
	}
	c.mu.Lock()
	cached := c.createEvents[roomID]
	c.mu.Unlock()
	if cached != nil {
		return cached
	}
	client := c.client()
	if client == nil || client.DB == nil {
		return nil
	}
	evt, err := client.DB.CurrentState.Get(ctx, roomID, event.StateCreate, "")
	if err != nil || evt == nil {
		return nil
	}
	createEvt := parseCreateEvent(roomID, evt)
	if createEvt == nil {
		return nil
	}
	c.mu.Lock()
	c.createEvents[roomID] = createEvt
	c.mu.Unlock()
	return createEvt
}

func (c *Cache) PowerLevels(ctx context.Context, roomID id.RoomID) *event.PowerLevelsEventContent {
	if roomID == "" {
		return nil
	}
	c.mu.Lock()
	cached := c.powerLevels[roomID]
	c.mu.Unlock()
	if cached != nil {
		if cached.CreateEvent == nil {
			if createEvt := c.CreateEvent(ctx, roomID); createEvt != nil {
				c.mu.Lock()
				cached.CreateEvent = createEvt
				c.mu.Unlock()
			}
		}
		return cached
	}
	createEvt := c.CreateEvent(ctx, roomID)
	client := c.client()
	if client == nil || client.DB == nil {
		if createEvt != nil {
			return &event.PowerLevelsEventContent{CreateEvent: createEvt}
		}
		return nil
	}
	evt, err := client.DB.CurrentState.Get(ctx, roomID, event.StatePowerLevels, "")
	if err != nil || evt == nil || len(evt.Content) == 0 {
		if createEvt != nil {
			return &event.PowerLevelsEventContent{CreateEvent: createEvt}
		}
		return nil
	}
	var pl event.PowerLevelsEventContent
	if err := json.Unmarshal(evt.Content, &pl); err != nil {
		if createEvt != nil {
			return &event.PowerLevelsEventContent{CreateEvent: createEvt}
		}
		return nil
	}
	pl.CreateEvent = createEvt
	c.mu.Lock()
	c.powerLevels[roomID] = &pl
	c.mu.Unlock()
	return &pl
}

func parseCreateEvent(roomID id.RoomID, ev *database.Event) *event.Event {
	if ev == nil || len(ev.Content) == 0 {
		return nil
	}
	var cc event.CreateEventContent
	if err := json.Unmarshal(ev.Content, &cc); err != nil {
		return nil
	}
	return &event.Event{
		Type:    event.StateCreate,
		ID:      ev.ID,
		RoomID:  roomID,
		Sender:  ev.Sender,
		Content: event.Content{Parsed: &cc},
	}
}

// JoinRule returns roomID's join rule, reading the local database once for
// rooms sync has not reported it for yet.
func (c *Cache) JoinRule(roomID id.RoomID) event.JoinRule {
	c.mu.Lock()
	rule, ok := c.joinRules[roomID]
	if !ok {
		rule, ok = c.roomJoinRules[roomID]
	}
	c.mu.Unlock()
	if ok {
		return rule
	}
	client := c.client()
	if client == nil || client.DB == nil || client.Account == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	evt, err := client.DB.CurrentState.Get(ctx, roomID, event.StateJoinRules, "")
	if err != nil {
		return ""
	}
	if evt != nil {
		var content event.JoinRulesEventContent
		if json.Unmarshal(evt.Content, &content) == nil {
			rule = content.JoinRule
		}
	}
	c.mu.Lock()
	if _, ok := c.roomJoinRules[roomID]; !ok {
		c.roomJoinRules[roomID] = rule
	}
	c.mu.Unlock()
	return rule
}

// Pending returns the join rule and the aliases this device set that sync has
// not reported yet. rule is empty and hasAliases false when there are none.
func (c *Cache) Pending(roomID id.RoomID) (rule event.JoinRule, aliases event.CanonicalAliasEventContent, hasAliases bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	aliases, hasAliases = c.canonicalAliases[roomID]
	return c.joinRules[roomID], aliases, hasAliases
}

func (c *Cache) SetJoinRule(roomID id.RoomID, rule event.JoinRule) {
	c.mu.Lock()
	c.joinRules[roomID] = rule
	c.mu.Unlock()
}

func (c *Cache) SetCanonicalAlias(roomID id.RoomID, aliases event.CanonicalAliasEventContent) {
	c.mu.Lock()
	c.canonicalAliases[roomID] = aliases
	c.mu.Unlock()
}

func parseHistoryVisibility(ev *database.Event) HistoryVisibility {
	if ev == nil {
		return HistoryVisibility{}
	}
	var c event.HistoryVisibilityEventContent
	_ = json.Unmarshal(ev.Content, &c)
	return HistoryVisibility{Value: c.HistoryVisibility, EventID: ev.ID}
}

// HistoryVisibility returns roomID's history visibility, reading the local
// database once for rooms sync has not reported it for yet.
func (c *Cache) HistoryVisibility(roomID id.RoomID) (HistoryVisibility, bool) {
	c.mu.Lock()
	hv, ok := c.historyVisibility[roomID]
	c.mu.Unlock()
	if ok {
		return hv, true
	}
	client := c.client()
	if client == nil || client.DB == nil {
		return HistoryVisibility{}, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	evt, err := client.DB.CurrentState.Get(ctx, roomID, event.StateHistoryVisibility, "")
	if err != nil {
		return HistoryVisibility{}, false
	}
	hv = parseHistoryVisibility(evt)
	c.mu.Lock()
	if cached, ok := c.historyVisibility[roomID]; ok {
		hv = cached
	} else {
		c.historyVisibility[roomID] = hv
	}
	c.mu.Unlock()
	return hv, true
}

// BotCommands lists the commands that joined bots describe in roomID. Only
// rooms that are loaded have their commands known.
func (c *Cache) BotCommands(roomID id.RoomID) []BotCommand {
	c.mu.Lock()
	defer c.mu.Unlock()
	members := c.memberNames[roomID]
	return c.botCommands.forRoom(roomID, func(bot id.UserID) bool {
		return members[bot].Membership == string(event.MembershipJoin)
	})
}

func (c *Cache) putThirdPartyInviteLocked(roomID id.RoomID, ev *database.Event) {
	token := *ev.StateKey
	name, active := isActiveThirdPartyInvite(ev)
	if _, exchanged := c.exchangedThirdPartyTokens[roomID][token]; exchanged || !active {
		delete(c.thirdPartyInvites[roomID], token)
		return
	}
	if c.thirdPartyInvites[roomID] == nil {
		c.thirdPartyInvites[roomID] = make(map[string]ThirdPartyInvite)
	}
	c.thirdPartyInvites[roomID][token] = pendingThirdPartyInvite(ev, name)
}

func (c *Cache) ThirdPartyInviteCount(roomID id.RoomID) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.thirdPartyInvites[roomID])
}

func (c *Cache) DropThirdPartyInvite(roomID id.RoomID, token string) {
	c.mu.Lock()
	delete(c.thirdPartyInvites[roomID], token)
	c.mu.Unlock()
}

// ThirdPartyInvites lists the active third-party invites of roomID, oldest
// first.
func (c *Cache) ThirdPartyInvites(ctx context.Context, roomID id.RoomID) []ThirdPartyInvite {
	if roomID == "" {
		return nil
	}
	var items []ThirdPartyInvite
	if client := c.client(); client != nil && client.DB != nil {
		current := client.DB.CurrentState
		events, err := current.GetAllExceptMembers(ctx, roomID)
		if err != nil {
			return nil
		}
		members, err := current.GetMembers(ctx, roomID)
		if err != nil {
			return nil
		}
		exchanged := make(map[string]struct{})
		for _, member := range members {
			if token := exchangedThirdPartyToken(member); token != "" {
				exchanged[token] = struct{}{}
			}
		}
		for _, ev := range events {
			if ev.Type != event.StateThirdPartyInvite.Type {
				continue
			}
			name, active := isActiveThirdPartyInvite(ev)
			if !active {
				continue
			}
			if _, ok := exchanged[*ev.StateKey]; !ok {
				items = append(items, pendingThirdPartyInvite(ev, name))
			}
		}
	} else {
		c.mu.Lock()
		items = slices.Collect(maps.Values(c.thirdPartyInvites[roomID]))
		c.mu.Unlock()
	}
	for i := range items {
		items[i].SenderName = c.MemberName(roomID, items[i].Sender)
	}
	slices.SortFunc(items, func(a, b ThirdPartyInvite) int {
		return cmp.Or(a.Timestamp.Compare(b.Timestamp), cmp.Compare(a.Token, b.Token))
	})
	return items
}
