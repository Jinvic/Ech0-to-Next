package model

import (
	"encoding/json"
	"testing"
)

func TestFlexInt64Unmarshal(t *testing.T) {
	cases := []struct {
		raw  string
		want int64
	}{
		{`12345`, 12345},
		{`"12345"`, 12345},
		{`0`, 0},
		{`"0"`, 0},
		{`null`, 0},
		{`""`, 0},
	}
	for _, tc := range cases {
		var got FlexInt64
		if err := json.Unmarshal([]byte(tc.raw), &got); err != nil {
			t.Fatalf("Unmarshal(%s): %v", tc.raw, err)
		}
		if got.Int64() != tc.want {
			t.Fatalf("Unmarshal(%s) = %d, want %d", tc.raw, got.Int64(), tc.want)
		}
	}
}
