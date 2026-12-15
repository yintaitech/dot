//go:build linux

package workspace

import (
	"context"
	"errors"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/sshtransport"
	"github.com/yintaitech/dot/internal/store"
	"github.com/yintaitech/dot/internal/wire"
)

// CheckoutHost is provided exclusively by a trusted host adapter, not by
// agent-controlled CLI options. RegistryID is the durable operator anchor.
// The host is responsible for editor quiescence, actual identity/mount
// isolation, protected profile/key paths and trusted ancestors.
type CheckoutHost struct {
	RegistryPath      string
	RegistryID        RootIdentity
	StageDir          string
	WorkspaceParent   string
	WorkspaceParentID RootIdentity
	ProfileName       string
	Profile           sshtransport.Profile
}

// CheckoutSelection is only a scope and exact optional Revision selector.
type CheckoutSelection struct {
	Root       string
	Repository string
	Strand     string
	Revision   string
}

type CheckoutResult struct {
	GitRules   bool
	Workspace  string
	Repository string
	Strand     string
	Revision   string
	Sequence   uint64
	Manifest   string
	Authority  string
	Principal  string
	Count      uint64
	Dirty      *bool
	Expansion  []string
}

type incrementalFetch func(context.Context, sshtransport.Profile, string, wire.SnapshotRequest, string, map[binding.Digest][]byte) (wire.SnapshotData, error)

type snapshotFetch func(context.Context, sshtransport.Profile, string, wire.SnapshotRequest, string) (wire.SnapshotData, error)

// CheckoutInitial connects authenticated full snapshot transport to the
// protected materializer. Existing registered READY workspaces use the
// same transaction as Update. No public operation can select a registry.
func CheckoutInitial(ctx context.Context, h CheckoutHost, q CheckoutSelection) (CheckoutResult, error) {
	return checkoutSelected(ctx, h, q, sshtransport.RunSnapshot, -1, true, false, sshtransport.RunIncrementalSnapshot)
}

// UpdateExisting is HEAD-only, and never registers or creates a root.
func UpdateExisting(ctx context.Context, h CheckoutHost, q CheckoutSelection) (CheckoutResult, error) {
	if q.Revision != "" {
		return CheckoutResult{}, store.ErrInvalidInput
	}
	return checkoutSelected(ctx, h, q, sshtransport.RunSnapshot, -1, true, true, sshtransport.RunIncrementalSnapshot)
}

func checkoutInitial(ctx context.Context, h CheckoutHost, q CheckoutSelection, fetch snapshotFetch, limit int) (CheckoutResult, error) {
	return checkoutSelected(ctx, h, q, fetch, limit, false, false)
}

func checkoutSelected(ctx context.Context, h CheckoutHost, q CheckoutSelection, fetch snapshotFetch, limit int, allowUpdate, requireExisting bool, incremental ...incrementalFetch) (CheckoutResult, error) {
	var zero CheckoutResult
	if fetch == nil || limit < -1 || !validAbsolute(q.Root) ||
		!validUUID(q.Repository) || !validUUID(q.Strand) ||
		(q.Revision != "" && !validUUID(q.Revision)) ||
		!validAbsolute(h.RegistryPath) || !validAbsolute(h.StageDir) ||
		h.ProfileName == "" || !disjoint(q.Root, h.RegistryPath) || !disjoint(q.Root, h.StageDir) {
		return zero, store.ErrInvalidInput
	}
	binding, err := h.Profile.Binding()
	if err != nil || !validBinding(binding) || !validUUID(h.Profile.PrincipalID) {
		return zero, sshtransport.ErrAuthority
	}
	reg, err := LockRecords(h.RegistryPath, h.RegistryID, true)
	if err != nil {
		return zero, err
	}
	defer reg.Close()
	binding, err = guardCollectionSelection(reg, h, q, binding, false)
	if err != nil {
		return zero, err
	}
	if requireExisting {
		r, _, err := loadRegistry(reg)
		if err != nil || r.Creating != nil {
			return zero, ErrUnsafe
		}
		found := false
		for _, e := range r.Entries {
			if e.RootPath == q.Root && e.Slot != nil {
				found = true
			}
		}
		if !found {
			return zero, ErrUnsafe
		}
	}
	live, err := openCheckoutRoot(reg, h, q, binding)
	if err != nil {
		return zero, err
	}
	defer live.Close()
	id := live.id
	if _, err := resumeRegistration(reg, live, q, h.Profile.PrincipalID, binding, h.ProfileName); err != nil {
		return zero, err
	}
	r, _, err := loadRegistry(reg)
	if err != nil {
		return zero, err
	}
	slots, err := registrySlots(reg, r)
	if err != nil {
		return zero, err
	}
	slots.Close()
	registered := false
	for _, e := range r.Entries {
		if e.RootPath == q.Root {
			if e.Root != rootRecord(id) {
				return zero, ErrUnsafe
			}
			registered = true
			break
		}
	}
	if !registered {
		if _, err := registerExistingEmpty(reg, live, q.Repository, q.Strand, h.Profile.PrincipalID, binding, h.ProfileName); err != nil {
			return zero, err
		}
	}
	reg.Close()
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
	if err != nil || s.Repository != q.Repository || s.Strand != q.Strand ||
		s.Principal != h.Profile.PrincipalID || !h.Profile.AllowsOriginal(s.Authority) || s.Profile != h.ProfileName || s.InitTarget != nil {
		return zero, ErrUnsafe
	}
	if allowUpdate && (s.Phase == "READY" || s.Phase == "MATERIALIZING" && s.UpdateCursor != nil) {
		return updateSelected(ctx, d, live, s, h, q, fetch, limit, incremental...)
	}
	if requireExisting {
		return zero, ErrUnsafe
	}
	switch s.Phase {
	case "INITIALIZING":
		recovered, err := recoverStagedCheckout(d, live, s)
		if err != nil {
			return zero, err
		}
		if recovered {
			_, stage, target, _, err := loadCheckout(ctx, d, live)
			if err != nil {
				return zero, err
			}
			stage.Close()
			if q.Revision != "" && q.Revision != target.Revision {
				return zero, ErrUnsafe
			}
			break
		}
		if _, err := live.List(".", 0); err != nil {
			return zero, err
		}
		// Nothing from the remote call is published until complete END,
		// EOF and exit verification in RunSnapshot. No state/key mutation
		// by an unverified transport response is possible.
		req := wire.SnapshotRequest{
			AuthorityID: h.Profile.AuthorityID, ActivationID: h.Profile.ActivationID,
			RepositoryID: q.Repository, StrandID: q.Strand, RevisionID: q.Revision,
		}
		snapshot, err := fetch(ctx, h.Profile, s.Authority, req, h.StageDir)
		if err != nil {
			return zero, err
		}
		m := snapshot.Manifest
		if _, err := wire.EncodeSnapshotManifest(req, m); err != nil {
			return zero, err
		}
		files := make(map[string]store.File, len(m.Entries))
		wanted := map[string]bool{}
		for p, e := range m.Entries {
			b, ok := snapshot.Contents[e.Content.Digest]
			if !ok || history.CheckContent(e.Content, b) != nil {
				return zero, history.ErrIntegrity
			}
			files[p] = store.File{Entry: e, Bytes: b}
			wanted[digestText(b)] = true
		}
		if len(wanted) != len(snapshot.Contents) {
			return zero, history.ErrIntegrity
		}
		if err := beginInitialCheckout(ctx, d, live, m.Revision, m.Sequence, m.Digest, files); err != nil {
			return zero, err
		}
	case "MATERIALIZING":
		// Reopen verifies the original target and syncs all reachable
		// intent artifacts. Never re-fetch or silently repin current head.
		_, stage, target, _, err := loadCheckout(ctx, d, live)
		if err != nil {
			return zero, err
		}
		stage.Close()
		if q.Revision != "" && q.Revision != target.Revision {
			return zero, ErrUnsafe
		}
	default:
		return zero, ErrUnsafe
	}
	done, err := resumeInitialCheckout(ctx, d, live, limit)
	if err != nil {
		return zero, err
	}
	if !done {
		return zero, ErrUnsafe
	}
	raw, err = d.ReadRecord()
	if err != nil {
		return zero, err
	}
	s, err = decodeState(raw)
	if err != nil || s.Phase != "READY" || s.Base == nil {
		return zero, ErrUnsafe
	}
	sequence, _ := parseDecimal(s.Base.Sequence)
	count, _ := parseDecimal(s.Base.Count)
	return CheckoutResult{
		Workspace: s.Workspace, Repository: s.Repository, Strand: s.Strand,
		Revision: s.Base.Revision, Sequence: sequence, Manifest: s.Base.ManifestDigest,
		Authority: s.Authority, Principal: s.Principal, Count: count,
	}, nil
}

// IsCheckoutRecovery indicates a local safety block, not an authoritative
// rejection. Initial checkout itself is read-only at the authority.
func IsCheckoutRecovery(err error) bool {
	return errors.Is(err, ErrUnsafe)
}
