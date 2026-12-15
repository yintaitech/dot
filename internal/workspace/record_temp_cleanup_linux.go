//go:build linux

package workspace

import (
	"bytes"
	"context"
	"encoding/hex"
	"os"
	"strings"

	"github.com/yintaitech/dot/internal/history"
	"golang.org/x/sys/unix"
)

func recordTempName(name string) bool {
	suffix, ok := strings.CutPrefix(name, "state-tmp-")
	if !ok || len(suffix) != 32 {
		return false
	}
	raw, err := hex.DecodeString(suffix)
	return err == nil && hex.EncodeToString(raw) == suffix
}

// Reclaim only unpublished replacement scratch in a verified, settled
// READY workspace. A temp name is never a selected state or permission
// to adopt another artifact. Registration must already have been verified
// by the exclusive-lock coordinator. Shared observers never call this.
func reclaimReadyRecordTemps(ctx context.Context, d *RecordDir, s stateRecord) error {
	if d.lock < 0 || !d.exclusive || d.uncertain || !s.valid() ||
		s.Phase != "READY" || s.Pending != nil || s.Transition != nil ||
		s.Disposition != nil || s.Finalization != nil || s.Cleanup != nil ||
		s.RetiredPackage != nil || s.CommitCleanup {
		return ErrUnsafe
	}
	names, err := d.root.List(".", history.MaxEntries)
	if err != nil {
		return err
	}
	var temps []string
	for _, name := range names {
		if recordTempName(name) {
			temps = append(temps, name)
			continue
		}
		switch name {
		case "lock", "state", "generations", "packages", "pending":
		default:
			// Do not interpret unrecognized root entries or cleanup
			// an ambiguous namespace. The capacity check still charges
			// retained files.
			return nil
		}
	}
	if len(temps) == 0 {
		return nil
	}
	base, err := syncTarget(ctx, d, s, *s.Base)
	if err != nil {
		return err
	}
	if err := verifyFreezeSlot(ctx, d, s, base); err != nil {
		return err
	}
	check := s
	if check.Rejected != nil {
		check.Package, check.Rejected = check.Rejected, nil
	}
	if check.Package != nil {
		if _, err := readFrozen(ctx, d, check, base, true); err != nil {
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
	fd, err := d.root.open("state", unix.O_PATH)
	if err != nil {
		return err
	}
	stateStat, err := stat(fd)
	unix.Close(fd)
	if err != nil {
		return err
	}
	// Inspect the complete deletion set first. Do not delete anything
	// if any candidate is a link, a special file, or an oversized object.
	stamps := make([]unix.Stat_t, 0, len(temps))
	for _, name := range temps {
		if err := ctx.Err(); err != nil {
			return err
		}
		fd, err := d.root.open(name, unix.O_PATH|unix.O_NOFOLLOW)
		if err != nil {
			return err
		}
		st, err := stat(fd)
		unix.Close(fd)
		if err != nil {
			return err
		}
		if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Mode&07777 != 0600 ||
			st.Nlink != 1 || st.Uid != stateStat.Uid || st.Uid != uint32(os.Geteuid()) ||
			st.Size < 0 || st.Size > maxRecord+40 {
			return ErrUnsafe
		}
		stamps = append(stamps, st)
	}
	for i, name := range temps {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := d.root.checkPath(name, stamps[i]); err != nil {
			return err
		}
		if err := removeProtected(d.root, name, 0); err != nil {
			d.uncertain = true
			return err
		}
	}
	again, err := d.ReadRecord()
	if err != nil || !bytes.Equal(again, selected) {
		d.uncertain = true
		return ErrUnsafe
	}
	return nil
}
