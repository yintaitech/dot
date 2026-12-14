package workspace

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"unicode/utf8"
)

// decodeStrictJSON is the common syntax gate for protected records.
// Concrete record schemas must additionally validate required fields,
// exact field names, canonical serialization and semantic references.
func decodeStrictJSON(raw []byte, dst any) error {
	if len(raw) == 0 || len(raw) > maxJSONRecord || !utf8.Valid(raw) {
		return ErrRecordJSON
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if err := checkJSONValue(d, 0); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return ErrRecordJSON
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		return ErrRecordJSON
	}
	return nil
}

var ErrRecordJSON = errors.New("invalid protected record JSON")

const maxJSONRecord = 32 * 1024 * 1024

func checkJSONValue(d *json.Decoder, depth int) error {
	if depth > 64 {
		return ErrRecordJSON
	}
	t, err := d.Token()
	if err != nil {
		return ErrRecordJSON
	}
	switch t {
	case json.Delim('{'):
		seen := map[string]bool{}
		for d.More() {
			key, err := d.Token()
			k, ok := key.(string)
			if err != nil || !ok || seen[k] {
				return ErrRecordJSON
			}
			seen[k] = true
			if err := checkJSONValue(d, depth+1); err != nil {
				return err
			}
		}
		t, err = d.Token()
		if err != nil || t != json.Delim('}') {
			return ErrRecordJSON
		}
	case json.Delim('['):
		for d.More() {
			if err := checkJSONValue(d, depth+1); err != nil {
				return err
			}
		}
		t, err = d.Token()
		if err != nil || t != json.Delim(']') {
			return ErrRecordJSON
		}
	case json.Delim('}'), json.Delim(']'):
		return ErrRecordJSON
	}
	return nil
}
