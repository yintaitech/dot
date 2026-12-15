//go:build linux

package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"

	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/store"
	"github.com/yintaitech/dot/internal/wire"
)

// The observation is selected by the protected state envelope. It contains
// the original independent input association even for an unbound barrier.
type commitObservation struct {
	Record pendingRecord    `json:"original"`
	End    wire.RecoveryEnd `json:"end"`
}

type commitFinalizing struct {
	Observation commitObservation `json:"observation"`
	Target      *baseRef          `json:"target"`
}

type deferredRule struct {
	Origin  string `json:"accepted_revision"`
	Present bool   `json:"present"`
	Bytes   []byte `json:"bytes"`
}

func observationRef(o commitObservation) (*artifactRef, error) {
	raw, err := json.Marshal(o)
	if err != nil {
		return nil, err
	}
	return &artifactRef{o.Record.Request, digestText(raw)}, nil
}

func (o commitObservation) valid(s stateRecord) bool {
	p, e := o.Record, o.End
	if p.Version != 1 || p.Binding != 2 || p.Workspace != s.Workspace || p.Repository != s.Repository ||
		p.Strand != s.Strand || p.Owner != s.Principal || p.Authority != s.Authority || p.Profile != s.Profile ||
		!p.Base.valid() || !p.Package.valid() || p.Package.ID != p.Request || !validUUID(p.Request) ||
		!validDigest(p.Asset) || !validDigest(p.Input) || !p.Descriptor.valid(wire.MaxCommitDescriptor) ||
		!p.Metadata.valid(wire.MaxCommitMetadata) || e.Status == "UNKNOWN" ||
		e.Repository != p.Repository || e.Strand != p.Strand || e.Owner != p.Owner || e.Request != p.Request ||
		e.Original != p.Authority || !wire.SameLineageBinding(e.Serving, p.Authority) || e.Input != nil && *e.Input != p.Input ||
		e.Base != nil && *e.Base != p.Base.Revision || e.BaseSeq != nil && *e.BaseSeq != p.Base.Sequence {
		return false
	}
	return wire.WriteRecoveryEnd(func(wire.Frame) error { return nil }, e) == nil
}

func validCommitState(s stateRecord) bool {
	if s.LatestCommit != nil && !s.LatestCommit.valid(s) {
		return false
	}
	if s.CommitCleanup && (s.Phase != "READY" || s.LatestCommit == nil || s.Base == nil ||
		s.Package != nil || s.Pending != nil || s.Finalization != nil || s.Cleanup != nil || s.RetiredPackage != nil) {
		return false
	}
	if s.Finalization != nil {
		f := s.Finalization
		ref, err := observationRef(f.Observation)
		if s.Phase != "TERMINAL_FINALIZING" || s.Base == nil || s.Pending == nil || s.Package == nil ||
			!f.Observation.valid(s) || err != nil || s.Disposition == nil || *s.Disposition != *ref ||
			f.Observation.Record.Request != s.Pending.ID || f.Observation.Record.Package != *s.Package ||
			!sameJSON(f.Observation.Record.Base, *s.Base) || !f.Target.valid() {
			return false
		}
		if f.Target != nil && (f.Observation.End.Status != "ACCEPTED" ||
			f.Target.Revision != *f.Observation.End.Revision || f.Target.Sequence != *f.Observation.End.Sequence ||
			f.Target.Generation.ID == s.Base.Generation.ID) {
			return false
		}
	}
	if s.DeferredRule != nil {
		q := s.DeferredRule
		if !validUUID(q.Origin) || len(q.Bytes) > history.MaxRuleBytes || (!q.Present && q.Bytes != nil) ||
			(q.Present && q.Bytes == nil) || s.Deferred == nil || s.Deferred.ID != q.Origin {
			return false
		}
		raw, err := json.Marshal(q)
		if err != nil || digestText(raw) != s.Deferred.Digest {
			return false
		}
	}
	return (s.DeferredRule == nil) == (s.Deferred == nil)
}

func recoveryQuery(p pendingView, operation string) wire.RecoveryRequest {
	parts := strings.Split(p.Record.Authority, ":")
	return wire.RecoveryRequest{
		Operation: operation, AuthorityID: parts[1], ActivationID: parts[2], Original: p.Record.Authority,
		Repository: p.Record.Repository, Strand: p.Record.Strand, Owner: p.Record.Owner, Request: p.Record.Request,
	}
}

func terminalFromEnd(p pendingView, e wire.RecoveryEnd, approved ...string) (terminalReceipt, error) {
	var zero terminalReceipt
	q := recoveryQuery(p, e.Operation)
	serving := p.Record.Authority
	if len(approved) == 1 {
		serving = approved[0]
	} else if len(approved) != 0 {
		return zero, store.ErrUnknown
	}
	_, activation, _, ok := wire.BindingParts(serving)
	q.ActivationID = activation
	if !ok || e.Serving != serving || e.RecoveryRequest != q || wire.WriteRecoveryEnd(func(wire.Frame) error { return nil }, e) != nil {
		return zero, store.ErrUnknown
	}
	out := store.Outcome{Status: e.Status, Reason: e.Reason, Owner: p.Input.Owner, Request: p.Input.Request}
	r := terminalReceipt{Complete: true, ApprovedServing: len(approved) == 1, Original: e.Original, Serving: e.Serving, Scope: p.Input.Scope}
	if e.Input != nil {
		d, err := digestFromText(*e.Input)
		if err != nil {
			return zero, err
		}
		out.Digest = &d
	}
	if e.Base != nil {
		id, err := history.ParseUUID(*e.Base)
		seq, ok := parseDecimal(*e.BaseSeq)
		if err != nil || !ok {
			return zero, history.ErrIntegrity
		}
		r.Base, out.BaseSequence = &id, &seq
	}
	if e.Status == "ACCEPTED" {
		id, err := history.ParseUUID(*e.Revision)
		tx, err2 := history.ParseUUID(*e.Transaction)
		seq, ok := parseDecimal(*e.Sequence)
		if err != nil || err2 != nil || !ok {
			return zero, history.ErrIntegrity
		}
		out.Accepted, out.Transaction = &store.Pin{ID: id, Sequence: seq}, &tx
	}
	r.Outcome = out
	if err := validateTerminal(p, r); err != nil {
		return zero, err
	}
	return r, nil
}

func loadSelectedState(d *RecordDir) (stateRecord, error) {
	raw, err := d.ReadRecord()
	if err != nil {
		return stateRecord{}, err
	}
	return decodeState(raw)
}

func publishCommitState(d *RecordDir, s stateRecord) error {
	raw, err := encodeState(s)
	if err != nil {
		return err
	}
	return d.ReplaceRecord(raw)
}

// Only an END delivered by verified transport enters this function.
// Reconciliation never upgrades UNKNOWN or mismatched terminal evidence.
func recordCommitTerminal(d *RecordDir, s stateRecord, p pendingView, e wire.RecoveryEnd, approved ...string) (stateRecord, error) {
	if !d.exclusive || d.uncertain || s.Pending == nil || s.Pending.ID != p.Record.Request ||
		(s.Phase != "PENDING" && s.Phase != "TERMINAL_FINALIZING") {
		return s, ErrUnsafe
	}
	if _, err := terminalFromEnd(p, e, approved...); err != nil {
		return s, err
	}
	if s.Finalization != nil {
		old := s.Finalization.Observation
		// A recovery operation may differ from the original accepting one,
		// but the authoritative result and all associations must match.
		e.Operation, e.ActivationID, e.Serving = old.End.Operation, old.End.ActivationID, old.End.Serving
		if !sameJSON(old, commitObservation{Record: p.Record, End: e}) {
			return s, store.ErrUnknown
		}
		return s, nil
	}
	o := commitObservation{Record: p.Record, End: e}
	ref, err := observationRef(o)
	if err != nil {
		return s, err
	}
	s.Phase, s.Disposition = "TERMINAL_FINALIZING", ref
	s.Finalization = &commitFinalizing{Observation: o}
	return s, publishCommitState(d, s)
}

// Stage only the explicitly selected generation. Existing partial files
// must already match exact bytes; incomplete/corrupt files block. No
// live path or later authority head is used for reconstruction.
func ensureAcceptedGeneration(ctx context.Context, d *RecordDir, s stateRecord, ref baseRef, raw []byte, files map[string]store.File) error {
	parent, err := openChild(d.root, "generations")
	if err != nil {
		return err
	}
	defer parent.Close()
	names, err := parent.List(".", 2)
	if err != nil {
		return err
	}
	for _, n := range names {
		if n != s.Base.Generation.ID && n != ref.Generation.ID {
			return ErrUnsafe
		}
	}
	g, err := optionalChild(parent, ref.Generation.ID)
	if err != nil {
		return err
	}
	if g == nil {
		g, err = mkdirGeneration(parent, ref.Generation.ID)
		if err != nil {
			return err
		}
		if err := syncDir(parent); err != nil {
			g.Close()
			return err
		}
	}
	defer g.Close()
	names, err = g.List(".", 2)
	if err != nil {
		return err
	}
	for _, n := range names {
		if n != "files" && n != "manifest" {
			return ErrUnsafe
		}
	}
	tree, err := optionalChild(g, "files")
	if err != nil {
		return err
	}
	if tree == nil {
		tree, err = mkdirGeneration(g, "files")
		if err != nil {
			return err
		}
		if err := syncDir(g); err != nil {
			tree.Close()
			return err
		}
	}
	defer tree.Close()
	dirs := map[string]bool{}
	for path := range files {
		for p := filepath.Dir(path); p != "."; p = filepath.Dir(p) {
			dirs[p] = true
		}
	}
	seen := map[string]bool{}
	count := 0
	var inspect func(string) error
	inspect = func(path string) error {
		children, err := tree.List(path, history.MaxEntries-count)
		if err != nil {
			return err
		}
		count += len(children)
		for _, name := range children {
			p := name
			if path != "." {
				p = path + "/" + name
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			seen[p] = true
			if dirs[p] {
				if err := inspect(p); err != nil {
					return err
				}
			} else {
				f, ok := files[p]
				if !ok {
					return ErrUnsafe
				}
				got, err := tree.ReadFile(p, f.Entry.Content.Length)
				if err != nil || !bytes.Equal(got, f.Bytes) {
					return history.ErrIntegrity
				}
			}
		}
		return nil
	}
	if err := inspect("."); err != nil {
		return err
	}
	ordered := make([]string, 0, len(dirs))
	for p := range dirs {
		ordered = append(ordered, p)
	}
	sort.Strings(ordered)
	for _, p := range ordered {
		if seen[p] {
			continue
		}
		dir, err := openChild(tree, filepath.Dir(p))
		if err != nil {
			return err
		}
		child, err := mkdirGeneration(dir, filepath.Base(p))
		dir.Close()
		if err != nil {
			return err
		}
		child.Close()
	}
	for path, f := range files {
		if seen[path] {
			continue
		}
		dir, err := openChild(tree, filepath.Dir(path))
		if err != nil {
			return err
		}
		err = newGenerationFile(dir, filepath.Base(path), f.Bytes)
		dir.Close()
		if err != nil {
			return err
		}
	}
	if _, err := readFrozenTree(ctx, tree, frozenItems(files), true); err != nil {
		return err
	}
	manifestExists := false
	for _, n := range names {
		if n == "manifest" {
			manifestExists = true
		}
	}
	if manifestExists {
		got, err := g.ReadFile("manifest", history.MaxAssetBytes)
		if err != nil || !bytes.Equal(raw, got) {
			return history.ErrIntegrity
		}
		if err := syncFileBytes(g, "manifest", raw); err != nil {
			return err
		}
	} else if err := newGenerationFile(g, "manifest", raw); err != nil {
		return err
	}
	if err := syncDir(g); err != nil {
		return err
	}
	if err := syncDir(parent); err != nil {
		return err
	}
	_, err = syncTarget(ctx, d, s, ref)
	return err
}

// finalizeCommit publishes the exact accepted base and E/Q, or retains
// the rejected frozen package. The next step is selected bounded cleanup.
// No live scan or live filesystem mutation occurs here.
func finalizeCommit(ctx context.Context, d *RecordDir, s stateRecord, p pendingView, snapshot *wire.SnapshotData) (stateRecord, error) {
	if !d.exclusive || d.uncertain || s.Finalization == nil || s.Phase != "TERMINAL_FINALIZING" ||
		!sameJSON(s.Finalization.Observation.Record, p.Record) {
		return s, ErrUnsafe
	}
	obs := s.Finalization.Observation
	receipt, err := terminalFromEnd(p, obs.End, obs.End.Serving)
	if err != nil {
		return s, err
	}
	if receipt.Outcome.Status == "ACCEPTED" {
		if snapshot == nil {
			return s, store.ErrUnknown
		}
		base, err := syncTarget(ctx, d, s, *s.Base)
		if err != nil {
			return s, err
		}
		candidate, err := pendingCandidate(ctx, d, p)
		if err != nil {
			return s, err
		}
		m := snapshot.Manifest
		req := wire.SnapshotRequest{AuthorityID: obs.End.AuthorityID, ActivationID: obs.End.ActivationID,
			RepositoryID: s.Repository, StrandID: s.Strand, RevisionID: *obs.End.Revision}
		if _, err := wire.EncodeSnapshotManifest(req, m); err != nil {
			return s, err
		}
		files, err := acceptedFiles(p, receipt, store.Pin{ID: m.Revision, Sequence: m.Sequence}, m.Entries, base, candidate)
		if err != nil {
			return s, err
		}
		for _, f := range files {
			data, ok := snapshot.Contents[f.Entry.Content.Digest]
			if !ok || !bytes.Equal(data, f.Bytes) {
				return s, history.ErrIntegrity
			}
		}
		ref, raw, err := prepareBase(s, m.Revision, m.Sequence, m.Digest, files)
		if err != nil {
			return s, err
		}
		if s.Finalization.Target == nil {
			plan := storagePlan{dirs: 1}
			plan.tree(files)
			plan.file(uint64(len(raw)))
			if err := preflightProtected(ctx, d, plan, storagePlan{}); err != nil {
				return s, err
			}
			s.Finalization.Target = ref
			if err := publishCommitState(d, s); err != nil {
				return s, err
			}
		} else {
			ref.Generation.ID = s.Finalization.Target.Generation.ID
			if !sameJSON(ref, s.Finalization.Target) {
				return s, history.ErrIntegrity
			}
		}
		if err := ensureAcceptedGeneration(ctx, d, s, *ref, raw, files); err != nil {
			return s, err
		}
		carry := []string{}
		for _, path := range s.Carry {
			if _, tracked := files[path]; !tracked {
				carry = append(carry, path)
			}
		}
		old, oldPresent := base[".dotignore"]
		newRule, newPresent := files[".dotignore"]
		if oldPresent != newPresent || !bytes.Equal(old.Bytes, newRule.Bytes) {
			q := &deferredRule{Origin: ref.Revision, Present: oldPresent}
			if oldPresent {
				q.Bytes = append([]byte{}, old.Bytes...)
			}
			raw, err := json.Marshal(q)
			if err != nil {
				return s, err
			}
			s.DeferredRule = q
			s.Deferred = &artifactRef{ref.Revision, digestText(raw)}
		}
		s.Base, s.Carry = ref, carry
		s.Rejected = nil
	} else {
		s.Rejected = s.Package
	}
	s.Phase, s.Package, s.Pending, s.Disposition, s.Finalization = "READY", nil, nil, nil, nil
	s.LatestCommit, s.CommitCleanup = &obs, true
	return s, publishCommitState(d, s)
}
