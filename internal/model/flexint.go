package model

import (
	"bytes"
	"encoding/json"
	"strconv"
)

// FlexInt64 accepts protojson int64 values encoded as either JSON numbers or
// decimal strings.
type FlexInt64 int64

func (v *FlexInt64) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		*v = 0
		return nil
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		if s == "" {
			*v = 0
			return nil
		}
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return err
		}
		*v = FlexInt64(n)
		return nil
	}
	var n int64
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	*v = FlexInt64(n)
	return nil
}

func (v FlexInt64) Int64() int64 {
	return int64(v)
}
