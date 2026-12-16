package wire

import (
	"encoding/json"
	"github.com/yintaitech/dot/internal/history"
	"io"
	"strings"
	"unicode/utf8"
)

// Locator labels are convenience selectors, never durable identity.
func ValidLocatorLabel(s string) bool {
	if s == "" || s == "." || s == ".." || len(s) > 255 || !utf8.ValidString(s) || strings.ContainsAny(s, "/:\\") {
		return false
	}
	for _, r := range s {
		if r < 32 || r == 127 || r == '\uFFFD' {
			return false
		}
	}
	return true
}

func ValidRepositoryLocator(s string) bool { _, _, ok := history.SplitRepositoryName(s); return ok }

type ScopeRequest struct {
	AuthorityID  string `json:"authority_id"`
	ActivationID string `json:"activation_id"`
	Repository   string `json:"repository"`
	Strand       string `json:"strand"`
}

type ScopeSelection struct {
	RepositoryID string
	StrandID     string
}

func (q ScopeRequest) valid() bool {
	return uuid(q.AuthorityID) && uuid(q.ActivationID) && ValidRepositoryLocator(q.Repository) && ValidLocatorLabel(q.Strand)
}

func WriteScopeRequest(w io.Writer, q ScopeRequest) error {
	if !q.valid() {
		return ErrProtocol
	}
	p, err := json.Marshal(struct {
		Operation string `json:"operation"`
		ScopeRequest
	}{"resolve_scope", q})
	if err != nil {
		return err
	}
	return WriteFrame(w, Frame{Type: Control, Payload: p})
}

func ReadScopeRequest(r io.Reader, id Identity) (ScopeRequest, error) {
	var q ScopeRequest
	f, err := ReadFrame(r)
	if err != nil || f.Type != Control || !id.valid() {
		return q, ErrProtocol
	}
	m, err := object(f.Payload, "operation", "authority_id", "activation_id", "repository", "strand")
	if err != nil {
		return q, err
	}
	op, _ := stringValue(m["operation"])
	q.AuthorityID, _ = stringValue(m["authority_id"])
	q.ActivationID, _ = stringValue(m["activation_id"])
	q.Repository, _ = stringValue(m["repository"])
	q.Strand, _ = stringValue(m["strand"])
	if op != "resolve_scope" || !q.valid() || q.AuthorityID != id.AuthorityID || q.ActivationID != id.ActivationID {
		return ScopeRequest{}, ErrProtocol
	}
	return q, nil
}

func WriteScopeEnd(send func(Frame) error, q ScopeRequest, s ScopeSelection) error {
	if !q.valid() || !uuid(s.RepositoryID) || !uuid(s.StrandID) {
		return ErrProtocol
	}
	p, err := json.Marshal(map[string]string{
		"operation": "resolve_scope", "status": "OK", "repository": q.Repository, "strand": q.Strand,
		"repository_id": s.RepositoryID, "strand_id": s.StrandID,
	})
	if err != nil {
		return err
	}
	return send(Frame{Type: End, Payload: p})
}

func ReadScopeEnd(r io.Reader, q ScopeRequest) (ScopeSelection, error) {
	var s ScopeSelection
	f, err := ReadFrame(r)
	if err != nil || f.Type != End || !q.valid() {
		return s, ErrProtocol
	}
	m, err := object(f.Payload, "operation", "status", "repository", "strand", "repository_id", "strand_id")
	if err != nil {
		return s, err
	}
	op, _ := stringValue(m["operation"])
	status, _ := stringValue(m["status"])
	repo, _ := stringValue(m["repository"])
	strand, _ := stringValue(m["strand"])
	s.RepositoryID, _ = stringValue(m["repository_id"])
	s.StrandID, _ = stringValue(m["strand_id"])
	if op != "resolve_scope" || status != "OK" || repo != q.Repository || strand != q.Strand ||
		!uuid(s.RepositoryID) || !uuid(s.StrandID) || RequireEOF(r) != nil {
		return ScopeSelection{}, ErrProtocol
	}
	return s, nil
}
