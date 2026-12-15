//go:build linux

package workspace

import (
	"context"
	"sort"

	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/store"
)

// An unselected complete Freeze package may be identified only under
// the exclusive lock with a settled READY state, no Pending, no other
// transition and the original base/carry/authority association. Validate
// it in an in-memory projection, never publish it as an active package
// or change the selected carry. Publish only the retirement reference
// before deleting anything, so another crash can resume exact cleanup.
// Incomplete or unknown artifacts remain blocked.
func retireUnpublishedFreeze(ctx context.Context, d *RecordDir, s stateRecord, base map[string]store.File) error {
	if d.lock < 0 || !d.exclusive || d.uncertain || !s.valid() ||
		s.Phase != "READY" || s.RetiredPackage != nil || s.Pending != nil ||
		s.Transition != nil || s.Disposition != nil || s.Cleanup != nil || s.CommitCleanup {
		return ErrUnsafe
	}
	parent, err := optionalChild(d.root, "packages")
	if err != nil || parent == nil {
		return err
	}
	defer parent.Close()
	names, err := parent.List(".", 2)
	if err != nil {
		return err
	}
	active := s.Package
	if active == nil {
		active = s.Rejected
	}
	var orphan string
	for _, name := range names {
		if active != nil && name == active.ID {
			continue
		}
		if orphan != "" || !validUUID(name) {
			return ErrUnsafe
		}
		orphan = name
	}
	if orphan == "" {
		return nil
	}
	p, err := openChild(parent, orphan)
	if err != nil {
		return err
	}
	defer p.Close()
	raw, err := p.ReadFile("manifest", history.MaxAssetBytes)
	if err != nil {
		return err
	}
	var m frozenPackage
	if err := decodeStrictJSON(raw, &m); err != nil {
		return err
	}
	if !sameJSON(m.CarryBefore, s.Carry) {
		return history.ErrIntegrity
	}
	ref := artifactRef{orphan, digestText(raw)}
	// Validate the complete original active slot and absence of any
	// competing transition using the proposed retirement reference.
	retiring := s
	retiring.RetiredPackage = &ref
	if !retiring.valid() {
		return ErrUnsafe
	}
	if err := verifyFreezeSlot(ctx, d, retiring, base); err != nil {
		return err
	}
	if active != nil {
		check := s
		check.Package, check.Rejected = active, nil
		if _, err := readFrozen(ctx, d, check, base, true); err != nil {
			return err
		}
	}
	projection := s
	projection.Package, projection.Rejected = &ref, nil
	carry := map[string]bool{}
	for _, path := range s.Carry {
		carry[path] = true
	}
	for _, path := range m.Expansion {
		carry[path] = true
	}
	projection.Carry = make([]string, 0, len(carry))
	for path := range carry {
		projection.Carry = append(projection.Carry, path)
	}
	sort.Strings(projection.Carry)
	if _, err := readFrozen(ctx, d, projection, base, true); err != nil {
		return err
	}
	if err := syncDir(parent); err != nil {
		return err
	}
	selected, err := encodeState(s)
	if err != nil {
		return err
	}
	if err := d.syncSelectedRecord(selected); err != nil {
		return err
	}
	next, err := encodeState(retiring)
	if err != nil {
		return err
	}
	return d.ReplaceRecord(next)
}
