package wire

import (
	"encoding/json"
	"errors"
	"io"
	"strconv"
)

// LogRequest is the first typed protected operation. No caller-supplied
// principal or role is accepted. Empty RevisionID/zero Limit mean omitted.
type LogRequest struct {
	AuthorityID  string
	ActivationID string
	RepositoryID string
	StrandID     string
	RevisionID   string
	Limit        uint64
	Message      bool
}

func (q LogRequest) valid() bool {
	return uuid(q.AuthorityID) && uuid(q.ActivationID) &&
		uuid(q.RepositoryID) && uuid(q.StrandID) &&
		(q.RevisionID == "" || uuid(q.RevisionID)) && q.Limit <= 100000
}

func WriteLogRequest(w io.Writer, q LogRequest) error {
	if !q.valid() {
		return ErrProtocol
	}
	p, err := json.Marshal(struct {
		Operation    string `json:"operation"`
		AuthorityID  string `json:"authority_id"`
		ActivationID string `json:"activation_id"`
		RepositoryID string `json:"repository_id"`
		StrandID     string `json:"strand_id"`
		RevisionID   string `json:"revision_id,omitempty"`
		Limit        string `json:"limit,omitempty"`
		Message      string `json:"message,omitempty"`
	}{
		Operation: "log", AuthorityID: q.AuthorityID, ActivationID: q.ActivationID,
		RepositoryID: q.RepositoryID, StrandID: q.StrandID, RevisionID: q.RevisionID,
		Limit: limitString(q.Limit), Message: logMessageSelector(q.Message),
	})
	if err != nil {
		return err
	}
	return WriteFrame(w, Frame{Type: Control, Payload: p})
}

func logMessageSelector(include bool) string {
	if include {
		return "include"
	}
	return ""
}

func limitString(n uint64) string {
	if n == 0 {
		return ""
	}
	return strconv.FormatUint(n, 10)
}

// ReadLogRequest must run after a successful HELLO with trusted configured
// identity, before any protected database access. The session adapter must
// also verify that the client has closed its request direction.
func ReadLogRequest(r io.Reader, trusted Identity) (LogRequest, error) {
	if !trusted.valid() {
		return LogRequest{}, ErrProtocol
	}
	f, err := ReadFrame(r)
	if err != nil {
		return LogRequest{}, err
	}
	if f.Type != Control {
		return LogRequest{}, ErrProtocol
	}
	required := []string{"operation", "authority_id", "activation_id", "repository_id", "strand_id"}
	m, err := fields(f.Payload, required, []string{"revision_id", "limit", "message"})
	if err != nil {
		return LogRequest{}, err
	}
	op, _ := stringValue(m["operation"])
	a, _ := stringValue(m["authority_id"])
	x, _ := stringValue(m["activation_id"])
	repo, _ := stringValue(m["repository_id"])
	strand, _ := stringValue(m["strand_id"])
	q := LogRequest{AuthorityID: a, ActivationID: x, RepositoryID: repo, StrandID: strand}
	if v, exists := m["revision_id"]; exists {
		var ok bool
		q.RevisionID, ok = stringValue(v)
		if !ok || !uuid(q.RevisionID) {
			return LogRequest{}, ErrProtocol
		}
	}
	if v, exists := m["limit"]; exists {
		var ok bool
		q.Limit, ok = decimal(v)
		if !ok || q.Limit == 0 {
			return LogRequest{}, ErrProtocol
		}
	}
	if raw, exists := m["message"]; exists {
		v, ok := stringValue(raw)
		if !ok || v != "include" {
			return LogRequest{}, ErrProtocol
		}
		q.Message = true
	}
	if op != "log" || a != trusted.AuthorityID || x != trusted.ActivationID || !q.valid() {
		return LogRequest{}, ErrProtocol
	}
	return q, nil
}

// LogCompletion is bound to the exact scope, pinned revision and verified
// logical stream. Count must be computed by the independent item decoder,
// never merely copied from an untrusted END. This is not a terminal commit.
type LogCompletion struct {
	RepositoryID string
	StrandID     string
	RevisionID   string
	ItemCount    uint64
	Stream       StreamSpec
}

func (c LogCompletion) valid(q LogRequest) bool {
	return q.valid() && c.RepositoryID == q.RepositoryID && c.StrandID == q.StrandID &&
		uuid(c.RevisionID) && (q.RevisionID == "" || q.RevisionID == c.RevisionID) &&
		c.ItemCount <= 100000 && (q.Limit == 0 || c.ItemCount <= q.Limit) &&
		c.Stream.Kind == "log_items" && c.Stream.Length <= MaxSpool &&
		hexLower(c.Stream.Digest, 64)
}

func WriteLogEnd(send func(Frame) error, q LogRequest, c LogCompletion) error {
	if !c.valid(q) {
		return ErrProtocol
	}
	p, err := json.Marshal(struct {
		Operation    string `json:"operation"`
		Status       string `json:"status"`
		RepositoryID string `json:"repository_id"`
		StrandID     string `json:"strand_id"`
		RevisionID   string `json:"revision_id"`
		ItemCount    string `json:"item_count"`
		Length       string `json:"length"`
		SHA256       string `json:"sha256"`
	}{
		"log", "OK", c.RepositoryID, c.StrandID, c.RevisionID,
		strconv.FormatUint(c.ItemCount, 10), strconv.FormatUint(c.Stream.Length, 10), c.Stream.Digest,
	})
	if err != nil {
		return err
	}
	return send(Frame{Type: End, Payload: p})
}

// ReadLogEnd requires a verified stream and independently decoded pinned
// revision and item count. No success on EOF, ERROR or a trailing byte.
func ReadLogEnd(r io.Reader, q LogRequest, expected LogCompletion) error {
	if !expected.valid(q) {
		return ErrProtocol
	}
	f, err := ReadFrame(r)
	if err != nil {
		return err
	}
	if f.Type != End {
		return ErrProtocol
	}
	m, err := object(f.Payload, "operation", "status", "repository_id", "strand_id", "revision_id", "item_count", "length", "sha256")
	if err != nil {
		return err
	}
	for k, want := range map[string]string{
		"operation": "log", "status": "OK", "repository_id": expected.RepositoryID,
		"strand_id": expected.StrandID, "revision_id": expected.RevisionID, "sha256": expected.Stream.Digest,
	} {
		got, ok := stringValue(m[k])
		if !ok || got != want {
			return ErrProtocol
		}
	}
	count, cok := decimal(m["item_count"])
	length, lok := decimal(m["length"])
	if !cok || !lok || count != expected.ItemCount || length != expected.Stream.Length {
		return ErrProtocol
	}
	return RequireEOF(r)
}

var ErrLogDenied = errors.New("DENIED_OR_UNAVAILABLE")
var ErrLogIntegrity = errors.New("INTEGRITY_ERROR")
var ErrLogLimit = errors.New("LIMIT_EXCEEDED")

// Only a sanitized code is permitted; no protected target or SQL detail.
func WriteLogError(w io.Writer, status string) error {
	if status != ErrLogDenied.Error() && status != ErrLogIntegrity.Error() && status != ErrLogLimit.Error() {
		return ErrProtocol
	}
	raw, err := json.Marshal(map[string]string{"operation": "log", "status": status})
	if err != nil {
		return err
	}
	return WriteFrame(w, Frame{Type: Error, Payload: raw})
}

func ReadLogError(f Frame) error {
	if f.Type != Error {
		return ErrProtocol
	}
	m, err := object(f.Payload, "operation", "status")
	if err != nil {
		return err
	}
	op, _ := stringValue(m["operation"])
	status, _ := stringValue(m["status"])
	if op != "log" {
		return ErrProtocol
	}
	switch status {
	case "DENIED_OR_UNAVAILABLE":
		return ErrLogDenied
	case "INTEGRITY_ERROR":
		return ErrLogIntegrity
	case "LIMIT_EXCEEDED":
		return ErrLogLimit
	default:
		return ErrProtocol
	}
}
