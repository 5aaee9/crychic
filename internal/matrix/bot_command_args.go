// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"slices"
	"strings"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"maunium.net/go/mautrix/event/cmdschema"
)

// BotCommand describes a local command or a room bot command using MSC4391.
type BotCommand struct {
	Bot     id.UserID
	eventID id.EventID
	*cmdschema.EventContent
}

// Description is the command's plain text description, or "" when it has
// none.
func (c BotCommand) Description() string {
	if c.EventContent == nil {
		return ""
	}
	return extensibleText(c.EventContent.Description)
}

func extensibleText(c *event.ExtensibleTextContainer) string {
	if c == nil {
		return ""
	}
	for _, t := range c.Text {
		if t.MimeType == "" || t.MimeType == "text/plain" {
			return t.Body
		}
	}
	return ""
}

// parseBotCommandDescription validates the schema and binds the command to its sender.
func parseBotCommandDescription(sender id.UserID, stateKey string, content jsontext.Value) (*cmdschema.EventContent, bool) {
	if sender == "" || len(content) == 0 {
		return nil, false
	}
	var ec cmdschema.EventContent
	if err := json.Unmarshal(content, &ec); err != nil || !ec.IsValid() {
		return nil, false
	}
	if ec.StateKey(sender) != stateKey {
		return nil, false
	}
	return &ec, true
}

// normalizeBotArguments moves named options before positional arguments so the
// schema parser can consume them before a trailing string or array.
func normalizeBotArguments(cmd BotCommand, input string) (string, error) {
	original := input
	var options, positional []string
	named := make(map[string]bool)
	for input != "" {
		token, rest, err := takeBotArgument(input)
		if err != nil {
			return "", err
		}
		input = rest
		if !strings.HasPrefix(token, "--") {
			position := 0
			for _, parameter := range cmd.Parameters {
				if named[parameter.Key] || (parameter.Optional && parameter.Key != cmd.TailParam) {
					continue
				}
				if position == len(positional) {
					if parameter.Key == cmd.TailParam {
						token += " " + input
						input = ""
					}
					break
				}
				position++
			}
			positional = append(positional, strings.TrimRight(token, " "))
			continue
		}
		key, value, hasValue := strings.Cut(token[2:], "=")
		index := slices.IndexFunc(cmd.Parameters, func(p *cmdschema.Parameter) bool { return strings.EqualFold(p.Key, key) })
		if index < 0 {
			return "", fmt.Errorf("unknown option --%s", key)
		}
		parameter := cmd.Parameters[index]
		named[parameter.Key] = true
		if !hasValue {
			boolean := parameter.Schema.SchemaType != cmdschema.SchemaTypeArray && parameter.Schema.AllowsPrimitive(cmdschema.PrimitiveTypeBoolean)
			if boolean {
				value = "true"
			} else {
				if input == "" || strings.HasPrefix(input, "--") {
					return "", fmt.Errorf("missing value for --%s", key)
				}
				value, input, err = takeBotArgument(input)
				if err != nil {
					return "", err
				}
			}
		}
		options = append(options, "--"+parameter.Key+"="+value)
	}
	if len(options) == 0 {
		return original, nil
	}
	return strings.Join(append(options, positional...), " "), nil
}

// takeBotArgument preserves quoting and array delimiters for cmdschema.
func takeBotArgument(input string) (string, string, error) {
	input = strings.TrimSpace(input)
	quoted, escaped, array := false, false, false
	for i, char := range input {
		if escaped {
			escaped = false
			continue
		}
		if quoted && char == '\\' {
			escaped = true
			continue
		}
		if char == '"' {
			quoted = !quoted
			continue
		}
		if quoted {
			continue
		}
		switch char {
		case '<':
			if i == 0 || input[i-1] == '=' {
				array = true
			}
		case '>':
			array = false
		case ' ', '\t', '\n':
			if !array {
				return input[:i], strings.TrimSpace(input[i:]), nil
			}
		}
	}
	if array {
		return "", "", fmt.Errorf("unclosed array argument")
	}
	return input, "", nil
}
