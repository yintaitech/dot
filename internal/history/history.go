// Package history is the internal E1 structural history verifier.
// It does not authenticate callers, accept requests or expose a public API.
package history

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/yintaitech/dot/internal/e4metrics"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/yintaitech/dot/internal/binding"
)

var ErrIntegrity = errors.New("INTEGRITY_ERROR")
var ErrLimit = errors.New("LIMIT_EXCEEDED")

const (
	MaxAssetBytes  = 16 * 1024 * 1024
	MaxChangeBytes = 64 * 1024 * 1024
	MaxChanges     = 1000
	MaxRuleBytes   = 65536
	MaxLiveAssets  = 10000
	MaxLiveBytes   = 256 * 1024 * 1024
	MaxEntries     = 100000
	MaxRevisions   = 100000
	MaxTransitions = 1000000
)

type UUID [16]byte

func ParseUUID(s string) (UUID, error) {
	var id UUID
	if len(s) != 36 || s[8] != '-' || s[13] != '-' || s[18] != '-' || s[23] != '-' {
		return id, fmt.Errorf("%w: UUID syntax", ErrIntegrity)
	}
	b, err := hex.DecodeString(strings.ReplaceAll(s, "-", ""))
	if err != nil || len(b) != 16 || s != strings.ToLower(s) {
		return id, fmt.Errorf("%w: UUID syntax", ErrIntegrity)
	}
	copy(id[:], b)
	return id, nil
}

type Scope struct{ Repository, Strand UUID }
type Content struct {
	Digest binding.Digest
	Length uint64
}
type Transaction struct {
	ID, Owner, Request UUID
	Base               uint64
	Input              binding.Digest
	Metadata           []byte // nil is SQL NULL; empty present distinct
}
type Revision struct {
	ID              UUID
	Sequence, Count uint64
	Digest          binding.Digest
	Transaction     *Transaction
}
type Transition struct {
	Asset, Version UUID
	Path           string
	Created        uint64
	Content        *Content // nil denotes tombstone
}
type Record struct {
	Asset, Version UUID
	Path           string
	Operation      byte
	Prior          *UUID
	Content        *Content
}
type Entry struct {
	Asset, Version UUID
	Content        Content
}
type Version struct {
	Asset, Version UUID
	Path           string
	Sequence       uint64
	Revision       UUID
	Content        *Content
}
type Change struct {
	Path          string
	Before, After *Entry
	Operation     byte
}

func bad(s string) error { return fmt.Errorf("%w: %s", ErrIntegrity, s) }

// ValidateRelativePath checks a physical relative path/component without
// applying asset-root reserved names. Use ValidatePath for complete
// logical asset paths; subordinate anchored filesystem handles use this.
func ValidateRelativePath(path string) error {
	if !utf8.ValidString(path) || len(path) == 0 || len(path) > 1024 {
		return bad("path bytes")
	}
	parts := strings.Split(path, "/")
	if len(parts) > 32 {
		return bad("path scope/depth")
	}
	for _, p := range parts {
		if p == "" || p == "." || p == ".." || len(p) > 255 {
			return bad("path component")
		}
		for _, r := range p {
			if r < 32 || r == 127 || r == '\\' {
				return bad("path control")
			}
		}
	}
	return nil
}

func ValidatePath(path string) error {
	if err := ValidateRelativePath(path); err != nil {
		return err
	}
	parts := strings.Split(path, "/")
	if parts[0] == ".dot" || (parts[0] == ".dotignore" && len(parts) > 1) {
		return bad("path scope/depth")
	}
	return nil
}

func ValidateManifest(live map[string]Entry) error {
	defer e4metrics.Start("manifest_validation").Done()
	e4metrics.Count("manifest_live_entries", uint64(len(live)))
	if len(live) > MaxLiveAssets {
		return ErrLimit
	}
	dirs := map[string]struct{}{}
	var size uint64
	for path, e := range live {
		if err := ValidatePath(path); err != nil {
			return err
		}
		if e.Content.Length > MaxAssetBytes || (path == ".dotignore" && e.Content.Length > MaxRuleBytes) {
			return ErrLimit
		}
		size += e.Content.Length
		if size > MaxLiveBytes {
			return ErrLimit
		}
		for i := strings.IndexByte(path, '/'); i >= 0; {
			parent := path[:i]
			if _, ok := live[parent]; ok {
				return bad("file ancestor conflict")
			}
			dirs[parent] = struct{}{}
			n := strings.IndexByte(path[i+1:], '/')
			if n < 0 {
				break
			}
			i += n + 1
		}
		if len(live)+len(dirs) > MaxEntries {
			return ErrLimit
		}
	}
	e4metrics.Count("manifest_ancestor_entries", uint64(len(dirs)))
	return nil
}

// Commitment is the exact DD-01 V2 encoding. Expected records must be
// prepared independently before E2 insertion; verification reconstructs them.
func Commitment(scope Scope, r Revision, records []Record) (binding.Digest, error) {
	defer e4metrics.Start("commitment").Done()
	var zero binding.Digest
	if r.Sequence > MaxRevisions || r.Count != uint64(len(records)) || r.Count > MaxChanges {
		return zero, bad("revision count")
	}
	buf := binding.Join(binding.Tag("DOT-REVISION-CHANGES-V2"), scope.Repository[:], scope.Strand[:], r.ID[:], binding.U64(r.Sequence), binding.U64(r.Count))
	if r.Sequence == 0 {
		if r.Transaction != nil || r.Count != 0 {
			return zero, bad("genesis header")
		}
		buf = append(buf, 0)
	} else {
		t := r.Transaction
		if t == nil || r.Count == 0 || t.Base != r.Sequence-1 {
			return zero, bad("transaction header")
		}
		buf = append(buf, binding.Join([]byte{1}, t.ID[:], t.Owner[:], t.Request[:], binding.U64(t.Base), t.Input[:], binding.MetadataBinding(t.Metadata))...)
	}
	var previous UUID
	for i, x := range records {
		if i > 0 && bytes.Compare(previous[:], x.Asset[:]) >= 0 {
			return zero, bad("record order")
		}
		previous = x.Asset
		if err := ValidatePath(x.Path); err != nil {
			return zero, err
		}
		if !(x.Operation == 1 && x.Prior == nil && x.Content != nil || x.Operation == 2 && x.Prior != nil && x.Content != nil || x.Operation == 3 && x.Prior != nil && x.Content == nil) {
			return zero, bad("record flags")
		}
		buf = append(buf, binding.Join(x.Asset[:], x.Version[:], []byte{x.Operation}, binding.LengthBytes([]byte(x.Path)))...)
		if x.Prior == nil {
			buf = append(buf, 0)
		} else {
			buf = append(buf, 1)
			buf = append(buf, x.Prior[:]...)
		}
		if x.Content == nil {
			buf = append(buf, 0)
		} else {
			buf = append(buf, binding.Join([]byte{1}, x.Content.Digest[:], binding.U64(x.Content.Length))...)
		}
	}
	return binding.Hash(buf), nil
}

// Verifier incrementally consumes complete revision groups in sequence. It
// retains only current live state, identity sets and version index; it is not
// a persisted projection. Failed instances are poisoned, never used for reads.
type assetIdentity struct {
	Path    string
	Created uint64
}
type Verifier struct {
	scope        Scope
	next         uint64
	live         map[string]Entry
	assets       map[UUID]assetIdentity
	versions     map[UUID]Version
	revisions    map[UUID]uint64
	transactions map[UUID]struct{}
	requests     map[[2]UUID]struct{}
	transitions  uint64
	failed       bool
}

func NewVerifier(scope Scope) *Verifier {
	return &Verifier{scope: scope, live: map[string]Entry{}, assets: map[UUID]assetIdentity{}, versions: map[UUID]Version{}, revisions: map[UUID]uint64{}, transactions: map[UUID]struct{}{}, requests: map[[2]UUID]struct{}{}}
}
func (v *Verifier) Add(r Revision, rows []Transition) (err error) {
	if v.failed {
		return bad("failed verifier")
	}
	defer func() {
		if err != nil {
			v.failed = true
		}
	}()
	if r.Sequence != v.next || r.Sequence > MaxRevisions || r.Count != uint64(len(rows)) || len(rows) > MaxChanges || v.transitions+r.Count > MaxTransitions {
		return bad("sequence/count/limit")
	}
	if _, ok := v.revisions[r.ID]; ok {
		return bad("duplicate revision")
	}
	if t := r.Transaction; t != nil {
		if _, ok := v.transactions[t.ID]; ok {
			return bad("duplicate transaction")
		}
		k := [2]UUID{t.Owner, t.Request}
		if _, ok := v.requests[k]; ok {
			return bad("duplicate request")
		}
	}
	// Reconstruct all records from the preceding state, before applying changes.
	records := make([]Record, 0, len(rows))
	remove := map[string]struct{}{}
	add := map[string]Entry{}
	newAssets := map[UUID]assetIdentity{}
	newVersions := map[UUID]Version{}
	var changedBytes uint64
	for _, x := range rows {
		if err = ValidatePath(x.Path); err != nil {
			return err
		}
		if _, ok := v.versions[x.Version]; ok {
			return bad("reused version")
		}
		if _, ok := newVersions[x.Version]; ok {
			return bad("duplicate version")
		}
		rec := Record{Asset: x.Asset, Version: x.Version, Path: x.Path, Content: x.Content}
		known, exists := v.assets[x.Asset]
		if exists && known.Path == x.Path {
			x.Path = known.Path
		}
		old, live := v.live[x.Path]
		if !exists {
			if x.Created != r.Sequence || x.Content == nil {
				return bad("missing creation")
			}
			if _, ok := newAssets[x.Asset]; ok {
				return bad("duplicate asset")
			}
			newAssets[x.Asset] = assetIdentity{x.Path, x.Created}
			rec.Operation = 1
		} else {
			if known.Path != x.Path || known.Created != x.Created || !live || old.Asset != x.Asset || x.Created == 0 || x.Created >= r.Sequence {
				return bad("resurrection or identity mismatch")
			}
			prior := old.Version
			rec.Prior = &prior
			remove[x.Path] = struct{}{}
			if x.Content == nil {
				rec.Operation = 3
			} else {
				if *x.Content == old.Content {
					return bad("no-net-change transition")
				}
				rec.Operation = 2
			}
		}
		if x.Content != nil {
			if x.Content.Length > MaxAssetBytes || (x.Path == ".dotignore" && x.Content.Length > MaxRuleBytes) {
				return bad("asset length")
			}
			changedBytes += x.Content.Length
			if changedBytes > MaxChangeBytes {
				return bad("transaction bytes")
			}
			if _, ok := add[x.Path]; ok {
				return bad("duplicate live path")
			}
			add[x.Path] = Entry{Asset: x.Asset, Version: x.Version, Content: *x.Content}
		}
		var saved *Content
		if x.Content != nil {
			cp := *x.Content
			saved = &cp
		}
		newVersions[x.Version] = Version{Asset: x.Asset, Version: x.Version, Path: x.Path, Sequence: r.Sequence, Revision: r.ID, Content: saved}
		records = append(records, rec)
	}
	sort.Slice(records, func(i, j int) bool { return bytes.Compare(records[i].Asset[:], records[j].Asset[:]) < 0 })
	digest, e := Commitment(v.scope, r, records)
	if e != nil {
		return e
	}
	if digest != r.Digest {
		return bad("revision commitment")
	}
	// A path may not be deleted and recreated in the same accepted revision:
	// net effect at an existing path is a MODIFY with the original Asset ID.
	for path, e := range add {
		if old, ok := v.live[path]; ok && old.Asset != e.Asset {
			return bad("same-revision identity replacement")
		}
	}
	for path := range remove {
		delete(v.live, path)
	}
	for path, e := range add {
		v.live[path] = e
	}
	if e := ValidateManifest(v.live); e != nil {
		return bad("final manifest: " + e.Error())
	}
	for id, path := range newAssets {
		v.assets[id] = path
	}
	for id, x := range newVersions {
		v.versions[id] = x
	}
	v.revisions[r.ID] = r.Sequence
	if t := r.Transaction; t != nil {
		v.transactions[t.ID] = struct{}{}
		v.requests[[2]UUID{t.Owner, t.Request}] = struct{}{}
	}
	v.transitions += r.Count
	v.next++
	return nil
}
func (v *Verifier) Snapshot(pin UUID, seq uint64) (map[string]Entry, error) {
	if v.failed || v.next == 0 || v.next-1 != seq {
		return nil, bad("incomplete prefix")
	}
	if n, ok := v.revisions[pin]; !ok || n != seq {
		return nil, bad("pin mismatch")
	}
	out := make(map[string]Entry, len(v.live))
	for p, e := range v.live {
		out[p] = e
	}
	return out, nil
}
func (v *Verifier) Version(id UUID) (Version, bool) {
	if v.failed || v.next == 0 {
		return Version{}, false
	}
	x, ok := v.versions[id]
	if x.Content != nil {
		c := *x.Content
		x.Content = &c
	}
	return x, ok
}
func (v *Verifier) AssetCount() int { return len(v.assets) }
func (v *Verifier) Contents() map[binding.Digest]uint64 {
	out := map[binding.Digest]uint64{}
	if v.failed || v.next == 0 {
		return out
	}
	for _, x := range v.versions {
		if x.Content != nil {
			out[x.Content.Digest] = x.Content.Length
		}
	}
	return out
}
func (v *Verifier) TransitionCount() uint64 { return v.transitions }

// Diff reports identity replacement as DELETE + ADD, not a rename.
func Diff(before, after map[string]Entry) []Change {
	paths := map[string]struct{}{}
	for p := range before {
		paths[p] = struct{}{}
	}
	for p := range after {
		paths[p] = struct{}{}
	}
	ordered := make([]string, 0, len(paths))
	for p := range paths {
		ordered = append(ordered, p)
	}
	sort.Strings(ordered)
	out := []Change{}
	for _, p := range ordered {
		b, bok := before[p]
		a, aok := after[p]
		switch {
		case bok && aok && b.Asset != a.Asset:
			out = append(out, Change{Path: p, Before: &b, Operation: 3}, Change{Path: p, After: &a, Operation: 1})
		case bok && aok && b != a:
			out = append(out, Change{Path: p, Before: &b, After: &a, Operation: 2})
		case bok && !aok:
			out = append(out, Change{Path: p, Before: &b, Operation: 3})
		case !bok && aok:
			out = append(out, Change{Path: p, After: &a, Operation: 1})
		}
	}
	return out
}

func CheckContent(c Content, data []byte) error {
	if uint64(len(data)) != c.Length || binding.Hash(data) != c.Digest {
		return bad("content bytes")
	}
	return nil
}

func (v *Verifier) AssetVersions(id UUID) ([]Version, bool) {
	if v.failed || v.next == 0 {
		return nil, false
	}
	if _, ok := v.assets[id]; !ok {
		return nil, false
	}
	out := []Version{}
	for vid, x := range v.versions {
		if x.Asset == id {
			item, _ := v.Version(vid)
			out = append(out, item)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Sequence < out[j].Sequence })
	return out, true
}
func (v *Verifier) RevisionSequence(id UUID) (uint64, bool) {
	if v.failed || v.next == 0 {
		return 0, false
	}
	n, ok := v.revisions[id]
	return n, ok
}
func (v *Verifier) RevisionVersions(seq uint64) []Version {
	if v.failed || v.next == 0 || seq >= v.next {
		return nil
	}
	out := []Version{}
	for vid, x := range v.versions {
		if x.Sequence == seq {
			item, _ := v.Version(vid)
			out = append(out, item)
		}
	}
	sort.Slice(out, func(i, j int) bool { return bytes.Compare(out[i].Asset[:], out[j].Asset[:]) < 0 })
	return out
}

type VersionComparison struct {
	From, To  Version
	Operation string
	Changes   []Change
}

func CompareVersions(from, to Version) VersionComparison {
	result := VersionComparison{From: from, To: to, Operation: "UNCHANGED", Changes: []Change{}}
	entry := func(v Version) *Entry {
		if v.Content == nil {
			return nil
		}
		return &Entry{Asset: v.Asset, Version: v.Version, Content: *v.Content}
	}
	b, a := entry(from), entry(to)
	if from.Asset != to.Asset {
		result.Operation = "DIFFERENT_IDENTITIES"
		if b != nil {
			result.Changes = append(result.Changes, Change{Path: from.Path, Before: b, Operation: 3})
		}
		if a != nil {
			result.Changes = append(result.Changes, Change{Path: to.Path, After: a, Operation: 1})
		}
	} else {
		switch {
		case b == nil && a != nil:
			result.Operation = "ADDED"
			result.Changes = append(result.Changes, Change{Path: to.Path, After: a, Operation: 1})
		case b != nil && a == nil:
			result.Operation = "DELETED"
			result.Changes = append(result.Changes, Change{Path: from.Path, Before: b, Operation: 3})
		case b != nil && a != nil && b.Content != a.Content:
			result.Operation = "MODIFIED"
			result.Changes = append(result.Changes, Change{Path: to.Path, Before: b, After: a, Operation: 2})
		}
	}
	return result
}
