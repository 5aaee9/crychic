// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package locales

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func TestCatalogsContainNoEmDash(t *testing.T) {
	files, err := filepath.Glob("*.yaml")
	if err != nil {
		t.Fatalf("glob *.yaml: %v", err)
	}
	if len(files) == 0 {
		t.Fatal("no locale YAML files found")
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read %s: %v", file, err)
		}
		var doc yaml.Node
		if err := yaml.Unmarshal(data, &doc); err != nil {
			t.Fatalf("parse %s: %v", file, err)
		}
		checkNoEmDash(t, file, "", &doc)
	}
}

func checkNoEmDash(t *testing.T, file, key string, n *yaml.Node) {
	t.Helper()
	switch n.Kind {
	case yaml.DocumentNode:
		for _, c := range n.Content {
			checkNoEmDash(t, file, key, c)
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i].Value
			nextKey := k
			if key != "" {
				nextKey = key + "." + k
			}
			checkNoEmDash(t, file, nextKey, n.Content[i+1])
		}
	case yaml.SequenceNode:
		for _, c := range n.Content {
			checkNoEmDash(t, file, key, c)
		}
	case yaml.ScalarNode:
		if strings.Contains(n.Value, "—") {
			t.Errorf("%s:%d (%s): user-facing catalog contains em dash: %q", file, n.Line, key, n.Value)
		}
	}
}
