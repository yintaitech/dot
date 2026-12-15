//go:build linux

package workspace

import (
	"errors"

	"golang.org/x/sys/unix"
)

// recoverStagedCheckout reuses a fully durable, exactly associated intent
// if the state replacement was interrupted before MATERIALIZING. Partial
// or ambiguous staged artifacts remain blocked; never choose a new target.
func recoverStagedCheckout(d *RecordDir, live *Root, s stateRecord) (bool, error) {
	if s.Phase != "INITIALIZING" || s.Root != rootRecord(live.id) || s.RootPath != live.path {
		return false, ErrUnsafe
	}
	stage, err := openChild(d.root, "checkout")
	if errors.Is(err, unix.ENOENT) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer stage.Close()
	return recoverCheckoutIntent(d, live, s, stage)
}
