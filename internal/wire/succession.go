package wire

import (
	"encoding/json"
	"strings"
)

// Succession is an operator-provisioned, offline continuity record,
// never a server-advertised redirect or evidence inferred from a DB copy.
type Succession struct {
	Authority string           `json:"authority_id"`
	Records   []SuccessionEdge `json:"records"`
}

type SuccessionEdge struct {
	Predecessor string `json:"predecessor"`
	Successor   string `json:"successor"`
	Host        string `json:"host"`
	Port        string `json:"port"`
	User        string `json:"user"`
	Evidence    string `json:"evidence"`
	Approved    bool   `json:"approved"`
	Fenced      bool   `json:"fenced"`
	Verified    bool   `json:"verified"`
}

func BindingParts(s string) (authority, activation, fingerprint string, ok bool) {
	p := strings.Split(s, ":")
	if len(p) != 4 || p[0] != "v1" || !uuid(p[1]) || !uuid(p[2]) || !hexLower(p[3], 64) {
		return "", "", "", false
	}
	return p[1], p[2], p[3], true
}

func SameLineageBinding(a, b string) bool {
	x, _, _, ok := BindingParts(a)
	y, _, _, other := BindingParts(b)
	return ok && other && x == y
}

func ParseSuccession(raw []byte) (*Succession, error) {
	if len(raw) > 16384 {
		return nil, ErrProtocol
	}
	m, err := object(raw, "authority_id", "records")
	if err != nil {
		return nil, err
	}
	var s Succession
	var records []json.RawMessage
	if json.Unmarshal(m["authority_id"], &s.Authority) != nil || json.Unmarshal(m["records"], &records) != nil || len(records) == 0 || len(records) > 32 {
		return nil, ErrProtocol
	}
	for _, record := range records {
		f, err := object(record, "predecessor", "successor", "host", "port", "user", "evidence", "approved", "fenced", "verified")
		if err != nil {
			return nil, err
		}
		for _, k := range []string{"approved", "fenced", "verified"} {
			if string(f[k]) != "true" {
				return nil, ErrProtocol
			}
		}
		for _, k := range []string{"predecessor", "successor", "host", "port", "user", "evidence"} {
			if _, ok := stringValue(f[k]); !ok {
				return nil, ErrProtocol
			}
		}
		var edge SuccessionEdge
		if json.Unmarshal(record, &edge) != nil {
			return nil, ErrProtocol
		}
		s.Records = append(s.Records, edge)
	}
	if !s.Valid() {
		return nil, ErrProtocol
	}
	return &s, nil
}

// All edges must form one ordered contiguous chain; both activation and
// host-key fingerprint are never reused, including the first predecessor.
func (s *Succession) Valid() bool {
	if s == nil || !uuid(s.Authority) || len(s.Records) == 0 || len(s.Records) > 32 {
		return false
	}
	a, first, key, ok := BindingParts(s.Records[0].Predecessor)
	if !ok || a != s.Authority {
		return false
	}
	activations, keys := map[string]bool{first: true}, map[string]bool{key: true}
	last := s.Records[0].Predecessor
	for _, e := range s.Records {
		a, next, fingerprint, ok := BindingParts(e.Successor)
		port, portOK := detailDecimal(e.Port, 65535)
		if !ok || a != s.Authority || e.Predecessor != last || activations[next] || keys[fingerprint] ||
			!e.Approved || !e.Fenced || !e.Verified || !portOK || port == 0 ||
			!catalogLabel(e.Host) || len(e.Host) > 253 || !catalogLabel(e.User) || len(e.User) > 255 ||
			strings.TrimSpace(e.Evidence) == "" || len(e.Evidence) > 4096 || strings.ContainsRune(e.Evidence, 0) {
			return false
		}
		activations[next], keys[fingerprint], last = true, true, e.Successor
	}
	return true
}

func (s *Succession) Active(active string) bool {
	return s.Valid() && s.Records[len(s.Records)-1].Successor == active
}

func (s *Succession) Allows(original, active string) bool {
	if !s.Active(active) {
		return false
	}
	if original == active {
		return true
	}
	for _, e := range s.Records {
		if original == e.Predecessor {
			return true
		}
	}
	return false
}

func (s *Succession) Predecessors(active string) []string {
	if !s.Active(active) {
		return nil
	}
	out := make([]string, 0, len(s.Records))
	for _, e := range s.Records {
		out = append(out, e.Predecessor)
	}
	return out
}
