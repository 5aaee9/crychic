// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strings"
)

func marshalPrettyJSON(v any) string {
	var buf bytes.Buffer
	if err := json.MarshalWrite(&buf, v, jsontext.WithIndent("  "), json.Deterministic(true)); err != nil {
		return ""
	}
	return strings.TrimRight(buf.String(), "\n")
}

// marshalVerbatim encodes v as JSON without escaping HTML characters, so
// that raw values it holds keep their bytes.
func marshalVerbatim(v any) (jsontext.Value, error) {
	var buf bytes.Buffer
	if err := json.MarshalWrite(&buf, v, json.Deterministic(true)); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}
