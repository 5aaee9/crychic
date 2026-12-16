package database

import (
	"database/sql/driver"
	"encoding/json/v2"
	"fmt"
)

type jsonColumn struct{ Data any }

func (j jsonColumn) Scan(value any) error {
	switch v := value.(type) {
	case nil:
		return nil
	case string:
		return json.Unmarshal([]byte(v), j.Data)
	case []byte:
		return json.Unmarshal(v, j.Data)
	default:
		return fmt.Errorf("invalid JSON column type %T", value)
	}
}

func (j jsonColumn) Value() (driver.Value, error) {
	if j.Data == nil {
		return nil, nil
	}
	raw, err := json.Marshal(j.Data)
	if err != nil {
		return nil, err
	}
	return string(raw), nil
}

func jsonPtr[T any](value *T) jsonColumn {
	if value == nil {
		return jsonColumn{}
	}
	return jsonColumn{Data: value}
}
