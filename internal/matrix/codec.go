// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"crychic/internal/matrix/roomstate"
	"crychic/internal/matrix/rtcwire"

	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"slices"
	"strings"
	"time"

	"crychic/internal/hicli"
	"crychic/internal/hicli/database"
	"crychic/internal/hicli/pollwire"

	"github.com/tidwall/gjson"
	"go.mau.fi/util/ptr"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/msc"
	"crychic/internal/state"
)

type redactionInfo struct {
	eventID id.EventID
	sender  id.UserID
	reason  string
}

// editContent is the part of an edit's m.new_content that replaces the
// target message's content.
type editContent struct {
	Body          string
	FormattedBody string
	MsgType       string
	LinkPreview   *state.LinkPreview
	Profile       *state.PerMessageProfile
	content       gjson.Result
}

func editContentFromNewContent(nc gjson.Result) editContent {
	return editContent{
		content:       nc,
		Body:          extractFallbackText(nc),
		FormattedBody: formattedBody(nc),
		MsgType:       nc.Get("msgtype").Str,
		LinkPreview:   parseBundledLinkPreview([]byte(nc.Raw)),
		Profile:       parsePerMessageProfile(nc),
	}
}

func extractEditNewContent(ev *database.Event) (editContent, bool) {
	if ev == nil {
		return editContent{}, false
	}
	raw := ev.Content
	if len(ev.Decrypted) > 0 {
		raw = ev.Decrypted
	}
	nc := gjson.GetBytes(raw, "m\\.new_content")
	if !nc.Exists() || !nc.IsObject() {
		return editContent{}, false
	}
	return editContentFromNewContent(nc), true
}

func trimMessageReplyFallback(msg *state.Message) {
	msg.Body = event.TrimReplyFallbackText(msg.Body)
	if msg.FormattedBody != "" {
		msg.FormattedBody = strings.TrimSpace(event.TrimReplyFallbackHTML(msg.FormattedBody))
	}
}

// applyTo replaces msg's content with the edit's, including its link
// preview: an edit can add, change or drop the link.
func (ec editContent) applyTo(msg *state.Message) {
	msg.Body = ec.Body
	msg.FormattedBody = ec.FormattedBody
	msg.PerMessageProfile = ec.Profile
	// The reply relation belongs to the original event, not m.new_content.
	if msg.ReplyTo != nil {
		trimMessageReplyFallback(msg)
	}
	wasGallery := state.IsGalleryType(msg.MsgType)
	if !wasGallery && ec.content.Exists() {
		if filename := ec.content.Get("filename"); filename.Type == gjson.String && filename.Str != "" {
			msg.MediaFilename = filename.Str
		}
	}
	if ec.MsgType != "" {
		msg.MsgType = ec.MsgType
	}
	if wasGallery || state.IsGalleryType(msg.MsgType) {
		applyMessageMedia(msg, ec.content)
	}
	msg.Unrenderable = !msg.IsSticker && unrenderableText(msg.MsgType, msg.Body, msg.FormattedBody)
	msg.LinkPreview = ec.LinkPreview
	msg.PreviewURL = ""
	if msg.LinkPreview == nil {
		msg.PreviewURL = previewCandidateURL(msg.MsgType, msg.Body)
	}
}

func convertEventReactions(ev *database.Event) []state.Reaction {
	if ev == nil || len(ev.Reactions) == 0 {
		return nil
	}
	out := make([]state.Reaction, 0, len(ev.Reactions))
	for key, count := range ev.Reactions {
		if count <= 0 {
			continue
		}
		var ownID id.EventID
		if ownList := ev.OwnReactions[key]; len(ownList) > 0 {
			ownID = ownList[0]
		}
		out = append(out, state.Reaction{
			Key:        key,
			Count:      count,
			Reacted:    ownID != "",
			OwnEventID: ownID,
		})
	}
	slices.SortFunc(out, func(a, b state.Reaction) int {
		return cmp.Compare(a.Key, b.Key)
	})
	return out
}

func applyLocalReactionDeltaLocked(st *state.Store, roomID id.RoomID, eventID id.EventID, emoji string, ownEventID id.EventID, delta int) bool {
	return st.ForEachRoomTimelineLocked(roomID, func(msgs []*state.Message) bool {
		for _, msg := range msgs {
			if msg == nil || msg.EventID != eventID {
				continue
			}
			idx := -1
			for i, r := range msg.Reactions {
				if r.Key == emoji {
					idx = i
					break
				}
			}
			if delta > 0 {
				if idx >= 0 {
					if !msg.Reactions[idx].Reacted {
						msg.Reactions[idx].Count++
					}
					msg.Reactions[idx].Reacted = true
					if ownEventID != "" {
						msg.Reactions[idx].OwnEventID = ownEventID
					}
				} else {
					msg.Reactions = append(msg.Reactions, state.Reaction{
						Key:        emoji,
						Count:      1,
						Reacted:    true,
						OwnEventID: ownEventID,
					})
					slices.SortFunc(msg.Reactions, func(a, b state.Reaction) int {
						return cmp.Compare(a.Key, b.Key)
					})
				}
			} else if delta < 0 && idx >= 0 {
				msg.Reactions[idx].Count--
				msg.Reactions[idx].Reacted = false
				msg.Reactions[idx].OwnEventID = ""
				if msg.Reactions[idx].Count <= 0 {
					msg.Reactions = append(msg.Reactions[:idx], msg.Reactions[idx+1:]...)
				}
			}
			return true
		}
		return false
	})
}

func isPolicyRoom(t string) bool { return slices.Contains(msc.PolicyRoomType.Reads(), t) }

func (s *Service) convertRoom(r *database.Room, prev *state.Room) *state.Room {
	out := &state.Room{
		ID:               r.ID,
		IsSpace:          r.GetType() == event.RoomTypeSpace,
		IsPolicy:         isPolicyRoom(string(r.GetType())),
		IsEncrypted:      r.EncryptionEvent != nil && r.EncryptionEvent.Algorithm != "",
		UnreadMessages:   r.UnreadMessages,
		UnreadNotifs:     r.UnreadNotifications,
		UnreadHighlights: r.UnreadHighlights,
		MarkedUnread:     ptr.Val(r.MarkedUnread),
		SortingTimestamp: r.SortingTimestamp.Time,
		ColorIndex:       state.ColorIndexFor(string(r.ID)),
	}
	if prev != nil {
		out.HistoryStart = prev.HistoryStart
		out.LoadingOlder = prev.LoadingOlder
		out.Tags = prev.Tags
		out.NotifyLevel = prev.NotifyLevel
		out.Preview = prev.Preview
		out.MemberCount = prev.MemberCount
		// hicli's counts ignore threads; refreshUnreadCounts keeps these.
		out.UnreadMessages = prev.UnreadMessages
		out.UnreadNotifs = prev.UnreadNotifs
		out.UnreadHighlights = prev.UnreadHighlights
		out.UnreadMentions = prev.UnreadMentions
		out.UnreadMainMessages = prev.UnreadMainMessages
		out.UnreadLowerBound = prev.UnreadLowerBound
		out.SpaceOrder = prev.SpaceOrder
		out.HasSpaceOrder = prev.HasSpaceOrder
	}
	if r.CanonicalAlias != nil {
		out.CanonicalAlias = *r.CanonicalAlias
	}
	if r.Name != nil && *r.Name != "" {
		out.Name = *r.Name
	} else if r.CanonicalAlias != nil && *r.CanonicalAlias != "" {
		out.Name = string(*r.CanonicalAlias)
	} else {
		out.Name = string(r.ID)
	}
	out.Abbr = state.AbbrFor(out.Name)
	if r.Topic != nil {
		out.Topic = *r.Topic
		if prev != nil && prev.Topic == out.Topic {
			out.TopicHTML = prev.TopicHTML
		}
	}
	if r.Avatar != nil && !r.Avatar.IsEmpty() {
		out.AvatarMXC = r.Avatar.CUString()
	}
	if r.DMUserID != nil {
		out.DMUserID = *r.DMUserID
	}
	if r.LazyLoadSummary != nil && r.LazyLoadSummary.JoinedMemberCount != nil {
		out.MemberCount = *r.LazyLoadSummary.JoinedMemberCount
	}
	if r.Bridge != nil {
		out.Bridge = roomBridge(r.Bridge.Protocol)
	}
	if r.Tombstone != nil {
		out.ReplacedBy = r.Tombstone.ReplacementRoom
	}
	return out
}

// roomBridge names the bridged network by its display name, falling back to
// its ID, and keeps only a valid mxc:// avatar.
func roomBridge(p event.BridgeInfoSection) state.RoomBridge {
	network := strings.TrimSpace(p.DisplayName)
	if network == "" {
		network = strings.TrimSpace(p.ID)
	}
	if network == "" {
		return state.RoomBridge{}
	}
	b := state.RoomBridge{Network: network}
	if p.AvatarURL.ParseOrIgnore().IsValid() {
		b.AvatarMXC = p.AvatarURL
	}
	return b
}

func collapsePreviewSpaces(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	return strings.Join(strings.Fields(s), " ")
}

// previewUserName is name, else uid's localpart, for a preview line.
func previewUserName(name string, uid id.UserID) string {
	name = strings.TrimSpace(name)
	if name == "" && uid != "" {
		name = strings.TrimPrefix(string(uid), "@")
		if colon := strings.IndexByte(name, ':'); colon > 0 {
			name = name[:colon]
		}
	}
	return name
}

// BuildMessagePreview builds a locale-independent structured preview for a
// message. The UI formats it in the active locale.
func BuildMessagePreview(msg *state.Message, selfUser id.UserID, isDM bool) state.MessagePreview {
	if msg == nil || msg.IsIgnored {
		return state.MessagePreview{}
	}
	if msg.IsStatus {
		return state.MessagePreview{
			Kind:   state.PreviewStatus,
			Status: msg,
		}
	}
	senderName := previewUserName(msg.SenderName, msg.Sender)
	p := state.MessagePreview{Forwarded: msg.Forward != nil}
	switch {
	case selfUser != "" && msg.Sender == selfUser:
		p.SenderSelf = true
	case !isDM:
		p.SenderName = senderName
	}

	switch {
	case msg.IsRedacted:
		p.Kind = state.PreviewRedacted
	case msg.DecryptionError != "":
		p.Kind = state.PreviewDecryptionError
	case msg.Poll != nil:
		p.Kind = state.PreviewPoll
		p.Text = collapsePreviewSpaces(state.PreviewPlainText(msg.Poll.Question, ""))
	case msg.UnsupportedType != "":
		p.Kind = state.PreviewUnsupported
		p.Text = msg.UnsupportedType
	case msg.Unrenderable:
		p.Kind = state.PreviewUnrenderable
	case msg.IsSticker:
		p.Kind = state.PreviewSticker
		p.Text = collapsePreviewSpaces(state.PreviewPlainText(msg.Body, ""))
		p.Thumbs, p.ThumbCount = state.PreviewThumbsFromMessage(msg)
	case state.IsGalleryType(msg.MsgType):
		p.Kind = state.PreviewGallery
		p.Text = collapsePreviewSpaces(state.PreviewPlainText(msg.Body, msg.FormattedBody))
		if p.Text != "" {
			p.FormattedBody = msg.FormattedBody
		}
		p.Thumbs, p.ThumbCount = state.PreviewThumbsFromMessage(msg)
	case msg.MsgType == string(event.MsgImage):
		p.Kind = state.PreviewImage
		if msg.MediaFilename != "" && strings.TrimSpace(msg.Body) != "" && msg.Body != msg.MediaFilename {
			p.Text = collapsePreviewSpaces(state.PreviewPlainText(msg.Body, msg.FormattedBody))
			p.FormattedBody = msg.FormattedBody
		} else {
			p.Text = collapsePreviewSpaces(cmp.Or(msg.MediaFilename, msg.Body))
		}
		p.Thumbs, p.ThumbCount = state.PreviewThumbsFromMessage(msg)
	case msg.MsgType == string(event.MsgVideo):
		p.Kind = state.PreviewVideo
		if msg.MediaFilename != "" && strings.TrimSpace(msg.Body) != "" && msg.Body != msg.MediaFilename {
			p.Text = collapsePreviewSpaces(state.PreviewPlainText(msg.Body, msg.FormattedBody))
			p.FormattedBody = msg.FormattedBody
		} else {
			p.Text = collapsePreviewSpaces(cmp.Or(msg.MediaFilename, msg.Body))
		}
		p.Thumbs, p.ThumbCount = state.PreviewThumbsFromMessage(msg)
	case msg.MsgType == string(event.MsgAudio) && msg.IsVoice:
		p.Kind = state.PreviewVoice
		if msg.MediaFilename != "" && strings.TrimSpace(msg.Body) != "" && msg.Body != msg.MediaFilename {
			p.Text = collapsePreviewSpaces(state.PreviewPlainText(msg.Body, msg.FormattedBody))
			p.FormattedBody = msg.FormattedBody
		}
	case msg.MsgType == string(event.MsgAudio):
		p.Kind = state.PreviewAudio
	case msg.MsgType == string(event.MsgFile):
		p.Kind = state.PreviewFile
		p.Text = collapsePreviewSpaces(state.PreviewPlainText(msg.MediaFilename, ""))
	case msg.Location != nil:
		p.Kind = state.PreviewLocation
		p.Text = collapsePreviewSpaces(state.PreviewPlainText(msg.Location.Description, ""))
	case msg.MsgType == string(event.MsgEmote) && msg.Forward != nil:
		// A forwarded emote acts out its original sender, under whoever
		// forwarded it.
		p.Kind = state.PreviewEmote
		p.Text = collapsePreviewSpaces(state.PreviewPlainText(msg.Body, msg.FormattedBody))
		p.FormattedBody = msg.FormattedBody
		p.EmoteActorName = previewUserName(msg.Forward.SenderName, msg.Forward.Sender)
	case msg.MsgType == string(event.MsgEmote):
		p.Kind = state.PreviewEmote
		p.Text = collapsePreviewSpaces(state.PreviewPlainText(msg.Body, msg.FormattedBody))
		p.FormattedBody = msg.FormattedBody
		if !p.SenderSelf {
			p.EmoteActorName = senderName
		}
		p.SenderName = ""
	default:
		body := collapsePreviewSpaces(state.PreviewPlainText(msg.Body, msg.FormattedBody))
		if body != "" {
			p.Kind = state.PreviewText
			p.Text = body
			p.FormattedBody = msg.FormattedBody
			p.Thumbs, p.ThumbCount = state.PreviewThumbsFromMessage(msg)
			if p.ThumbCount == 0 {
				p.PreviewURL = msg.PreviewURL
			}
		}
	}
	return p
}

func updateRoomPreviewFromTimelineLocked(st *state.Store, roomID id.RoomID) bool {
	r := st.Rooms[roomID]
	if r == nil || r.IsSpace {
		return false
	}
	prev := r.Preview
	if len(st.Timelines[roomID]) == 0 {
		if st.HideDeletedMessages && r.Preview.Kind == state.PreviewRedacted {
			r.Preview = state.MessagePreview{}
		}
		if r.Preview != prev {
			st.MarkDirtyLocked(state.DomainRoomList)
		}
		return false
	}
	if last := lastPreviewableLocked(st, roomID); last != nil {
		r.Preview = BuildMessagePreview(last, st.Account.UserID, r.DMUserID != "")
		if r.Preview != prev {
			st.MarkDirtyLocked(state.DomainRoomList)
		}
		return r.Preview.HasContent()
	}
	r.Preview = state.MessagePreview{}
	if r.Preview != prev {
		st.MarkDirtyLocked(state.DomainRoomList)
	}
	return false
}

// lastPreviewableLocked returns the newest message in roomID's timeline that
// the room list may preview, or nil.
func lastPreviewableLocked(st *state.Store, roomID id.RoomID) *state.Message {
	tl := st.Timelines[roomID]
	if len(tl) == 0 {
		return nil
	}
	for i := len(tl) - 1; i >= 0; i-- {
		m := tl[i]
		if m != nil && !m.IsIgnored &&
			!(st.HideJoinLeaves && m.StatusKind.IsJoinLeave()) &&
			!(st.HideDeletedMessages && m.IsRedacted) {
			return m
		}
	}
	return nil
}

func (s *Service) convertStateEvent(ev *database.Event) *state.Message {
	return (eventDecoder{Service: s}).convertStateEvent(ev)
}

func (s eventDecoder) convertStateEvent(ev *database.Event) *state.Message {
	if ev == nil || ev.StateKey == nil {
		return nil
	}
	raw := ev.Content
	if ev.RedactedBy != "" {
		return nil
	}

	var kind state.StatusKind
	var target id.UserID
	var targetName string
	var value string
	var prevValue string
	var reason string
	var aclChange *state.ServerACLChange
	var plChange *state.PowerLevelChange
	var policyRule *state.PolicyRule

	switch ev.Type {
	case event.StateMember.Type:
		target = id.UserID(*ev.StateKey)
		prev := s.prevState(ev)
		membership := gjson.GetBytes(raw, "membership").Str
		prevMembership := gjson.GetBytes(prev, "membership").Str
		displayName := strings.TrimSpace(gjson.GetBytes(raw, "displayname").Str)
		prevDisplayName := strings.TrimSpace(gjson.GetBytes(prev, "displayname").Str)
		reason = strings.TrimSpace(gjson.GetBytes(raw, "reason").Str)
		switch membership {
		case "join":
			if prevMembership == "join" {
				if displayName == prevDisplayName {
					// Skip noisy avatar-only or no-op member profile updates.
					return nil
				}
				target = ""
				reason = ""
				switch {
				case displayName == "":
					kind = state.StatusDisplayNameRemoved
				case prevDisplayName == "":
					kind = state.StatusDisplayNameSet
					value = displayName
				default:
					kind = state.StatusDisplayNameChanged
					prevValue = prevDisplayName
					value = displayName
				}
			} else {
				target = ""
				kind = state.StatusMemberJoined
			}
		case "invite":
			kind = state.StatusMemberInvited
		case "leave":
			if ev.Sender == target {
				target = ""
				switch prevMembership {
				case "invite":
					kind = state.StatusMemberInviteRejected
				case "knock":
					kind = state.StatusMemberKnockRetracted
				default:
					kind = state.StatusMemberLeft
				}
			} else {
				switch prevMembership {
				case "ban":
					kind = state.StatusMemberUnbanned
				case "invite":
					kind = state.StatusMemberInviteWithdrawn
				default:
					kind = state.StatusMemberKicked
				}
			}
		case "ban":
			kind = state.StatusMemberBanned
		case "knock":
			target = ""
			kind = state.StatusMemberKnocked
		default:
			return nil
		}
		if target != "" {
			targetName = s.resolveMemberName(ev.RoomID, target)
			if targetName == string(target) && displayName != "" {
				targetName = displayName
			}
		}
	case event.StateCreate.Type:
		if gjson.GetBytes(raw, "type").Str == string(event.RoomTypeSpace) {
			kind = state.StatusSpaceCreated
		} else {
			kind = state.StatusRoomCreated
		}
	case event.StateThirdPartyInvite.Type:
		if displayName, active := roomstate.ThirdPartyInviteContent(raw); active {
			kind = state.StatusThirdPartyInvite
			value = displayName
		} else {
			kind = state.StatusThirdPartyInviteRevoked
			value = strings.TrimSpace(gjson.GetBytes(s.prevState(ev), "display_name").Str)
		}
	case event.StateRoomName.Type:
		name := strings.TrimSpace(gjson.GetBytes(raw, "name").Str)
		if name == "" {
			kind = state.StatusRoomNameRemoved
		} else {
			kind = state.StatusRoomNameChanged
			value = name
		}
	case event.StateTopic.Type:
		topic := ParseRoomTopic(raw).Plain
		if topic == "" {
			kind = state.StatusTopicRemoved
		} else {
			kind = state.StatusTopicChanged
			value = topic
		}
	case event.StateRoomAvatar.Type:
		if strings.TrimSpace(gjson.GetBytes(raw, "url").Str) == "" {
			kind = state.StatusAvatarRemoved
		} else {
			kind = state.StatusAvatarChanged
		}
	case msc.RoomBanner.Stable, msc.RoomBanner.Unstable:
		if strings.TrimSpace(gjson.GetBytes(raw, "url").Str) == "" {
			kind = state.StatusBannerRemoved
		} else {
			kind = state.StatusBannerChanged
		}
	case event.StateEncryption.Type:
		kind = state.StatusEncryptionEnabled
	case event.StateJoinRules.Type:
		rule := strings.TrimSpace(gjson.GetBytes(raw, "join_rule").Str)
		if rule == "" {
			kind = state.StatusJoinRuleUpdated
		} else {
			kind = state.StatusJoinRuleChanged
			value = rule
		}
	case event.StateHistoryVisibility.Type:
		vis := strings.TrimSpace(gjson.GetBytes(raw, "history_visibility").Str)
		if vis == "" {
			kind = state.StatusHistoryVisUpdated
		} else {
			kind = state.StatusHistoryVisChanged
			value = vis
		}
	case event.StateGuestAccess.Type:
		if gjson.GetBytes(raw, "guest_access").Str == string(event.GuestAccessCanJoin) {
			kind = state.StatusGuestAccessAllowed
		} else {
			kind = state.StatusGuestAccessDisallowed
		}
	case event.StateCanonicalAlias.Type:
		alias := strings.TrimSpace(gjson.GetBytes(raw, "alias").Str)
		if alias == "" {
			kind = state.StatusCanonicalAliasRemoved
		} else {
			kind = state.StatusCanonicalAliasSet
			value = alias
		}
	case event.StatePowerLevels.Type:
		kind = state.StatusPowerLevelsUpdated
		plChange = s.powerLevelChange(ev.RoomID, raw, s.prevState(ev))
		if plChange.HasPrev && len(plChange.Users) == 1 && len(plChange.Rules) == 0 {
			target = plChange.Users[0].UserID
			targetName = plChange.Users[0].Name
		}
	case event.StatePinnedEvents.Type:
		kind = state.StatusPinnedEventsUpdated
	case event.StateTombstone.Type:
		kind = state.StatusRoomUpgraded
		value = strings.TrimSpace(gjson.GetBytes(raw, "body").Str)
	case event.StateServerACL.Type:
		kind = state.StatusServerACLUpdated
		aclChange = serverACLChange(raw, s.prevState(ev))
	case stateImagePack.Type, stateRoomEmotes.Type:
		images := gjson.GetBytes(raw, "images")
		if images.IsObject() && len(images.Map()) > 0 {
			kind = state.StatusImagePackUpdated
			value = strings.TrimSpace(gjson.GetBytes(raw, "pack.display_name").Str)
		} else {
			kind = state.StatusImagePackRemoved
			value = strings.TrimSpace(gjson.GetBytes(s.prevState(ev), "pack.display_name").Str)
		}
		if value == "" && ev.StateKey != nil {
			value = strings.TrimSpace(*ev.StateKey)
		}
	case event.StateSpaceChild.Type:
		if gjson.GetBytes(raw, "via").IsArray() && len(gjson.GetBytes(raw, "via").Array()) > 0 {
			kind = state.StatusSpaceChildAdded
		} else {
			kind = state.StatusSpaceChildRemoved
		}
	case event.StateSpaceParent.Type:
		return nil
	case msc.RoomPolicy.Stable, msc.RoomPolicy.Unstable:
		kind, value = policyServerStatus(raw)
	case event.StatePolicyUser.Type, event.StatePolicyRoom.Type, event.StatePolicyServer.Type:
		var ok bool
		if kind, policyRule, ok = policyRuleStatus(ev.Type, raw, prevContent(ev.Unsigned)); !ok {
			kind = state.StatusGenericUpdated
			value = ev.Type
		}
	case rtcwire.Stable.Slot, rtcwire.Unstable.Slot:
		if !rtcwire.IsCallSlot(*ev.StateKey) {
			return nil
		}
		var slot event.RTCSlotEventContent
		_ = json.Unmarshal(raw, &slot)
		if slot.Status == event.RTCSlotOpen && slot.Application != nil && slot.Application.Type == event.RTCApplicationCall {
			kind = state.StatusCallsEnabled
		} else {
			kind = state.StatusCallsDisabled
		}
	default:
		kind = state.StatusGenericUpdated
		value = ev.Type
	}

	senderName := s.resolveMemberName(ev.RoomID, ev.Sender)
	return &state.Message{
		EventID:          ev.ID,
		RowID:            state.EventRowID(ev.RowID),
		TimelinePos:      state.TimelinePos{Rank: ev.TimelinePos.Rank, Seq: ev.TimelinePos.Seq},
		RoomID:           ev.RoomID,
		Sender:           ev.Sender,
		SenderName:       senderName,
		SenderAbbr:       state.AbbrFor(senderName),
		SenderAvatarMXC:  s.resolveMemberAvatar(ev.RoomID, ev.Sender),
		SenderColorIdx:   state.ColorIndexFor(string(ev.Sender)),
		Timestamp:        ev.Timestamp.Time,
		IsStatus:         true,
		StatusKind:       kind,
		StatusTarget:     target,
		StatusTargetName: targetName,
		StatusValue:      value,
		StatusPrevValue:  prevValue,
		StatusReason:     reason,
		ServerACLChange:  aclChange,
		PowerLevelChange: plChange,
		PolicyRule:       policyRule,
	}
}

func isTimelineCallEventType(evtType string) bool {
	switch evtType {
	case event.CallInvite.Type, event.CallAnswer.Type, event.CallHangup.Type, event.CallReject.Type, rtcwire.InviteType:
		return true
	default:
		return false
	}
}

func isCallSignalingEventType(evtType string) bool {
	switch evtType {
	case event.CallCandidates.Type, event.CallNegotiate.Type, event.CallSelectAnswer.Type, "m.call.sdp_stream_metadata_changed":
		return true
	default:
		return false
	}
}

func isHiddenTimelineEvent(ev *database.Event, evtType string, raw []byte) bool {
	relType := ev.RelationType
	if relType == "" {
		relType = event.RelationType(gjson.GetBytes(raw, "m\\.relates_to.rel_type").Str)
	}
	// Edits merge onto their target event, reactions aggregate on it, and
	// redactions mark it deleted.
	if relType == event.RelReplace || relType == event.RelAnnotation ||
		evtType == event.EventReaction.Type || evtType == event.EventRedaction.Type ||
		isCallSignalingEventType(evtType) || rtcwire.IsSignaling(evtType) {
		return true
	}
	if evtType == rtcwire.InviteType {
		c, ok := rtcwire.ParseInvite(raw)
		return !ok || c.Withdrawn()
	}
	// An undecryptable sticky event has nothing to show.
	if evtType == event.EventEncrypted.Type && ev.StickyDuration.Duration > 0 {
		return true
	}
	if evtType == event.EventMessage.Type || evtType == event.EventSticker.Type ||
		evtType == event.EventEncrypted.Type || isTimelineCallEventType(evtType) {
		return false
	}
	// Sub-events referencing another event (poll responses, beacons, in-room
	// verification steps) must not clutter the timeline.
	if relType == event.RelReference || strings.HasPrefix(evtType, "m.key.verification.") {
		return true
	}
	switch evtType {
	case msc.PollResponse.Stable, msc.PollResponse.Unstable, msc.Beacon.Stable, msc.Beacon.Unstable:
		return true
	}
	return false
}

func isKnownMessageType(msgType string) bool {
	switch event.MessageType(msgType) {
	case event.MsgText, event.MsgEmote, event.MsgNotice,
		event.MsgImage, event.MsgVideo, event.MsgAudio, event.MsgFile,
		event.MsgLocation:
		return true
	}
	return state.IsGalleryType(msgType) || msgType == msgTypeServerNotice
}

func extractFallbackText(content gjson.Result) string {
	if s := content.Get("body"); s.Type == gjson.String && s.Str != "" {
		return s.Str
	}
	if s := content.Get(gjson.Escape(msc.PlainText.Unstable)); s.Type == gjson.String && s.Str != "" {
		return s.Str
	}
	for _, path := range []string{gjson.Escape(msc.ExtensibleText.Stable), gjson.Escape(msc.ExtensibleText.Unstable)} {
		v := content.Get(path)
		if v.Type == gjson.String && v.Str != "" {
			return v.Str
		}
		if v.IsArray() {
			if text := pollwire.FirstExtensibleText(v); text != "" {
				return text
			}
		}
	}
	return ""
}

type parsedEventContent struct {
	Forward         *state.Forward
	Forwarded       bool
	RawBody         string
	MsgType         string
	Body            string
	FormattedBody   string
	IsSticker       bool
	Location        *state.Location
	Poll            *state.Poll
	LinkPreview     *state.LinkPreview
	ServerNotice    *state.ServerNotice
	UnsupportedType string
	mediaSrc        gjson.Result
}

func parseEventContent(evtType string, raw []byte) parsedEventContent {
	if evtType == event.EventEncrypted.Type {
		return parsedEventContent{}
	}
	if evtType == event.EventMessage.Type || evtType == event.EventSticker.Type {
		fw, src, forwarded := messageContent(evtType, raw)
		content := gjson.ParseBytes(src)
		msgType := content.Get("msgtype").Str
		body := content.Get("body").Str
		if body == "" && !isKnownMessageType(msgType) {
			body = extractFallbackText(content)
		}
		return parsedEventContent{
			Forward:       fw,
			Forwarded:     forwarded,
			RawBody:       gjson.GetBytes(raw, "body").Str,
			MsgType:       msgType,
			Body:          body,
			FormattedBody: formattedBody(content),
			IsSticker:     evtType == event.EventSticker.Type,
			Location:      parseLocation(src, msgType, body),
			LinkPreview:   parseBundledLinkPreview(src),
			ServerNotice:  parseServerNotice(src, msgType),
			mediaSrc:      content,
		}
	}
	if poll := parsePollStart(evtType, raw); poll != nil {
		return parsedEventContent{RawBody: poll.Question, Body: poll.Question, Poll: poll}
	}
	content := gjson.ParseBytes(raw)
	body := extractFallbackText(content)
	out := parsedEventContent{
		RawBody: body,
		Body:    body,
	}
	if strings.TrimSpace(body) == "" {
		out.Body = ""
		out.UnsupportedType = evtType
	}
	return out
}

func unsupportedMessageType(evtType, msgType, body, formattedBody string, hasMedia, hasLocation, hasServerNotice bool) string {
	switch evtType {
	case event.EventSticker.Type:
		if !hasMedia && strings.TrimSpace(body) == "" {
			return evtType
		}
	case event.EventMessage.Type:
		if !isKnownMessageType(msgType) && strings.TrimSpace(body) == "" && strings.TrimSpace(formattedBody) == "" && !hasMedia && !hasLocation && !hasServerNotice {
			return cmp.Or(msgType, evtType)
		}
	}
	return ""
}

func isVideoCallInvite(raw []byte) bool {
	if sdp := gjson.GetBytes(raw, "offer.sdp").Str; sdp != "" {
		for _, line := range strings.Split(sdp, "\n") {
			line = strings.TrimSpace(strings.TrimRight(line, "\r"))
			if line == "m=video" || strings.HasPrefix(line, "m=video ") {
				return true
			}
		}
	}
	if meta := gjson.GetBytes(raw, "sdp_stream_metadata"); meta.Exists() && meta.IsObject() {
		isVideo := false
		meta.ForEach(func(_, val gjson.Result) bool {
			if !val.IsObject() {
				return true
			}
			if val.Get("purpose").Str == "m.screenshare" {
				isVideo = true
				return false
			}
			if vm := val.Get("video_muted"); vm.Exists() && vm.Type == gjson.False {
				isVideo = true
				return false
			}
			return true
		})
		if isVideo {
			return true
		}
	}
	return false
}

func callEventStatusKind(evtType string, raw []byte) state.StatusKind {
	switch evtType {
	case rtcwire.InviteType:
		return state.StatusCallStarted
	case event.CallInvite.Type:
		if isVideoCallInvite(raw) {
			return state.StatusCallVideoInvite
		}
		return state.StatusCallVoiceInvite
	case event.CallAnswer.Type:
		return state.StatusCallAnswered
	case event.CallReject.Type:
		return state.StatusCallRejected
	case event.CallHangup.Type:
		switch gjson.GetBytes(raw, "reason").Str {
		case "", string(event.CallHangupUserHangup):
			return state.StatusCallEnded
		case string(event.CallHangupInviteTimeout):
			return state.StatusCallMissed
		case string(event.CallHangupICEFailed), "ice_timeout":
			return state.StatusCallConnectionFailed
		case "user_busy":
			return state.StatusCallBusy
		case string(event.CallHangupUserMediaFailed), string(event.CallHangupUnknownError):
			return state.StatusCallFailed
		default:
			return state.StatusCallEnded
		}
	default:
		return state.StatusNone
	}
}

// A sync decoder owns a snapshot of related events. Cache misses during
// store updates must not fall through to SQLite.
type eventDecoder struct {
	byID map[id.EventID]*database.Event
	rows map[database.EventRowID]*database.Event
	*Service
	edits      map[database.EventRowID]*database.Event
	redactions map[id.EventID]*database.Event
	// members names senders in a room the user is not in, whose members the
	// Service does not track. Nil falls back to the Service.
	members map[id.UserID]roomstate.Member
}

func (s eventDecoder) resolveMemberName(roomID id.RoomID, uid id.UserID) string {
	if m, ok := s.members[uid]; ok && m.DisplayName != "" {
		return m.DisplayName
	}
	if s.members != nil {
		return string(uid)
	}
	return s.roomState.MemberName(roomID, uid)
}

func (s eventDecoder) resolveMemberAvatar(roomID id.RoomID, uid id.UserID) id.ContentURIString {
	if s.members != nil {
		return s.members[uid].AvatarMXC
	}
	return s.roomState.MemberAvatar(roomID, uid)
}

func (s *Service) convertEvent(ev *database.Event) *state.Message {
	return (eventDecoder{Service: s}).convertEvent(ev)
}

func (s eventDecoder) convertEvent(ev *database.Event) *state.Message {
	if ev == nil {
		return nil
	}
	evtType := ev.Type
	raw := ev.Content
	if ev.DecryptedType != "" {
		evtType = ev.DecryptedType
		raw = ev.Decrypted
	}

	if ev.StateKey != nil {
		return s.convertStateEvent(ev)
	}
	if isHiddenTimelineEvent(ev, evtType, raw) {
		return nil
	}
	if s.ignored.has(ev.Sender) {
		senderName := s.resolveMemberName(ev.RoomID, ev.Sender)
		return &state.Message{
			EventID:         ev.ID,
			RoomID:          ev.RoomID,
			RowID:           state.EventRowID(ev.RowID),
			TimelinePos:     state.TimelinePos{Rank: ev.TimelinePos.Rank, Seq: ev.TimelinePos.Seq},
			Sender:          ev.Sender,
			SenderName:      senderName,
			SenderAbbr:      state.AbbrFor(senderName),
			SenderAvatarMXC: s.resolveMemberAvatar(ev.RoomID, ev.Sender),
			SenderColorIdx:  state.ColorIndexFor(string(ev.Sender)),
			Timestamp:       ev.Timestamp.Time,
			ThreadRoot:      threadRootOf(ev),
			IsIgnored:       true,
		}
	}
	isCall := isTimelineCallEventType(evtType)

	var sendErr string
	if sendFailed(ev) {
		sendErr = ev.SendError
	}
	senderName := s.resolveMemberName(ev.RoomID, ev.Sender)
	msg := &state.Message{
		EventID:         ev.ID,
		RowID:           state.EventRowID(ev.RowID),
		TimelinePos:     state.TimelinePos{Rank: ev.TimelinePos.Rank, Seq: ev.TimelinePos.Seq},
		TransactionID:   ev.TransactionID,
		RoomID:          ev.RoomID,
		Sender:          ev.Sender,
		SenderName:      senderName,
		SenderAbbr:      state.AbbrFor(senderName),
		SenderAvatarMXC: s.resolveMemberAvatar(ev.RoomID, ev.Sender),
		SenderColorIdx:  state.ColorIndexFor(string(ev.Sender)),
		Timestamp:       ev.Timestamp.Time,
		IsRedacted:      ev.RedactedBy != "",
		IsPending:       strings.HasPrefix(string(ev.ID), "~"),
		SendError:       sendErr,
		SendAborted:     sendErr == hicli.SendErrorAborted,
		DecryptionError: ev.DecryptionError,
		MegolmSessionID: ev.MegolmSessionID,
		ThreadRoot:      threadRootOf(ev),
	}

	if msg.IsRedacted {
		redactor := id.UserID(gjson.GetBytes(ev.Unsigned, "redacted_because.sender").Str)
		reason := gjson.GetBytes(ev.Unsigned, "redacted_because.content.reason").Str
		if redactor == "" && ev.RedactedBy != "" {
			redEv := s.redactions[ev.RedactedBy]
			if s.redactions == nil {
				redEv = s.redactionOf(ev)
			}
			if redEv != nil {
				redactor = redEv.Sender
				if reason == "" {
					reason = gjson.GetBytes(redEv.Content, "reason").Str
				}
			}
		}
		redactorName := ""
		if redactor != "" {
			redactorName = s.resolveMemberName(ev.RoomID, redactor)
		}
		msg.RedactedBySender = redactor
		msg.RedactedByName = redactorName
		msg.RedactedReason = reason
		return msg
	}
	if ev.DecryptionError != "" && len(ev.Decrypted) == 0 {
		return msg
	}
	trust := s.trust.MessageTrust(ev)
	msg.SenderTrustWarning = trust.Warning
	msg.KeySharedBy = trust.SharedBy

	if isCall {
		msg.IsStatus = true
		msg.StatusKind = callEventStatusKind(evtType, raw)
		if msg.Timestamp.IsZero() {
			msg.Timestamp = time.Now()
		}
		return msg
	}

	if evtType == event.EventMessage.Type && gjson.GetBytes(raw, "msgtype").Str == string(event.MsgVerificationRequest) {
		msg.IsStatus = true
		msg.StatusKind = state.StatusVerificationRequest
		msg.StatusTarget = id.UserID(gjson.GetBytes(raw, "to").Str)
		msg.StatusTargetName = s.resolveMemberName(ev.RoomID, msg.StatusTarget)
		return msg
	}

	// A forward renders the original message's content, so content fields
	// come from src. Relations stay those of the event itself.
	parsed := parseEventContent(evtType, raw)
	if parsed.Forward != nil {
		parsed.Forward.SenderName = s.forwardSenderName(ev.RoomID, parsed.Forward)
		msg.Forward = parsed.Forward
	}
	msg.MsgType = parsed.MsgType
	// A forward keeps the original event's type.
	msg.IsSticker = parsed.IsSticker
	msg.Body = parsed.Body
	msg.FormattedBody = parsed.FormattedBody
	msg.PerMessageProfile = parsePerMessageProfile(gjson.ParseBytes(raw))
	if parsed.mediaSrc.Exists() {
		applyMessageMedia(msg, parsed.mediaSrc)
	}
	msg.Location = parsed.Location
	msg.Poll = s.pollWithVotes(context.Background(), ev, parsed.Poll)
	msg.LinkPreview = parsed.LinkPreview
	msg.ServerNotice = parsed.ServerNotice
	msg.UnsupportedType = parsed.UnsupportedType

	// Reply reference + legacy reply fallback stripping. Senders strip the
	// fallback from forwarded content, so only the event's own body has one.
	if inReplyTo := ev.GetReplyTo(); inReplyTo != "" && !parsed.Forwarded {
		trimMessageReplyFallback(msg)
	}
	if replyID := replyTargetOf(ev); replyID != "" {
		targetEvt := s.byID[replyID]
		if s.byID == nil {
			targetEvt = s.timeline.eventByID(replyID)
		}
		if targetEvt != nil {
			msg.ReplyTo = s.buildReplyRefFromEvent(targetEvt)
		} else {
			fbSender, fbSnippet := parseReplyFallback(parsed.RawBody)
			ref := &state.ReplyRef{
				EventID:    replyID,
				Sender:     fbSender,
				SenderAbbr: "?",
				Snippet:    fbSnippet,
				ColorIndex: state.ColorIndexFor(string(replyID)),
				Resolved:   false,
			}
			if s.ignored.has(fbSender) {
				ref = state.IgnoredReply(replyID, fbSender)
			} else if fbSender != "" {
				name := s.resolveMemberName(ev.RoomID, fbSender)
				ref.SenderName = name
				ref.SenderAbbr = state.AbbrFor(name)
				ref.SenderAvatarMXC = s.resolveMemberAvatar(ev.RoomID, fbSender)
				ref.ColorIndex = state.ColorIndexFor(string(fbSender))
			}
			msg.ReplyTo = ref
		}
	}

	if msg.LinkPreview == nil {
		msg.PreviewURL = previewCandidateURL(msg.MsgType, msg.Body)
	}

	// Pre-aggregated reaction counts
	msg.Reactions = convertEventReactions(ev)

	checkUnsupported := func() {
		if msg.UnsupportedType == "" && (evtType == event.EventMessage.Type || evtType == event.EventSticker.Type) {
			hasMedia := msg.MediaMXC != "" || len(msg.Gallery) > 0
			msg.UnsupportedType = unsupportedMessageType(evtType, msg.MsgType, msg.Body, msg.FormattedBody, hasMedia, msg.Location != nil, msg.ServerNotice != nil)
		}
		msg.Unrenderable = msg.UnsupportedType == "" && evtType == event.EventMessage.Type && unrenderableText(msg.MsgType, msg.Body, msg.FormattedBody)
	}
	checkUnsupported()
	if ev.LastEditRowID != 0 && msg.AcceptsEdits() {
		msg.IsEdited = true
		editEv := s.lastEditOf(ev)
		if ec, ok := extractEditNewContent(editEv); ok {
			ec.applyTo(msg)
			checkUnsupported()
		}
		if editEv != nil && !editEv.Timestamp.Time.IsZero() {
			msg.EditedAt = editEv.Timestamp.Time
		}
	}

	if msg.Timestamp.IsZero() {
		msg.Timestamp = time.Now()
	}

	return msg
}

// parseEncryptedFile reads an E2EE file object such as content.file, or
// nil when res holds none.
func parseEncryptedFile(res gjson.Result) *event.EncryptedFileInfo {
	if !res.IsObject() {
		return nil
	}
	var encFile event.EncryptedFileInfo
	if err := json.Unmarshal([]byte(res.Raw), &encFile); err != nil || encFile.URL == "" {
		return nil
	}
	return &encFile
}

// lastEditOf returns the newest edit of ev, or nil when it has none or the
// edit cannot be loaded.
func (s *Service) lastEditOf(ev *database.Event) *database.Event {
	if ev.LastEditRowID == 0 {
		return nil
	}
	editEv := s.timeline.event(ev.LastEditRowID)
	if editEv == nil && s.client != nil && s.client.DB != nil {
		editEv, _ = s.client.DB.Event.GetByRowID(context.Background(), ev.LastEditRowID)
	}
	return editEv
}

// loadEvent returns the event eventID of roomID from the event cache or the
// local database, or nil when neither holds it.
func (s *Service) loadEvent(ctx context.Context, roomID id.RoomID, eventID id.EventID) *database.Event {
	if ev := s.timeline.eventByID(eventID); ev != nil {
		return ev
	}
	if s.client == nil || s.client.DB == nil {
		return nil
	}
	ev, _ := s.client.DB.Event.GetByID(ctx, roomID, eventID)
	return ev
}

func (s *Service) redactionOf(ev *database.Event) *database.Event {
	return s.loadEvent(context.Background(), ev.RoomID, ev.RedactedBy)
}

func (s eventDecoder) lastEditOf(ev *database.Event) *database.Event {
	if s.edits != nil {
		return s.edits[ev.LastEditRowID]
	}
	return s.Service.lastEditOf(ev)
}

func (s *Service) buildReplyRefFromEvent(ev *database.Event) *state.ReplyRef {
	return (eventDecoder{Service: s}).buildReplyRefFromEvent(ev)
}

func (s eventDecoder) buildReplyRefFromEvent(ev *database.Event) *state.ReplyRef {
	if ev == nil {
		return nil
	}
	ref := s.replyRefWithEdit(ev, s.lastEditOf(ev))
	if ref != nil && !ref.IsIgnored && s.members != nil {
		ref.SenderName = s.resolveMemberName(ev.RoomID, ev.Sender)
		ref.SenderAbbr = state.AbbrFor(ref.SenderName)
		ref.SenderAvatarMXC = s.resolveMemberAvatar(ev.RoomID, ev.Sender)
	}
	return ref
}

func (s *Service) replyRefWithEdit(ev, edit *database.Event) *state.ReplyRef {
	if ev.StateKey == nil && s.ignored.has(ev.Sender) {
		return state.IgnoredReply(ev.ID, ev.Sender)
	}
	raw := ev.Content
	evtType := ev.Type
	if ev.DecryptedType != "" {
		evtType = ev.DecryptedType
		raw = ev.Decrypted
	}
	senderName := s.roomState.MemberName(ev.RoomID, ev.Sender)
	ref := &state.ReplyRef{
		EventID:         ev.ID,
		Sender:          ev.Sender,
		SenderName:      senderName,
		SenderAbbr:      state.AbbrFor(senderName),
		SenderAvatarMXC: s.roomState.MemberAvatar(ev.RoomID, ev.Sender),
		IsSticker:       evtType == event.EventSticker.Type,
		IsRedacted:      ev.RedactedBy != "",
		ColorIndex:      state.ColorIndexFor(string(ev.Sender)),
		Resolved:        true,
	}
	if ref.IsRedacted || (ev.DecryptionError != "" && len(ev.Decrypted) == 0) || isTimelineCallEventType(evtType) {
		return ref
	}
	parsed := parseEventContent(evtType, raw)
	msgType := parsed.MsgType
	body := parsed.Body
	formatted := parsed.FormattedBody
	loc := parsed.Location
	unsupported := parsed.UnsupportedType
	// Edits never apply to forwards or unsupported placeholders, as in convertEvent.
	if unsupported == "" && parsed.Forward == nil && (evtType == event.EventMessage.Type || evtType == event.EventSticker.Type) {
		if ec, ok := extractEditNewContent(edit); ok {
			body = ec.Body
			formatted = ec.FormattedBody
			if ec.MsgType != "" {
				msgType = ec.MsgType
			}
		}
	}
	var mediaTmp state.Message
	hasMediaTmp := false
	if unsupported == "" && (evtType == event.EventMessage.Type || evtType == event.EventSticker.Type) {
		hasMedia := false
		if parsed.mediaSrc.Exists() {
			mediaTmp = state.Message{MsgType: msgType, IsSticker: ref.IsSticker}
			applyMessageMedia(&mediaTmp, parsed.mediaSrc)
			hasMedia = mediaTmp.MediaMXC != "" || len(mediaTmp.Gallery) > 0
			hasMediaTmp = hasMedia
		}
		unsupported = unsupportedMessageType(evtType, msgType, body, formatted, hasMedia, loc != nil, parsed.ServerNotice != nil)
	}
	plainSrc := state.PreviewPlainText(body, formatted)
	if plainSrc == "" && hasMediaTmp && mediaTmp.MediaFilename != "" {
		plainSrc = mediaTmp.MediaFilename
	}
	snippet := state.ReplySnippet(plainSrc, false)
	if loc != nil {
		snippet = state.PreviewPlainText(loc.Description, "")
	}
	if unsupported == "" && snippet == "" && evtType != event.EventMessage.Type && evtType != event.EventSticker.Type && evtType != event.EventEncrypted.Type {
		unsupported = evtType
	}
	ref.MsgType = msgType
	ref.Snippet = snippet
	ref.UnsupportedType = unsupported
	ref.Unrenderable = unsupported == "" && evtType == event.EventMessage.Type && unrenderableText(msgType, body, formatted)
	if loc == nil && ref.UnsupportedType == "" && !ref.Unrenderable {
		ref.FormattedBody = strings.TrimSpace(event.TrimReplyFallbackHTML(formatted))
		if hasMediaTmp {
			ref.Thumbs, ref.ThumbCount = state.PreviewThumbsFromMessage(&mediaTmp)
		} else if parsed.LinkPreview != nil {
			if t, ok := state.PreviewThumbFromLinkPreview(parsed.LinkPreview); ok {
				ref.Thumbs[0] = t
				ref.ThumbCount = 1
			}
		}
		if ref.ThumbCount == 0 {
			ref.PreviewURL = previewCandidateURL(msgType, body)
		}
	}
	return ref
}

// parseReplyFallback extracts sender and snippet hints from a legacy Matrix
// reply fallback block (`> <@user:server> text`) while the target event loads.
func parseReplyFallback(rawBody string) (id.UserID, string) {
	if !strings.HasPrefix(rawBody, "> ") {
		return "", ""
	}
	lines := strings.Split(strings.ReplaceAll(rawBody, "\r\n", "\n"), "\n")
	var quoted []string
	for _, line := range lines {
		if !strings.HasPrefix(line, ">") {
			break
		}
		quoted = append(quoted, strings.TrimSpace(strings.TrimPrefix(line, ">")))
	}
	if len(quoted) == 0 {
		return "", ""
	}
	var sender id.UserID
	first := quoted[0]
	if strings.HasPrefix(first, "<") {
		if end := strings.IndexByte(first, '>'); end > 1 {
			candidate := first[1:end]
			if strings.HasPrefix(candidate, "@") && strings.Contains(candidate, ":") {
				sender = id.UserID(candidate)
			}
			quoted[0] = strings.TrimSpace(first[end+1:])
		}
	}
	var parts []string
	for _, q := range quoted {
		if q != "" {
			parts = append(parts, q)
		}
	}
	return sender, state.ReplySnippet(strings.Join(parts, " "), false)
}

// upsertSingleEvent converts ev and writes it into the domain store,
// returning any updated own-message read position for the caller to persist.
func (s *Service) upsertSingleEvent(roomID id.RoomID, ev *database.Event) (state.ReadPosition, bool) {
	if ev == nil {
		return state.ReadPosition{}, false
	}
	msg := s.convertEvent(ev)
	if msg == nil {
		return state.ReadPosition{}, false
	}
	var savePos state.ReadPosition
	var saveRead bool
	s.store.WithTrackedLock(func(st *state.Store) {
		st.UpsertMessageLocked(roomID, msg)
		updateRoomPreviewFromTimelineLocked(st, roomID)
		if !msg.IsPending && msg.ThreadRoot == "" && st.Account.UserID != "" && msg.Sender == st.Account.UserID {
			if st.AdvanceReadPositionLocked(roomID, msg) {
				st.SetScrollAnchorLocked(roomID, "", 0)
				savePos = st.ReadPositions[roomID]
				saveRead = true
			}
		}
	})
	return savePos, saveRead
}

// applyEdit is content replaced by newContent, an edit's m.new_content,
// keeping the m.relates_to of content as the spec requires.
func applyEdit(content map[string]jsontext.Value, newContent jsontext.Value) (map[string]jsontext.Value, error) {
	var edited map[string]jsontext.Value
	if json.Unmarshal(newContent, &edited) != nil || edited == nil {
		return nil, ErrCannotForward
	}
	delete(edited, "m.relates_to")
	if rel, ok := content["m.relates_to"]; ok {
		edited["m.relates_to"] = rel
	}
	return edited, nil
}
