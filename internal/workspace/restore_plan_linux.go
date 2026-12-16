//go:build linux

package workspace

import (
	"context"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/store"
	"golang.org/x/sys/unix"
)

// Build an ephemeral transition preimage from one verified scan. Retained
// ignore expansions are deliberately omitted from the destructive preimage.
func planRestore(ctx context.Context, live *Root, s stateRecord, base map[string]store.File) (*updatePlan, error) {
	scan, err := live.Scan(ctx, base, s.Carry, deferredBytes(s))
	if err != nil {
		return nil, err
	}
	retain := make(map[string]bool, len(scan.Expansion))
	for _, p := range scan.Expansion {
		retain[p] = true
	}
	from := make(map[string]store.File, len(scan.Files))
	for p, b := range scan.Files {
		if retain[p] {
			continue
		}
		entry := base[p].Entry
		if entry.Asset == (history.UUID{}) {
			entry.Asset, err = history.AllocateUUID()
			if err != nil {
				return nil, err
			}
			entry.Version, err = history.AllocateUUID()
			if err != nil {
				return nil, err
			}
		}
		entry.Content = history.Content{Digest: binding.Hash(b), Length: uint64(len(b))}
		from[p] = store.File{Entry: entry, Bytes: b}
	}
	plan, err := planTransition(ctx, live, from, base, s.Carry, deferredBytes(s), true)
	if err != nil {
		return nil, err
	}
	// Such a path is retained but would become an effective addition after
	// the old ignore rules are restored. Never turn it into a delete action.
	if len(plan.Visible) != 0 {
		return nil, ErrUnsafe
	}
	return plan, nil
}

func transitionDirectory(restore bool) string {
	if restore {
		return "restore"
	}
	return "update"
}

func checkTransitionProjection(in updateIntent, base, target map[string]store.File) error {
	if !in.Restore {
		return checkUpdateProjection(in, base, target)
	}
	if !sameUpdateJSON(in.Old, in.Target) || len(in.Plan.Visible) != 0 {
		return ErrUnsafe
	}
	nodes, err := updateExpected(in, 0)
	if err != nil {
		return err
	}
	preimage := make(map[string]store.File)
	for p, n := range nodes {
		if n.Kind == unix.S_IFREG && n.Stamp == "" && n.Content != nil {
			preimage[p] = store.File{Entry: history.Entry{Content: *n.Content}}
		}
	}
	return checkUpdateProjection(in, preimage, target)
}
