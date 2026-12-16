//go:build linux

package workspace

import (
	"context"
	"errors"
	"os"
	"strings"

	"github.com/yintaitech/dot/internal/history"
	"golang.org/x/sys/unix"
)

const restoreIntentDraft = "intent.draft"

func guardRestoreStage(d *RecordDir) error {
	stage, err := optionalChild(d.root, "restore")
	if err != nil {
		return err
	}
	if stage != nil {
		stage.Close()
		return ErrUnsafe
	}
	return nil
}

// A restore cannot touch live files before the workspace record selects an
// exact final intent. Under the exclusive record lock, reclaim only the
// private BUILDING subtree (no final intent), never the live workspace or a
// selected or complete intent. A crash during this cleanup is restartable.
func reclaimIncompleteRestore(ctx context.Context, d *RecordDir, s stateRecord) error {
	if d.lock < 0 || !d.exclusive || d.uncertain || s.Phase != "READY" || s.Transition != nil ||
		s.Restoring || s.Base == nil || s.Pending != nil || s.Cleanup != nil || s.CommitCleanup ||
		s.Disposition != nil || s.Finalization != nil || s.RetiredPackage != nil {
		return ErrUnsafe
	}
	stage, err := optionalChild(d.root, "restore")
	if err != nil || stage == nil {
		return err
	}
	defer stage.Close()
	if err = registryPrivateDir(stage); err != nil {
		return err
	}
	var final unix.Stat_t
	if err = unix.Fstatat(stage.fd, "intent", &final, unix.AT_SYMLINK_NOFOLLOW); err == nil {
		return nil // complete intent is validated by exact preselection recovery
	} else if !errors.Is(err, unix.ENOENT) {
		return err
	}
	base, err := syncTarget(ctx, d, s, *s.Base)
	if err != nil {
		return err
	}
	if err := verifyFreezeSlot(ctx, d, s, base); err != nil {
		return err
	}
	selected, err := encodeState(s)
	if err != nil {
		return err
	}
	if err := d.syncSelectedRecord(selected); err != nil {
		return err
	}
	names, err := stage.listBounded(".", 2*history.MaxEntries+1, 2*history.MaxEntries+1)
	if err != nil {
		return err
	}
	for _, name := range names {
		if name == restoreIntentDraft {
			var st unix.Stat_t
			if err := unix.Fstatat(stage.fd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil ||
				st.Mode&unix.S_IFMT != unix.S_IFREG || st.Mode&0777 != 0600 && st.Mode&0777 != 0400 ||
				st.Uid != uint32(os.Geteuid()) || st.Nlink != 1 || st.Size < 0 || st.Size > int64(history.MaxAssetBytes) {
				return ErrUnsafe
			}
			continue
		}
		n, valid := parseDecimal(strings.TrimPrefix(name, "dir-"))
		if !strings.HasPrefix(name, "dir-") || !valid || n >= 2*history.MaxEntries {
			return ErrUnsafe
		}
		child, err := openChild(stage, name)
		if err != nil {
			return err
		}
		err = registryPrivateDir(child)
		if err == nil {
			_, err = child.List(".", 0)
		}
		child.Close()
		if err != nil {
			return err
		}
	}
	for _, name := range names {
		flags := unix.AT_REMOVEDIR
		if name == restoreIntentDraft {
			flags = 0
		}
		if err = removeProtected(stage, name, flags); err != nil {
			return err
		}
	}
	if err = stage.Check(); err != nil {
		return err
	}
	return removeProtected(d.root, "restore", unix.AT_REMOVEDIR)
}
