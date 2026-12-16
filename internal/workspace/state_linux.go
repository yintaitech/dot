//go:build linux

package workspace

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
)

type diskRoot struct {
	Device string `json:"device"`
	Inode  string `json:"inode"`
	Mount  string `json:"mount"`
}

func rootRecord(id RootIdentity) diskRoot {
	return diskRoot{decimalText(id.Device), decimalText(id.Inode), decimalText(id.Mount)}
}

func decimalText(n uint64) string { return strconv.FormatUint(n, 10) }

func parseDecimal(s string) (uint64, bool) {
	n, err := strconv.ParseUint(s, 10, 64)
	return n, err == nil && decimalText(n) == s
}

func (r diskRoot) valid() bool {
	_, d := parseDecimal(r.Device)
	i, a := parseDecimal(r.Inode)
	m, b := parseDecimal(r.Mount)
	return d && a && b && i != 0 && m != 0
}

func validUUID(s string) bool {
	id, err := history.ParseUUID(s)
	return err == nil && id[6]>>4 == 4 && id[8]>>6 == 2
}

func uuidText(id history.UUID) string {
	h := hex.EncodeToString(id[:])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

func validDigest(s string) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == 32 && hex.EncodeToString(b) == s
}

func validBinding(s string) bool {
	p := strings.Split(s, ":")
	return len(p) == 4 && p[0] == "v1" && validUUID(p[1]) && validUUID(p[2]) && validDigest(p[3])
}

func validAbsolute(p string) bool {
	return filepath.IsAbs(p) && filepath.Clean(p) == p && p != "/" && !strings.ContainsRune(p, 0)
}

func disjoint(a, b string) bool {
	return a != b && !strings.HasPrefix(a, b+"/") && !strings.HasPrefix(b, a+"/")
}

type artifactRef struct {
	ID     string `json:"id"`
	Digest string `json:"sha256"`
}

func (a *artifactRef) valid() bool {
	return a == nil || validUUID(a.ID) && validDigest(a.Digest)
}

type contentRef struct {
	Length string `json:"length"`
	Digest string `json:"sha256"`
}

func (c *contentRef) valid(max uint64) bool {
	if c == nil {
		return true
	}
	n, ok := parseDecimal(c.Length)
	return ok && n <= max && validDigest(c.Digest)
}

type baseRef struct {
	Generation     artifactRef `json:"generation"`
	Revision       string      `json:"revision"`
	Sequence       string      `json:"sequence"`
	Count          string      `json:"count"`
	ManifestDigest string      `json:"manifest_digest"`
	Rule           *contentRef `json:"rule"`
}

func (b *baseRef) valid() bool {
	if b == nil {
		return true
	}
	seq, sok := parseDecimal(b.Sequence)
	n, nok := parseDecimal(b.Count)
	return b.Generation.valid() && validUUID(b.Revision) && sok && seq <= history.MaxRevisions &&
		nok && n <= history.MaxLiveAssets && (seq != 0 || n == 0) &&
		validDigest(b.ManifestDigest) && b.Rule.valid(history.MaxRuleBytes) && (seq != 0 || b.Rule == nil)
}

// stateRecord is a canonical internal record. Artifact refs are opaque
// until the relevant phase coordinator verifies their exact bytes.
type checkoutProgress struct {
	Cursor string     `json:"cursor"`
	Dirs   []diskRoot `json:"directories"`
	Log    *string    `json:"directory_log_sha256,omitempty"`
}

type stateRecord struct {
	Version        int                `json:"version"`
	Workspace      string             `json:"workspace_uuid"`
	RootPath       string             `json:"root_path"`
	Root           diskRoot           `json:"root"`
	Repository     string             `json:"repository"`
	Strand         string             `json:"strand"`
	Principal      string             `json:"principal"`
	Authority      string             `json:"authority_binding"`
	Profile        string             `json:"profile_hint"`
	Phase          string             `json:"phase"`
	Base           *baseRef           `json:"base"`
	Package        *artifactRef       `json:"package"`
	Pending        *artifactRef       `json:"pending"`
	Transition     *artifactRef       `json:"transition"`
	Disposition    *artifactRef       `json:"disposition"`
	Rejected       *artifactRef       `json:"rejected"`
	Carry          []string           `json:"carry"`
	Deferred       *artifactRef       `json:"deferred"`
	Checkout       *checkoutProgress  `json:"checkout"`
	InitTarget     *baseRef           `json:"init_target"`
	Restoring      bool               `json:"restoring,omitempty"`
	UpdateCursor   *string            `json:"update_cursor"`
	Cleanup        *updateCleanup     `json:"cleanup"`
	RetiredPackage *artifactRef       `json:"retired_package"`
	Finalization   *commitFinalizing  `json:"commit_finalizing"`
	LatestCommit   *commitObservation `json:"latest_commit"`
	CommitCleanup  bool               `json:"commit_cleanup"`
	DeferredRule   *deferredRule      `json:"deferred_rule"`
	KnownHead      *wire.LogPin       `json:"known_head,omitempty"`
}

func (s stateRecord) valid() bool {
	if s.Restoring && (s.Version != 2 || s.Phase != "MATERIALIZING" || s.UpdateCursor == nil || s.Checkout != nil) {
		return false
	}
	if !validCommitState(s) {
		return false
	}
	if s.RetiredPackage != nil && (!s.RetiredPackage.valid() || s.Phase != "READY" || (s.Package != nil && s.Package.ID == s.RetiredPackage.ID) || (s.Rejected != nil && s.Rejected.ID == s.RetiredPackage.ID) || s.Cleanup != nil || s.Disposition != nil || s.CommitCleanup) {
		return false
	}
	if !s.Cleanup.valid(s) {
		return false
	}
	if s.UpdateCursor != nil {
		n, ok := parseDecimal(*s.UpdateCursor)
		if !ok || n > 2*history.MaxEntries || s.Phase != "MATERIALIZING" || s.Base == nil || s.Checkout != nil || s.Transition == nil || s.Rejected != nil || s.Disposition != nil {
			return false
		}
	}
	if s.InitTarget != nil && (s.Phase != "INITIALIZING" || s.Checkout != nil || !s.InitTarget.valid() || s.InitTarget.Sequence != "0") {
		return false
	}
	if s.Checkout != nil {
		n, ok := parseDecimal(s.Checkout.Cursor)
		if s.Phase != "MATERIALIZING" || s.Base != nil || !ok || n > history.MaxEntries || s.Checkout.Dirs == nil || uint64(len(s.Checkout.Dirs)) > n {
			return false
		}
		if s.Checkout.Log != nil && (len(s.Checkout.Dirs) != 0 || !validDigest(*s.Checkout.Log)) {
			return false
		}
		for _, dir := range s.Checkout.Dirs {
			if !dir.valid() {
				return false
			}
		}
	}
	if (s.Version != 1 && s.Version != 2) || !validUUID(s.Workspace) || (s.Version == 1 && !validAbsolute(s.RootPath)) || (s.Version == 2 && !history.ValidStrandName(s.RootPath)) || !s.Root.valid() ||
		!validUUID(s.Repository) || !validUUID(s.Strand) || !validUUID(s.Principal) ||
		!validBinding(s.Authority) || s.Profile == "" || len(s.Profile) > 1024 ||
		strings.ContainsRune(s.Profile, 0) || !s.Base.valid() || s.Carry == nil ||
		len(s.Carry) > history.MaxLiveAssets {
		return false
	}
	if s.KnownHead != nil {
		n, ok := parseDecimal(s.KnownHead.Sequence)
		if s.Version != 2 || !validUUID(s.KnownHead.RevisionID) || !ok || n > history.MaxRevisions {
			return false
		}
	}
	if s.Version == 2 && s.Base != nil && s.KnownHead == nil {
		return false
	}
	for i, p := range s.Carry {
		if p == ".dotignore" || history.ValidatePath(p) != nil || (i > 0 && s.Carry[i-1] >= p) {
			return false
		}
	}
	for _, a := range []*artifactRef{s.Package, s.Pending, s.Transition, s.Disposition, s.Rejected, s.Deferred} {
		if !a.valid() {
			return false
		}
	}
	switch s.Phase {
	case "INITIALIZING":
		return s.Base == nil && s.Package == nil && s.Pending == nil && s.Transition == nil &&
			s.Disposition == nil && s.Rejected == nil && s.Deferred == nil && len(s.Carry) == 0
	case "READY":
		return s.Base != nil && s.Pending == nil && s.Transition == nil
	case "MATERIALIZING":
		return s.Transition != nil && s.Package == nil && s.Pending == nil && (s.Checkout == nil || s.Base == nil && s.Disposition == nil && s.Rejected == nil && s.Deferred == nil && len(s.Carry) == 0) && (s.UpdateCursor != nil || s.Checkout != nil)
	case "PENDING":
		return s.Base != nil && s.Package != nil && s.Pending != nil && s.Transition == nil
	case "TERMINAL_FINALIZING":
		return s.Base != nil && s.Package != nil && s.Pending != nil && s.Disposition != nil && s.Finalization != nil && s.Transition == nil
	case "BLOCKED":
		// Retain any known evidence. No operations authorized here.
		return true
	default:
		return false
	}
}

func encodeState(s stateRecord) ([]byte, error) {
	if !s.valid() {
		return nil, ErrRecordJSON
	}
	return json.Marshal(s)
}

func decodeState(raw []byte) (stateRecord, error) {
	var s stateRecord
	if err := decodeStrictJSON(raw, &s); err != nil {
		return stateRecord{}, err
	}
	canonical, err := encodeState(s)
	if err != nil || !bytes.Equal(canonical, raw) {
		return stateRecord{}, ErrRecordJSON
	}
	return s, nil
}

func (s stateRecord) matchesLive(live *Root) bool {
	if s.Version == 2 {
		return s.RootPath == filepath.Base(live.path) && s.Root.Device == decimalText(live.id.Device) && s.Root.Inode == decimalText(live.id.Inode)
	}
	return s.RootPath == live.path && s.Root == rootRecord(live.id)
}
func (s stateRecord) checkedRequest(q *wire.SnapshotRequest) {
	if s.Version != 2 {
		return
	}
	q.CheckHead = true
	if s.KnownHead != nil {
		q.KnownRevision = s.KnownHead.RevisionID
		q.KnownSequence = s.KnownHead.Sequence
	}
}
func (s *stateRecord) acceptCheckedHead(m wire.SnapshotManifest) error {
	if s.Version != 2 {
		return nil
	}
	n, ok := parseDecimal(m.CheckedSequence)
	if !ok || !validUUID(m.CheckedHead) || n < m.Sequence {
		return history.ErrIntegrity
	}
	if s.KnownHead != nil {
		old, _ := parseDecimal(s.KnownHead.Sequence)
		if n < old || n == old && m.CheckedHead != s.KnownHead.RevisionID {
			return history.ErrIntegrity
		}
	}
	s.KnownHead = &wire.LogPin{RevisionID: m.CheckedHead, Sequence: m.CheckedSequence}
	return nil
}
