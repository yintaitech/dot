//go:build linux

package workspace

import (
	"bytes"
	"context"
	"path/filepath"

	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/registrydb"
	"github.com/yintaitech/dot/internal/wire"
)

type ObservedContent struct {
	Length string `json:"length"`
	Digest string `json:"sha256"`
}

type ObservedEntry struct {
	Asset   string          `json:"asset_id"`
	Version string          `json:"version_id"`
	Content ObservedContent `json:"content"`
}

type ObservedChange struct {
	Path      string           `json:"path"`
	Operation string           `json:"operation"`
	Old       *ObservedEntry   `json:"old"`
	New       *ObservedContent `json:"new"`
}

type WorkspaceObservation struct {
	GitRules     bool                  `json:"gitignore_not_applied,omitempty"`
	Workspace    string                `json:"workspace_uuid"`
	Repository   string                `json:"repository_id"`
	Strand       string                `json:"strand_id"`
	Authority    string                `json:"authority_binding"`
	Principal    string                `json:"principal_id"`
	Revision     string                `json:"base_revision_id"`
	Sequence     string                `json:"base_sequence"`
	Manifest     string                `json:"manifest_digest"`
	Phase        string                `json:"local_state"`
	Dirty        bool                  `json:"dirty"`
	Changes      []ObservedChange      `json:"changes"`
	Expansion    []string              `json:"ignore_expansion"`
	PendingKey   *wire.RecoveryRequest `json:"pending_key,omitempty"`
	PendingInput string                `json:"pending_input_digest,omitempty"`
	Latest       *wire.RecoveryEnd     `json:"latest_disposition,omitempty"`
}

// ObserveWorkspace is a local-only read of the verified READY baseline and
// one complete scan. It never allocates keys, publishes state or contacts
// the authority. Until artifact readers are integrated, extra protected
// artifacts and unfinished states are deliberately rejected.
func ObserveWorkspace(ctx context.Context, regPath string, regID RootIdentity, path string) (WorkspaceObservation, error) {
	var zero WorkspaceObservation
	if filepath.Base(regPath) == ".dot" {
		return observeLocalRegistered(ctx, regPath, path)
	}
	reg, err := openRegistryV2(ctx, regPath, regID)
	if err != nil {
		return zero, err
	}
	defer reg.Close()
	r, found, err := reg.lookup(ctx, path, false)
	if err != nil || !found || r.Slot == nil {
		return zero, ErrUnsafe
	}
	slots, err := openChild(reg.root, "workspaces")
	if err != nil {
		return zero, err
	}
	defer slots.Close()
	o, err := observeRegistered(ctx, slots, r.registration, r.Scope)
	if err != nil {
		return zero, err
	}
	if o.Repository != r.Scope.Repository || o.Strand != r.Scope.Strand || o.Principal != r.Scope.Principal || o.Authority != r.Scope.Authority {
		return zero, ErrUnsafe
	}
	return o, reg.check()
}

// Caller holds the shared registry lock and has verified the complete slot
// set once. This avoids registry re-parsing and O(N²) slot verification
// for read-only collection scans.
func observeRegistered(ctx context.Context, slots *Root, e registration, scope v2Scope) (WorkspaceObservation, error) {
	var zero WorkspaceObservation
	path := e.RootPath
	id, err := ObserveRoot(path)
	if err != nil || rootRecord(id) != e.Root {
		return zero, ErrUnsafe
	}
	live, err := OpenRoot(path, id)
	if err != nil {
		return zero, err
	}
	defer live.Close()
	slot, err := openChild(slots, e.Workspace)
	if err != nil {
		return zero, err
	}
	defer slot.Close()
	if e.Slot == nil || rootRecord(slot.id) != *e.Slot {
		return zero, ErrUnsafe
	}
	d, err := LockRecords(slot.path, slot.id, false)
	if err != nil {
		return zero, err
	}
	defer d.Close()
	raw, err := d.ReadRecord()
	if err != nil {
		return zero, err
	}
	s, err := decodeState(raw)
	if err != nil || s.Root != e.Root || !s.matchesLive(live) || s.Workspace != e.Workspace || scopeV2(s) != scope {
		return zero, ErrUnsafe
	}
	return observeLocked(ctx, d, live, s, raw)
}

// Both callers hold the shared record lock and have verified their own
// registration/identity contract. The Repo-local v2 contract retains the
// persistent device/inode and relative name, not transient mount IDs.
// Current Root handles still check the full observed mount for every access.
func observeLocked(ctx context.Context, d *RecordDir, live *Root, s stateRecord, raw []byte) (WorkspaceObservation, error) {
	var zero WorkspaceObservation
	if (s.Phase != "READY" && s.Phase != "PENDING" && s.Phase != "TERMINAL_FINALIZING") || s.Base == nil ||
		s.RetiredPackage != nil || s.Transition != nil || s.Cleanup != nil || s.CommitCleanup {
		return zero, ErrUnsafe
	}
	if err := guardRestoreStage(d); err != nil {
		return zero, err
	}
	base, err := readBase(ctx, d, s)
	if err != nil {
		return zero, err
	}
	var pending *pendingView
	if s.Pending != nil {
		pending, err = loadPending(ctx, d, s, false)
		if err != nil {
			return zero, err
		}
	} else if err := verifyFreezeSlot(ctx, d, s, base); err != nil {
		return zero, err
	}
	scan, err := scanSelectedBase(ctx, live, base, s)
	if err != nil {
		return zero, err
	}
	out := WorkspaceObservation{
		GitRules:  scan.GitRules,
		Workspace: s.Workspace, Repository: s.Repository, Strand: s.Strand, Authority: s.Authority,
		Principal: s.Principal, Revision: s.Base.Revision, Sequence: s.Base.Sequence,
		Manifest: s.Base.ManifestDigest, Phase: s.Phase, Dirty: len(scan.Changes) != 0,
		Changes: []ObservedChange{}, Expansion: append([]string{}, scan.Expansion...),
	}
	if pending != nil {
		q := recoveryQuery(*pending, "result")
		out.PendingKey, out.PendingInput = &q, pending.Record.Input
	}
	if s.LatestCommit != nil {
		e := s.LatestCommit.End
		out.Latest = &e
	}
	if s.Finalization != nil {
		e := s.Finalization.Observation.End
		out.Latest = &e
		out.Phase = "FINALIZATION_REQUIRED"
	}
	for _, change := range scan.Changes {
		item := ObservedChange{Path: change.Path}
		old, existed := base[change.Path]
		newBytes, present := scan.Files[change.Path]
		switch change.Operation {
		case 1:
			item.Operation = "ADD"
			if existed || !present {
				return zero, history.ErrIntegrity
			}
		case 2:
			item.Operation = "MODIFY"
			if !existed || !present {
				return zero, history.ErrIntegrity
			}
		case 3:
			item.Operation = "DELETE"
			if !existed || present {
				return zero, history.ErrIntegrity
			}
		default:
			return zero, history.ErrIntegrity
		}
		if existed {
			item.Old = &ObservedEntry{
				Asset: uuidText(old.Entry.Asset), Version: uuidText(old.Entry.Version),
				Content: ObservedContent{Length: decimalText(old.Entry.Content.Length), Digest: digestText(old.Bytes)},
			}
		}
		if present {
			item.New = &ObservedContent{Length: decimalText(uint64(len(newBytes))), Digest: digestText(newBytes)}
		}
		out.Changes = append(out.Changes, item)
	}
	again, err := d.ReadRecord()
	if err != nil || !bytes.Equal(again, raw) {
		return zero, ErrUnsafe
	}
	return out, nil
}

func observeLocalRegistered(ctx context.Context, regPath, path string) (WorkspaceObservation, error) {
	r, e := openLocalRepo(ctx, filepath.Dir(regPath), true)
	if e != nil {
		return WorkspaceObservation{}, e
	}
	defer r.Close()
	w, e := r.locate(path, false)
	if e != nil || w.Phase != "REGISTERED" {
		return WorkspaceObservation{}, ErrUnsafe
	}
	live, e := openLocalRoot(path)
	if e != nil {
		return WorkspaceObservation{}, e
	}
	defer live.Close()
	d, s, e := r.openRecord(w, live, false)
	if e != nil {
		return WorkspaceObservation{}, e
	}
	defer d.Close()
	// openRecord already checked the v2 persistent root anchor, exact
	// workspace/scope, and current physical handles. Re-entering the old
	// external registry observer here would incorrectly compare a mount ID
	// persisted at initialization with a new namespace's ephemeral mount ID.
	raw, e := encodeState(s)
	if e != nil {
		return WorkspaceObservation{}, e
	}
	return observeLocked(ctx, d, live, s, raw)
}

type LocalOverviewMember struct {
	Name        string                `json:"name"`
	Strand      string                `json:"strand_id"`
	Phase       string                `json:"state"`
	Observation *WorkspaceObservation `json:"observation,omitempty"`
}

func LocalOverview(ctx context.Context, root string, visit func(LocalOverviewMember) error) error {
	r, e := openLocalRepo(ctx, root, true)
	if e != nil {
		return e
	}
	defer r.Close()
	rows, e := r.db.Workspaces(ctx)
	if e != nil {
		return e
	}
	names := map[string]bool{}
	for _, w := range rows {
		names[w.Name] = true
		m := LocalOverviewMember{Name: w.Name, Strand: w.Strand, Phase: w.Phase}
		if w.Phase == "REGISTERED" {
			o, e := observeLocalRegistered(ctx, r.dot.path, filepath.Join(root, w.Name))
			if e == nil {
				m.Observation = &o
				m.Phase = o.Phase
			} else {
				m.Phase = "BLOCKED"
			}
		}
		if e = visit(m); e != nil {
			return e
		}
	}
	live, e := openLocalRoot(root)
	if e != nil {
		return e
	}
	defer live.Close()
	live.child = true
	children, e := live.listBounded(".", registrydb.MaxClaims+1, registrydb.MaxClaims+1)
	if e != nil {
		return e
	}
	for _, name := range children {
		if name != ".dot" && !names[name] {
			if e = visit(LocalOverviewMember{Name: name, Phase: "UNMANAGED"}); e != nil {
				return e
			}
		}
	}
	return nil
}
