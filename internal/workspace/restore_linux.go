//go:build linux

package workspace

import (
	"context"
	"errors"
	"path/filepath"
)

var ErrRestoreBaseConflict = errors.New("expected Base does not match selected Base")

// RestoreLocal does not load a remote profile or perform remote work.
func RestoreLocal(ctx context.Context, path string, implicit bool, expected string) (CheckoutResult, error) {
	var zero CheckoutResult
	root, err := FindLocalRepo(path)
	if err != nil {
		return zero, err
	}
	r, err := openLocalRepo(ctx, root, true)
	if err != nil {
		return zero, err
	}
	defer r.Close()
	w, err := r.locate(path, implicit)
	if err != nil {
		return zero, err
	}
	if w.Phase != "REGISTERED" {
		return zero, ErrUnsafe
	}
	live, err := openLocalRoot(filepath.Join(root, w.Name))
	if err != nil {
		return zero, err
	}
	defer live.Close()
	d, s, err := r.openRecord(w, live, true)
	if err != nil {
		return zero, err
	}
	defer d.Close()
	if s.Base == nil || s.Pending != nil || s.Disposition != nil || s.CommitCleanup || s.RetiredPackage != nil {
		return zero, ErrUnsafe
	}
	if s.Base.Revision != expected {
		return zero, ErrRestoreBaseConflict
	}
	if s.Cleanup != nil {
		if s.Cleanup.Kind != "restore" {
			return zero, ErrUnsafe
		}
		if err = finishUpdateCleanup(ctx, d, s); err != nil {
			return zero, err
		}
		return checkedRestoreResult(ctx, d, live)
	}
	if !s.Restoring {
		if s.Phase != "READY" {
			return zero, ErrUnsafe
		}
		// Preserve unfinished foreign Update and checkout staging.
		for _, name := range []string{"update", "checkout"} {
			x, e := optionalChild(d.root, name)
			if e != nil {
				return zero, e
			}
			if x != nil {
				x.Close()
				return zero, ErrUnsafe
			}
		}
		if err = reclaimIncompleteRestore(ctx, d, s); err != nil {
			return zero, err
		}
		recovered, err := recoverStagedTransition(ctx, d, live, s, expected, true)
		if err != nil {
			return zero, err
		}
		if !recovered {
			if err = beginTransition(ctx, d, live, [16]byte{}, 0, [32]byte{}, nil, true); err != nil {
				return zero, err
			}
		}
		s, err = loadSelectedState(d)
		if err != nil {
			return zero, err
		}
	}
	if s.Restoring {
		if _, err = resumeTransition(ctx, d, live, -1, true); err != nil {
			return zero, err
		}
	}
	return checkedRestoreResult(ctx, d, live)
}

func checkedRestoreResult(ctx context.Context, d *RecordDir, live *Root) (CheckoutResult, error) {
	out, e := readyCheckoutResult(ctx, d, live)
	if e != nil {
		return CheckoutResult{}, e
	}
	if out.Dirty == nil || *out.Dirty {
		return CheckoutResult{}, ErrUnsafe
	}
	return out, nil
}
