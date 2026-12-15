//go:build linux

package workspace

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"

	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/registrydb"
	"golang.org/x/sys/unix"
)

// claimLock is scoped to one already-admitted workspace identity. The
// protected lock inode is permanent; no removal/recreation on retry.
// No global lock is held while the slot or working files are checked.
func (v *registryV2) claimLock(workspace string) (func(), error) {
	if !validUUID(workspace) || v.check() != nil {
		return nil, ErrUnsafe
	}
	locks, e := openChild(v.root, "locks")
	if e != nil {
		return nil, e
	}
	fd, e := unix.Openat(locks.fd, workspace, unix.O_RDWR|unix.O_CREAT|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0600)
	if e != nil {
		locks.Close()
		return nil, e
	}
	close := func() { unix.Close(fd); locks.Close() }
	st, e := stat(fd)
	if e != nil || st.Uid != uint32(os.Geteuid()) || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Mode&0777 != 0600 || st.Nlink != 1 || st.Size != 0 {
		close()
		return nil, ErrUnsafe
	}
	if e = unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); e != nil {
		close()
		return nil, e
	}
	if e = locks.checkPath(workspace, st); e != nil {
		close()
		return nil, e
	}
	if e = unix.Fsync(fd); e != nil {
		close()
		return nil, e
	}
	if e = syncDir(locks); e != nil {
		close()
		return nil, e
	}
	return close, nil
}

// finishV2Registration resumes the selected claim only. Foreign slots are
// not scanned; the indexed identity boundary disallows aliasing. The caller
// holds claimLock across this exact filesystem publication.
func finishV2Registration(ctx context.Context, v *registryV2, live *Root, initial stateRecord) (string, error) {
	if v.check() != nil || !initial.valid() || initial.Phase != "INITIALIZING" || initial.RootPath != live.path || initial.Root != rootRecord(live.id) || !disjoint(v.root.path, live.path) || v.root.id.Device != live.id.Device || v.root.id.Mount != live.id.Mount {
		return "", ErrUnsafe
	}
	c, e := v.db.Claim(ctx, live.path)
	if e != nil {
		return "", e
	}
	r, e := decodeV2Registration(c)
	if e != nil || r.Initial == nil || r.Slot != nil {
		return "", ErrUnsafe
	}
	payload, e := encodeState(initial)
	if e != nil {
		return "", e
	}
	expected, e := encodeState(*r.Initial)
	if e != nil || !bytes.Equal(expected, payload) {
		return "", ErrUnsafe
	}
	envelope, err := encodeRecord(payload)
	if err != nil {
		return "", err
	}
	if err = checkRegistrationRoot(live, initial); err != nil {
		return "", err
	}
	slots, err := openChild(v.root, "workspaces")
	if err != nil {
		return "", err
	}
	defer slots.Close()
	name := initial.Workspace
	if existingSlot, e := rootIfExists(slots, name); e != nil {
		return "", e
	} else if existingSlot == nil {
		if err := unix.Mkdirat(slots.fd, name, 0700); err != nil {
			return "", err
		}
	} else {
		existingSlot.Close()
	}
	slot, err := openChild(slots, name)
	if err != nil {
		return "", err
	}
	defer slot.Close()
	children, err := slot.List(".", 3)
	if err != nil {
		return "", err
	}
	existing := map[string]bool{}
	for _, child := range children {
		switch child {
		case "lock", "state", "generations":
			existing[child] = true
		default:
			return "", ErrUnsafe
		}
	}
	// Slot creation precedes these writes in order. Refuse an impossible
	// partial order rather than recreating missing authority state.
	if existing["state"] && !existing["lock"] || existing["generations"] && !existing["state"] {
		return "", ErrUnsafe
	}
	if existing["lock"] {
		if err := syncFileBytes(slot, "lock", nil); err != nil {
			return "", err
		}
	} else if err := createProtectedFile(slot, "lock", nil); err != nil {
		return "", err
	}
	if existing["state"] {
		if err := syncFileBytes(slot, "state", envelope); err != nil {
			return "", err
		}
	} else if err := createProtectedFile(slot, "state", envelope); err != nil {
		return "", err
	}
	if !existing["generations"] {
		if err := unix.Mkdirat(slot.fd, "generations", 0700); err != nil {
			return "", err
		}
	}
	g, err := openChild(slot, "generations")
	if err != nil {
		return "", err
	}
	defer g.Close()
	if _, err := g.List(".", 0); err != nil {
		return "", err
	}
	if err := syncDir(g); err != nil {
		return "", err
	}
	if err := syncDir(slot); err != nil {
		return "", err
	}
	if err := syncDir(slots); err != nil {
		return "", err
	}
	w, err := LockRecords(slot.path, slot.id, true)
	if err != nil {
		return "", err
	}
	defer w.Close()
	if err := w.syncSelectedRecord(payload); err != nil {
		return "", err
	}
	if err := checkRegistrationRoot(live, initial); err != nil {
		return "", err
	}
	if err := syncDir(live); err != nil {
		return "", err
	}
	id := rootRecord(slot.id)
	r.Slot = &id
	r.Initial = nil
	complete, e := json.Marshal(r)
	if e != nil {
		return "", e
	}
	e = v.db.Write(ctx, func(tx *sql.Tx) error {
		if e := v.check(); e != nil {
			return e
		}
		if e := bindRegistryPhysical(ctx, tx, r.RootPath, "slot", id); e != nil {
			return e
		}
		return registrydb.ConvertClaim(ctx, tx, r.RootPath, c.Workspace, "INITIALIZING", "REGISTERED", complete)
	})
	if e != nil {
		return "", e
	}
	return name, v.check()
}

// Admit a standalone pre-existing root (ordinary checkout or explicit
// Genesis import). The precise INITIALIZING record and physical root are
// committed with the new quota claim before creating the slot.
func reserveV2Existing(ctx context.Context, v *registryV2, live *Root, initial stateRecord) error {
	if v.check() != nil || !initial.valid() || initial.Phase != "INITIALIZING" || initial.Root != rootRecord(live.id) || initial.RootPath != live.path || !disjoint(v.root.path, live.path) || v.root.id.Device != live.id.Device || v.root.id.Mount != live.id.Mount {
		return ErrUnsafe
	}
	workspace, e := registryUUID(initial.Workspace)
	if e != nil {
		return e
	}
	r := v2Registration{registration: registration{Workspace: initial.Workspace, RootPath: live.path, Root: initial.Root, Initial: &initial}, Scope: scopeV2(initial)}
	body, e := json.Marshal(r)
	if e != nil {
		return e
	}
	if e = checkRegistrationRoot(live, initial); e != nil {
		return e
	}
	return v.db.Write(ctx, func(tx *sql.Tx) error {
		if e := v.check(); e != nil {
			return e
		}
		if e := registryPathFree(ctx, tx, live.path, nil); e != nil {
			return e
		}
		if e := bindRegistryPhysical(ctx, tx, live.path, "root", r.Root); e != nil {
			return e
		}
		e := registrydb.ReserveClaims(ctx, tx, []registrydb.Claim{{Path: live.path, Workspace: workspace, Phase: "INITIALIZING", Body: body}})
		if errors.Is(e, registrydb.ErrLimit) {
			return history.ErrLimit
		}
		return e
	})
}
