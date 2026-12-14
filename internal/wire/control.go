package wire

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"unicode/utf8"
)

var ErrProtocol = errors.New("invalid V1 protocol message")

// object accepts an exact, flat field set. Each caller must validate every
// value's type and semantics; raw nested values are not trusted controls.
func object(p []byte, names ...string) (map[string]json.RawMessage, error) {
	return fields(p, names, nil)
}

func fields(p []byte, required, optional []string) (map[string]json.RawMessage, error) {
	if len(p) == 0 || len(p) > MaxPayload || !utf8.Valid(p) {
		return nil, ErrProtocol
	}
	d := json.NewDecoder(bytes.NewReader(p))
	t, err := d.Token()
	if err != nil || t != json.Delim('{') {
		return nil, ErrProtocol
	}
	allowed := make(map[string]bool, len(required)+len(optional))
	for _, n := range required {
		allowed[n] = true
	}
	for _, n := range optional {
		allowed[n] = true
	}
	out := make(map[string]json.RawMessage, len(required)+len(optional))
	for d.More() {
		t, err = d.Token()
		k, ok := t.(string)
		if err != nil || !ok || !allowed[k] {
			return nil, ErrProtocol
		}
		if _, exists := out[k]; exists {
			return nil, ErrProtocol
		}
		var v json.RawMessage
		if d.Decode(&v) != nil {
			return nil, ErrProtocol
		}
		out[k] = v
	}
	t, err = d.Token()
	if err != nil || t != json.Delim('}') {
		return nil, ErrProtocol
	}
	for _, n := range required {
		if _, exists := out[n]; !exists {
			return nil, ErrProtocol
		}
	}
	if _, err = d.Token(); err != io.EOF {
		return nil, ErrProtocol
	}
	return out, nil
}

func stringValue(v json.RawMessage) (string, bool) {
	var s string
	if len(v) == 0 || v[0] != '"' || json.Unmarshal(v, &s) != nil {
		return "", false
	}
	return s, true
}

func decimal(v json.RawMessage) (uint64, bool) {
	s, ok := stringValue(v)
	if !ok || len(s) == 0 || len(s) > 20 || (len(s) > 1 && s[0] == '0') {
		return 0, false
	}
	for i := range s {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseUint(s, 10, 64)
	return n, err == nil
}

func hexLower(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for i := range s {
		if !(s[i] >= '0' && s[i] <= '9' || s[i] >= 'a' && s[i] <= 'f') {
			return false
		}
	}
	return true
}

func uuid(s string) bool {
	return len(s) == 36 && s[8] == '-' && s[13] == '-' && s[18] == '-' && s[23] == '-' &&
		hexLower(s[:8]+s[9:13]+s[14:18]+s[19:23]+s[24:], 32) &&
		s != "00000000-0000-0000-0000-000000000000"
}
