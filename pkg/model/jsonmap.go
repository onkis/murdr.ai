package model

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
)

// JSON columns are stored as text, so SQLite's JSON functions and the ->>
// operator work on them. jsonValue and scanJSON are the Valuer and Scanner
// bodies every JSON column type shares.

// jsonValue marshals v to the text stored in a JSON column.
func jsonValue(v any) (driver.Value, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

// scanJSON unmarshals a JSON column into dst (a pointer). NULL and empty
// values leave dst as it is.
func scanJSON(value any, dst any) error {
	switch v := value.(type) {
	case nil:
		return nil
	case string:
		if v == "" {
			return nil
		}
		return json.Unmarshal([]byte(v), dst)
	case []byte:
		if len(v) == 0 {
			return nil
		}
		return json.Unmarshal(v, dst)
	default:
		return fmt.Errorf("unsupported type %T for a JSON column", value)
	}
}

type JSONMap map[string]interface{}

func (a JSONMap) Value() (driver.Value, error)  { return jsonValue(a) }
func (a *JSONMap) Scan(value interface{}) error { return scanJSON(value, a) }

type JSONArr []map[string]any

func (a JSONArr) Value() (driver.Value, error)  { return jsonValue(a) }
func (a *JSONArr) Scan(value interface{}) error { return scanJSON(value, a) }
