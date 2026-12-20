package wire

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"

	"github.com/yintaitech/dot/internal/history"
)

const MaxARMRows = 100000
const MaxARMResult = 128 << 20

type ARMRequest struct {
	Operation       string `json:"operation"`
	AuthorityID     string `json:"authority_id"`
	ActivationID    string `json:"activation_id"`
	Name            string `json:"name"`
	Admin           string `json:"admin"`
	Limit           string `json:"principal_limit,omitempty"`
	After           string `json:"principal_after,omitempty"`
	TargetPrincipal string `json:"target_principal_id,omitempty"`
	PublicKey       string `json:"public_key,omitempty"`
	Fingerprint     string `json:"fingerprint,omitempty"`
	FeatureSet      string `json:"feature_set,omitempty"`
}

func (q ARMRequest) Mutation() bool {
	return q.Operation == "arm_namespace_create" || q.Operation == "arm_repository_create" || q.Operation == "arm_principal_create" || q.Operation == "arm_principal_retire" || q.Operation == "arm_key_add" || q.Operation == "arm_key_revoke"
}
func (q ARMRequest) Valid() bool {
	if !uuid(q.AuthorityID) || !uuid(q.ActivationID) ||
		(q.FeatureSet != "" && (q.Operation != "arm_status" || (q.FeatureSet != ARMRetirementCapability && q.FeatureSet != CatalogMetadataFeature))) {
		return false
	}
	if q.Key() {
		return q.validKey()
	}
	if q.Principal() {
		return q.PublicKey == "" && q.Fingerprint == "" && q.validPrincipal()
	}
	if q.PublicKey != "" || q.Fingerprint != "" || q.TargetPrincipal != "" {
		return false
	}
	if q.Limit != "" || q.After != "" {
		return false
	}
	switch q.Operation {
	case "arm_status", "arm_namespace_list":
		return q.Name == "" && q.Admin == ""
	case "arm_namespace_create":
		return history.ValidRepositoryComponent(q.Name) && q.Admin == ""
	case "arm_repository_list":
		return (q.Name == "" || history.ValidRepositoryComponent(q.Name)) && q.Admin == ""
	case "arm_repository_create":
		_, _, ok := history.SplitRepositoryName(q.Name)
		return ok && uuid(q.Admin)
	}
	return false
}
func WriteARMRequest(w io.Writer, q ARMRequest) error {
	if !q.Valid() {
		return ErrProtocol
	}
	raw, e := json.Marshal(q)
	if e != nil {
		return e
	}
	return WriteFrame(w, Frame{Type: Control, Payload: raw})
}
func ReadARMRequest(r io.Reader, id Identity) (ARMRequest, error) {
	var q ARMRequest
	f, e := ReadFrame(r)
	if e != nil || f.Type != Control || canonicalDetail(f.Payload, &q) != nil ||
		!q.Valid() || q.AuthorityID != id.AuthorityID || q.ActivationID != id.ActivationID || RequireEOF(r) != nil {
		return ARMRequest{}, ErrProtocol
	}
	return q, nil
}

type ARMStatus struct {
	AuthorityID  string   `json:"authority_id"`
	ActivationID string   `json:"activation_id"`
	PrincipalID  string   `json:"principal_id"`
	Lane         string   `json:"lane"`
	Database     string   `json:"database"`
	Protocol     string   `json:"protocol"`
	Capabilities []string `json:"capabilities"`
}

func ARMCapabilities(lane string) []string {
	if lane == "management" {
		return []string{"namespace_management", "repository_inventory"}
	}
	return []string{"asset_history", "repository_access", "repository_catalog"}
}

type ARMItem struct {
	NamespaceID   string `json:"namespace_id"`
	NamespaceName string `json:"namespace_name,omitempty"`
	RepositoryID  string `json:"repository_id,omitempty"`
	Name          string `json:"name"`
	Admin         string `json:"admin,omitempty"`
	Role          string `json:"effective_role,omitempty"`
}
type ARMResult struct {
	Query         ARMRequest        `json:"query"`
	Status        string            `json:"status"`
	Items         []ARMItem         `json:"items"`
	Remote        *ARMStatus        `json:"remote"`
	PrincipalPage *ARMPrincipalPage `json:"principal_page,omitempty"`
	Keys          *[]ARMKey         `json:"ordinary_keys,omitempty"`
}

func (r ARMResult) valid(q ARMRequest, id Identity) bool {
	if r.Query != q.ResultQuery() || r.Items == nil || len(r.Items) > MaxARMRows {
		return false
	}
	switch r.Status {
	case "CONFLICT":
		if !q.Mutation() {
			return false
		}
		fallthrough
	case "DENIED_OR_UNAVAILABLE", "LIMIT_EXCEEDED", "RETRYABLE", "INTEGRITY_ERROR":
		return len(r.Items) == 0 && r.Remote == nil && r.PrincipalPage == nil && r.Keys == nil
	case "OK":
	default:
		return false
	}
	if q.Key() {
		return r.validKeys(q)
	}
	if r.Keys != nil {
		return false
	}
	if q.Principal() {
		return len(r.Items) == 0 && r.Remote == nil && r.PrincipalPage != nil && r.PrincipalPage.valid(q)
	}
	if r.PrincipalPage != nil {
		return false
	}
	if q.Operation == "arm_status" {
		s := r.Remote
		return s != nil && len(r.Items) == 0 && s.AuthorityID == id.AuthorityID && s.ActivationID == id.ActivationID &&
			s.PrincipalID == id.PrincipalID && (s.Lane == "ordinary" || s.Lane == "management") && s.Protocol == "1" &&
			s.Database == "AVAILABLE" && validARMStatusCapabilities(s.Lane, s.Capabilities, q.FeatureSet)
	}
	if r.Remote != nil || (q.Mutation() && len(r.Items) != 1) {
		return false
	}
	last := ""
	for _, x := range r.Items {
		if !uuid(x.NamespaceID) {
			return false
		}
		key := x.NamespaceID
		switch q.Operation {
		case "arm_namespace_create", "arm_namespace_list":
			if !history.ValidRepositoryComponent(x.Name) || x.RepositoryID != "" || x.NamespaceName != "" || x.Role != "" || x.Admin != "" {
				return false
			}
		case "arm_repository_create", "arm_repository_list":
			ns, _, ok := history.SplitRepositoryName(x.Name)
			if !ok || x.NamespaceName != ns || !uuid(x.RepositoryID) || (q.Operation == "arm_repository_list" && q.Name != "" && ns != q.Name) {
				return false
			}
			key = x.RepositoryID
			if q.Operation == "arm_repository_create" {
				if x.Admin != q.Admin || x.Role != "" {
					return false
				}
			} else if x.Admin != "" || (x.Role != "none" && x.Role != "operator" && x.Role != "admin") {
				return false
			}
		}
		if key <= last || (q.Mutation() && x.Name != q.Name) {
			return false
		}
		last = key
	}
	return true
}
func SendARMResult(send func(Frame) error, r ARMResult, q ARMRequest, id Identity) error {
	if !r.valid(q, id) {
		return ErrProtocol
	}
	raw, e := json.Marshal(r)
	if e != nil {
		return e
	}
	if len(raw) > armResultLimit(q) {
		return history.ErrLimit
	}
	sum := sha256.Sum256(raw)
	s := StreamSpec{Kind: "arm_result", Length: uint64(len(raw)), Digest: hex.EncodeToString(sum[:])}
	if e = SendStream(send, bytes.NewReader(raw), s); e != nil {
		return e
	}
	return send(Frame{Type: End, Payload: []byte(s.Digest)})
}
func ReceiveARMResult(source io.Reader, q ARMRequest, id Identity) (ARMResult, error) {
	var buf bytes.Buffer
	var r ARMResult
	s, e := ReceiveStream(source, &buf, "arm_result", uint64(armResultLimit(q)))
	if e != nil {
		return r, e
	}
	f, e := ReadFrame(source)
	if e != nil || f.Type != End || string(f.Payload) != s.Digest || RequireEOF(source) != nil ||
		canonicalDetail(buf.Bytes(), &r) != nil || !r.valid(q, id) {
		return ARMResult{}, ErrProtocol
	}
	return r, nil
}

func armResultLimit(q ARMRequest) int {
	if q.Principal() || q.Key() {
		return 32 << 20
	}
	return MaxARMResult
}
