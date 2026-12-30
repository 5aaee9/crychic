// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strconv"
	"strings"

	"crychic/internal/hicli/cmdspec"
	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/matrix/mxerr"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/format"
	"maunium.net/go/mautrix/id"

	"crychic/internal/mxrich"
	"crychic/internal/state"
)

// SlashCommand describes a supported composer slash command for autocomplete
// and execution. Usage and descriptions are localized in the UI layer by Name.
type SlashCommand struct {
	Name      string // without leading slash, e.g. "me"
	TakesArgs bool
}

// SlashCommands is the ordered catalog of supported slash commands.
var SlashCommands = []SlashCommand{
	{Name: "me", TakesArgs: true},
	{Name: "notice", TakesArgs: true},
	{Name: "plain", TakesArgs: true},
	{Name: "html", TakesArgs: true},
	{Name: "rawmsg", TakesArgs: true},
	{Name: "shrug", TakesArgs: true},
	{Name: "tableflip", TakesArgs: true},
	{Name: "unflip", TakesArgs: true},
	{Name: "fudu", TakesArgs: false},
	{Name: "join", TakesArgs: true},
	{Name: "leave", TakesArgs: false},
	{Name: "forget", TakesArgs: true},
	{Name: "invite", TakesArgs: true},
	{Name: "kick", TakesArgs: true},
	{Name: "ban", TakesArgs: true},
	{Name: "unban", TakesArgs: true},
	{Name: "mute", TakesArgs: true},
	{Name: "unmute", TakesArgs: true},
	{Name: "op", TakesArgs: true},
	{Name: "deop", TakesArgs: true},
	{Name: "topic", TakesArgs: true},
	{Name: "roomname", TakesArgs: true},
	{Name: "nick", TakesArgs: true},
	{Name: "myroomnick", TakesArgs: true},
	{Name: "myroomavatar", TakesArgs: true},
	{Name: "discardsession", TakesArgs: false},
	{Name: "upgraderoom", TakesArgs: false},
}

// ParseSlashCommand splits a leading-slash message into (name, args, isCommand).
// Messages starting with "//" are escaped literal text and return isCommand=false.
func ParseSlashCommand(text string) (name, args string, isCommand bool) {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "//") {
		return "", "", false
	}
	rest := trimmed[1:]
	if rest == "" {
		return "", "", false
	}
	if idx := strings.IndexAny(rest, " \t\n"); idx >= 0 {
		return strings.ToLower(rest[:idx]), strings.TrimSpace(rest[idx+1:]), true
	}
	return strings.ToLower(rest), "", true
}

// CommandFeedbackKind identifies the localized toast shown after a slash command succeeds.
type CommandFeedbackKind uint8

const (
	CmdFeedbackNone CommandFeedbackKind = iota
	CmdFeedbackJoined
	CmdFeedbackLeft
	CmdFeedbackForgotten
	CmdFeedbackInvited
	CmdFeedbackKicked
	CmdFeedbackBanned
	CmdFeedbackUnbanned
	CmdFeedbackMuted
	CmdFeedbackUnmuted
	CmdFeedbackPowerLevelSet
	CmdFeedbackPowerLevelReset
	CmdFeedbackTopicUpdated
	CmdFeedbackRoomNameUpdated
	CmdFeedbackDisplayNameUpdated
	CmdFeedbackRoomDisplayNameUpdated
	CmdFeedbackRoomAvatarUpdated
	CmdFeedbackOutboundSessionReset
)

// CommandResult describes the outcome of executing a slash command.
type CommandResult struct {
	InviteHistory   InviteHistoryNotice
	Handled         bool
	FeedbackKind    CommandFeedbackKind
	FeedbackTarget  string
	FeedbackValue   string
	JoinedRoom      id.RoomID
	LeftRoom        bool
	OpenUpgradeRoom bool
	PickRoomAvatar  bool
	LocalNotice     string
}

// BuildHTMLContent builds a text message whose formatted body is html as
// written, with the plain-text body and mentions derived from it.
func BuildHTMLContent(html string) *event.MessageEventContent {
	body, mentions := format.HTMLToMarkdownFull(nil, html)
	if strings.TrimSpace(body) == "" {
		body = html
	}
	return &event.MessageEventContent{
		MsgType:       event.MsgText,
		Body:          body,
		Format:        event.FormatHTML,
		FormattedBody: html,
		Mentions:      mentions,
	}
}

// ParseRawMessageContent validates that args is a JSON object and returns it
// unchanged for use as m.room.message content.
func ParseRawMessageContent(args string) (jsontext.Value, error) {
	if strings.TrimSpace(args) == "" {
		return nil, &CommandError{Kind: CmdErrUsage, Cmd: "rawmsg"}
	}
	var obj map[string]jsontext.Value
	if err := json.Unmarshal([]byte(args), &obj); err != nil {
		return nil, &CommandError{Kind: CmdErrRawMsgJSON, Cmd: "rawmsg", Err: err}
	}
	if obj == nil {
		return nil, &CommandError{Kind: CmdErrRawMsgJSON, Cmd: "rawmsg"}
	}
	return jsontext.Value(args), nil
}

func splitFirstArg(args string) (first, rest string) {
	args = strings.TrimSpace(args)
	if args == "" {
		return "", ""
	}
	if idx := strings.IndexAny(args, " \t"); idx >= 0 {
		return strings.TrimSpace(args[:idx]), strings.TrimSpace(args[idx+1:])
	}
	return args, ""
}

// PreparedCommand is a slash command whose input passed local validation.
type PreparedCommand struct {
	run func(context.Context) (CommandResult, error)
}

// Run executes the command, which may contact the homeserver.
func (p *PreparedCommand) Run(ctx context.Context) (CommandResult, error) {
	return p.run(ctx)
}

// ExecuteSlashCommand runs a Matrix slash command if text starts with a single "/".
// Returns Handled=false when text is a regular message (or escaped with "//").
func (s *Service) ExecuteSlashCommand(ctx context.Context, roomID id.RoomID, text string, rel Relation) (CommandResult, error) {
	cmd, err := s.PrepareSlashCommand(roomID, text, rel)
	if err != nil {
		return CommandResult{Handled: true}, err
	}
	if cmd == nil {
		return CommandResult{Handled: false}, nil
	}
	return cmd.Run(ctx)
}

// PrepareSlashCommand resolves text to a slash command and validates its
// arguments without contacting the homeserver. It returns nil, nil when text
// is a regular message (or escaped with "//"), and an error such as a
// *CommandError or *BotCommandError when the input cannot run as written.
func (s *Service) PrepareSlashCommand(roomID id.RoomID, text string, rel Relation) (*PreparedCommand, error) {
	name, args, isCmd := ParseSlashCommand(text)
	if !isCmd {
		return nil, nil
	}
	if s == nil {
		return nil, mxerr.ErrClientUnavailable
	}
	prepared := func(run func(context.Context) (CommandResult, error)) (*PreparedCommand, error) {
		return &PreparedCommand{run: func(ctx context.Context) (CommandResult, error) {
			if s.client == nil || s.client.Client == nil {
				return CommandResult{Handled: true}, mxerr.ErrClientUnavailable
			}
			res, err := run(ctx)
			res.Handled = true
			return res, err
		}}, nil
	}
	usage := func() (*PreparedCommand, error) {
		return nil, &CommandError{Kind: CmdErrUsage, Cmd: name}
	}

	relatesTo, mentions := s.relatesTo(roomID, rel)
	finishSend := func(evt *database.Event, err error) (CommandResult, error) {
		if err != nil || evt == nil {
			return CommandResult{}, err
		}
		if evt.RowID < 0 && (evt.Sender == cmdspec.FakeGomuksSender || strings.HasPrefix(string(evt.ID), "$gomuks-internal-")) {
			return CommandResult{LocalNotice: commandNotice(evt)}, nil
		}
		if pos, ok := s.upsertSingleEvent(roomID, evt); ok {
			s.SaveReadPositionAsync(roomID, pos)
		}
		s.notify()
		return CommandResult{}, nil
	}
	sendContent := func(ctx context.Context, content *event.MessageEventContent) (CommandResult, error) {
		return finishSend(s.client.SendMessage(ctx, roomID, content, nil, "", relatesTo, mentions, nil))
	}
	sendPrepared := func(content *event.MessageEventContent) (*PreparedCommand, error) {
		return prepared(func(ctx context.Context) (CommandResult, error) { return sendContent(ctx, content) })
	}
	bots := s.roomState.BotCommands(roomID)
	if content, err := resolveBotCommand(bots, text, true); err != nil {
		return nil, err
	} else if content != nil {
		return sendPrepared(content)
	}
	sendCustomMsg := func(msgType event.MessageType, body string, formatted bool) (*PreparedCommand, error) {
		body = strings.TrimSpace(body)
		if body == "" {
			return usage()
		}
		return prepared(func(ctx context.Context) (CommandResult, error) {
			var packs []state.CustomEmojiPack
			if formatted && strings.Contains(body, ":") {
				packs = s.GetCustomEmojiPacks(ctx, roomID)
			}
			var members []state.Member
			if formatted && strings.Contains(body, "@") {
				members = s.roomMembersSnapshot(roomID)
			}
			content := BuildTextContentFull(body, formatted, packs, members)
			content.MsgType = msgType
			return sendContent(ctx, content)
		})
	}
	withSuffix := func(suffix string) (*PreparedCommand, error) {
		if args != "" {
			return sendCustomMsg(event.MsgText, args+" "+suffix, false)
		}
		return sendCustomMsg(event.MsgText, suffix, false)
	}

	switch name {
	case "me":
		return sendCustomMsg(event.MsgEmote, args, true)
	case "notice":
		return sendCustomMsg(event.MsgNotice, args, true)
	case "plain":
		return sendCustomMsg(event.MsgText, args, false)
	case "html":
		if args == "" {
			return usage()
		}
		return sendPrepared(BuildHTMLContent(args))
	case "rawmsg":
		content, err := ParseRawMessageContent(args)
		if err != nil {
			return nil, err
		}
		return prepared(func(ctx context.Context) (CommandResult, error) {
			return finishSend(s.client.Send(ctx, roomID, event.EventMessage, content, false, false))
		})
	case "shrug":
		return withSuffix(`¯\_(ツ)_/¯`)
	case "tableflip":
		return withSuffix(`(╯°□°)╯︵ ┻━┻`)
	case "unflip":
		return withSuffix(`┬─┬ノ( º _ ºノ)`)
	case "fudu":
		if args != "" {
			return usage()
		}
		if roomID == "" {
			return nil, mxerr.ErrNoRoomSelected
		}
		eventID, ok := s.lastFuduEvent(roomID, rel.Thread)
		if !ok {
			return nil, ErrNothingToRepeat
		}
		return prepared(func(ctx context.Context) (CommandResult, error) {
			evtType, content, ok := s.fuduContent(ctx, roomID, eventID, relatesTo, mentions)
			if !ok {
				return CommandResult{}, ErrNothingToRepeat
			}
			return finishSend(s.client.Send(ctx, roomID, evtType, content, false, false))
		})
	case "join":
		target, _ := splitFirstArg(args)
		if target == "" {
			return usage()
		}
		return prepared(func(ctx context.Context) (CommandResult, error) {
			rid, err := s.JoinRoom(ctx, target, nil)
			if err != nil {
				return CommandResult{}, err
			}
			return CommandResult{FeedbackKind: CmdFeedbackJoined, FeedbackTarget: target, JoinedRoom: rid}, nil
		})
	case "forget":
		target := roomID
		if args != "" {
			if !strings.HasPrefix(args, "!") || strings.ContainsAny(args, " \t") {
				return usage()
			}
			target = id.RoomID(args)
		}
		if target == "" {
			return nil, mxerr.ErrNoRoomSelected
		}
		return prepared(func(ctx context.Context) (CommandResult, error) {
			if err := s.ForgetRoom(ctx, target); err != nil {
				return CommandResult{}, err
			}
			return CommandResult{FeedbackKind: CmdFeedbackForgotten, FeedbackTarget: string(target), LeftRoom: target == roomID}, nil
		})
	case "upgraderoom":
		if roomID == "" {
			return nil, mxerr.ErrNoRoomSelected
		}
		if args != "" {
			return usage()
		}
		return prepared(func(context.Context) (CommandResult, error) {
			return CommandResult{OpenUpgradeRoom: true}, nil
		})
	case "leave":
		if roomID == "" {
			return nil, mxerr.ErrNoRoomSelected
		}
		return prepared(func(ctx context.Context) (CommandResult, error) {
			if err := s.LeaveRoom(ctx, roomID); err != nil {
				return CommandResult{}, err
			}
			return CommandResult{FeedbackKind: CmdFeedbackLeft, LeftRoom: true}, nil
		})
	case "invite":
		target, _ := splitFirstArg(args)
		if target == "" {
			return usage()
		}
		return prepared(func(ctx context.Context) (CommandResult, error) {
			notice, err := s.InviteTarget(ctx, roomID, target, "")
			if err != nil {
				return CommandResult{}, err
			}
			return CommandResult{FeedbackKind: CmdFeedbackInvited, InviteHistory: notice, FeedbackTarget: target}, nil
		})
	case "kick", "ban", "unban":
		target, reason := splitFirstArg(args)
		if target == "" {
			return usage()
		}
		var feedback CommandFeedbackKind
		switch name {
		case "kick":
			feedback = CmdFeedbackKicked
		case "ban":
			feedback = CmdFeedbackBanned
		case "unban":
			feedback, reason = CmdFeedbackUnbanned, ""
		}
		return prepared(func(ctx context.Context) (CommandResult, error) {
			_, err := s.setMembership(ctx, jsoncmd.SetMembershipParams{
				Action: name, RoomID: roomID, UserID: id.UserID(target), Reason: reason,
			})
			if err != nil {
				return CommandResult{}, err
			}
			return CommandResult{FeedbackKind: feedback, FeedbackTarget: target}, nil
		})
	case "mute":
		target, _ := splitFirstArg(args)
		if target == "" {
			return usage()
		}
		return prepared(func(ctx context.Context) (CommandResult, error) {
			if err := s.MuteMember(ctx, roomID, id.UserID(target)); err != nil {
				return CommandResult{}, err
			}
			return CommandResult{FeedbackKind: CmdFeedbackMuted, FeedbackTarget: target}, nil
		})
	case "unmute":
		target, _ := splitFirstArg(args)
		if target == "" {
			return usage()
		}
		return prepared(func(ctx context.Context) (CommandResult, error) {
			if err := s.UnmuteMember(ctx, roomID, id.UserID(target)); err != nil {
				return CommandResult{}, err
			}
			return CommandResult{FeedbackKind: CmdFeedbackUnmuted, FeedbackTarget: target}, nil
		})
	case "op":
		target, levelStr := splitFirstArg(args)
		if target == "" {
			return usage()
		}
		level := 50
		if levelStr != "" {
			v, err := strconv.Atoi(levelStr)
			if err != nil {
				return usage()
			}
			level = v
		}
		return prepared(func(ctx context.Context) (CommandResult, error) {
			if err := s.SetMemberPowerLevel(ctx, roomID, id.UserID(target), level); err != nil {
				return CommandResult{}, err
			}
			return CommandResult{
				FeedbackKind:   CmdFeedbackPowerLevelSet,
				FeedbackTarget: target,
				FeedbackValue:  strconv.Itoa(level),
			}, nil
		})
	case "deop":
		target, _ := splitFirstArg(args)
		if target == "" {
			return usage()
		}
		return prepared(func(ctx context.Context) (CommandResult, error) {
			if err := s.ResetMemberPowerLevel(ctx, roomID, id.UserID(target)); err != nil {
				return CommandResult{}, err
			}
			return CommandResult{FeedbackKind: CmdFeedbackPowerLevelReset, FeedbackTarget: target}, nil
		})
	case "topic":
		return prepared(func(ctx context.Context) (CommandResult, error) {
			packs := s.GetCustomEmojiPacks(ctx, roomID)
			if _, err := s.client.SetState(ctx, roomID, event.StateTopic, "", BuildTopicEventContent(mxrich.MarkdownDraft(args), packs...)); err != nil {
				return CommandResult{}, err
			}
			return CommandResult{FeedbackKind: CmdFeedbackTopicUpdated}, nil
		})
	case "roomname":
		if args == "" {
			return usage()
		}
		return prepared(func(ctx context.Context) (CommandResult, error) {
			if _, err := s.client.SetState(ctx, roomID, event.StateRoomName, "", &event.RoomNameEventContent{Name: args}); err != nil {
				return CommandResult{}, err
			}
			return CommandResult{FeedbackKind: CmdFeedbackRoomNameUpdated}, nil
		})
	case "nick":
		if args == "" {
			return usage()
		}
		return prepared(func(ctx context.Context) (CommandResult, error) {
			if err := s.SetOwnDisplayName(ctx, args); err != nil {
				return CommandResult{}, err
			}
			return CommandResult{FeedbackKind: CmdFeedbackDisplayNameUpdated}, nil
		})
	case "myroomnick":
		if roomID == "" {
			return nil, mxerr.ErrNoRoomSelected
		}
		if args == "" {
			return usage()
		}
		return prepared(func(ctx context.Context) (CommandResult, error) {
			if err := s.SetOwnRoomDisplayName(ctx, roomID, args); err != nil {
				return CommandResult{}, err
			}
			return CommandResult{FeedbackKind: CmdFeedbackRoomDisplayNameUpdated}, nil
		})
	case "myroomavatar":
		if roomID == "" {
			return nil, mxerr.ErrNoRoomSelected
		}
		if args == "" {
			return prepared(func(context.Context) (CommandResult, error) {
				return CommandResult{PickRoomAvatar: true}, nil
			})
		}
		mxc, ok := parseRoomAvatarURI(args)
		if !ok {
			return usage()
		}
		return prepared(func(ctx context.Context) (CommandResult, error) {
			if err := s.SetOwnRoomAvatarURL(ctx, roomID, mxc); err != nil {
				return CommandResult{}, err
			}
			return CommandResult{FeedbackKind: CmdFeedbackRoomAvatarUpdated}, nil
		})
	case "discardsession":
		return prepared(func(ctx context.Context) (CommandResult, error) {
			if err := s.client.DiscardOutboundGroupSession(ctx, roomID); err != nil {
				return CommandResult{}, err
			}
			return CommandResult{FeedbackKind: CmdFeedbackOutboundSessionReset}, nil
		})
	default:
		// Built-in commands come first: a bot command with a built-in name
		// only runs when the user names the bot.
		if content, err := matchBotCommand(gomuksCommands, text); err != nil {
			return nil, err
		} else if content != nil {
			if roomID == "" {
				return nil, mxerr.ErrNoRoomSelected
			}
			return prepared(func(ctx context.Context) (CommandResult, error) {
				return finishSend(s.sendGomuksCommand(ctx, roomID, content, relatesTo))
			})
		}
		content, err := matchBotCommand(bots, text)
		if err != nil {
			return nil, err
		}
		if content == nil {
			return nil, &CommandError{Kind: CmdErrUnknown, Cmd: name}
		}
		// The content mentions the bot; sending adds any reply mention.
		return sendPrepared(content)
	}
}
