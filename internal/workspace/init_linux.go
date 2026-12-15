//go:build linux

package workspace

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"sort"

	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/sshtransport"
	"github.com/yintaitech/dot/internal/store"
	"github.com/yintaitech/dot/internal/wire"
)

func checkRegistrationRoot(live *Root, initial stateRecord) error {
	if initial.InitTarget == nil {
		_, err := live.List(".", 0)
		return err
	}
	_, err := live.scanForImport(context.Background(), map[string]store.File{}, []string{}, nil)
	return err
}

// InitExisting explicitly associates an existing directory with a current
// verified Genesis. It does not write any live file or accept a transaction.
func InitExisting(ctx context.Context, h CheckoutHost, q CheckoutSelection) (CheckoutResult, error) {
	return initExisting(ctx, h, q, sshtransport.RunSnapshot)
}

func initExisting(ctx context.Context, h CheckoutHost, q CheckoutSelection, fetch snapshotFetch) (CheckoutResult, error) {
	var zero CheckoutResult
	if fetch == nil || q.Revision != "" || !validAbsolute(q.Root) || !validUUID(q.Repository) || !validUUID(q.Strand) ||
		!disjoint(q.Root, h.RegistryPath) || !disjoint(q.Root, h.StageDir) {
		return zero, store.ErrInvalidInput
	}
	authority, err := h.Profile.Binding()
	if err != nil {
		return zero, err
	}
	id, err := ObserveRoot(q.Root)
	if err != nil {
		return zero, err
	}
	live, err := OpenRoot(q.Root, id)
	if err != nil {
		return zero, err
	}
	defer live.Close()
	reg, err := LockRecords(h.RegistryPath, h.RegistryID, true)
	if err != nil {
		return zero, err
	}
	defer reg.Close()
	if _, err := guardCollectionSelection(reg, h, q, authority, true); err != nil {
		return zero, err
	}
	if reg.root.id.Device != live.id.Device || reg.root.id.Mount != live.id.Mount {
		return zero, ErrUnsafe
	}
	r, raw, err := loadRegistry(reg)
	if err != nil || r.Creating != nil {
		return zero, ErrUnsafe
	}
	matches := func(s stateRecord) bool {
		return s.Phase == "INITIALIZING" && s.InitTarget != nil && s.Root == rootRecord(id) &&
			s.RootPath == q.Root && s.Repository == q.Repository && s.Strand == q.Strand &&
			s.Principal == h.Profile.PrincipalID && s.Authority == authority && s.Profile == h.ProfileName
	}
	registered := false
	for _, e := range r.Entries {
		if e.RootPath == q.Root {
			if e.Root != rootRecord(id) {
				return zero, ErrUnsafe
			}
			if e.Slot == nil {
				if e.Initial == nil || !matches(*e.Initial) {
					return zero, ErrUnsafe
				}
				if _, err := finishRegistration(reg, live, *e.Initial); err != nil {
					return zero, err
				}
			}
			registered = true
			break
		}
		if !disjoint(e.RootPath, q.Root) || e.Slot == nil {
			return zero, ErrUnsafe
		}
	}
	if !registered {
		slots, err := registrySlots(reg, r)
		if err != nil {
			return zero, err
		}
		defer slots.Close()
		empty := map[string]store.File{}
		if _, err := live.scanForImport(ctx, empty, []string{}, nil); err != nil {
			return zero, err
		}
		req := wire.SnapshotRequest{
			AuthorityID: h.Profile.AuthorityID, ActivationID: h.Profile.ActivationID,
			RepositoryID: q.Repository, StrandID: q.Strand, Initialize: true,
		}
		data, err := fetch(ctx, h.Profile, authority, req, h.StageDir)
		if err != nil {
			return zero, err
		}
		m := data.Manifest
		if m.Sequence != 0 || m.Entries == nil || len(m.Entries) != 0 || data.Contents == nil || len(data.Contents) != 0 {
			return zero, ErrUnsafe
		}
		if _, err := wire.EncodeSnapshotManifest(req, m); err != nil {
			return zero, err
		}
		wid, err := history.AllocateUUID()
		if err != nil {
			return zero, err
		}
		s := stateRecord{
			Version: 1, Workspace: uuidText(wid), RootPath: q.Root, Root: rootRecord(id),
			Repository: q.Repository, Strand: q.Strand, Principal: h.Profile.PrincipalID,
			Authority: authority, Profile: h.ProfileName, Phase: "INITIALIZING", Carry: []string{},
		}
		target, _, err := prepareBase(s, m.Revision, 0, m.Digest, empty)
		if err != nil {
			return zero, err
		}
		s.InitTarget = target
		r.Entries = append(r.Entries, registration{Workspace: s.Workspace, RootPath: s.RootPath, Root: s.Root, Initial: &s})
		sort.Slice(r.Entries, func(i, j int) bool { return r.Entries[i].RootPath < r.Entries[j].RootPath })
		if err := registryCapacity(r, maxRecord); err != nil {
			return zero, err
		}
		next, err := encodeRegistry(r)
		if err != nil {
			return zero, err
		}
		if err := syncDir(slots); err != nil {
			return zero, err
		}
		if err := reg.syncSelectedRecord(raw); err != nil {
			return zero, err
		}
		if err := checkRegistrationRoot(live, s); err != nil {
			return zero, err
		}
		if err := reg.ReplaceRecord(next); err != nil {
			return zero, err
		}
		if _, err := finishRegistration(reg, live, s); err != nil {
			return zero, err
		}
	}
	reg.Close()
	d, err := openInitialCheckout(h.RegistryPath, h.RegistryID, live)
	if err != nil {
		return zero, err
	}
	defer d.Close()
	raw, err = d.ReadRecord()
	if err != nil {
		return zero, err
	}
	s, err := decodeState(raw)
	if err != nil || !matches(s) {
		return zero, ErrUnsafe
	}
	var gitRules bool
	if err := publishGenesis(ctx, d, live, s, raw, &gitRules); err != nil {
		return zero, err
	}
	return CheckoutResult{
		GitRules: gitRules, Workspace: s.Workspace, Repository: s.Repository, Strand: s.Strand, Revision: s.InitTarget.Revision,
		Manifest: s.InitTarget.ManifestDigest, Authority: s.Authority, Principal: s.Principal,
	}, nil
}

// The reserved target reference precedes this function. Reopen can finish
// any complete empty directory/manifest creation, never derive base bytes
// from the nonempty live root or choose a different remote pin.
func publishGenesis(ctx context.Context, d *RecordDir, live *Root, s stateRecord, selected []byte, gitRules *bool) error {
	ref := s.InitTarget
	if ref == nil || ref.Sequence != "0" || ref.Count != "0" || ref.Rule != nil || !d.exclusive || d.uncertain {
		return ErrUnsafe
	}
	m := baseManifest{
		Version: 1, Complete: true, Repository: s.Repository, Strand: s.Strand,
		Revision: ref.Revision, Sequence: "0", Items: []manifestItem{},
	}
	payload, err := json.Marshal(m)
	if err != nil || digestText(payload) != ref.Generation.Digest {
		return history.ErrIntegrity
	}
	repo, _ := history.ParseUUID(s.Repository)
	strand, _ := history.ParseUUID(s.Strand)
	pin, _ := history.ParseUUID(ref.Revision)
	digest, err := history.BaseDigest(history.Scope{Repository: repo, Strand: strand}, pin, 0, map[string]history.Entry{})
	if err != nil || hex.EncodeToString(digest[:]) != ref.ManifestDigest {
		return history.ErrIntegrity
	}
	if _, err := live.scanForImport(ctx, map[string]store.File{}, []string{}, nil); err != nil {
		return err
	}
	if err := d.syncSelectedRecord(selected); err != nil {
		return err
	}
	parent, err := openChild(d.root, "generations")
	if err != nil {
		return err
	}
	defer parent.Close()
	names, err := parent.List(".", 1)
	if err != nil || len(names) == 1 && names[0] != ref.Generation.ID {
		return ErrUnsafe
	}
	// Reopened generations can still require directories, manifest bytes
	// and a READY record replacement. Charge all retained artifacts and
	// reserve the conservative remaining capacity on every attempt.
	plan := storagePlan{dirs: 2}
	plan.file(uint64(len(payload)))
	if err := preflightProtected(ctx, d, plan, storagePlan{}); err != nil {
		return err
	}
	var g *Root
	if len(names) == 0 {
		g, err = mkdirGeneration(parent, ref.Generation.ID)
	} else {
		g, err = openChild(parent, ref.Generation.ID)
	}
	if err != nil {
		return err
	}
	defer g.Close()
	names, err = g.List(".", 2)
	if err != nil {
		return err
	}
	files, manifest := false, false
	for _, name := range names {
		switch name {
		case "files":
			files = true
		case "manifest":
			manifest = true
		default:
			return ErrUnsafe
		}
	}
	if manifest && !files {
		return ErrUnsafe
	}
	var tree *Root
	if files {
		tree, err = openChild(g, "files")
	} else {
		tree, err = mkdirGeneration(g, "files")
	}
	if err != nil {
		return err
	}
	defer tree.Close()
	if _, err := tree.List(".", 0); err != nil {
		return err
	}
	if err := syncDir(tree); err != nil {
		return err
	}
	if manifest {
		got, err := g.ReadFile("manifest", history.MaxAssetBytes)
		if err != nil || !bytes.Equal(got, payload) {
			return history.ErrIntegrity
		}
		if err := syncFileBytes(g, "manifest", payload); err != nil {
			return err
		}
	} else if err := newGenerationFile(g, "manifest", payload); err != nil {
		return err
	}
	if err := syncDir(g); err != nil {
		return err
	}
	if err := syncDir(parent); err != nil {
		return err
	}
	if err := syncDir(d.root); err != nil {
		return err
	}
	s.Phase, s.Base, s.InitTarget = "READY", ref, nil
	got, err := readBase(ctx, d, s)
	if err != nil || got == nil || len(got) != 0 {
		return history.ErrIntegrity
	}
	scan, err := live.scanForImport(ctx, got, []string{}, nil)
	if err != nil {
		return err
	}
	*gitRules = scan.GitRules
	current, err := d.ReadRecord()
	if err != nil || !bytes.Equal(current, selected) {
		return ErrUnsafe
	}
	// No filesystem action on the live root has occurred.
	next, err := encodeState(s)
	if err != nil {
		return err
	}
	return d.ReplaceRecord(next)
}
