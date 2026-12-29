// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"strings"

	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix"
	"crychic/internal/matrix/roomstate"
	"crychic/internal/state"
)

func (a *App) botCommands(roomID id.RoomID) []roomstate.BotCommand {
	if a.botCommandsFn != nil {
		return a.botCommandsFn(roomID)
	}
	if a.matrix == nil || roomID == "" {
		return nil
	}
	return a.matrix.RoomState().BotCommands(roomID)
}

// conflictsWithBuiltinCommand reports whether a room bot command would be
// shadowed by a built-in command unless it names its bot.
func conflictsWithBuiltinCommand(cmd roomstate.BotCommand) bool {
	first, _, _ := strings.Cut(cmd.Command, " ")
	if slices.ContainsFunc(matrix.SlashCommands, func(c matrix.SlashCommand) bool {
		return strings.EqualFold(c.Name, first)
	}) {
		return true
	}
	for _, local := range matrix.GomuksCommands() {
		if (!strings.Contains(local.Command, " ") && strings.EqualFold(local.Command, first)) ||
			strings.EqualFold(local.Command, cmd.Command) ||
			slices.ContainsFunc(local.Aliases, func(a string) bool { return strings.EqualFold(a, cmd.Command) }) {
			return true
		}
	}
	return false
}

// botCommandInsert is the text that runs cmd from the composer. It names
// the bot when the command shares its first word with a built-in command,
// which would run instead, or when another bot offers the same command.
func botCommandInsert(cmd roomstate.BotCommand, shared bool) string {
	if cmd.IsBuiltin() {
		if len(cmd.Parameters) > 0 {
			return "/" + cmd.Command + " "
		}
		return "/" + cmd.Command
	}
	if conflictsWithBuiltinCommand(cmd) || shared {
		return "/" + cmd.Command + cmd.Bot.String() + " "
	}
	return "/" + cmd.Command + " "
}

// botCommandSuggestItems lists the room's bot commands matching q, each with
// the bot's avatar and name so a bot cannot pass its command off as a
// built-in one or another bot's.
func (a *App) botCommandSuggestItems(roomID id.RoomID, q string) (prefix, other []composerSuggestItem) {
	a.observeService()
	cmds := a.botCommands(roomID)
	if len(cmds) == 0 {
		a.observeMembers()
		return nil, nil
	}
	offers := make(map[string]int, len(cmds))
	for _, cmd := range cmds {
		for _, name := range append([]string{cmd.Command}, cmd.Aliases...) {
			offers[name]++
		}
	}
	bots := make(map[id.UserID]state.Member)
	withMembersStore(a, func(st *state.Store) {
		for _, m := range st.Members[roomID] {
			bots[m.UserID] = m
		}
	})
	for _, cmd := range cmds {
		bot := bots[cmd.Bot]
		name := bot.DisplayName
		if name == "" {
			name = string(cmd.Bot)
		}
		abbr := bot.Abbr
		if abbr == "" {
			abbr = state.AbbrFor(name)
		}
		desc := cmd.Description()
		detail := name
		if desc != "" {
			detail = name + " · " + desc
		}
		item := composerSuggestItem{
			ID:          "bot:" + string(cmd.Bot) + " " + cmd.Command,
			Label:       "/" + cmd.Command,
			Usage:       botCommandUsage(cmd),
			Description: detail,
			Insert:      botCommandInsert(cmd, offers[cmd.Command] > 1),
			AvatarAbbr:  abbr,
			AvatarMXC:   bot.AvatarMXC,
			AvatarColor: bot.ColorIndex,
			HasAvatar:   true,
		}
		command := strings.ToLower(cmd.Command)
		switch {
		case q == "" || strings.HasPrefix(command, q):
			prefix = append(prefix, item)
		case strings.Contains(command, q) || strings.Contains(strings.ToLower(detail), q) || slices.ContainsFunc(cmd.Aliases, func(alias string) bool { return strings.Contains(strings.ToLower(alias), q) }):
			other = append(other, item)
		}
	}
	return prefix, other
}
