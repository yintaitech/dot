//go:build linux

package workspace

import (
	"context"

	"github.com/yintaitech/dot/internal/store"
)

func updateRetired(s stateRecord) *artifactRef {
	if s.Package != nil {
		return s.Package
	}
	return s.Rejected
}

// The journal identifies the exact invalidated package. It is still
// reachable during MATERIALIZING and must verify against the old base.
func verifyUpdateRetired(ctx context.Context, d *RecordDir, s stateRecord, ref *artifactRef, base map[string]store.File) error {
	if !ref.valid() {
		return ErrUnsafe
	}
	parent, err := optionalChild(d.root, "packages")
	if err != nil {
		return err
	}
	if parent == nil {
		if ref != nil {
			return ErrUnsafe
		}
		return nil
	}
	defer parent.Close()
	names, err := parent.List(".", 1)
	if err != nil {
		return err
	}
	if ref == nil {
		if len(names) != 0 {
			return ErrUnsafe
		}
		return nil
	}
	if len(names) != 1 || names[0] != ref.ID {
		return ErrUnsafe
	}
	check := s
	check.Package, check.Rejected = ref, nil
	_, err = readFrozen(ctx, d, check, base, true)
	return err
}
