// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"errors"
	"image"
	"math"
	"strconv"
	"strings"
	"time"

	"crychic/internal/matrix/identity"
	"crychic/internal/matrix/media"
	"crychic/internal/matrix/roomstate"
	"crychic/internal/matrix/trust"

	"crychic/internal/matrix/uia"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/delayed"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/state"
)

const (
	pillTokenA = "\uE001"
	pillTokenB = "\uE002"
)

func statusActorFallback(m *state.Message) string {
	if m == nil {
		return ""
	}
	if m.SenderName != "" {
		return m.SenderName
	}
	return string(m.Sender)
}

func statusTargetFallback(m *state.Message) string {
	if m == nil {
		return ""
	}
	if m.StatusTargetName != "" {
		return m.StatusTargetName
	}
	return string(m.StatusTarget)
}

func formatStatusWithTokens(msgs locales.Messages, m *state.Message, actor, target string) string {
	if m == nil {
		return ""
	}
	reason := m.StatusReason
	switch m.StatusKind {
	case state.StatusMemberJoined:
		if reason != "" {
			return msgs.StatusMemberJoinedReason(actor, reason)
		}
		return msgs.StatusMemberJoined(actor)
	case state.StatusMemberLeft:
		if reason != "" {
			return msgs.StatusMemberLeftReason(actor, reason)
		}
		return msgs.StatusMemberLeft(actor)
	case state.StatusMemberInvited:
		if reason != "" {
			return msgs.StatusMemberInvitedReason(actor, target, reason)
		}
		return msgs.StatusMemberInvited(actor, target)
	case state.StatusMemberKicked:
		if reason != "" {
			return msgs.StatusMemberKickedReason(actor, target, reason)
		}
		return msgs.StatusMemberKicked(actor, target)
	case state.StatusMemberBanned:
		if reason != "" {
			return msgs.StatusMemberBannedReason(actor, target, reason)
		}
		return msgs.StatusMemberBanned(actor, target)
	case state.StatusMemberUnbanned:
		if reason != "" {
			return msgs.StatusMemberUnbannedReason(actor, target, reason)
		}
		return msgs.StatusMemberUnbanned(actor, target)
	case state.StatusMemberInviteWithdrawn:
		if reason != "" {
			return msgs.StatusMemberInviteWithdrawnReason(actor, target, reason)
		}
		return msgs.StatusMemberInviteWithdrawn(actor, target)
	case state.StatusMemberInviteRejected:
		if reason != "" {
			return msgs.StatusMemberInviteRejectedReason(actor, reason)
		}
		return msgs.StatusMemberInviteRejected(actor)
	case state.StatusMemberKnocked:
		if reason != "" {
			return msgs.StatusMemberKnockedReason(actor, reason)
		}
		return msgs.StatusMemberKnocked(actor)
	case state.StatusMemberKnockRetracted:
		if reason != "" {
			return msgs.StatusMemberKnockRetractedReason(actor, reason)
		}
		return msgs.StatusMemberKnockRetracted(actor)
	case state.StatusThirdPartyInvite:
		if m.StatusValue != "" {
			return msgs.StatusThirdPartyInvite(actor, m.StatusValue)
		}
		return msgs.StatusThirdPartyInviteGeneric(actor)
	case state.StatusThirdPartyInviteRevoked:
		if m.StatusValue != "" {
			return msgs.StatusThirdPartyInviteRevoked(actor, m.StatusValue)
		}
		return msgs.StatusThirdPartyInviteRevokedGeneric(actor)
	case state.StatusDisplayNameSet:
		return msgs.StatusDisplayNameSet(actor, m.StatusValue)
	case state.StatusDisplayNameChanged:
		return msgs.StatusDisplayNameChanged(actor, m.StatusPrevValue, m.StatusValue)
	case state.StatusDisplayNameRemoved:
		return msgs.StatusDisplayNameRemoved(actor)
	case state.StatusRoomCreated:
		return msgs.StatusRoomCreated(actor)
	case state.StatusSpaceCreated:
		return msgs.StatusSpaceCreated(actor)
	case state.StatusRoomNameChanged:
		return msgs.StatusRoomNameChanged(actor, m.StatusValue)
	case state.StatusRoomNameRemoved:
		return msgs.StatusRoomNameRemoved(actor)
	case state.StatusTopicChanged:
		return msgs.StatusTopicChanged(actor, m.StatusValue)
	case state.StatusTopicRemoved:
		return msgs.StatusTopicRemoved(actor)
	case state.StatusAvatarChanged:
		return msgs.StatusAvatarChanged(actor)
	case state.StatusAvatarRemoved:
		return msgs.StatusAvatarRemoved(actor)
	case state.StatusBannerChanged:
		return msgs.StatusBannerChanged(actor)
	case state.StatusBannerRemoved:
		return msgs.StatusBannerRemoved(actor)
	case state.StatusEncryptionEnabled:
		return msgs.StatusEncryptionEnabled(actor)
	case state.StatusJoinRuleUpdated:
		return msgs.StatusJoinRuleUpdated(actor)
	case state.StatusJoinRuleChanged:
		val := strings.ToLower(formatJoinRuleLabel(msgs, event.JoinRule(m.StatusValue)))
		if val == "" {
			return msgs.StatusJoinRuleUpdated(actor)
		}
		return msgs.StatusJoinRuleChanged(actor, val)
	case state.StatusHistoryVisUpdated:
		return msgs.StatusHistoryVisUpdated(actor)
	case state.StatusHistoryVisChanged:
		val := strings.ToLower(formatHistoryVisibilityLabel(msgs, event.HistoryVisibility(m.StatusValue)))
		if val == "" {
			return msgs.StatusHistoryVisUpdated(actor)
		}
		return msgs.StatusHistoryVisChanged(actor, val)
	case state.StatusGuestAccessAllowed:
		return msgs.StatusGuestAccessAllowed(actor)
	case state.StatusGuestAccessDisallowed:
		return msgs.StatusGuestAccessDisallowed(actor)
	case state.StatusCanonicalAliasSet:
		return msgs.StatusCanonicalAliasSet(actor, m.StatusValue)
	case state.StatusCanonicalAliasRemoved:
		return msgs.StatusCanonicalAliasRemoved(actor)
	case state.StatusPowerLevelsUpdated:
		return formatPowerLevelStatus(msgs, m.PowerLevelChange, actor, target)
	case state.StatusPinnedEventsUpdated:
		return msgs.StatusPinnedEventsUpdated(actor)
	case state.StatusRoomUpgraded:
		if m.StatusValue != "" {
			return msgs.StatusRoomUpgradedBody(actor, m.StatusValue)
		}
		return msgs.StatusRoomUpgraded(actor)
	case state.StatusServerACLUpdated:
		return formatServerACLStatus(msgs, m.ServerACLChange, actor)
	case state.StatusSpaceChildAdded:
		return msgs.StatusSpaceChildAdded(actor)
	case state.StatusSpaceChildRemoved:
		return msgs.StatusSpaceChildRemoved(actor)
	case state.StatusImagePackUpdated:
		if m.StatusValue != "" {
			return msgs.StatusImagePackUpdated(actor, m.StatusValue)
		}
		return msgs.StatusImagePackUpdatedGeneric(actor)
	case state.StatusImagePackRemoved:
		if m.StatusValue != "" {
			return msgs.StatusImagePackRemoved(actor, m.StatusValue)
		}
		return msgs.StatusImagePackRemovedGeneric(actor)
	case state.StatusGenericUpdated:
		return msgs.StatusGenericUpdated(actor, m.StatusValue)
	case state.StatusPolicyServerSet:
		return msgs.StatusPolicyServerSet(actor, m.StatusValue)
	case state.StatusPolicyServerRemoved:
		return msgs.StatusPolicyServerRemoved(actor)
	case state.StatusPolicyRuleSet, state.StatusPolicyRuleRemoved:
		return formatPolicyRuleStatus(msgs, m.StatusKind, m.PolicyRule, actor)
	case state.StatusCallVoiceInvite:
		return msgs.StatusCallVoiceInvite(actor)
	case state.StatusCallVideoInvite:
		return msgs.StatusCallVideoInvite(actor)
	case state.StatusCallAnswered:
		return msgs.StatusCallAnswered(actor)
	case state.StatusCallEnded:
		return msgs.StatusCallEnded(actor)
	case state.StatusCallMissed:
		return msgs.StatusCallMissed(actor)
	case state.StatusCallConnectionFailed:
		return msgs.StatusCallConnectionFailed(actor)
	case state.StatusCallBusy:
		return msgs.StatusCallBusy(actor)
	case state.StatusCallFailed:
		return msgs.StatusCallFailed(actor)
	case state.StatusCallRejected:
		return msgs.StatusCallRejected(actor)
	case state.StatusCallStarted:
		return msgs.StatusCallStarted(actor)
	case state.StatusVerificationRequest:
		return msgs.StatusVerificationRequest(actor, target)
	case state.StatusCallsEnabled:
		return msgs.StatusCallsEnabled(actor)
	case state.StatusCallsDisabled:
		return msgs.StatusCallsDisabled(actor)
	default:
		return m.Body
	}
}

func formatPolicyRuleStatus(msgs locales.Messages, kind state.StatusKind, r *state.PolicyRule, actor string) string {
	if r == nil {
		return ""
	}
	type forms struct {
		ban, rule, removed func(actor, entity string) string
	}
	var f forms
	switch r.Kind {
	case state.PolicyRuleRoom:
		f = forms{msgs.StatusPolicyBanRoom, msgs.StatusPolicyRuleRoom, msgs.StatusPolicyRuleRemovedRoom}
	case state.PolicyRuleServer:
		f = forms{msgs.StatusPolicyBanServer, msgs.StatusPolicyRuleServer, msgs.StatusPolicyRuleRemovedServer}
	default:
		f = forms{msgs.StatusPolicyBanUser, msgs.StatusPolicyRuleUser, msgs.StatusPolicyRuleRemovedUser}
	}
	switch {
	case kind == state.StatusPolicyRuleRemoved:
		return f.removed(actor, r.Entity)
	case !r.Ban:
		return f.rule(actor, r.Entity)
	case r.Reason == "":
		return f.ban(actor, r.Entity)
	}
	switch r.Kind {
	case state.PolicyRuleRoom:
		return msgs.StatusPolicyBanRoomReason(actor, r.Entity, r.Reason)
	case state.PolicyRuleServer:
		return msgs.StatusPolicyBanServerReason(actor, r.Entity, r.Reason)
	default:
		return msgs.StatusPolicyBanUserReason(actor, r.Entity, r.Reason)
	}
}

func formatServerACLStatus(msgs locales.Messages, c *state.ServerACLChange, actor string) string {
	if c == nil || !c.OnlyDenyChanged() {
		return msgs.StatusServerACLUpdated(actor)
	}
	blocked, unblocked := len(c.DenyAdded), len(c.DenyRemoved)
	switch {
	case unblocked == 0:
		return msgs.StatusServerACLBlocked(actor, blocked)
	case blocked == 0:
		return msgs.StatusServerACLUnblocked(actor, unblocked)
	default:
		return msgs.StatusServerACLBlockedUnblocked(actor, blocked, unblocked)
	}
}

func formatPowerLevelStatus(msgs locales.Messages, c *state.PowerLevelChange, actor, target string) string {
	if c == nil || !c.HasPrev {
		return msgs.StatusPowerLevelsUpdated(actor)
	}
	users, rules := len(c.Users), len(c.Rules)
	switch {
	case users == 1 && rules == 0:
		u := c.Users[0]
		return msgs.StatusPowerLevelUserChanged(actor, target, formatPowerLevelRole(msgs, u.Old), formatPowerLevelRole(msgs, u.New))
	case users > 0 && rules == 0:
		return msgs.StatusPowerLevelUsersChanged(actor, users)
	case users == 0 && rules > 0:
		return msgs.StatusPowerLevelRulesChanged(actor, rules)
	case users > 0:
		return msgs.StatusPowerLevelUsersRulesChanged(actor, users, rules)
	default:
		return msgs.StatusPowerLevelsUpdated(actor)
	}
}

// formatPowerLevelRule names what a required power level permits.
func formatPowerLevelRule(msgs locales.Messages, r state.PowerLevelRuleChange) string {
	switch r.Key {
	case "users_default":
		return msgs.PlUsersDefault()
	case "events_default":
		return msgs.PlEventsDefault()
	case "state_default":
		return msgs.PlStateDefault()
	case "invite":
		return msgs.PlInvite()
	case "kick":
		return msgs.PlKick()
	case "ban":
		return msgs.PlBan()
	case "redact":
		return msgs.PlRedact()
	case "notifications.room":
		return msgs.PlNotificationsRoom()
	}
	switch r.EventType {
	case event.StateRoomName.Type:
		return msgs.PlEventRoomName()
	case event.StateTopic.Type:
		return msgs.PlEventTopic()
	case event.StateRoomAvatar.Type:
		return msgs.PlEventAvatar()
	case event.StateCanonicalAlias.Type:
		return msgs.PlEventCanonicalAlias()
	case event.StatePowerLevels.Type:
		return msgs.PlEventPowerLevels()
	case event.StateHistoryVisibility.Type:
		return msgs.PlEventHistoryVisibility()
	case event.StateJoinRules.Type:
		return msgs.PlEventJoinRules()
	case event.StateEncryption.Type:
		return msgs.PlEventEncryption()
	case event.StateServerACL.Type:
		return msgs.PlEventServerACL()
	case event.StateTombstone.Type:
		return msgs.PlEventTombstone()
	case event.StatePinnedEvents.Type:
		return msgs.PlEventPinnedEvents()
	}
	return r.EventType
}

func formatStatusPlainText(msgs locales.Messages, m *state.Message) string {
	if m == nil {
		return ""
	}
	text := formatStatusWithTokens(msgs, m, statusActorFallback(m), statusTargetFallback(m))
	return strings.TrimSpace(text)
}

// buildStatusSpans formats a localized status line and splices clickable user
// pills at the exact {actor} and {target} positions for any language word order.
func buildStatusSpans(msgs locales.Messages, m *state.Message, actorPill, targetPill core.Node) []core.Span {
	if m == nil {
		return nil
	}
	actorArg := ""
	if m.Sender != "" && actorPill != nil {
		actorArg = pillTokenA
	} else {
		actorArg = statusActorFallback(m)
	}
	targetArg := ""
	if m.StatusTarget != "" && targetPill != nil {
		targetArg = pillTokenB
	} else {
		targetArg = statusTargetFallback(m)
	}

	templated := formatStatusWithTokens(msgs, m, actorArg, targetArg)
	if actorArg == "" {
		templated = strings.TrimLeft(templated, " ")
	}
	if templated == "" {
		return nil
	}

	return spliceTemplateSpans(templated,
		pillSlot{Token: pillTokenA, Text: statusActorFallback(m), Pill: actorPill},
		pillSlot{Token: pillTokenB, Text: statusTargetFallback(m), Pill: targetPill},
	)
}

// pillSlot is a pill that replaces Token in a localized template.
type pillSlot struct {
	Token string
	Text  string
	Pill  core.Node
}

// userWithIDSpans renders a template whose {user} is a pill for uid. The
// Matrix ID follows the pill when name differs from it, because display
// names can impersonate.
func userWithIDSpans(msgs locales.Messages, template func(user string) string, uid id.UserID, name string, pill core.Node) []core.Span {
	slot := pillTokenA
	name = state.NameBesideUserID(name, uid)
	if name != "" && name != string(uid) {
		slot = msgs.UserNameWithID(pillTokenA, string(uid))
	} else {
		name = string(uid)
	}
	return spliceTemplateSpans(template(slot), pillSlot{Token: pillTokenA, Text: name, Pill: pill})
}

// spliceTemplateSpans splits templated at each slot's token and puts the
// slot's pill there, so pills follow each language's word order.
func spliceTemplateSpans(templated string, slots ...pillSlot) []core.Span {
	var spans []core.Span
	for templated != "" {
		next, slot := -1, -1
		for i, s := range slots {
			if at := strings.Index(templated, s.Token); at >= 0 && (next < 0 || at < next) {
				next, slot = at, i
			}
		}
		if next < 0 || slot < 0 || slot >= len(slots) {
			spans = append(spans, core.Span{Content: templated})
			break
		}
		if next > 0 {
			spans = append(spans, core.Span{Content: templated[:next]})
		}
		s := slots[slot]
		spans = append(spans, core.Span{
			Content:    s.Text,
			Style:      core.Style{VerticalAlign: core.VerticalAlignMiddle},
			Attachment: s.Pill,
		})
		templated = templated[next+len(s.Token):]
	}
	return spans
}

func formatRedactedMessage(msgs locales.Messages, m *state.Message) string {
	if m == nil {
		return msgs.MsgDeletedGeneric()
	}
	return formatRedactedWithNames(msgs, m, m.RedactedByName, m.SenderName)
}

// buildRedactedSpans formats the deleted-message line with the redactor and
// the original sender as pills.
func buildRedactedSpans(msgs locales.Messages, m *state.Message, redactorPill, senderPill core.Node) []core.Span {
	if m == nil {
		return []core.Span{{Content: msgs.MsgDeletedGeneric()}}
	}
	return spliceTemplateSpans(formatRedactedWithNames(msgs, m, pillTokenA, pillTokenB),
		pillSlot{Token: pillTokenA, Text: m.RedactedByName, Pill: redactorPill},
		pillSlot{Token: pillTokenB, Text: m.SenderName, Pill: senderPill},
	)
}

// formatRedactedWithNames names the deleter only when a different, known member
// deleted a message from a known sender. Self-deletions and unknown deleters
// use the generic wording, so the UI never claims a deleter it cannot verify.
func formatRedactedWithNames(msgs locales.Messages, m *state.Message, redactor, sender string) string {
	reason := strings.TrimSpace(m.RedactedReason)
	if m.RedactedBySender != "" && m.RedactedByName != "" && m.Sender != "" && m.SenderName != "" && m.RedactedBySender != m.Sender {
		if reason != "" {
			return msgs.MsgDeletedOtherReason(redactor, sender, reason)
		}
		return msgs.MsgDeletedOther(redactor, sender)
	}
	if reason != "" {
		return msgs.MsgDeletedGenericReason(reason)
	}
	return msgs.MsgDeletedGeneric()
}

func formatMessageBodyText(msgs locales.Messages, m *state.Message) string {
	if m == nil {
		return ""
	}
	if m.IsIgnored {
		return msgs.MsgIgnored()
	}
	if m.IsRedacted {
		return formatRedactedMessage(msgs, m)
	}
	if m.DecryptionError != "" {
		return msgs.MsgUnableToDecryptDetail(formatDecryptionError(msgs, m.DecryptionError))
	}
	if m.UnsupportedType != "" {
		return msgs.MsgUnsupportedType(m.UnsupportedType)
	}
	if m.Unrenderable {
		return msgs.MsgUnableToLoad()
	}
	return m.Body
}

// formatDecryptionError maps known raw Matrix crypto error strings to
// localized, human-readable explanations, keeping unknown errors intact.
func formatDecryptionError(msgs locales.Messages, raw string) string {
	lower := strings.ToLower(raw)
	switch {
	case strings.Contains(lower, "no session with given id found"):
		return msgs.MsgDecryptErrNoSession()
	case strings.Contains(lower, "earlier than our earliest known session key"):
		return msgs.MsgDecryptErrHistory()
	case strings.Contains(lower, "m.unverified"):
		return msgs.MsgDecryptErrUnverified()
	case strings.Contains(lower, "withheld") ||
		strings.Contains(lower, "m.blacklisted") ||
		strings.Contains(lower, "m.unauthorised") ||
		strings.Contains(lower, "m.no_olm") ||
		strings.Contains(lower, "m.unavailable"):
		return msgs.MsgDecryptErrWithheld()
	case strings.Contains(lower, "device keys in event and verified device info do not match"):
		return msgs.MsgDecryptErrKeyMismatch()
	default:
		return raw
	}
}

// localizePreviewText replaces spoiler markers in preview text with the
// active locale's label.
func localizePreviewText(msgs locales.Messages, text string) string {
	return state.ReplacePreviewTokens(text, msgs.PreviewSpoiler())
}

func formatMessagePreview(msgs locales.Messages, p state.MessagePreview) (sender, text string) {
	if p.SenderSelf {
		sender = msgs.PreviewYou()
	} else {
		sender = p.SenderName
	}
	previewText := localizePreviewText(msgs, p.Text)
	switch p.Kind {
	case state.PreviewNone:
		return "", ""
	case state.PreviewStatus:
		return "", formatStatusPlainText(msgs, p.Status)
	case state.PreviewRedacted:
		return sender, msgs.MsgDeletedGeneric()
	case state.PreviewDecryptionError:
		return sender, msgs.MsgUnableToDecrypt()
	case state.PreviewUnsupported:
		if previewText != "" {
			return sender, msgs.MsgUnsupportedType(previewText)
		}
		return sender, msgs.MsgUnsupported()
	case state.PreviewUnrenderable:
		return sender, msgs.MsgUnableToLoad()
	case state.PreviewSticker:
		if previewText != "" {
			return sender, previewText
		}
		return sender, msgs.PreviewSticker()
	case state.PreviewGallery:
		if previewText != "" {
			return sender, previewText
		}
		return sender, msgs.PreviewGallery()
	case state.PreviewImage:
		if previewText != "" {
			return sender, previewText
		}
		return sender, msgs.PreviewPhoto()
	case state.PreviewVideo:
		if previewText != "" {
			return sender, previewText
		}
		return sender, msgs.PreviewVideo()
	case state.PreviewAudio:
		return sender, msgs.PreviewAudio()
	case state.PreviewVoice:
		if previewText != "" {
			return sender, previewText
		}
		return sender, msgs.PreviewVoice()
	case state.PreviewFile:
		if previewText != "" {
			return sender, previewText
		}
		return sender, msgs.PreviewFile()
	case state.PreviewEmote:
		if p.Forwarded {
			// The emote acts out the original sender, under the forwarder.
			who := p.EmoteActorName
			if who == "" {
				who = msgs.MsgForwardGenericActor()
			}
			if previewText == "" {
				return sender, ""
			}
			return sender, msgs.PreviewEmote(who, previewText)
		}
		who := sender
		if who == "" {
			who = p.EmoteActorName
		}
		if who != "" && previewText != "" {
			return "", msgs.PreviewEmote(who, previewText)
		}
		return "", previewText
	case state.PreviewLocation:
		return sender, formatLocationPreview(msgs, previewText)
	case state.PreviewPoll:
		return sender, msgs.PreviewPoll(previewText)
	case state.PreviewMessage:
		return sender, msgs.PreviewMessage()
	case state.PreviewIgnored:
		return "", msgs.MsgIgnored()
	case state.PreviewLoadingPinned:
		return "", msgs.PreviewLoadingPinned()
	case state.PreviewText:
		return sender, previewText
	default:
		return sender, previewText
	}
}

func formatLocationPreview(msgs locales.Messages, description string) string {
	if description == "" {
		return msgs.PreviewLocation()
	}
	return msgs.PreviewLocationDescription(description)
}

func formatReplySenderName(msgs locales.Messages, ref *state.ReplyRef) string {
	if ref == nil {
		return ""
	}
	if ref.SenderName != "" {
		return ref.SenderName
	}
	return msgs.PreviewReply()
}

func formatReplyRefSnippet(msgs locales.Messages, ref *state.ReplyRef) string {
	if ref == nil {
		return ""
	}
	if ref.IsIgnored {
		return msgs.MsgIgnored()
	}
	if ref.IsRedacted {
		return msgs.MsgDeletedGeneric()
	}
	if ref.UnsupportedType != "" {
		return msgs.MsgUnsupportedType(ref.UnsupportedType)
	}
	if ref.Unrenderable {
		return msgs.MsgUnableToLoad()
	}
	snippet := localizePreviewText(msgs, ref.Snippet)
	if ref.MsgType == string(event.MsgLocation) {
		return formatLocationPreview(msgs, snippet)
	}
	if ref.Snippet != "" {
		return snippet
	}
	if state.IsGalleryType(ref.MsgType) {
		return msgs.PreviewGallery()
	}
	if ref.IsSticker {
		return msgs.PreviewSticker()
	}
	switch ref.MsgType {
	case string(event.MsgImage):
		return msgs.PreviewImage()
	case string(event.MsgVideo):
		return msgs.PreviewVideo()
	case string(event.MsgAudio):
		return msgs.PreviewAudio()
	case string(event.MsgFile):
		return msgs.PreviewFile()
	}
	if !ref.Resolved {
		return msgs.PreviewOriginalMessage()
	}
	return msgs.PreviewMessage()
}

func formatPinnedSnippet(msgs locales.Messages, pm state.PinnedMessage) string {
	if pm.Preview.Kind != state.PreviewNone {
		_, text := formatMessagePreview(msgs, pm.Preview)
		return text
	}
	if pm.Snippet != "" {
		return localizePreviewText(msgs, pm.Snippet)
	}
	return msgs.PreviewMessage()
}

func memberRoleTier(powerLevel int) int {
	switch {
	case powerLevel >= 100:
		return 2
	case powerLevel >= 50:
		return 1
	default:
		return 0
	}
}

func memberRoleKey(tier int) string {
	switch tier {
	case 2:
		return "hdr:admin"
	case 1:
		return "hdr:mod"
	default:
		return "hdr:member"
	}
}

func formatMemberRoleHeader(msgs locales.Messages, tier int) string {
	switch tier {
	case 2:
		return msgs.MemberRoleAdmins()
	case 1:
		return msgs.MemberRoleModerators()
	default:
		return msgs.MemberRoleMembers()
	}
}

func formatPowerLevelRole(msgs locales.Messages, level int) string {
	if level == math.MaxInt {
		return msgs.RoleCreator()
	}
	s := strconv.Itoa(level)
	switch {
	case level >= 100:
		return msgs.RoleAdminLevel(s)
	case level >= 50:
		return msgs.RoleModeratorLevel(s)
	default:
		return msgs.RoleMemberLevel(s)
	}
}

func formatUserRoomRole(msgs locales.Messages, level int, isCreator, isMuted bool) string {
	if isCreator || level == math.MaxInt {
		return msgs.RoleCreator()
	}
	if isMuted {
		return msgs.RoleMutedLevel(strconv.Itoa(level))
	}
	return formatPowerLevelRole(msgs, level)
}

func formatJoinRuleLabel(msgs locales.Messages, r event.JoinRule) string {
	switch r {
	case event.JoinRulePublic:
		return msgs.JoinRulePublic()
	case event.JoinRuleInvite:
		return msgs.JoinRuleInvite()
	case event.JoinRuleKnock:
		return msgs.JoinRuleKnock()
	case event.JoinRuleRestricted:
		return msgs.JoinRuleRestricted()
	case event.JoinRuleKnockRestricted:
		return msgs.JoinRuleKnockRestricted()
	case event.JoinRulePrivate:
		return msgs.JoinRulePrivate()
	default:
		return string(r)
	}
}

func formatHistoryVisibilityLabel(msgs locales.Messages, v event.HistoryVisibility) string {
	switch v {
	case event.HistoryVisibilityWorldReadable:
		return msgs.HistoryVisWorldReadable()
	case event.HistoryVisibilityShared:
		return msgs.HistoryVisShared()
	case event.HistoryVisibilityInvited:
		return msgs.HistoryVisInvited()
	case event.HistoryVisibilityJoined:
		return msgs.HistoryVisJoined()
	default:
		return string(v)
	}
}

func formatGuestAccessLabel(msgs locales.Messages, g event.GuestAccess) string {
	switch g {
	case event.GuestAccessCanJoin:
		return msgs.GuestAccessAllowed()
	case event.GuestAccessForbidden:
		return msgs.GuestAccessForbidden()
	default:
		return ""
	}
}

func formatEncryptionLabel(msgs locales.Messages, alg id.Algorithm) string {
	if alg == "" || alg == id.AlgorithmMegolmV1 {
		return msgs.EncryptionE2EE()
	}
	return msgs.EncryptionE2EEAlg(string(alg))
}

func formatVerificationCancelReason(msgs locales.Messages, kind state.VerificationCancelKind) string {
	switch kind {
	case state.VerifyCancelTimeout:
		return msgs.VerifyCancelTimeout()
	case state.VerifyCancelMismatch:
		return msgs.VerifyCancelMismatch()
	case state.VerifyCancelUser:
		return msgs.VerifyCancelUser()
	case state.VerifyCancelUnsupported:
		return msgs.VerifyCancelUnsupported()
	case state.VerifyCancelKeyTransfer:
		return msgs.VerifyCancelKeyTransfer()
	case state.VerifyCancelNoIdentity:
		return msgs.VerifyCancelNoIdentity()
	default:
		return msgs.VerifyCancelOther()
	}
}

// formatSASEmojiName maps the 64 Matrix spec SAS emoji English names to
// localized display labels, preserving unrecognized names verbatim.
func formatSASEmojiName(msgs locales.Messages, specName string) string {
	switch specName {
	case "Dog":
		return msgs.SasEmojiDog()
	case "Cat":
		return msgs.SasEmojiCat()
	case "Lion":
		return msgs.SasEmojiLion()
	case "Horse":
		return msgs.SasEmojiHorse()
	case "Unicorn":
		return msgs.SasEmojiUnicorn()
	case "Pig":
		return msgs.SasEmojiPig()
	case "Elephant":
		return msgs.SasEmojiElephant()
	case "Rabbit":
		return msgs.SasEmojiRabbit()
	case "Panda":
		return msgs.SasEmojiPanda()
	case "Rooster":
		return msgs.SasEmojiRooster()
	case "Penguin":
		return msgs.SasEmojiPenguin()
	case "Turtle":
		return msgs.SasEmojiTurtle()
	case "Fish":
		return msgs.SasEmojiFish()
	case "Octopus":
		return msgs.SasEmojiOctopus()
	case "Butterfly":
		return msgs.SasEmojiButterfly()
	case "Flower":
		return msgs.SasEmojiFlower()
	case "Tree":
		return msgs.SasEmojiTree()
	case "Cactus":
		return msgs.SasEmojiCactus()
	case "Mushroom":
		return msgs.SasEmojiMushroom()
	case "Globe":
		return msgs.SasEmojiGlobe()
	case "Moon":
		return msgs.SasEmojiMoon()
	case "Cloud":
		return msgs.SasEmojiCloud()
	case "Fire":
		return msgs.SasEmojiFire()
	case "Banana":
		return msgs.SasEmojiBanana()
	case "Apple":
		return msgs.SasEmojiApple()
	case "Strawberry":
		return msgs.SasEmojiStrawberry()
	case "Corn":
		return msgs.SasEmojiCorn()
	case "Pizza":
		return msgs.SasEmojiPizza()
	case "Cake":
		return msgs.SasEmojiCake()
	case "Heart":
		return msgs.SasEmojiHeart()
	case "Smiley":
		return msgs.SasEmojiSmiley()
	case "Robot":
		return msgs.SasEmojiRobot()
	case "Hat":
		return msgs.SasEmojiHat()
	case "Glasses":
		return msgs.SasEmojiGlasses()
	case "Spanner":
		return msgs.SasEmojiSpanner()
	case "Santa":
		return msgs.SasEmojiSanta()
	case "Thumbs Up":
		return msgs.SasEmojiThumbsUp()
	case "Umbrella":
		return msgs.SasEmojiUmbrella()
	case "Hourglass":
		return msgs.SasEmojiHourglass()
	case "Clock":
		return msgs.SasEmojiClock()
	case "Gift":
		return msgs.SasEmojiGift()
	case "Light Bulb":
		return msgs.SasEmojiLightBulb()
	case "Book":
		return msgs.SasEmojiBook()
	case "Pencil":
		return msgs.SasEmojiPencil()
	case "Paperclip":
		return msgs.SasEmojiPaperclip()
	case "Scissors":
		return msgs.SasEmojiScissors()
	case "Lock":
		return msgs.SasEmojiLock()
	case "Key":
		return msgs.SasEmojiKey()
	case "Hammer":
		return msgs.SasEmojiHammer()
	case "Telephone":
		return msgs.SasEmojiTelephone()
	case "Flag":
		return msgs.SasEmojiFlag()
	case "Train":
		return msgs.SasEmojiTrain()
	case "Bicycle":
		return msgs.SasEmojiBicycle()
	case "Aeroplane":
		return msgs.SasEmojiAeroplane()
	case "Rocket":
		return msgs.SasEmojiRocket()
	case "Trophy":
		return msgs.SasEmojiTrophy()
	case "Ball":
		return msgs.SasEmojiBall()
	case "Guitar":
		return msgs.SasEmojiGuitar()
	case "Trumpet":
		return msgs.SasEmojiTrumpet()
	case "Bell":
		return msgs.SasEmojiBell()
	case "Anchor":
		return msgs.SasEmojiAnchor()
	case "Headphones":
		return msgs.SasEmojiHeadphones()
	case "Folder":
		return msgs.SasEmojiFolder()
	case "Pin":
		return msgs.SasEmojiPin()
	default:
		return specName
	}
}

func formatSlashCommandMeta(msgs locales.Messages, name string) (usage, desc string) {
	switch name {
	case "me":
		return msgs.CmdUsageMe(), msgs.CmdDescMe()
	case "notice":
		return msgs.CmdUsageMessage(), msgs.CmdDescNotice()
	case "plain":
		return msgs.CmdUsageMessage(), msgs.CmdDescPlain()
	case "html":
		return msgs.CmdUsageHTML(), msgs.CmdDescHTML()
	case "rawmsg":
		return msgs.CmdUsageJSON(), msgs.CmdDescRawMsg()
	case "shrug":
		return msgs.CmdUsageOptMessage(), msgs.CmdDescShrug()
	case "tableflip":
		return msgs.CmdUsageOptMessage(), msgs.CmdDescTableflip()
	case "unflip":
		return msgs.CmdUsageOptMessage(), msgs.CmdDescUnflip()
	case "fudu":
		return "", msgs.CmdDescFudu()
	case "join":
		return msgs.CmdUsageRoom(), msgs.CmdDescJoin()
	case "leave":
		return "", msgs.CmdDescLeave()
	case "forget":
		return msgs.CmdUsageOptRoom(), msgs.CmdDescForget()
	case "invite":
		return msgs.CmdUsageInvite(), msgs.CmdDescInvite()
	case "kick":
		return msgs.CmdUsageUserReason(), msgs.CmdDescKick()
	case "ban":
		return msgs.CmdUsageUserReason(), msgs.CmdDescBan()
	case "unban":
		return msgs.CmdUsageUser(), msgs.CmdDescUnban()
	case "mute":
		return msgs.CmdUsageUser(), msgs.CmdDescMute()
	case "unmute":
		return msgs.CmdUsageUser(), msgs.CmdDescUnmute()
	case "op":
		return msgs.CmdUsageUserLevel(), msgs.CmdDescOp()
	case "deop":
		return msgs.CmdUsageUser(), msgs.CmdDescDeop()
	case "topic":
		return msgs.CmdUsageText(), msgs.CmdDescTopic()
	case "roomname":
		return msgs.CmdUsageName(), msgs.CmdDescRoomName()
	case "nick":
		return msgs.CmdUsageName(), msgs.CmdDescNick()
	case "myroomnick":
		return msgs.CmdUsageName(), msgs.CmdDescMyRoomNick()
	case "myroomavatar":
		return msgs.CmdUsageOptMXC(), msgs.CmdDescMyRoomAvatar()
	case "discardsession":
		return "", msgs.CmdDescDiscardSession()
	case "upgraderoom":
		return "", msgs.CmdDescUpgradeRoom()
	default:
		return "", ""
	}
}

func formatGomuksCommandDesc(msgs locales.Messages, cmd roomstate.BotCommand) string {
	switch cmd.Command {
	case "alias add":
		return msgs.CmdDescAliasAdd()
	case "alias del":
		return msgs.CmdDescAliasDel()
	case "converttodm":
		return msgs.CmdDescConvertToDM()
	case "converttoroom":
		return msgs.CmdDescConvertToRoom()
	case "poll":
		return msgs.CmdDescPoll()
	case "powerlevel":
		return msgs.CmdDescPowerLevel()
	case "raw":
		return msgs.CmdDescRaw()
	case "rawstate":
		return msgs.CmdDescRawState()
	case "redact":
		return msgs.CmdDescRedact()
	case "unencryptedraw":
		return msgs.CmdDescUnencryptedRaw()
	default:
		return cmd.Description()
	}
}

func inviteFeedback(msgs locales.Messages, target string, notice matrix.InviteHistoryNotice, success string) string {
	switch notice {
	case matrix.HistoryNoEligibleDevices:
		return msgs.InviteHistoryNoDevices(target)
	case matrix.HistoryShareFailed:
		return msgs.InviteHistoryFailed(target)
	default:
		return success
	}
}

func formatCommandFeedback(msgs locales.Messages, res matrix.CommandResult) string {
	switch res.FeedbackKind {
	case matrix.CmdFeedbackJoined:
		return msgs.CmdFeedbackJoined(res.FeedbackTarget)
	case matrix.CmdFeedbackLeft:
		return msgs.CmdFeedbackLeft()
	case matrix.CmdFeedbackForgotten:
		return msgs.CmdFeedbackForgotten(res.FeedbackTarget)
	case matrix.CmdFeedbackInvited:
		return inviteFeedback(msgs, res.FeedbackTarget, res.InviteHistory, msgs.CmdFeedbackInvited(res.FeedbackTarget))
	case matrix.CmdFeedbackKicked:
		return msgs.CmdFeedbackKicked(res.FeedbackTarget)
	case matrix.CmdFeedbackBanned:
		return msgs.CmdFeedbackBanned(res.FeedbackTarget)
	case matrix.CmdFeedbackUnbanned:
		return msgs.CmdFeedbackUnbanned(res.FeedbackTarget)
	case matrix.CmdFeedbackMuted:
		return msgs.CmdFeedbackMuted(res.FeedbackTarget)
	case matrix.CmdFeedbackUnmuted:
		return msgs.CmdFeedbackUnmuted(res.FeedbackTarget)
	case matrix.CmdFeedbackPowerLevelSet:
		return msgs.CmdFeedbackPowerLevelSet(res.FeedbackTarget, res.FeedbackValue)
	case matrix.CmdFeedbackPowerLevelReset:
		return msgs.CmdFeedbackPowerLevelReset(res.FeedbackTarget)
	case matrix.CmdFeedbackTopicUpdated:
		return msgs.CmdFeedbackTopicUpdated()
	case matrix.CmdFeedbackRoomNameUpdated:
		return msgs.CmdFeedbackRoomNameUpdated()
	case matrix.CmdFeedbackDisplayNameUpdated:
		return msgs.CmdFeedbackDisplayNameUpdated()
	case matrix.CmdFeedbackRoomDisplayNameUpdated:
		return msgs.CmdFeedbackRoomDisplayNameUpdated()
	case matrix.CmdFeedbackRoomAvatarUpdated:
		return msgs.CmdFeedbackRoomAvatarUpdated()
	case matrix.CmdFeedbackOutboundSessionReset:
		return msgs.CmdFeedbackOutboundSessionReset()
	default:
		return ""
	}
}

// formatMatrixError localizes known common client-side errors while passing
// homeserver/Matrix error text through verbatim.
func formatMatrixError(msgs locales.Messages, err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, matrix.ErrUserLimitExceeded) {
		return msgs.ErrUserLimitExceeded()
	}
	var badShortcode *matrix.InvalidShortcodeError
	if errors.As(err, &badShortcode) {
		return msgs.ImagePackImportShortcodeInvalid(badShortcode.Shortcode)
	}
	var cmdErr *matrix.CommandError
	if errors.As(err, &cmdErr) {
		switch cmdErr.Kind {
		case matrix.CmdErrUsage:
			usage, desc := formatSlashCommandMeta(msgs, cmdErr.Cmd)
			if usage == "" && desc == "" {
				usage = msgs.CmdUsageMessage()
			}
			return strings.TrimSpace(msgs.ErrCmdUsage(cmdErr.Cmd, usage))
		case matrix.CmdErrUnknown:
			return msgs.ErrCmdUnknown(cmdErr.Cmd)
		case matrix.CmdErrRawMsgJSON:
			if cmdErr.Err != nil {
				return msgs.ErrCmdRawMsgJSONDetail(cmdErr.Err.Error())
			}
			return msgs.ErrCmdRawMsgJSON()
		}
	}
	var botErr *matrix.BotCommandError
	if errors.As(err, &botErr) {
		cmd := botErr.Command.Command
		switch botErr.Kind {
		case matrix.BotCmdErrArgs, matrix.BotCmdErrAmbiguousAliases:
			target := cmd + string(botErr.Command.Bot)
			if botErr.Command.IsBuiltin() {
				target = cmd
			}
			return strings.TrimSpace(msgs.ErrCmdUsage(target, botCommandUsage(botErr.Command)))
		case matrix.BotCmdErrAmbiguous:
			return msgs.ErrBotCmdAmbiguous(cmd, string(botErr.Command.Bot))
		}
	}
	var tooLarge *media.UploadTooLargeError
	if errors.As(err, &tooLarge) {
		return msgs.ErrUploadTooLarge(formatByteSize(tooLarge.Size), formatByteSize(tooLarge.Limit))
	}
	var authErr *matrix.AuthServerError
	if errors.As(err, &authErr) {
		switch authErr.Kind {
		case matrix.AuthServerUnreachable:
			detail := ""
			if authErr.Err != nil {
				detail = authErr.Err.Error()
			}
			return msgs.ErrAuthUnreachable(authErr.Server, detail)
		case matrix.AuthServerNoLoginMethod:
			return msgs.ErrAuthNoLoginMethod(authErr.Server)
		}
	}
	var weak *uia.WeakPasswordError
	if errors.As(err, &weak) {
		if weak == nil || weak.Reason == "" {
			return msgs.AccountPasswordWeak()
		}
		return msgs.AccountPasswordWeakReason(weak.Reason)
	}
	switch {
	case errors.Is(err, matrix.ErrDeviceCodeExpired):
		return msgs.LoginDeviceCodeExpired()
	case errors.Is(err, matrix.ErrDeviceCodeDenied):
		return msgs.LoginDeviceCodeDenied()
	case errors.Is(err, matrix.ErrInsecureHomeserver):
		return msgs.LoginErrInsecureHomeserver()
	case errors.Is(err, matrix.ErrAuthEnterHomeserver):
		return msgs.LoginErrEnterHomeserver()
	case errors.Is(err, matrix.ErrAuthBrowserUnsupported):
		return msgs.ErrAuthBrowserUnsupported()
	case errors.Is(err, matrix.ErrAuthDeviceUnsupported):
		return msgs.ErrAuthDeviceUnsupported()
	case errors.Is(err, matrix.ErrRegisterUnsupported):
		return msgs.ErrRegisterUnsupported()
	case errors.Is(err, matrix.ErrLoginTokenInvalid):
		return msgs.ErrLoginTokenInvalid()
	case errors.Is(err, matrix.ErrLoginTokenEmpty):
		return msgs.ErrLoginTokenEmpty()
	case errors.Is(err, matrix.ErrLoginTokenUnsupported):
		return msgs.ErrLoginTokenUnsupported()
	case errors.Is(err, matrix.ErrLoginTokenUnavailable):
		return msgs.ErrLoginTokenUnavailable()
	case errors.Is(err, matrix.ErrLoginTokenRateLimited):
		return msgs.ErrLoginTokenRateLimited()
	case errors.Is(err, matrix.ErrUsernameInUse):
		return msgs.ErrUsernameInUse()
	case errors.Is(err, matrix.ErrUsernameInvalid):
		return msgs.ErrUsernameInvalid()
	case errors.Is(err, matrix.ErrUsernameExclusive):
		return msgs.ErrUsernameExclusive()
	case errors.Is(err, matrix.ErrRegisterRateLimited):
		return msgs.ErrRegisterRateLimited()
	case errors.Is(err, matrix.ErrRegisterTokenRequired):
		return msgs.ErrRegisterTokenRequired()
	case errors.Is(err, matrix.ErrRegisterNoSupportedFlow):
		return msgs.ErrRegisterNoSupportedFlow()
	case matrix.IsGuestAccessForbidden(err):
		return msgs.ErrGuestAccessForbidden()
	case errors.Is(err, matrix.ErrGuestRegistrationUnsupported):
		return msgs.ErrGuestRegistrationUnsupported()
	case errors.Is(err, matrix.ErrNotGuestAccount):
		return msgs.ErrNotGuestAccount()
	case errors.Is(err, matrix.ErrRoomNameRequired):
		return msgs.CreateRoomNameRequired()
	case errors.Is(err, matrix.ErrRoomCreationUncertain):
		return msgs.CreateRoomUncertain()
	case errors.Is(err, matrix.ErrSpaceChildForbidden):
		return msgs.ErrSpaceChildForbidden()
	case errors.Is(err, matrix.ErrInvalidSpaceChild):
		return msgs.ErrInvalidSpaceChild()
	case errors.Is(err, matrix.ErrImagePackMissing):
		return msgs.ImagePackMissing()
	case errors.Is(err, matrix.ErrImagePackShortcodeTaken):
		return msgs.ImagePackShortcodeTaken()
	case errors.Is(err, matrix.ErrImagePackShortcodeInvalid):
		return msgs.ImagePackShortcodeInvalid()
	case errors.Is(err, matrix.ErrImagePackNotImage):
		return msgs.ImagePackNotImage()
	case errors.Is(err, matrix.ErrImagePackInvalid):
		return msgs.ImagePackInvalid()
	case errors.Is(err, matrix.ErrImagePackTooLarge):
		return msgs.ImagePackTooLarge()
	case errors.Is(err, mxerr.ErrClientUnavailable):
		return msgs.ErrClientUnavailable()
	case errors.Is(err, matrix.ErrCannotModifyCreator):
		return msgs.ErrCannotModifyCreator()
	case errors.Is(err, matrix.ErrInvalidUserID):
		return msgs.ErrInvalidUserID()
	case errors.Is(err, matrix.ErrDirectoryTimeout):
		return msgs.ErrDirectoryTimeout()
	case errors.Is(err, mxerr.ErrNoRoomSelected):
		return msgs.ErrNoRoomSelected()
	case errors.Is(err, matrix.ErrCryptoStoreUnavailable):
		return msgs.ErrCryptoStoreUnavailable()
	case errors.Is(err, mxerr.ErrNotLoggedIn):
		return msgs.ErrNotLoggedIn()
	case errors.Is(err, trust.ErrVerifyInProgress):
		return msgs.ErrVerifyInProgress()
	case errors.Is(err, trust.ErrVerifyNoRequest):
		return msgs.ErrVerifyNoRequest()
	case errors.Is(err, trust.ErrVerifyNothingConfirm):
		return msgs.ErrVerifyNothingConfirm()
	case errors.Is(err, trust.ErrVerifyEmojiUnavailable):
		return msgs.ErrVerifyEmojiUnavailable()
	case errors.Is(err, trust.ErrVerifyUnsupported):
		return msgs.ErrVerifyUnsupported()
	case errors.Is(err, trust.ErrVerifyWrongCode):
		return msgs.ErrVerifyWrongCode()
	case errors.Is(err, trust.ErrVerifyOwnDeviceFirst):
		return msgs.ErrVerifyOwnDeviceFirst()
	case errors.Is(err, trust.ErrVerifyNoIdentity):
		return msgs.ErrVerifyNoIdentity()
	case errors.Is(err, trust.ErrRecoverySecretsMissing):
		return msgs.ErrRecoverySecretsMissing()
	case errors.Is(err, matrix.ErrNotifyRulesNotLoaded):
		return msgs.ErrNotifyRulesNotLoaded()
	case errors.Is(err, media.ErrMediaTooLarge):
		return msgs.ErrMediaTooLarge()
	case errors.Is(err, media.ErrImageTooLarge):
		return msgs.ErrImageTooLarge()
	case errors.Is(err, media.ErrMediaBackoff):
		return msgs.ErrMediaBackoff()
	case errors.Is(err, image.ErrFormat):
		return msgs.ErrImageFormat()
	case errors.Is(err, matrix.ErrNotifyKeywordSlash):
		return msgs.SettingsNotifKeywordSlash()
	case errors.Is(err, matrix.ErrReportUnsupported):
		return msgs.ErrReportUnsupported()
	case errors.Is(err, matrix.ErrInviteBlocked), matrix.IsInviteBlockedError(err):
		return msgs.ErrInviteBlocked()
	case errors.Is(err, matrix.ErrInvalidTimeZone):
		return msgs.ErrInvalidTimeZone()
	case errors.Is(err, matrix.ErrPronounsTooLong):
		return msgs.ErrPronounsTooLong()
	case errors.Is(err, matrix.ErrTimeZoneUnsupported):
		return msgs.ErrTimeZoneUnsupported()
	case errors.Is(err, matrix.ErrBioUnsupported):
		return msgs.ErrBioUnsupported()
	case errors.Is(err, matrix.ErrPronounsUnsupported):
		return msgs.ErrPronounsUnsupported()
	case errors.Is(err, matrix.ErrBannerUnsupported):
		return msgs.ErrBannerUnsupported()
	case errors.Is(err, matrix.ErrIgnoreSelf):
		return msgs.ErrIgnoreSelf()
	case errors.Is(err, matrix.ErrCannotLeaveServerNoticeRoom):
		return msgs.ErrCannotLeaveServerNoticeRoom()
	case errors.Is(err, matrix.ErrRoomNotLeft):
		return msgs.ErrRoomNotLeft()
	case errors.Is(err, matrix.ErrJumpDateNoMessages):
		return msgs.ErrJumpDateNoMessages()
	case errors.Is(err, matrix.ErrJumpDateUnsupported):
		return msgs.ErrJumpDateUnsupported()
	case errors.Is(err, matrix.ErrNothingToRepeat):
		return msgs.ErrCmdNothingToRepeat()
	case errors.Is(err, matrix.ErrCannotForward):
		return msgs.ErrCannotForward()
	case errors.Is(err, matrix.ErrGalleryTooLarge):
		return msgs.ErrGalleryTooLarge()
	case errors.Is(err, matrix.ErrInvalidGallery):
		return msgs.ErrInvalidGallery()
	case errors.Is(err, matrix.ErrForwardTooLarge):
		return msgs.ErrForwardTooLarge()
	case errors.Is(err, delayed.ErrUnsupported):
		return msgs.ErrDelayedEventsUnsupported()
	case errors.Is(err, delayed.ErrDelayTooLarge):
		return msgs.ErrDelayTooLarge()
	case errors.Is(err, delayed.ErrTooManyScheduled):
		return msgs.ErrTooManyScheduled()
	case errors.Is(err, delayed.ErrNotFound):
		return msgs.ErrScheduledNotFound()
	case errors.Is(err, delayed.ErrFinalised):
		return msgs.ErrScheduledFinalised()
	case errors.Is(err, matrix.ErrScheduleTimePassed):
		return msgs.ErrScheduleTimePassed()
	case errors.Is(err, trust.ErrNoRoomKeys):
		return msgs.ErrNoRoomKeys()
	case errors.Is(err, trust.ErrKeyFileInvalid):
		return msgs.ErrKeyFileInvalid()
	case errors.Is(err, trust.ErrKeyFilePassphrase):
		return msgs.ErrKeyFilePassphrase()
	case errors.Is(err, identity.ErrThreePIDInUse):
		return msgs.ErrThreePIDInUse()
	case errors.Is(err, identity.ErrThreePIDDenied):
		return msgs.ErrThreePIDDenied()
	case errors.Is(err, identity.ErrThreePIDUnsupported):
		return msgs.ErrThreePIDUnsupported()
	case errors.Is(err, identity.ErrThreePIDNotValidated):
		return msgs.ErrThreePIDNotValidated()
	case errors.Is(err, identity.ErrThreePIDCodeInvalid):
		return msgs.ErrThreePIDCodeInvalid()
	case errors.Is(err, identity.ErrThreePIDPhoneFormat):
		return msgs.ErrThreePIDPhoneFormat()
	case errors.Is(err, identity.ErrIdentityServerNotConfigured):
		return msgs.ErrIdentityServerNotConfigured()
	case errors.Is(err, identity.ErrIdentityServerInvalidURL):
		return msgs.ErrIdentityServerInvalidURL()
	case errors.Is(err, identity.ErrIdentityServerUnavailable):
		return msgs.ErrIdentityServerUnavailable()
	case errors.Is(err, identity.ErrInvalidEmail):
		return msgs.ErrInvalidEmail()
	case errors.Is(err, identity.ErrThreePIDUnbindUnsupported):
		return msgs.ErrThreePIDUnbindUnsupported()
	case func() bool { var te *identity.IdentityTermsRequiredError; return errors.As(err, &te) }():
		return msgs.ErrIdentityTermsRequired()
	case errors.Is(err, matrix.ErrPollNotFound):
		return msgs.ErrPollNotFound()
	case errors.Is(err, matrix.ErrPollSending):
		return msgs.ErrPollSending()
	case errors.Is(err, matrix.ErrPollEnded):
		return msgs.ErrPollEnded()
	case errors.Is(err, matrix.ErrCannotEndPoll):
		return msgs.ErrCannotEndPoll()
	case errors.Is(err, matrix.ErrInvalidPoll):
		return msgs.ErrInvalidPoll()
	case errors.Is(err, matrix.ErrDuplicateAccount):
		return msgs.AccountErrDuplicate()
	case errors.Is(err, matrix.ErrAccountNotFound):
		return msgs.AccountErrNotFound()
	case errors.Is(err, matrix.ErrPendingAccountNotReady):
		return msgs.AccountErrPendingNotReady()
	default:
		return err.Error()
	}
}

// formatUserLocalTime formats a validated IANA time zone and the user's current
// local clock time in the active UI locale. Invalid or empty values return ok=false.
func formatUserLocalTime(msgs locales.Messages, tz string, now time.Time) (clockText, zoneText string, ok bool) {
	loc, valid := matrix.ParseTimeZone(tz)
	if !valid {
		return "", "", false
	}
	inLoc := now.In(loc)
	if inLoc.Year() == now.Year() && inLoc.YearDay() == now.YearDay() {
		clockText = msgs.TimeShort(inLoc)
	} else {
		clockText = msgs.DetailsLocalTimeWeekday(inLoc)
	}
	_, offsetSec := inLoc.Zone()
	offset := matrix.FormatUTCOffset(offsetSec)
	if tz == offset {
		zoneText = tz
	} else {
		zoneText = msgs.DetailsTimeZoneOffset(tz, offset)
	}
	return clockText, zoneText, true
}

func formatTrustStateLabel(msgs locales.Messages, t id.TrustState) string {
	switch t {
	case id.TrustStateVerified, id.TrustStateCrossSignedVerified:
		return msgs.TrustVerified()
	case id.TrustStateCrossSignedTOFU:
		return msgs.TrustTOFU()
	case id.TrustStateCrossSignedUntrusted:
		return msgs.TrustKeyChanged()
	case id.TrustStateBlacklisted:
		return msgs.TrustBlocked()
	default:
		return msgs.TrustUnverified()
	}
}
