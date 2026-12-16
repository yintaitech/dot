package wire

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"strings"

	"github.com/yintaitech/dot/internal/history"
)

// Add is a distinct structural request, never a business commit.
type AddRequest struct {
	Operation    string `json:"operation"`
	AuthorityID  string `json:"authority_id"`
	ActivationID string `json:"activation_id"`
	Original     string `json:"authority_binding"`
	Repository   string `json:"repository_id"`
	Strand       string `json:"strand_id"`
	Owner        string `json:"owner_principal_id"`
	Request      string `json:"request_id"`
	Name         string `json:"name"`
}

func (q AddRequest) valid() bool {
	a, _, _, ok := BindingParts(q.Original)
	return q.Operation == "strand_add_v1" && ok && a == q.AuthorityID && uuid(q.ActivationID) && uuid(q.Repository) && uuid(q.Strand) && uuid(q.Owner) && uuid(q.Request) && q.Request[14] == '4' && strings.ContainsRune("89ab", rune(q.Request[19])) && history.ValidStrandName(q.Name)
}
func (q AddRequest) Digest() string {
	h := sha256.New()
	h.Write([]byte("dot-strand-add-v1"))
	for _, v := range []string{q.Original, q.Repository, q.Strand, q.Owner, q.Request, q.Name} {
		var n [4]byte
		binary.BigEndian.PutUint32(n[:], uint32(len(v)))
		h.Write(n[:])
		h.Write([]byte(v))
	}
	return hex.EncodeToString(h.Sum(nil))
}
func WriteAddRequest(w io.Writer, q AddRequest) error {
	if !q.valid() {
		return ErrProtocol
	}
	b, e := json.Marshal(q)
	if e != nil {
		return e
	}
	return WriteFrame(w, Frame{Type: Control, Payload: b})
}
func ReadAddRequest(r io.Reader, id Identity, serving string, predecessors ...string) (AddRequest, error) {
	var q AddRequest
	f, e := ReadFrame(r)
	if e != nil || f.Type != Control || !id.valid() {
		return q, ErrProtocol
	}
	if canonicalDetail(f.Payload, &q) != nil || !q.valid() || q.AuthorityID != id.AuthorityID || q.ActivationID != id.ActivationID || q.Owner != id.PrincipalID {
		return AddRequest{}, ErrProtocol
	}
	a, b, _, ok := BindingParts(serving)
	if !ok || a != id.AuthorityID || b != id.ActivationID {
		return AddRequest{}, ErrProtocol
	}
	if q.Original != serving {
		allowed := false
		for _, p := range predecessors {
			if p == q.Original && SameLineageBinding(p, serving) {
				allowed = true
			}
		}
		if !allowed {
			return AddRequest{}, ErrProtocol
		}
	}
	return q, nil
}

type AddReceipt struct {
	Query   AddRequest `json:"query"`
	Digest  string     `json:"request_digest"`
	Outcome string     `json:"outcome"`
	Genesis string     `json:"genesis_revision_id"`
	Reason  string     `json:"reason"`
}

func (r AddReceipt) Valid(q AddRequest) bool {
	return q.valid() && r.Query == q && r.Digest == q.Digest() &&
		((r.Outcome == "CREATED" && uuid(r.Genesis) && r.Reason == "") || (r.Outcome == "REJECTED" && r.Genesis == "" && (r.Reason == "NAME_CONFLICT" || r.Reason == "STRAND_ID_CONFLICT")))
}
func SendAddReceipt(send func(Frame) error, q AddRequest, r AddReceipt) error {
	if !r.Valid(q) {
		return ErrProtocol
	}
	b, e := json.Marshal(r)
	if e != nil {
		return e
	}
	return send(Frame{Type: End, Payload: b})
}
func ReadAddReceipt(r io.Reader, q AddRequest) (AddReceipt, error) {
	var out AddReceipt
	f, e := ReadFrame(r)
	if e != nil {
		return out, e
	}
	if f.Type == Error && RequireEOF(r) == nil {
		return out, ReadCatalogError(f, CatalogRequest{Operation: q.Operation})
	}
	if f.Type != End || canonicalDetail(f.Payload, &out) != nil || !out.Valid(q) || RequireEOF(r) != nil {
		return AddReceipt{}, ErrProtocol
	}
	return out, nil
}
