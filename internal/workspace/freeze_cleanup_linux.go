//go:build linux

package workspace

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"

	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/store"
	"golang.org/x/sys/unix"
)

func verifyFreezeSlot(ctx context.Context, d *RecordDir, s stateRecord, base map[string]store.File) error {
	if s.CommitCleanup {
		return ErrUnsafe
	}
	if s.Rejected != nil {
		if s.Package != nil {
			return ErrUnsafe
		}
		s.Package, s.Rejected = s.Rejected, nil
	}
	pending, err := optionalChild(d.root, "pending")
	if err != nil {
		return err
	}
	if pending != nil {
		_, err := pending.List(".", 0)
		pending.Close()
		if err != nil {
			return ErrUnsafe
		}
	}
	for _, name := range []string{"checkout", "update"} {
		if err := absentUpdatePath(d.root, name); err != nil {
			return err
		}
	}
	gens, err := openChild(d.root, "generations")
	if err != nil {
		return err
	}
	names, err := gens.List(".", 1)
	gens.Close()
	if err != nil || len(names) != 1 || names[0] != s.Base.Generation.ID {
		return ErrUnsafe
	}
	parent, err := optionalChild(d.root, "packages")
	if err != nil {
		return err
	}
	if parent == nil {
		if s.Package != nil || s.RetiredPackage != nil {
			return ErrUnsafe
		}
		return nil
	}
	defer parent.Close()
	names, err = parent.List(".", 2)
	if err != nil {
		return err
	}
	active := false
	for _, name := range names {
		if s.Package != nil && name == s.Package.ID {
			active = true
		} else if s.RetiredPackage == nil || name != s.RetiredPackage.ID {
			return ErrUnsafe
		}
	}
	if active != (s.Package != nil) {
		return ErrUnsafe
	}
	if active {
		_, err = readFrozen(ctx, d, s, base, false)
	}
	return err
}

// Retired manifest is authenticated by the durable previous reference,
// never inferred from the currently mutable live files. Keep the manifest
// until both view trees and descriptor have been reclaimed.
func finishFrozenCleanup(ctx context.Context, d *RecordDir, s stateRecord, base map[string]store.File) error {
	if s.RetiredPackage == nil {
		return nil
	}
	if !d.exclusive || d.uncertain || !s.valid() {
		return ErrUnsafe
	}
	active := s
	if active.Rejected != nil {
		active.Package, active.Rejected = active.Rejected, nil
	}
	if active.Package != nil {
		if _, err := readFrozen(ctx, d, active, base, true); err != nil {
			return err
		}
	}
	selected, err := encodeState(s)
	if err != nil {
		return err
	}
	if err := d.syncSelectedRecord(selected); err != nil {
		return err
	}
	parent, err := openChild(d.root, "packages")
	if err != nil {
		return err
	}
	defer parent.Close()
	ref := s.RetiredPackage
	if err := reclaimFrozenPackage(ctx, parent, s, *ref, base); err != nil {
		return err
	}
	if err := syncDir(parent); err != nil {
		return err
	}
	names, err := parent.List(".", 1)
	if err != nil {
		return err
	}
	if active.Package == nil {
		if len(names) != 0 {
			return ErrUnsafe
		}
	} else if len(names) != 1 || names[0] != active.Package.ID {
		return ErrUnsafe
	}
	s.RetiredPackage = nil
	next, err := encodeState(s)
	if err != nil {
		return err
	}
	return d.ReplaceRecord(next)
}

// Reclaim a selected retired package using its authenticated manifest
// and original base. The manifest survives until all view bytes are gone.
func reclaimFrozenPackage(ctx context.Context, parent *Root, s stateRecord, ref artifactRef, base map[string]store.File) error {
	p, err := optionalChild(parent, ref.ID)
	if err != nil {
		return err
	}
	if p != nil {
		defer p.Close()
		names, err := p.List(".", 4)
		if err != nil {
			return err
		}
		if len(names) != 0 {
			present := map[string]bool{}
			for _, n := range names {
				switch n {
				case "base", "candidate", "descriptor", "manifest":
					present[n] = true
				default:
					return ErrUnsafe
				}
			}
			if !present["manifest"] {
				return ErrUnsafe
			}
			raw, err := p.ReadFile("manifest", history.MaxAssetBytes)
			if err != nil || digestText(raw) != ref.Digest {
				return history.ErrIntegrity
			}
			var m frozenPackage
			if decodeStrictJSON(raw, &m) != nil || m.Request != ref.ID || m.Workspace != s.Workspace ||
				m.Owner != s.Principal || m.Authority != s.Authority || m.Repository != s.Repository ||
				m.Strand != s.Strand || !sameJSON(m.Base, *s.Base) {
				return history.ErrIntegrity
			}
			canonical, err := json.Marshal(m)
			if err != nil || !bytes.Equal(canonical, raw) {
				return history.ErrIntegrity
			}
			old := make(map[string]history.Entry, len(base))
			for path, f := range base {
				old[path] = f.Entry
			}
			candidate := make(map[string]history.Entry, len(m.Candidate))
			prev := ""
			for _, item := range m.Candidate {
				n, ok := parseDecimal(item.Length)
				if !ok || !validDigest(item.Digest) || item.Path <= prev || history.ValidatePath(item.Path) != nil {
					return history.ErrIntegrity
				}
				prev = item.Path
				hash, _ := hex.DecodeString(item.Digest)
				e := history.Entry{Content: history.Content{Length: n}}
				copy(e.Content.Digest[:], hash)
				candidate[item.Path] = e
			}
			if m.Candidate == nil || history.ValidateManifest(candidate) != nil {
				return history.ErrIntegrity
			}
			if present["descriptor"] {
				a, err := p.ReadFile("descriptor", history.MaxAssetBytes)
				if err != nil || digestText(a) != m.Asset {
					return history.ErrIntegrity
				}
			}
			for _, view := range []struct {
				name string
				data map[string]history.Entry
			}{{"base", old}, {"candidate", candidate}} {
				if !present[view.name] {
					continue
				}
				tree, err := openChild(p, view.name)
				if err != nil {
					return err
				}
				err = reclaimTree(ctx, tree, view.data)
				tree.Close()
				if err != nil {
					return err
				}
				if err := removeProtected(p, view.name, unix.AT_REMOVEDIR); err != nil {
					return err
				}
			}
			for _, name := range []string{"descriptor", "manifest"} {
				if present[name] {
					if err := removeProtected(p, name, 0); err != nil {
						return err
					}
				}
			}
		}
		if err := removeProtected(parent, ref.ID, unix.AT_REMOVEDIR); err != nil {
			return err
		}
	}
	return syncDir(parent)
}
