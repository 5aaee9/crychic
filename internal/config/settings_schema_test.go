// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"flag"
	"os"
	"testing"
)

var updateSettingsSchema = flag.Bool("update-settings-schema", false, "regenerate settings.schema.json")

type schema map[string]any

func schemaObject() schema {
	return schema{"type": "object", "properties": schema{}, "additionalProperties": false}
}

// Each dot can be written literally or as an object boundary.
func addSchemaPath(obj schema, key string, leaf schema) {
	props := obj["properties"].(schema)
	props[key] = leaf
	for i, c := range key {
		if c != '.' {
			continue
		}
		prefix := key[:i]
		if props[prefix] == nil {
			props[prefix] = schemaObject()
		}
		addSchemaPath(props[prefix].(schema), key[i+1:], leaf)
	}
}

func settingSchema(t *testing.T, s Setting) schema {
	out := schema{"default": s.Default()}
	switch s.Kind {
	case SettingBool:
		out["type"] = "boolean"
	case SettingString:
		out["type"] = "string"
	case SettingEnum:
		out["type"] = "string"
		if s.Custom {
			if s.Key != "appearance.accent" {
				t.Fatalf("missing schema for custom choice %s", s.Key)
			}
			out["anyOf"] = []schema{{"enum": s.Choices}, {"pattern": "^#[0-9a-f]{6}$"}}
		} else {
			out["enum"] = s.Choices
		}
	case SettingInt:
		out["type"] = "integer"
		if len(s.Allowed) > 0 {
			out["enum"] = s.Allowed
		}
		if s.HasRange {
			bounds := out
			if len(s.Special) > 0 {
				bounds = schema{}
				out["anyOf"] = []schema{bounds, {"enum": s.Special}}
			}
			bounds["minimum"], bounds["maximum"] = s.Min, s.Max
			if s.Step > 1 {
				if s.Min%s.Step != 0 {
					t.Fatalf("%s has an offset step", s.Key)
				}
				bounds["multipleOf"] = s.Step
			}
		}
	default:
		t.Fatalf("no schema for %s (%s)", s.Key, s.Kind)
	}
	return out
}

func TestSettingsSchema(t *testing.T) {
	root, account := schemaObject(), schemaObject()
	defs := schema{"account": account}
	root["$schema"] = "https://json-schema.org/draft/2020-12/schema"
	root["$id"] = "https://updates.crychic.moe/schemas/settings.schema.json"
	root["title"] = "Crychic settings"
	root["$defs"] = defs
	props := root["properties"].(schema)
	props["$schema"] = schema{"type": "string"}
	accounts := schemaObject()
	accounts["patternProperties"] = schema{"^@[^:]+:.+$": schema{"$ref": "#/$defs/account"}}
	props["accounts"] = accounts
	for _, s := range Settings() {
		if !s.Overridable() {
			continue
		}
		defs[s.Key] = settingSchema(t, s)
		ref := schema{"$ref": "#/$defs/" + s.Key}
		addSchemaPath(root, s.Key, ref)
		if s.Scope == ScopeAccount {
			addSchemaPath(account, s.Key, ref)
		}
	}
	data, err := json.Marshal(root, json.Deterministic(true), jsontext.WithIndent("  "))
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, '\n')
	const path = "../../assets/schemas/settings.schema.json"
	if *updateSettingsSchema {
		if err := os.WriteFile(path, data, 0644); err != nil {
			t.Fatal(err)
		}
		return
	}
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, saved) {
		t.Fatal("settings.schema.json is stale: run go generate ./internal/config")
	}
}
