// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"crychic/internal/matrix/roomstate"
	"fmt"
	"slices"
	"strings"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

// BotCommandErrorKind identifies why a slash command typed for a bot was not
// sent.
type BotCommandErrorKind uint8

const (
	// BotCmdErrArgs means the arguments do not fit the command description.
	BotCmdErrArgs BotCommandErrorKind = iota + 1
	// BotCmdErrAmbiguous means several bots describe the command, so it
	// must name one, as in /command@bot:example.org.
	BotCmdErrAmbiguous
	// BotCmdErrAmbiguousAliases means one bot advertises a shared alias.
	BotCmdErrAmbiguousAliases
)

// BotCommandError reports a slash command that matched a bot command but
// could not be sent. Command is the matched command, or the first of the
// ambiguous ones.
type BotCommandError struct {
	Kind    BotCommandErrorKind
	Command roomstate.BotCommand
	Bots    []id.UserID
	Err     error
}

func (e *BotCommandError) Error() string {
	switch e.Kind {
	case BotCmdErrAmbiguous:
		return fmt.Sprintf("several bots offer /%s: %v", e.Command.Command, e.Bots)
	case BotCmdErrAmbiguousAliases:
		return fmt.Sprintf("several commands of %s share an alias for /%s", e.Command.Bot, e.Command.Command)
	default:
		return fmt.Sprintf("invalid arguments for /%s: %v", e.Command.Command, e.Err)
	}
}

func (e *BotCommandError) Unwrap() error { return e.Err }

// matchedName chooses a whole command name before parsing its arguments.
func matchedName(cmd roomstate.BotCommand, input string) (name string, named bool, args string) {
	input = strings.TrimPrefix(input, "/")
	for _, candidate := range append([]string{cmd.Command}, cmd.Aliases...) {
		if candidate == "" || len(candidate) <= len(name) || !strings.HasPrefix(input, candidate) {
			continue
		}
		rest := input[len(candidate):]
		explicit := strings.HasPrefix(rest, cmd.Bot.String())
		if explicit {
			rest = strings.TrimPrefix(rest, cmd.Bot.String())
		}
		if rest == "" || rest[0] == ' ' || rest[0] == '\t' || rest[0] == '\n' {
			name, named, args = candidate, explicit, strings.TrimSpace(rest)
		}
	}
	return
}

// resolveBotCommand resolves the longest matching name and its owner.
func resolveBotCommand(cmds []roomstate.BotCommand, input string, explicitOnly bool) (*event.MessageEventContent, error) {
	input = strings.TrimSpace(input)
	var matches []roomstate.BotCommand
	var bestName, arguments string
	for _, cmd := range cmds {
		name, named, args := matchedName(cmd, input)
		if name == "" || (explicitOnly && !named) || len(name) < len(bestName) {
			continue
		}
		if len(name) > len(bestName) {
			matches = nil
			bestName, arguments = name, args
		}
		matches = append(matches, cmd)
	}
	if len(matches) == 0 {
		return nil, nil
	}
	// A canonical name takes precedence over aliases of the same bot.
	canonicalBots := make(map[id.UserID]bool)
	for _, cmd := range matches {
		if cmd.Command == bestName {
			canonicalBots[cmd.Bot] = true
		}
	}
	matches = slices.DeleteFunc(matches, func(cmd roomstate.BotCommand) bool { return cmd.Command != bestName && canonicalBots[cmd.Bot] })
	if len(matches) > 1 {
		bots := make([]id.UserID, 0, len(matches))
		for _, cmd := range matches {
			if !slices.Contains(bots, cmd.Bot) {
				bots = append(bots, cmd.Bot)
			}
		}
		kind := BotCmdErrAmbiguous
		if len(bots) == 1 {
			kind = BotCmdErrAmbiguousAliases
		}
		return nil, &BotCommandError{Kind: kind, Command: matches[0], Bots: bots}
	}
	cmd := matches[0]
	normalized, err := normalizeBotArguments(cmd, arguments)
	if err != nil {
		return nil, &BotCommandError{Kind: BotCmdErrArgs, Command: cmd, Err: err}
	}
	var args []byte
	if cmd.IsBuiltin() {
		args, err = parseGomuksArguments(cmd, normalized)
	} else {
		args, err = cmd.ParseArguments(normalized)
	}
	if err != nil {
		return nil, &BotCommandError{Kind: BotCmdErrArgs, Command: cmd, Err: err}
	}
	return &event.MessageEventContent{
		MsgType: event.MsgText, Body: input, Mentions: &event.Mentions{UserIDs: []id.UserID{cmd.Bot}},
		MSC4391BotCommand: &event.MSC4391BotCommandInput{Command: cmd.Command, Arguments: args},
	}, nil
}

func matchBotCommand(cmds []roomstate.BotCommand, input string) (*event.MessageEventContent, error) {
	return resolveBotCommand(cmds, input, false)
}
