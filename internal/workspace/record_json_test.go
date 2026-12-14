package workspace

import (
	"strings"
	"testing"
)

func TestStrictRecordJSON(t *testing.T) {
	type record struct {
		Version int `json:"version"`
		Child   struct {
			ID string `json:"id"`
		} `json:"child"`
	}
	var out record
	if err := decodeStrictJSON([]byte(`{"version":1,"child":{"id":"x"}}`), &out); err != nil || out.Version != 1 || out.Child.ID != "x" {
		t.Fatal(out, err)
	}
	for _, raw := range []string{
		`{"version":1,"version":2}`,
		`{"version":1,"\u0076ersion":2}`,
		`{"child":{"id":"x","id":"y"}}`,
		`{"unknown":1}`,
		`{}{}`,
		`{"version":1.5}`,
		`{"child":`,
		string([]byte{255}),
		strings.Repeat("[", 66) + strings.Repeat("]", 66),
	} {
		var got record
		if err := decodeStrictJSON([]byte(raw), &got); err == nil {
			t.Fatal("invalid record accepted", raw)
		}
	}
}
