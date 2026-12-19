// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package theme

//go:generate go run ./internal/gen ../../assets/schemas/crychic_theme.json

import (
	"encoding/json"
	"fmt"
)

// SchemaURL is where editors read the JSON Schema of scheme files.
const SchemaURL = "https://updates.crychic.moe/schemas/crychic_theme.json"

// object is a JSON Schema object.
type object = map[string]any

// JSONSchema describes the shape of the files ParseFile reads, for editors'
// YAML language servers. ParseFile's semantic rules (inherit bases, a full
// ramp without one, the base's appearance) are left to it.
func JSONSchema() ([]byte, error) {
	variantKeys := []string{"flavor", "inherit", "colors", "soft", "hard", "roles"}
	variantProps := func() object {
		return object{
			"flavor":  object{"type": "string", "description": "Names this variant among others of the same appearance."},
			"inherit": ref("inherit"),
			"colors":  object{"$ref": "#/$defs/slots", "description": "All 26 slots, or the slots patched onto the base."},
			"soft":    object{"$ref": "#/$defs/slots", "minProperties": 1, "description": "Slots of the soft contrast tail."},
			"hard":    object{"$ref": "#/$defs/slots", "minProperties": 1, "description": "Slots of the hard contrast tail."},
			"roles":   ref("roles"),
		}
	}

	slots := object{}
	for _, s := range slotNames {
		slots[s] = ref("rgb")
	}
	roles := object{}
	for s := range roleSlotCount {
		roles[RoleSlotName(RoleSlot(s))] = ref("rgba")
	}
	palette := variantProps()
	for _, s := range slotNames {
		palette[s] = ref("rgb")
	}
	variant := variantProps()
	variant["dark"] = object{"type": "boolean", "description": "Whether the variant is dark; required without inherit."}

	s := object{
		"$schema":  "https://json-schema.org/draft/2020-12/schema",
		"$id":      SchemaURL,
		"title":    "Crychic color scheme",
		"type":     "object",
		"required": []string{"name"},
		"anyOf":    []object{{"required": []string{"light"}}, {"required": []string{"dark"}}, {"required": []string{"variants"}}},
		"properties": object{
			"name":     object{"type": "string", "minLength": 1, "maxLength": maxSchemeNameRunes},
			"inherit":  ref("inherit"),
			"light":    object{"$ref": "#/$defs/palette", "description": "The light palette."},
			"dark":     object{"$ref": "#/$defs/palette", "description": "The dark palette."},
			"variants": object{"type": "array", "items": ref("variant")},
		},
		"additionalProperties": false,
		"$defs": object{
			"rgb":     object{"type": "string", "pattern": `^\s*#[0-9A-Fa-f]{6}\s*$`, "description": "#rrggbb"},
			"rgba":    object{"type": "string", "pattern": `^\s*#([0-9A-Fa-f]{6}|[0-9A-Fa-f]{8})\s*$`, "description": "#rrggbb or #rrggbbaa"},
			"inherit": object{"type": "string", "description": "A built-in scheme, or a variant of this file, to patch."},
			"slots":   object{"type": "object", "properties": slots, "additionalProperties": false},
			"roles":   object{"type": "object", "description": "Overrides of derived UI role colors.", "properties": roles, "additionalProperties": false},
			// Slots go under colors or inline, not both.
			"palette": object{"type": "object", "properties": palette, "additionalProperties": false,
				"dependentSchemas": object{"colors": object{"propertyNames": object{"enum": variantKeys}}}},
			"variant": object{"type": "object", "properties": variant, "additionalProperties": false},
		},
	}
	out, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("theme: JSON Schema: %w", err)
	}
	return append(out, '\n'), nil
}

func ref(def string) object { return object{"$ref": "#/$defs/" + def} }
