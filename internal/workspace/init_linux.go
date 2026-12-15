//go:build linux

package workspace

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"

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
	reg, err := openRegistryV2(ctx, h.RegistryPath, h.RegistryID)
	if err != nil {
		return zero, err
	}
	defer reg.Close()
	if _, err = guardV2CollectionSelection(ctx, reg, h, q, authority, true); err != nil {
		return zero, err
	}
	if reg.root.id.Device != live.id.Device || reg.root.id.Mount != live.id.Mount {
		return zero, ErrUnsafe
	}
	matches := func(s stateRecord) bool {
		return s.Phase == "INITIALIZING" && s.InitTarget != nil && s.Root == rootRecord(id) && s.RootPath == q.Root && s.Repository == q.Repository && s.Strand == q.Strand && s.Principal == h.Profile.PrincipalID && h.Profile.AllowsOriginal(s.Authority) && s.Profile == h.ProfileName
	}
	c, e := reg.db.Claim(ctx, q.Root)
	if errors.Is(e, sql.ErrNoRows) {
		empty := map[string]store.File{}
		if _, err = live.scanForImport(ctx, empty, []string{}, nil); err != nil {
			return zero, err
		}
		req := wire.SnapshotRequest{AuthorityID: h.Profile.AuthorityID, ActivationID: h.Profile.ActivationID, RepositoryID: q.Repository, StrandID: q.Strand, Initialize: true}
		data, err := fetch(ctx, h.Profile, authority, req, h.StageDir)
		if err != nil {
			return zero, err
		}
		m := data.Manifest
		if m.Sequence != 0 || m.Entries == nil || len(m.Entries) != 0 || data.Contents == nil || len(data.Contents) != 0 {
			return zero, ErrUnsafe
		}
		if _, err = wire.EncodeSnapshotManifest(req, m); err != nil {
			return zero, err
		}
		wid, err := history.AllocateUUID()
		if err != nil {
			return zero, err
		}
		s := stateRecord{Version: 1, Workspace: uuidText(wid), RootPath: q.Root, Root: rootRecord(id), Repository: q.Repository, Strand: q.Strand, Principal: h.Profile.PrincipalID, Authority: authority, Profile: h.ProfileName, Phase: "INITIALIZING", Carry: []string{}}
		target, _, err := prepareBase(s, m.Revision, 0, m.Digest, empty)
		if err != nil {
			return zero, err
		}
		s.InitTarget = target
		if err = reserveV2Existing(ctx, reg, live, s, nil); err != nil {
			return zero, err
		}
		c, e = reg.db.Claim(ctx, q.Root)
	}
	if e != nil {
		return zero, e
	}
	r, e := decodeV2Registration(c)
	if e != nil || r.Root != rootRecord(id) || r.Scope.Repository != q.Repository || r.Scope.Strand != q.Strand || r.Scope.Principal != h.Profile.PrincipalID || !h.Profile.AllowsOriginal(r.Scope.Authority) || r.Scope.Profile != h.ProfileName {
		return zero, ErrUnsafe
	}
	if r.Slot == nil {
		unlock, e := reg.claimLock(r.Workspace)
		if e != nil {
			return zero, e
		}
		defer unlock()
		c, e = reg.db.Claim(ctx, q.Root)
		if e != nil {
			return zero, e
		}
		r, e = decodeV2Registration(c)
		if e != nil {
			return zero, e
		}
		if r.Slot == nil {
			if r.Initial == nil || !matches(*r.Initial) {
				return zero, ErrUnsafe
			}
			if _, e = finishV2Registration(ctx, reg, live, *r.Initial); e != nil {
				return zero, e
			}
		}
	}
	d, err := openInitialCheckout(h.RegistryPath, h.RegistryID, live)
	if err != nil {
		return zero, err
	}
	defer d.Close()
	raw, err := d.ReadRecord()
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
