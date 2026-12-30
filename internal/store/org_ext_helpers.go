package store

import (
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"github.com/colorlesspilgrimage/aran/internal/types"
)

// Compile-time check that *Org implements the extended surface.
var _ OrgExt = (*Org)(nil)

func defaultLimit(limit int) int {
	if limit <= 0 {
		return 50
	}
	return limit
}

// nullableID maps the zero ID to SQL NULL and any other ID to its string form.
func nullableID(id types.ID) any {
	if id == "" {
		return nil
	}
	return string(id)
}

func nullableString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func anyIntPtr(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

func intPtr(n sql.NullInt64) *int {
	if !n.Valid {
		return nil
	}
	v := int(n.Int64)
	return &v
}

func defaultJSONObject(b []byte) []byte {
	if len(b) == 0 {
		return []byte("{}")
	}
	return b
}

func defaultJSONArray(b []byte) []byte {
	if len(b) == 0 {
		return []byte("[]")
	}
	return b
}

func encodeIDList(ids []types.ID) (string, error) {
	if ids == nil {
		ids = []types.ID{}
	}
	b, err := json.Marshal(ids)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func decodeIDList(s string) ([]types.ID, error) {
	if strings.TrimSpace(s) == "" || s == "null" {
		return []types.ID{}, nil
	}
	var ids []types.ID
	if err := json.Unmarshal([]byte(s), &ids); err != nil {
		return nil, err
	}
	if ids == nil {
		ids = []types.ID{}
	}
	return ids, nil
}

func jsonField(s string) json.RawMessage {
	if strings.TrimSpace(s) == "" {
		s = "{}"
	}
	return json.RawMessage([]byte(s))
}

func utcTimePtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	tt := t.UTC()
	return &tt
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func intToBool(v int) bool { return v != 0 }
