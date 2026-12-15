//go:build linux

package workspace

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/yintaitech/dot/internal/history"
)

// A persisted complete intent is a pinned target, even if INITIALIZING
// remains selected. Verify all target bytes and sync the complete tree
// before adopting it. No live bytes may exist in this prepublication gap.
func recoverCheckoutIntent(d *RecordDir, live *Root, s stateRecord, stage *Root) (bool, error) {
	if _, err := live.List(".", 0); err != nil {
		return false, err
	}
	stageNames, err := stage.List(".", 2)
	if err != nil || !(len(stageNames) == 1 && stageNames[0] == "intent" || len(stageNames) == 2 && stageNames[0] == checkoutLogName && stageNames[1] == "intent") {
		return false, ErrUnsafe
	}
	raw, err := stage.ReadFile("intent", history.MaxAssetBytes)
	if err != nil {
		return false, err
	}
	var in checkoutIntent
	if err := decodeStrictJSON(raw, &in); err != nil {
		return false, err
	}
	canonical, err := json.Marshal(in)
	if err != nil || !bytes.Equal(canonical, raw) || in.Version != 1 || in.Workspace != s.Workspace ||
		in.Root != s.Root || !in.Target.valid() {
		return false, ErrUnsafe
	}
	gens, err := openChild(d.root, "generations")
	if err != nil {
		return false, err
	}
	defer gens.Close()
	generationNames, err := gens.List(".", 1)
	if err != nil || len(generationNames) != 1 || generationNames[0] != in.Target.Generation.ID {
		return false, ErrUnsafe
	}
	if _, err := syncTarget(context.Background(), d, s, in.Target); err != nil {
		return false, err
	}
	if err := syncFileBytes(stage, "intent", raw); err != nil {
		return false, err
	}
	logged := len(stageNames) == 2
	if logged {
		seed := digestText(raw)
		j, _, err := openCheckoutLog(stage, seed, 0, seed, false)
		if err != nil {
			return false, err
		}
		j.close()
	}
	if err := syncDir(stage); err != nil {
		return false, err
	}
	previous, err := encodeState(s)
	if err != nil {
		return false, err
	}
	if err := d.syncSelectedRecord(previous); err != nil {
		return false, err
	}
	s.Phase = "MATERIALIZING"
	s.Transition = &artifactRef{in.Target.Generation.ID, digestText(raw)}
	s.Checkout = &checkoutProgress{Cursor: "0", Dirs: []diskRoot{}}
	if logged {
		seed := s.Transition.Digest
		s.Checkout.Log = &seed
	}
	next, err := encodeState(s)
	if err != nil {
		return false, err
	}
	if err := d.ReplaceRecord(next); err != nil {
		return false, err
	}
	return true, nil
}
