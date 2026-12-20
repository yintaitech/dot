package wire

import (
	"bytes"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yintaitech/dot/internal/history"
)

const MaxCatalogRows = 100000
const MaxRepositoryCatalogRows = 200000

const RepositoryCatalogMetadataOperation = "repository_catalog_metadata_v1"
const CatalogMetadataFeature = "commit_metadata"

// IsRepositoryCatalog includes the explicit metadata projection without
// changing the legacy operation's grammar or canonical response.
func (q CatalogRequest) IsRepositoryCatalog() bool {
	return q.Operation == "repository_catalog" || q.Operation == RepositoryCatalogMetadataOperation
}

func catalogRowLimit(q CatalogRequest) int {
	if q.IsRepositoryCatalog() {
		return MaxRepositoryCatalogRows
	}
	return MaxCatalogRows
}

type CatalogRequest struct {
	Operation    string `json:"operation"`
	AuthorityID  string `json:"authority_id"`
	ActivationID string `json:"activation_id"`
	RepositoryID string `json:"repository_id"`
	StrandID     string `json:"strand_id"`
	Name         string `json:"name"`
	PrincipalID  string `json:"principal_id"`
	Role         string `json:"role"`
}

func catalogLabel(s string) bool {
	return s != "" && utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}

func (q CatalogRequest) valid() bool {
	if !uuid(q.AuthorityID) || !uuid(q.ActivationID) ||
		q.RepositoryID != "" && !uuid(q.RepositoryID) || q.StrandID != "" && !uuid(q.StrandID) {
		return false
	}
	switch q.Operation {
	case "repository_catalog", RepositoryCatalogMetadataOperation:
		return (q.RepositoryID != "") != (q.Name != "") && (q.Name == "" || ValidRepositoryLocator(q.Name)) && q.StrandID == "" && q.PrincipalID == "" && q.Role == ""
	case "repository_admit_v1":
		return q.RepositoryID != "" && q.StrandID == "" && q.Name == "" && q.PrincipalID == "" && q.Role == ""
	case "strand_find_v1":
		return q.RepositoryID != "" && q.StrandID == "" && history.ValidStrandName(q.Name) && q.PrincipalID == "" && q.Role == ""
	case "strand_list":
		return q.StrandID == "" && q.Name == "" && q.PrincipalID == "" && q.Role == ""
	case "strand_create":
		return q.RepositoryID != "" && q.StrandID == "" && history.ValidStrandName(q.Name) && q.PrincipalID == "" && q.Role == ""
	case "verify":
		return q.RepositoryID != "" && q.StrandID != "" && q.Name == "" && q.PrincipalID == "" && q.Role == ""
	case "admin_list":
		return q.RepositoryID != "" && q.StrandID == "" && q.Name == "" && q.PrincipalID == "" && q.Role == ""
	case "admin_grant":
		return q.RepositoryID != "" && q.StrandID == "" && q.Name == "" && uuid(q.PrincipalID) && (q.Role == "admin" || q.Role == "operator")
	case "admin_revoke":
		return q.RepositoryID != "" && q.StrandID == "" && q.Name == "" && uuid(q.PrincipalID) && q.Role == ""
	}
	return false
}

func WriteCatalogRequest(w io.Writer, q CatalogRequest) error {
	if !q.valid() {
		return ErrProtocol
	}
	raw, err := json.Marshal(q)
	if err != nil {
		return err
	}
	return WriteFrame(w, Frame{Type: Control, Payload: raw})
}

func ReadCatalogRequest(r io.Reader, id Identity) (CatalogRequest, error) {
	var q CatalogRequest
	f, err := ReadFrame(r)
	if err != nil || f.Type != Control || !id.valid() {
		return q, ErrProtocol
	}
	m, err := object(f.Payload, "operation", "authority_id", "activation_id", "repository_id", "strand_id", "name", "principal_id", "role")
	if err != nil {
		return q, err
	}
	for _, v := range m {
		if _, ok := stringValue(v); !ok {
			return q, ErrProtocol
		}
	}
	if json.Unmarshal(f.Payload, &q) != nil || !q.valid() || q.AuthorityID != id.AuthorityID || q.ActivationID != id.ActivationID {
		return CatalogRequest{}, ErrProtocol
	}
	return q, nil
}

type CatalogStrand struct {
	RepositoryID   string `json:"repository_id"`
	RepositoryName string `json:"repository_name"`
	StrandID       string `json:"strand_id"`
	Name           string `json:"strand_name"`
	RevisionID     string `json:"revision_id"`
	Sequence       string `json:"sequence"`
	Role           string `json:"effective_role"`
	Commitment     string `json:"commitment,omitempty"`
	Message        string `json:"message,omitempty"`
	CommittedAt    string `json:"committed_at,omitempty"`
}

type CatalogGrant struct {
	PrincipalID string `json:"principal_id"`
	Role        string `json:"role"`
	Source      string `json:"source"`
}

type CatalogRepository struct {
	RepositoryID string `json:"repository_id"`
	Name         string `json:"name"`
	Role         string `json:"effective_role"`
}

type CatalogResult struct {
	Query      CatalogRequest     `json:"query"`
	Strands    []CatalogStrand    `json:"strands"`
	Grants     []CatalogGrant     `json:"grants"`
	Pin        *LogPin            `json:"verified_pin"`
	Repository *CatalogRepository `json:"repository,omitempty"`
}

func catalogRole(s string) bool { return s == "operator" || s == "admin" }

func catalogTimestamp(s string) bool {
	if s == "" {
		return false
	}
	_, err := time.Parse(time.RFC3339Nano, s)
	return err == nil
}

func (r CatalogResult) valid(q CatalogRequest) bool {
	if !q.valid() || q != r.Query || r.Strands == nil || r.Grants == nil ||
		len(r.Strands) > catalogRowLimit(q) || len(r.Grants) > MaxCatalogRows {
		return false
	}
	if q.Operation != "strand_find_v1" && q.Operation != "strand_list" && q.Operation != "strand_create" && !q.IsRepositoryCatalog() && len(r.Strands) != 0 ||
		q.Operation != "admin_list" && len(r.Grants) != 0 {
		return false
	}
	if q.IsRepositoryCatalog() {
		if r.Repository == nil || !uuid(r.Repository.RepositoryID) || !history.ValidCatalogLabel(r.Repository.Name) || !catalogRole(r.Repository.Role) ||
			q.RepositoryID != "" && r.Repository.RepositoryID != q.RepositoryID || q.Name != "" && r.Repository.Name != q.Name {
			return false
		}
	} else if r.Repository != nil {
		return false
	}
	if q.Operation == "verify" {
		if r.Pin == nil || !uuid(r.Pin.RevisionID) {
			return false
		}
		_, ok := detailDecimal(r.Pin.Sequence, history.MaxRevisions)
		return ok
	}
	if r.Pin != nil {
		return false
	}
	if q.Operation == "strand_create" && (len(r.Strands) != 1 || r.Strands[0].Sequence != "0" || r.Strands[0].Name != q.Name) {
		return false
	}
	if q.Operation == "strand_find_v1" && (len(r.Strands) != 1 || r.Strands[0].Name != q.Name) {
		return false
	}
	last := ""
	names := map[string]bool{}
	for _, s := range r.Strands {
		key := s.RepositoryID + s.StrandID
		_, ok := detailDecimal(s.Sequence, history.MaxRevisions)
		if !uuid(s.RepositoryID) || !uuid(s.StrandID) || !uuid(s.RevisionID) || !catalogLabel(s.RepositoryName) ||
			!history.ValidStrandName(s.Name) || names[s.RepositoryID+"\x00"+s.Name] || !catalogRole(s.Role) || !ok || key <= last ||
			q.RepositoryID != "" && s.RepositoryID != q.RepositoryID {
			return false
		}
		if r.Repository != nil && (!history.ValidStrandName(s.Name) || s.RepositoryID != r.Repository.RepositoryID || s.RepositoryName != r.Repository.Name || s.Role != r.Repository.Role) {
			return false
		}
		if q.Operation == RepositoryCatalogMetadataOperation {
			if !hexLower(s.Commitment, 64) || !catalogTimestamp(s.CommittedAt) ||
				(s.Sequence == "0" && s.Message != "") ||
				(s.Sequence != "0" && !history.ValidCommitMessage([]byte(s.Message))) {
				return false
			}
		} else if s.Commitment != "" || s.Message != "" || s.CommittedAt != "" {
			// Never send or accept an extended row for a legacy request.
			return false
		}
		names[s.RepositoryID+"\x00"+s.Name] = true
		last = key
	}
	last = ""
	for _, g := range r.Grants {
		key := g.PrincipalID + g.Source
		if !uuid(g.PrincipalID) || !catalogRole(g.Role) || key <= last ||
			g.Source != "repository" {
			return false
		}
		last = key
	}
	return true
}

type catalogEnd struct {
	Query  CatalogRequest `json:"query"`
	Count  string         `json:"item_count"`
	Length string         `json:"length"`
	Digest string         `json:"sha256"`
	Status string         `json:"status"`
}

func catalogCompletion(q CatalogRequest, r CatalogResult, spec StreamSpec) catalogEnd {
	return catalogEnd{q, strconv.Itoa(len(r.Strands) + len(r.Grants)), strconv.FormatUint(spec.Length, 10), spec.Digest, "OK"}
}

func SendCatalog(send func(Frame) error, q CatalogRequest, r CatalogResult) error {
	if !r.valid(q) {
		return ErrProtocol
	}
	if q.IsRepositoryCatalog() {
		spec, err := RepositoryCatalogSpec(r)
		if err != nil {
			return err
		}
		if err = SendStream(send, CatalogEncoding(r), spec); err != nil {
			return err
		}
		end, err := json.Marshal(catalogCompletion(q, r, spec))
		if err != nil {
			return err
		}
		return send(Frame{Type: End, Payload: end})
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if len(raw) > MaxSpool {
		return history.ErrLimit
	}
	spec := SnapshotSpec("catalog_result", raw)
	if err := SendStream(send, bytes.NewReader(raw), spec); err != nil {
		return err
	}
	end, err := json.Marshal(catalogCompletion(q, r, spec))
	if err != nil {
		return err
	}
	return send(Frame{Type: End, Payload: end})
}

func ReceiveCatalog(r io.Reader, q CatalogRequest) (CatalogResult, error) {
	var zero CatalogResult
	var raw bytes.Buffer
	spec, err := ReceiveStream(r, &raw, "catalog_result", MaxSpool)
	if err != nil {
		return zero, err
	}
	var out CatalogResult
	if canonicalDetail(raw.Bytes(), &out) != nil || !out.valid(q) {
		return zero, ErrProtocol
	}
	f, err := ReadFrame(r)
	var end catalogEnd
	if err != nil || f.Type != End || canonicalDetail(f.Payload, &end) != nil ||
		end != catalogCompletion(q, out, spec) || RequireEOF(r) != nil {
		return zero, ErrProtocol
	}
	return out, nil
}

func WriteCatalogError(w io.Writer, q CatalogRequest, status string) error {
	if !q.valid() || status != ErrLogDenied.Error() && status != ErrLogIntegrity.Error() && status != ErrLogLimit.Error() {
		return ErrProtocol
	}
	raw, err := json.Marshal(map[string]string{"operation": q.Operation, "status": status})
	if err != nil {
		return err
	}
	return WriteFrame(w, Frame{Type: Error, Payload: raw})
}

func ReadCatalogError(f Frame, q CatalogRequest) error {
	if f.Type != Error {
		return ErrProtocol
	}
	m, err := object(f.Payload, "operation", "status")
	if err != nil {
		return err
	}
	op, _ := stringValue(m["operation"])
	status, _ := stringValue(m["status"])
	if op != q.Operation {
		return ErrProtocol
	}
	switch status {
	case "DENIED_OR_UNAVAILABLE":
		return ErrLogDenied
	case "INTEGRITY_ERROR":
		return ErrLogIntegrity
	case "LIMIT_EXCEEDED":
		return ErrLogLimit
	}
	return ErrProtocol
}
