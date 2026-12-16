package database

import (
	// Use v1 to generate stored JSON from older releases.
	jsonv1 "encoding/json"
	"reflect"
	"testing"
)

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

func TestJSONColumnReadsLegacyAndWritesBack(t *testing.T) {
	raw, _ := openTestDB(t)
	original := LocalContent{HTMLVersion: 2, WasPlaintext: true, PreviewText: "hello"}
	legacy, err := jsonv1.Marshal(original)
	if err != nil {
		t.Fatal(err)
	}
	var got LocalContent
	if err := raw.QueryRow("SELECT ?", string(legacy)).Scan(jsonColumn{Data: &got}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, original) {
		t.Fatalf("legacy content = %+v, want %+v", got, original)
	}
	var restored LocalContent
	if err := raw.QueryRow("SELECT ?", jsonPtr(&got)).Scan(jsonColumn{Data: &restored}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(restored, original) {
		t.Fatalf("stored content = %+v, want %+v", restored, original)
	}
	var nullable *LocalContent
	var isNull bool
	if err := raw.QueryRow("SELECT ? IS NULL", jsonPtr(nullable)).Scan(&isNull); err != nil {
		t.Fatal(err)
	}
	if !isNull {
		t.Fatal("nil content was stored as JSON instead of SQL NULL")
	}
	if err := raw.QueryRow("SELECT NULL").Scan(jsonColumn{Data: &nullable}); err != nil {
		t.Fatal(err)
	}
	if nullable != nil {
		t.Fatal("SQL NULL changed missing content")
	}
}
