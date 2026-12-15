//go:build linux

package workspace

import (
	"context"
	"encoding/json"

	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/store"
	"golang.org/x/sys/unix"
)

func deferredBytes(s stateRecord) []byte {
	if s.DeferredRule == nil {
		return nil
	}
	return s.DeferredRule.Bytes
}

// The selected original record authenticates every surviving pending file.
func reclaimPending(d *RecordDir, p pendingRecord) error {
	parent, err := openChild(d.root, "pending")
	if err != nil {
		return err
	}
	defer parent.Close()
	names, err := parent.List(".", 1)
	if err != nil || len(names) == 1 && names[0] != p.Request {
		return ErrUnsafe
	}
	root, err := optionalChild(parent, p.Request)
	if err != nil {
		return err
	}
	if root == nil {
		return syncDir(parent)
	}
	defer root.Close()
	names, err = root.List(".", 3)
	if err != nil {
		return err
	}
	expected, err := json.Marshal(p)
	if err != nil {
		return err
	}
	for _, name := range names {
		var ref contentRef
		switch name {
		case "descriptor":
			ref = p.Descriptor
		case "metadata":
			if p.Metadata == nil {
				return ErrUnsafe
			}
			ref = *p.Metadata
		case "manifest":
			ref = contentPointer(expected)
		default:
			return ErrUnsafe
		}
		n, ok := parseDecimal(ref.Length)
		if !ok {
			return ErrUnsafe
		}
		data, err := root.ReadFile(name, n)
		if err != nil || !checkContentPointer(ref, data) {
			return history.ErrIntegrity
		}
	}
	for _, name := range names {
		if err := removeProtected(root, name, 0); err != nil {
			return err
		}
	}
	return removeProtected(parent, p.Request, unix.AT_REMOVEDIR)
}

// Clean only after READY has selected the exact accepted base or verified
// rejection. Unknown artifacts block. Rejected candidates remain readable.
func finishCommitCleanup(ctx context.Context, d *RecordDir, s stateRecord) error {
	if !s.CommitCleanup {
		return nil
	}
	if !d.exclusive || d.uncertain || !s.valid() {
		return ErrUnsafe
	}
	base, err := syncTarget(ctx, d, s, *s.Base)
	if err != nil {
		return err
	}
	raw, err := encodeState(s)
	if err != nil {
		return err
	}
	if err := d.syncSelectedRecord(raw); err != nil {
		return err
	}
	o := s.LatestCommit
	parent, err := openChild(d.root, "packages")
	if err != nil {
		return err
	}
	defer parent.Close()
	names, err := parent.List(".", 1)
	if err != nil || len(names) == 1 && names[0] != o.Record.Package.ID {
		return ErrUnsafe
	}
	gens, err := openChild(d.root, "generations")
	if err != nil {
		return err
	}
	defer gens.Close()
	if o.End.Status == "ACCEPTED" {
		if s.Rejected != nil || s.Base.Revision != *o.End.Revision ||
			s.Base.Generation.ID == o.Record.Base.Generation.ID {
			return ErrUnsafe
		}
		g, err := gens.List(".", 2)
		if err != nil {
			return err
		}
		for _, n := range g {
			if n != s.Base.Generation.ID && n != o.Record.Base.Generation.ID {
				return ErrUnsafe
			}
		}
		if len(names) == 1 {
			old := s
			old.Base = &o.Record.Base
			oldFiles, err := syncTarget(ctx, d, old, o.Record.Base)
			if err != nil {
				return err
			}
			if err := reclaimFrozenPackage(ctx, parent, old, o.Record.Package, oldFiles); err != nil {
				return err
			}
		}
		if err := reclaimOldGeneration(ctx, gens, s, o.Record.Base); err != nil {
			return err
		}
	} else {
		if s.Rejected == nil || *s.Rejected != o.Record.Package || !sameJSON(*s.Base, o.Record.Base) || len(names) != 1 {
			return ErrUnsafe
		}
		check := s
		check.Package, check.Rejected, check.CommitCleanup = s.Rejected, nil, false
		if _, err := readFrozen(ctx, d, check, base, true); err != nil {
			return err
		}
	}
	if err := reclaimPending(d, o.Record); err != nil {
		return err
	}
	if err := syncDir(parent); err != nil {
		return err
	}
	names, err = gens.List(".", 1)
	if err != nil || len(names) != 1 || names[0] != s.Base.Generation.ID {
		return ErrUnsafe
	}
	if err := syncDir(d.root); err != nil {
		return err
	}
	s.CommitCleanup = false
	return publishCommitState(d, s)
}

func scanSelectedBase(ctx context.Context, live *Root, base map[string]store.File, s stateRecord) (*ScanResult, error) {
	if s.DeferredRule != nil {
		if _, err := store.ParseIgnore(s.DeferredRule.Bytes); err != nil {
			return nil, history.ErrIntegrity
		}
	}
	return live.Scan(ctx, base, s.Carry, deferredBytes(s))
}
