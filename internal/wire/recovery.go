package wire

import (
	"encoding/json"
	"io"
	"strings"

	"github.com/yintaitech/dot/internal/history"
)

// RecoveryRequest always carries the original full key and exact binding.
// No implicit owner, selected head, or workspace identity is accepted.
type RecoveryRequest struct {
	Operation    string `json:"operation"`
	AuthorityID  string `json:"authority_id"`
	ActivationID string `json:"activation_id"`
	Original     string `json:"authority_binding"`
	Repository   string `json:"repository_id"`
	Strand       string `json:"strand_id"`
	Owner        string `json:"owner_principal_id"`
	Request      string `json:"request_id"`
}

func validRecoveryBinding(q RecoveryRequest) bool {
	a, _, _, ok := BindingParts(q.Original)
	return ok && a == q.AuthorityID
}

func (q RecoveryRequest) valid() bool {
	return (q.Operation == "result" || q.Operation == "resolve" || q.Operation == "commit") &&
		uuid(q.AuthorityID) && uuid(q.ActivationID) && validRecoveryBinding(q) &&
		uuid(q.Repository) && uuid(q.Strand) && uuid(q.Owner) && uuid(q.Request) &&
		q.Request[14] == '4' && strings.ContainsRune("89ab", rune(q.Request[19]))
}

var recoveryFields = []string{"operation", "authority_id", "activation_id", "authority_binding",
	"repository_id", "strand_id", "owner_principal_id", "request_id"}

func WriteRecoveryRequest(w io.Writer, q RecoveryRequest) error {
	if !q.valid() {
		return ErrProtocol
	}
	p, err := json.Marshal(q)
	if err != nil {
		return err
	}
	return WriteFrame(w, Frame{Type: Control, Payload: p})
}

func ReadRecoveryRequest(r io.Reader, id Identity, serving string, predecessors ...string) (RecoveryRequest, error) {
	var q RecoveryRequest
	f, err := ReadFrame(r)
	if err != nil || f.Type != Control || !id.valid() {
		return q, ErrProtocol
	}
	m, err := object(f.Payload, recoveryFields...)
	if err != nil {
		return q, err
	}
	for _, field := range recoveryFields {
		if _, ok := stringValue(m[field]); !ok {
			return q, ErrProtocol
		}
	}
	if json.Unmarshal(f.Payload, &q) != nil || !q.valid() ||
		q.AuthorityID != id.AuthorityID || q.ActivationID != id.ActivationID {
		return RecoveryRequest{}, ErrProtocol
	}
	a, activation, _, ok := BindingParts(serving)
	if !ok || a != id.AuthorityID || activation != id.ActivationID {
		return RecoveryRequest{}, ErrProtocol
	}
	if q.Original != serving {
		allowed := false
		for _, predecessor := range predecessors {
			if q.Original == predecessor && SameLineageBinding(predecessor, serving) {
				allowed = true
			}
		}
		if !allowed {
			return RecoveryRequest{}, ErrProtocol
		}
	}
	return q, nil
}

// RecoveryEnd is a single typed terminal envelope; all optional fields
// are explicit null when absent, never synthesized from caller arguments.
type RecoveryEnd struct {
	RecoveryRequest
	Serving     string  `json:"serving_authority_binding"`
	Status      string  `json:"status"`
	Reason      string  `json:"reason"`
	Input       *string `json:"input_digest"`
	Base        *string `json:"base_revision_id"`
	BaseSeq     *string `json:"base_sequence"`
	Revision    *string `json:"revision_id"`
	Sequence    *string `json:"sequence"`
	Transaction *string `json:"transaction_id"`
}

func (e RecoveryEnd) valid() bool {
	a, activation, _, ok := BindingParts(e.Serving)
	if !e.RecoveryRequest.valid() || !ok || a != e.AuthorityID || activation != e.ActivationID || !SameLineageBinding(e.Original, e.Serving) {
		return false
	}
	if e.Input != nil && !hexLower(*e.Input, 64) || (e.Base == nil) != (e.BaseSeq == nil) ||
		e.Base != nil && !uuid(*e.Base) {
		return false
	}
	parse := func(s *string) (uint64, bool) {
		if s == nil {
			return 0, false
		}
		b, _ := json.Marshal(*s)
		n, ok := decimal(b)
		return n, ok && n <= history.MaxRevisions
	}
	base, validBase := parse(e.BaseSeq)
	if e.BaseSeq != nil && !validBase {
		return false
	}
	if e.Status == "ACCEPTED" {
		seq, ok := parse(e.Sequence)
		return e.Reason == "ACCEPTED" && e.Input != nil && validBase && e.Revision != nil &&
			uuid(*e.Revision) && *e.Revision != *e.Base && e.Transaction != nil && uuid(*e.Transaction) &&
			ok && seq == base+1
	}
	if e.Revision != nil || e.Sequence != nil || e.Transaction != nil {
		return false
	}
	switch e.Status {
	case "UNKNOWN":
		return e.Operation == "result" && e.Reason == "UNKNOWN" && e.Input == nil && e.Base == nil
	case "NOT_ACCEPTED":
		if e.Input == nil {
			return e.Reason == "RESOLVED" && e.Base == nil
		}
		return e.Reason == "CONFLICT" || validBase && (e.Reason == "NO_CHANGES" || e.Reason == "METADATA_ONLY")
	default:
		return false
	}
}

func WriteRecoveryEnd(send func(Frame) error, e RecoveryEnd) error {
	if !e.valid() {
		return ErrProtocol
	}
	p, err := json.Marshal(e)
	if err != nil {
		return err
	}
	return send(Frame{Type: End, Payload: p})
}

func ReadRecoveryEnd(r io.Reader, q RecoveryRequest, serving ...string) (RecoveryEnd, error) {
	var e RecoveryEnd
	expected := q.Original
	if len(serving) == 1 {
		expected = serving[0]
	} else if len(serving) != 0 {
		return e, ErrProtocol
	}
	f, err := ReadFrame(r)
	if err == nil && f.Type == Error {
		if q.Operation == "commit" {
			return e, readCommitError(r, f)
		}
		if q.Operation != "result" && q.Operation != "resolve" {
			return e, ErrProtocol
		}
		return e, readDiagnostic(r, f, q.Operation)
	}
	if err != nil || f.Type != End {
		return e, ErrProtocol
	}
	keys := append(append([]string{}, recoveryFields...), "serving_authority_binding", "status", "reason", "input_digest",
		"base_revision_id", "base_sequence", "revision_id", "sequence", "transaction_id")
	m, err := object(f.Payload, keys...)
	if err != nil {
		return e, err
	}
	for _, k := range keys {
		if _, ok := stringValue(m[k]); !ok && string(m[k]) != "null" {
			return e, ErrProtocol
		}
	}
	if json.Unmarshal(f.Payload, &e) != nil || e.RecoveryRequest != q || e.Serving != expected || !e.valid() || RequireEOF(r) != nil {
		return RecoveryEnd{}, ErrProtocol
	}
	return e, nil
}
