//go:build linux

package workspace

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/store"
	"github.com/yintaitech/dot/internal/wire"
)

var errReviewMismatch = errors.New("REVIEW_MISMATCH")

// sessionAssociation is populated by the trusted authenticated transport,
// never by CLI assertions. Until succession is verified, only the exact
// original authority is supported. This is not a grant or wire receipt.
type sessionAssociation struct {
	Authority string
	Principal string
}

type pendingRecord struct {
	Version    int         `json:"version"`
	Binding    int         `json:"binding_version"`
	Workspace  string      `json:"workspace_uuid"`
	Repository string      `json:"repository"`
	Strand     string      `json:"strand"`
	Owner      string      `json:"owner"`
	Request    string      `json:"request"`
	Authority  string      `json:"authority_binding"`
	Profile    string      `json:"profile_hint"`
	Base       baseRef     `json:"base"`
	Package    artifactRef `json:"package"`
	Asset      string      `json:"asset_digest"`
	Input      string      `json:"input_digest"`
	Descriptor contentRef  `json:"descriptor"`
	Metadata   *contentRef `json:"metadata"`
}

type pendingView struct {
	Record     pendingRecord
	Input      store.Input
	Descriptor []byte
	Metadata   []byte
	Expansion  []string
}

func contentPointer(data []byte) contentRef {
	return contentRef{Length: decimalText(uint64(len(data))), Digest: digestText(data)}
}

func checkContentPointer(c contentRef, data []byte) bool {
	return c == contentPointer(data)
}

func digestFromText(s string) (binding.Digest, error) {
	var d binding.Digest
	if !validDigest(s) {
		return d, history.ErrIntegrity
	}
	raw, _ := hex.DecodeString(s)
	copy(d[:], raw)
	return d, nil
}

// bindPending recomputes the full approved digest from exact frozen A and
// final metadata. DecodeInput is the independent authority-side parser.
// No metadata-only or asset-only digest can substitute for input_digest.
func bindPending(s stateRecord, view *frozenView, metadata []byte, expect binding.Digest) (pendingView, error) {
	var zero pendingView
	if s.Base == nil || s.Package == nil || view == nil || s.Phase != "READY" ||
		view.Package.Request != s.Package.ID || view.Package.Asset != digestText(view.Descriptor) {
		return zero, ErrUnsafe
	}
	full := binding.InputDigest(binding.Hash(view.Descriptor), metadata)
	if full != expect {
		return zero, errReviewMismatch
	}
	descriptor := binding.Descriptor(view.Descriptor, metadata)
	repo, _ := history.ParseUUID(s.Repository)
	strand, _ := history.ParseUUID(s.Strand)
	owner, _ := history.ParseUUID(s.Principal)
	in, err := store.DecodeInput(descriptor, metadata, full, history.Scope{Repository: repo, Strand: strand}, store.Actor{Principal: owner})
	if err != nil {
		return zero, err
	}
	if uuidText(in.Request) != s.Package.ID || uuidText(in.Base.ID) != s.Base.Revision ||
		decimalText(in.Base.Sequence) != s.Base.Sequence || hex.EncodeToString(in.Baseline[:]) != s.Base.ManifestDigest {
		return zero, history.ErrIntegrity
	}
	p := pendingRecord{
		Version: 1, Binding: 2, Workspace: s.Workspace, Repository: s.Repository,
		Strand: s.Strand, Owner: s.Principal, Request: s.Package.ID, Authority: s.Authority,
		Profile: s.Profile, Base: *s.Base, Package: *s.Package, Asset: view.Package.Asset,
		Input: hex.EncodeToString(full[:]), Descriptor: contentPointer(descriptor),
	}
	if metadata != nil {
		c := contentPointer(metadata)
		p.Metadata = &c
	}
	return pendingView{Record: p, Input: in, Descriptor: descriptor, Metadata: bytes.Clone(metadata),
		Expansion: append([]string{}, view.Package.Expansion...)}, nil
}

// loadPending verifies the original protected correlation and all retained
// package bytes. It never allocates a key, scans live data or sends anything.
// The caller must establish the registry/anchor durability barrier first.
func loadPending(ctx context.Context, d *RecordDir, s stateRecord, sync bool) (*pendingView, error) {
	if s.Pending == nil || s.Package == nil || s.Base == nil ||
		(s.Phase != "PENDING" && s.Phase != "TERMINAL_FINALIZING") {
		return nil, ErrUnsafe
	}
	base, err := readBase(ctx, d, s)
	if sync {
		base, err = syncTarget(ctx, d, s, *s.Base)
	}
	if err != nil {
		return nil, err
	}
	frozen, err := readFrozen(ctx, d, s, base, sync)
	if err != nil {
		return nil, err
	}
	parent, err := openChild(d.root, "pending")
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	names, err := parent.List(".", 1)
	if err != nil || len(names) != 1 || names[0] != s.Pending.ID {
		return nil, ErrUnsafe
	}
	root, err := openChild(parent, s.Pending.ID)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	raw, err := root.ReadFile("manifest", history.MaxAssetBytes)
	if err != nil || digestText(raw) != s.Pending.Digest {
		return nil, history.ErrIntegrity
	}
	var p pendingRecord
	if err := decodeStrictJSON(raw, &p); err != nil {
		return nil, err
	}
	expect, err := digestFromText(p.Input)
	if err != nil {
		return nil, err
	}
	descriptor, err := root.ReadFile("descriptor", 2*1024*1024)
	if err != nil || !checkContentPointer(p.Descriptor, descriptor) {
		return nil, history.ErrIntegrity
	}
	var metadata []byte
	names = []string{"descriptor", "manifest"}
	if p.Metadata != nil {
		metadata, err = root.ReadFile("metadata", 36928)
		if err != nil || !checkContentPointer(*p.Metadata, metadata) {
			return nil, history.ErrIntegrity
		}
		names = append(names, "metadata")
	}
	actualNames, err := root.List(".", len(names))
	if err != nil || !sameJSON(actualNames, names) {
		return nil, history.ErrIntegrity
	}
	ready := s
	ready.Phase = "READY"
	ready.Pending = nil
	ready.Disposition = nil
	ready.Finalization = nil
	expected, err := bindPending(ready, frozen, metadata, expect)
	if err != nil || !sameJSON(p, expected.Record) || !bytes.Equal(descriptor, expected.Descriptor) {
		return nil, history.ErrIntegrity
	}
	canonical, err := json.Marshal(expected.Record)
	if err != nil || !bytes.Equal(canonical, raw) {
		return nil, history.ErrIntegrity
	}
	if sync {
		for _, name := range names {
			data := raw
			if name == "descriptor" {
				data = descriptor
			} else if name == "metadata" {
				data = metadata
			}
			if err := freezeSyncFile(root, name, data); err != nil {
				return nil, err
			}
		}
		if err := syncDir(root); err != nil {
			return nil, err
		}
		parent, err := openChild(d.root, "pending")
		if err != nil {
			return nil, err
		}
		err = syncDir(parent)
		parent.Close()
		if err != nil {
			return nil, err
		}
	}
	return &expected, nil
}

// prepareGuardedPending is the local pre-send publication boundary. No
// accepting transport call is made here. A successful return may be used
// for the FIRST send only by the same authenticated, locked coordinator.
// A reopened pending state is recovery-only, never a resend instruction.
// The host coordinator must verify registry, reachable base and anchors.
func prepareGuardedPending(ctx context.Context, d *RecordDir, live *Root, session sessionAssociation, metadata []byte, expect binding.Digest) (*pendingView, error) {
	if d.lock < 0 || !d.exclusive || d.uncertain || !disjoint(d.root.path, live.path) ||
		d.root.id.Device != live.id.Device || d.root.id.Mount != live.id.Mount {
		return nil, ErrUnsafe
	}
	raw, err := d.ReadRecord()
	if err != nil {
		return nil, err
	}
	s, err := decodeState(raw)
	if err != nil || s.Phase != "READY" || s.Package == nil || s.Pending != nil ||
		s.RootPath != live.path || s.Root != rootRecord(live.id) ||
		s.Rejected != nil || s.Disposition != nil || s.Cleanup != nil || s.RetiredPackage != nil || s.CommitCleanup {
		return nil, ErrUnsafe
	}
	if session.Authority != s.Authority || session.Principal != s.Principal {
		return nil, store.ErrUnknown
	}
	base, err := syncTarget(ctx, d, s, *s.Base)
	if err != nil {
		return nil, err
	}
	if err := verifyFreezeSlot(ctx, d, s, base); err != nil {
		return nil, err
	}
	view, err := readFrozen(ctx, d, s, base, true)
	if err != nil {
		return nil, err
	}
	pending, err := bindPending(s, view, metadata, expect)
	if err != nil {
		return nil, err
	}
	if err := reclaimReadyRecordTemps(ctx, d, s); err != nil {
		return nil, err
	}
	// Reserve the exact pending payloads and space for the accepted
	// candidate generation BEFORE an accepting transport may send.
	pendingPayload, err := json.Marshal(pending.Record)
	if err != nil {
		return nil, err
	}
	plan := storagePlan{dirs: 3}
	plan.file(uint64(len(pendingPayload)))
	plan.file(uint64(len(pending.Descriptor)))
	if pending.Metadata != nil {
		plan.file(uint64(len(pending.Metadata)))
	}
	if err := plan.frozenTree(view.Package.Candidate); err != nil {
		return nil, err
	}
	plan.file(history.MaxAssetBytes)
	if err := preflightProtected(ctx, d, plan, storagePlan{}); err != nil {
		return nil, err
	}
	// Verify all base bytes and manifest before publishing a new dependency.
	g, err := openChild(d.root, "generations/"+s.Base.Generation.ID)
	if err != nil {
		return nil, err
	}
	defer g.Close()
	tree, err := openChild(g, "files")
	if err != nil {
		return nil, err
	}
	defer tree.Close()
	if _, err := readFrozenTree(ctx, tree, frozenItems(base), true); err != nil {
		return nil, err
	}
	manifest, err := g.ReadFile("manifest", history.MaxAssetBytes)
	if err != nil || digestText(manifest) != s.Base.Generation.Digest {
		return nil, history.ErrIntegrity
	}
	if err := freezeSyncFile(g, "manifest", manifest); err != nil {
		return nil, err
	}
	if err := syncDir(g); err != nil {
		return nil, err
	}
	parent, err := optionalChild(d.root, "pending")
	if err != nil {
		return nil, err
	}
	if parent == nil {
		parent, err = mkdirGeneration(d.root, "pending")
		if err != nil {
			return nil, err
		}
	}
	defer parent.Close()
	if err := syncDir(d.root); err != nil {
		return nil, err
	}
	for _, name := range []string{"generations", "packages", "pending"} {
		dir, err := openChild(d.root, name)
		if err != nil {
			return nil, err
		}
		err = syncDir(dir)
		dir.Close()
		if err != nil {
			return nil, err
		}
	}
	if err := d.syncSelectedRecord(raw); err != nil {
		return nil, err
	}
	// Orphan pending artifacts are evidence, not permission for a new key.
	if _, err := parent.List(".", 0); err != nil {
		return nil, err
	}
	root, err := mkdirGeneration(parent, pending.Record.Request)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	payload, err := json.Marshal(pending.Record)
	if err != nil {
		return nil, err
	}
	if err := newGenerationFile(root, "descriptor", pending.Descriptor); err != nil {
		return nil, err
	}
	if pending.Metadata != nil {
		if err := newGenerationFile(root, "metadata", pending.Metadata); err != nil {
			return nil, err
		}
	}
	if err := newGenerationFile(root, "manifest", payload); err != nil {
		return nil, err
	}
	if err := syncDir(root); err != nil {
		return nil, err
	}
	if err := syncDir(parent); err != nil {
		return nil, err
	}
	s.Phase = "PENDING"
	s.Pending = &artifactRef{pending.Record.Request, digestText(payload)}
	verified, err := loadPending(ctx, d, s, true)
	if err != nil {
		return nil, err
	}
	next, err := encodeState(s)
	if err != nil {
		return nil, err
	}
	current, err := d.ReadRecord()
	if err != nil || !bytes.Equal(current, raw) {
		return nil, ErrUnsafe
	}
	if err := d.ReplaceRecord(next); err != nil {
		return nil, err
	}
	return verified, nil
}

// terminalReceipt is the internal representation of a fully authenticated
// result. Only the verified wire decoder may construct one for persistence.
// Complete is a precondition, not a substitute for transport verification.
type terminalReceipt struct {
	Complete        bool
	ApprovedServing bool
	Serving         string
	Original        string
	Scope           history.Scope
	Base            *history.UUID
	Outcome         store.Outcome
}

// validateTerminal never treats absence, mismatches or unverified serving
// identity as permanent nonacceptance. The original request is immutable.
func validateTerminal(p pendingView, receipt terminalReceipt) error {
	out := receipt.Outcome
	if !receipt.Complete || receipt.Serving != p.Record.Authority && (!receipt.ApprovedServing || !wire.SameLineageBinding(receipt.Serving, p.Record.Authority)) || receipt.Original != p.Record.Authority ||
		receipt.Scope != p.Input.Scope || out.Owner != p.Input.Owner || out.Request != p.Input.Request {
		return store.ErrUnknown
	}
	if out.Digest != nil && *out.Digest != p.Input.Digest {
		return store.ErrBindingMismatch
	}
	if out.BaseSequence != nil && *out.BaseSequence != p.Input.Base.Sequence {
		return history.ErrIntegrity
	}
	if receipt.Base != nil && *receipt.Base != p.Input.Base.ID {
		return history.ErrIntegrity
	}
	switch out.Status {
	case "ACCEPTED":
		if out.Reason != "ACCEPTED" || out.Digest == nil || out.BaseSequence == nil || receipt.Base == nil ||
			out.Accepted == nil || out.Transaction == nil || out.Accepted.Sequence != p.Input.Base.Sequence+1 ||
			out.Accepted.Sequence > history.MaxRevisions || out.Accepted.ID == p.Input.Base.ID ||
			!validUUID(uuidText(out.Accepted.ID)) || !validUUID(uuidText(*out.Transaction)) || len(p.Input.Changes) == 0 {
			return history.ErrIntegrity
		}
	case "NOT_ACCEPTED":
		if out.Accepted != nil || out.Transaction != nil {
			return history.ErrIntegrity
		}
		if out.Digest == nil {
			if out.Reason != "RESOLVED" || out.BaseSequence != nil || receipt.Base != nil {
				return history.ErrIntegrity
			}
		} else {
			switch out.Reason {
			case "CONFLICT":
			case "NO_CHANGES", "METADATA_ONLY":
				if out.BaseSequence == nil || receipt.Base == nil || len(p.Input.Changes) != 0 ||
					(out.Reason == "NO_CHANGES") != (p.Metadata == nil) {
					return history.ErrIntegrity
				}
			default:
				return history.ErrIntegrity
			}
		}
	default:
		return store.ErrUnknown
	}
	return nil
}

// acceptedFiles reconstructs the exact new protected base from frozen
// candidate bytes, not from the live tree. The caller must supply the
// independently authorized and verified exact accepted revision manifest
// and transaction association, never a later head.
func acceptedFiles(p pendingView, receipt terminalReceipt, pin store.Pin, entries map[string]history.Entry, base, candidate map[string]store.File) (map[string]store.File, error) {
	if err := validateTerminal(p, receipt); err != nil {
		return nil, err
	}
	out := receipt.Outcome
	if out.Status != "ACCEPTED" || *out.Accepted != pin || entries == nil || base == nil || candidate == nil {
		return nil, history.ErrIntegrity
	}
	bm := make(map[string]history.Entry, len(base))
	for path, f := range base {
		if history.CheckContent(f.Entry.Content, f.Bytes) != nil {
			return nil, history.ErrIntegrity
		}
		bm[path] = f.Entry
	}
	expected, err := p.Input.Candidate(bm)
	if err != nil || len(entries) != len(expected) || len(candidate) != len(expected) {
		return nil, history.ErrIntegrity
	}
	if err := history.ValidateManifest(entries); err != nil {
		return nil, err
	}
	assets := map[history.UUID]bool{}
	versions := map[history.UUID]bool{}
	priorAssets := map[history.UUID]bool{}
	priorVersions := map[history.UUID]bool{}
	for _, f := range base {
		priorAssets[f.Entry.Asset] = true
		priorVersions[f.Entry.Version] = true
	}
	files := make(map[string]store.File, len(entries))
	for path, c := range expected {
		entry, ok := entries[path]
		f, frozen := candidate[path]
		if !ok || !frozen || entry.Content != c || f.Entry.Content != c || history.CheckContent(c, f.Bytes) != nil ||
			!validUUID(uuidText(entry.Asset)) || !validUUID(uuidText(entry.Version)) || assets[entry.Asset] || versions[entry.Version] {
			return nil, history.ErrIntegrity
		}
		old, tracked := base[path]
		if tracked {
			if entry.Asset != old.Entry.Asset ||
				(old.Entry.Content == c && entry.Version != old.Entry.Version) ||
				(old.Entry.Content != c && priorVersions[entry.Version]) {
				return nil, history.ErrIntegrity
			}
		} else if priorAssets[entry.Asset] || priorVersions[entry.Version] {
			return nil, history.ErrIntegrity
		}
		assets[entry.Asset], versions[entry.Version] = true, true
		files[path] = store.File{Entry: entry, Bytes: bytes.Clone(f.Bytes)}
	}
	return files, nil
}

// pendingCandidate loads only the frozen candidate. No lookup through a
// live path or mutable caller-provided candidate is permitted.
func pendingCandidate(ctx context.Context, d *RecordDir, p pendingView) (map[string]store.File, error) {
	root, err := openChild(d.root, filepath.Join("packages", p.Record.Package.ID))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	raw, err := root.ReadFile("manifest", history.MaxAssetBytes)
	if err != nil || digestText(raw) != p.Record.Package.Digest {
		return nil, history.ErrIntegrity
	}
	var m frozenPackage
	if err := decodeStrictJSON(raw, &m); err != nil {
		return nil, err
	}
	c, err := openChild(root, "candidate")
	if err != nil {
		return nil, err
	}
	defer c.Close()
	return readFrozenTree(ctx, c, m.Candidate, false)
}
