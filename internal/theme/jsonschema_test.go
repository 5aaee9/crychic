// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package theme

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"go.yaml.in/yaml/v3"
)

const schemaFile = "../../assets/schemas/crychic_theme.json"

func TestJSONSchemaIsGenerated(t *testing.T) {
	want, err := JSONSchema()
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(schemaFile)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s is stale; run go generate ./internal/theme", schemaFile)
	}
}

func resolvedSchema(t *testing.T) *jsonschema.Resolved {
	t.Helper()
	data, err := JSONSchema()
	if err != nil {
		t.Fatal(err)
	}
	var s jsonschema.Schema
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatal(err)
	}
	rs, err := s.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

func yamlInstance(t *testing.T, data []byte) any {
	t.Helper()
	var v any
	if err := yaml.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	// Round-trip through JSON so maps and numbers take JSON's types.
	j, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(j, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// The files Crychic ships and writes must pass the schema editors check.
func TestJSONSchemaAcceptsSchemeFiles(t *testing.T) {
	rs := resolvedSchema(t)
	examples, err := filepath.Glob("../../assets/schemes/*" + SchemeFileExt)
	if err != nil || len(examples) == 0 {
		t.Fatalf("no example schemes: %v", err)
	}
	for _, path := range examples {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := rs.Validate(yamlInstance(t, data)); err != nil {
			t.Errorf("%s: %v", path, err)
		}
	}
	formatted, err := FormatVariants(Builtin.Variants)
	if err != nil {
		t.Fatal(err)
	}
	if err := rs.Validate(yamlInstance(t, formatted)); err != nil {
		t.Errorf("FormatVariants(Builtin): %v", err)
	}
}

func TestJSONSchemaRejectsWhatParseFileRejects(t *testing.T) {
	rs := resolvedSchema(t)
	for name, doc := range map[string]string{
		"no palette":     "name: X\n",
		"unknown key":    "name: X\nbogus: 1\ndark: {base: \"#000000\"}\n",
		"unknown slot":   "name: X\ndark: {bogus: \"#000000\"}\n",
		"bad hex":        "name: X\ndark: {base: \"#0000\"}\n",
		"mixed colors":   "name: X\ndark: {base: \"#000000\", colors: {text: \"#ffffff\"}}\n",
		"unknown role":   "name: X\ndark: {roles: {bogus: \"#000000\"}}\n",
		"empty tail":     "name: X\ndark: {soft: {}}\n",
		"variant extras": "name: X\nvariants: [{dark: true, base: \"#000000\"}]\n",
	} {
		if _, err := ParseFile([]byte(doc)); err == nil {
			t.Errorf("%s: ParseFile accepts it", name)
		}
		if err := rs.Validate(yamlInstance(t, []byte(doc))); err == nil {
			t.Errorf("%s: schema accepts it", name)
		}
	}
}
