// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"slices"
	"strings"

	"crychic/internal/hicli/cmdspec"
	"crychic/internal/hicli/database"
	"crychic/internal/matrix/roomstate"

	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/event/cmdschema"
	"maunium.net/go/mautrix/id"
)

var gomuksCommands = func() []roomstate.BotCommand {
	var commands []roomstate.BotCommand
	for _, def := range cmdspec.CommandDefinitions {
		switch def.Command {
		case cmdspec.Redact, cmdspec.Raw, cmdspec.UnencryptedRaw, cmdspec.RawState,
			cmdspec.AddAlias, cmdspec.DelAlias, cmdspec.ConvertToDM, cmdspec.ConvertToRoom,
			cmdspec.PowerLevel, cmdspec.Poll:
			commands = append(commands, roomstate.BotCommand{Bot: cmdspec.FakeGomuksSender, EventContent: def})
		}
	}
	slices.SortFunc(commands, func(a, b roomstate.BotCommand) int { return cmp.Compare(a.Command, b.Command) })
	return commands
}()

// GomuksCommands lists the additional local commands. The schemas are shared
// and read-only; insert their names without a bot suffix.
func GomuksCommands() []roomstate.BotCommand { return slices.Clone(gomuksCommands) }

func parseGomuksArguments(cmd roomstate.BotCommand, input string) ([]byte, error) {
	def := *cmd.EventContent
	switch cmd.Command {
	case cmdspec.ConvertToRoom:
		if input != "" {
			return nil, errors.New("expected no arguments")
		}
	case cmdspec.ConvertToDM, cmdspec.Redact:
		first := *def.Parameters[0]
		if cmd.Command == cmdspec.Redact {
			// cmdschema encodes event links as objects and rejects bare IDs.
			// hicli's redactParams expects the original ID or URL as a string.
			first.Schema = cmdschema.PrimitiveTypeString.Schema()
		} else if input != "" {
			// An invalid optional ID would silently trigger DM auto-detection.
			first.Optional = false
		}
		if cloned := slices.Clone(def.Parameters); len(cloned) > 0 {
			cloned[0] = &first
			def.Parameters = cloned
		}
	}
	args, err := def.ParseArguments(input)
	if err != nil {
		return nil, err
	}
	switch cmd.Command {
	case cmdspec.Redact:
		target := gjson.GetBytes(args, "event_id").Str
		if !strings.HasPrefix(target, "$") || len(target) == 1 {
			link, err := id.ParseMatrixURIOrMatrixToURL(target)
			if err != nil || link.RoomID() == "" || link.EventID() == "" {
				return nil, errors.New("invalid event ID or link")
			}
		}
	case cmdspec.Poll:
		if len(gjson.GetBytes(args, "options").Array()) == 0 {
			return nil, errors.New("missing poll options")
		}
	}
	return args, nil
}

func (s *Service) sendGomuksCommand(ctx context.Context, roomID id.RoomID, content *event.MessageEventContent, rel *event.RelatesTo) (*database.Event, error) {
	if content.MSC4391BotCommand.Command == cmdspec.PowerLevel {
		// hicli dereferences the current power level event even when absent.
		levels, err := s.client.DB.CurrentState.Get(ctx, roomID, event.StatePowerLevels, "")
		if err != nil {
			return nil, err
		}
		if levels == nil {
			return nil, errors.New("room power levels are unavailable")
		}
	}
	// A reply mention here would send the literal command to the room
	// instead of dispatching it locally via hicli.ProcessCommand.
	mentions := &event.Mentions{UserIDs: []id.UserID{cmdspec.FakeGomuksSender}}
	return s.client.SendMessage(ctx, roomID, content, nil, "", rel, mentions, nil)
}

func commandNotice(evt *database.Event) string {
	if evt.LocalContent != nil && evt.LocalContent.SanitizedHTML != "" {
		return plainHTMLText(evt.LocalContent.SanitizedHTML)
	}
	var message event.MessageEventContent
	_ = json.Unmarshal(evt.Content, &message)
	if message.FormattedBody != "" {
		return plainHTMLText(message.FormattedBody)
	}
	return message.Body
}
