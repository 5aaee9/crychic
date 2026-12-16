package database

import "testing"

func TestJSONColumnRejectsInvalidData(t *testing.T) {
	for _, raw := range []string{"{\"body\":\"a\",\"body\":\"b\"}", "{\"body\":\"\xff\"}"} {
		var data map[string]any
		for _, input := range []any{raw, []byte(raw)} {
			if err := (jsonColumn{Data: &data}).Scan(input); err == nil {
				t.Fatal("accepted invalid stored JSON")
			}
		}
	}
}
