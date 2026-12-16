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

type CommitResult struct {
	Query       wire.RecoveryRequest
	End         *wire.RecoveryEnd
	LocalState  string
	Latest      *wire.RecoveryEnd
	ReviewInput string
	Expansion   []string
}

type commitSend func(context.Context, sshtransport.Profile, string, string, func(wire.Identity, string) (sshtransport.CommitUpload, error)) (wire.RecoveryEnd, error)
type recoverySend func(context.Context, sshtransport.Profile, wire.RecoveryRequest, string) (wire.RecoveryEnd, error)

func IsReviewMismatch(err error) bool { return errors.Is(err, errReviewMismatch) }

func openCommitWorkspace(h CheckoutHost, q CheckoutSelection) (*Root, *RecordDir, stateRecord, error) {
	var zero stateRecord
	id, err := ObserveRoot(q.Root)
	if err != nil {
		return nil, nil, zero, err
	}
	live, err := OpenRoot(q.Root, id)
	if err != nil {
		return nil, nil, zero, err
	}
	d, err := openInitialCheckout(h.RegistryPath, h.RegistryID, live)
	if err != nil {
		live.Close()
		return nil, nil, zero, err
	}
	s, err := loadSelectedState(d)
	if err != nil || s.Repository != q.Repository || s.Strand != q.Strand ||
		!s.matchesLive(live) {
		d.Close()
		live.Close()
		return nil, nil, zero, ErrUnsafe
	}
	return live, d, s, nil
}

// The public accepting path can only call RunCommit with a callback
// which publishes Pending under this exact locked workspace.
func CommitWorkspace(ctx context.Context, h CheckoutHost, q CheckoutSelection, metadata []byte, expect *binding.Digest, warn func(string, []string) error) (CommitResult, error) {
	return commitWorkspace(ctx, h, q, metadata, expect, warn, sshtransport.RunCommit, sshtransport.RunSnapshot)
}

func commitWorkspace(ctx context.Context, h CheckoutHost, q CheckoutSelection, metadata []byte, expect *binding.Digest, warn func(string, []string) error, send commitSend, fetch snapshotFetch) (CommitResult, error) {
	var result CommitResult
	live, d, s, err := openCommitWorkspace(h, q)
	if err != nil {
		return result, err
	}
	defer live.Close()
	defer d.Close()
	result.LocalState = s.Phase
	if s.Phase != "READY" || s.CommitCleanup || s.Cleanup != nil || s.RetiredPackage != nil {
		return result, ErrUnsafe
	}
	if err := guardRestoreStage(d); err != nil {
		return result, err
	}
	if !h.Profile.AllowsOriginal(s.Authority) || h.Profile.PrincipalID != s.Principal || h.ProfileName != s.Profile {
		return result, sshtransport.ErrAuthority
	}
	if send == nil || fetch == nil || warn == nil {
		return result, store.ErrInvalidInput
	}
	if err := store.ValidateCommitMetadata(metadata, false); err != nil {
		return result, err
	}
	var view *frozenView
	if expect == nil {
		view, err = localFreezeChecked(ctx, d, live, s.Workspace, func(changed bool) error {
			return store.ValidateCommitMetadata(metadata, changed)
		})
	} else {
		if s.Package == nil || s.Rejected != nil {
			return result, errReviewMismatch
		}
		base, e := syncTarget(ctx, d, s, *s.Base)
		if e != nil {
			return result, e
		}
		if e := verifyFreezeSlot(ctx, d, s, base); e != nil {
			return result, e
		}
		view, err = readFrozen(ctx, d, s, base, true)
	}
	if err != nil {
		return result, err
	}
	s, err = loadSelectedState(d)
	if err != nil {
		return result, err
	}
	full := binding.InputDigest(binding.Hash(view.Descriptor), metadata)
	if expect != nil && *expect != full {
		return result, errReviewMismatch
	}
	// Independently validate metadata/descriptor before opening SSH.
	if _, err := bindPending(s, view, metadata, full); err != nil {
		return result, err
	}
	var pending *pendingView
	attempted := false
	e, err := send(ctx, h.Profile, s.Authority, h.StageDir, func(id wire.Identity, b string) (sshtransport.CommitUpload, error) {
		var zero sshtransport.CommitUpload
		if attempted {
			return zero, ErrUnsafe
		}
		attempted = true
		if id.PrincipalID != s.Principal || b != s.Authority {
			return zero, sshtransport.ErrAuthority
		}
		pending, err = prepareGuardedPending(ctx, d, live, sessionAssociation{Authority: b, Principal: id.PrincipalID}, metadata, full)
		if err != nil {
			return zero, err
		}
		result.Query = recoveryQuery(*pending, "commit")
		result.ReviewInput, result.LocalState = pending.Record.Input, "PENDING"
		result.Expansion = append([]string{}, pending.Expansion...)
		if err := warn(pending.Record.Input, pending.Expansion); err != nil {
			return zero, err
		}
		candidate, err := pendingCandidate(ctx, d, *pending)
		if err != nil {
			return zero, err
		}
		contents := map[binding.Digest][]byte{}
		for _, change := range pending.Input.Changes {
			if change.New == nil {
				continue
			}
			f, ok := candidate[change.Path]
			if !ok || history.CheckContent(*change.New, f.Bytes) != nil {
				return zero, history.ErrIntegrity
			}
			contents[change.New.Digest] = f.Bytes
		}
		return sshtransport.CommitUpload{Query: result.Query, Input: full, Descriptor: pending.Descriptor,
			Metadata: pending.Metadata, Contents: contents}, nil
	})
	if err != nil {
		if pending != nil {
			if errors.Is(err, wire.ErrCommitBindingMismatch) {
				return result, store.ErrBindingMismatch
			}
			return result, store.ErrUnknown
		}
		// A failed publication may still have selected Pending. Re-read;
		// never allow a new accepting send if state is uncertain.
		if latest, e := loadSelectedState(d); e == nil && latest.Phase == "PENDING" {
			result.LocalState = "PENDING"
			return result, store.ErrUnknown
		}
		return result, err
	}
	if pending == nil {
		return result, store.ErrUnknown
	}
	return reconcileCommit(ctx, d, h, *pending, e, fetch, result)
}

func RecoverPendingWorkspace(ctx context.Context, h CheckoutHost, q CheckoutSelection, operation string) (CommitResult, error) {
	return recoverPendingWorkspace(ctx, h, q, operation, sshtransport.RunRecovery, sshtransport.RunSnapshot)
}

func recoverPendingWorkspace(ctx context.Context, h CheckoutHost, q CheckoutSelection, operation string, send recoverySend, fetch snapshotFetch) (CommitResult, error) {
	var result CommitResult
	if operation != "result" && operation != "resolve" || send == nil || fetch == nil {
		return result, store.ErrInvalidInput
	}
	live, d, s, err := openCommitWorkspace(h, q)
	if err != nil {
		return result, err
	}
	defer live.Close()
	defer d.Close()
	result.LocalState = s.Phase
	if err := guardRestoreStage(d); err != nil {
		return result, err
	}
	if s.Phase == "READY" {
		if s.LatestCommit != nil {
			end := s.LatestCommit.End
			result.Latest = &end
		}
		if s.CommitCleanup {
			if err := finishCommitCleanup(ctx, d, s); err != nil {
				result.LocalState = "FINALIZATION_REQUIRED"
				return result, err
			}
		}
		return result, ErrNoPending
	}
	if s.Phase != "PENDING" && s.Phase != "TERMINAL_FINALIZING" {
		return result, ErrUnsafe
	}
	p, err := loadPending(ctx, d, s, true)
	if err != nil {
		return result, err
	}
	result.Query = recoveryQuery(*p, operation)
	result.ReviewInput = p.Record.Input
	if !h.Profile.AllowsOriginal(p.Record.Authority) {
		return result, sshtransport.ErrAuthority
	}
	// Fresh authorized query using exactly the retained original owner
	// and key. The authority enforces scoped Admin for another owner.
	e, err := send(ctx, h.Profile, result.Query, h.StageDir)
	if errors.Is(err, wire.ErrRemoteDenied) || errors.Is(err, wire.ErrRemoteIntegrity) {
		return result, err
	}
	if err != nil || e.Status == "UNKNOWN" {
		return result, store.ErrUnknown
	}
	return reconcileCommit(ctx, d, h, *p, e, fetch, result)
}

var ErrNoPending = errors.New("NO_PENDING")

func reconcileCommit(ctx context.Context, d *RecordDir, h CheckoutHost, p pendingView, e wire.RecoveryEnd, fetch snapshotFetch, result CommitResult) (CommitResult, error) {
	active, err := h.Profile.Binding()
	if err != nil || !h.Profile.AllowsOriginal(p.Record.Authority) || e.Serving != active {
		return result, store.ErrUnknown
	}
	if _, err := terminalFromEnd(p, e, active); err != nil {
		return result, err
	}
	// A complete authoritative receipt can be reported even if local
	// publication fails; it is never confused with a successful commit.
	result.End, result.LocalState = &e, "FINALIZATION_REQUIRED"
	s, err := loadSelectedState(d)
	if err != nil {
		return result, err
	}
	s, err = recordCommitTerminal(d, s, p, e, active)
	if err != nil {
		// Contradiction with a retained observation is not a newly
		// verified disposition of this local operation.
		if errors.Is(err, store.ErrUnknown) {
			result.End = nil
		}
		return result, err
	}
	var snapshot *wire.SnapshotData
	if e.Status == "ACCEPTED" {
		req := wire.SnapshotRequest{
			AuthorityID: h.Profile.AuthorityID, ActivationID: h.Profile.ActivationID,
			RepositoryID: p.Record.Repository, StrandID: p.Record.Strand, RevisionID: *e.Revision,
		}
		s.checkedRequest(&req)
		data, err := fetch(ctx, h.Profile, p.Record.Authority, req, h.StageDir)
		if err != nil {
			return result, err
		}
		if s.Version == 2 {
			if err = s.acceptCheckedHead(data.Manifest); err != nil {
				return result, err
			}
			if err = localWriteInitial(d, s); err != nil {
				return result, err
			}
		}
		snapshot = &data
	}
	s, err = finalizeCommit(ctx, d, s, p, snapshot)
	if err != nil {
		return result, err
	}
	if err := finishCommitCleanup(ctx, d, s); err != nil {
		return result, err
	}
	result.LocalState = "READY"
	return result, nil
}
