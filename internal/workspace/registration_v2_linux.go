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
	if !validUUID(workspace) {
		return nil, ErrUnsafe
	}
	return v.registryLockKey(workspace)
}
func (v *registryV2) registryLockKey(workspace string) (func(), error) {
	if history.ValidatePath(workspace) != nil || v.check() != nil {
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
func reserveV2Existing(ctx context.Context, v *registryV2, live *Root, initial stateRecord, revision *string) error {
	if v.check() != nil || !initial.valid() || initial.Phase != "INITIALIZING" || initial.Root != rootRecord(live.id) || initial.RootPath != live.path || !disjoint(v.root.path, live.path) || v.root.id.Device != live.id.Device || v.root.id.Mount != live.id.Mount {
		return ErrUnsafe
	}
	workspace, e := registryUUID(initial.Workspace)
	if e != nil {
		return e
	}
	r := v2Registration{registration: registration{Workspace: initial.Workspace, RootPath: live.path, Root: initial.Root, Initial: &initial}, Scope: scopeV2(initial), RequestedRevision: revision}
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
		if e := v.preflight(65536, 12); e != nil {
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

// Complete an existing exact claim, or admit a new empty standalone root.
// No globally incomplete registration can block this disjoint path.
func ensureV2CheckoutRegistration(ctx context.Context, v *registryV2, live *Root, h CheckoutHost, q CheckoutSelection, authority string) error {
	c, e := v.db.Claim(ctx, live.path)
	if errors.Is(e, sql.ErrNoRows) {
		id, allocErr := history.AllocateUUID()
		if allocErr != nil {
			return allocErr
		}
		initial := stateRecord{Version: 1, Workspace: uuidText(id), RootPath: live.path, Root: rootRecord(live.id), Repository: q.Repository, Strand: q.Strand, Principal: h.Profile.PrincipalID, Authority: authority, Profile: h.ProfileName, Phase: "INITIALIZING", Carry: []string{}}
		if _, e = encodeState(initial); e != nil {
			return e
		}
		if e = reserveV2Existing(ctx, v, live, initial, &q.Revision); e != nil {
			return e
		}
		c, e = v.db.Claim(ctx, live.path)
	}
	if e != nil {
		return e
	}
	r, e := decodeV2Registration(c)
	if e != nil {
		return e
	}
	if r.Root != rootRecord(live.id) || r.Scope.Repository != q.Repository || r.Scope.Strand != q.Strand || r.Scope.Principal != h.Profile.PrincipalID || r.Scope.Profile != h.ProfileName || !h.Profile.AllowsOriginal(r.Scope.Authority) {
		return ErrUnsafe
	}
	if r.Slot != nil {
		return nil
	}
	if r.RequestedRevision == nil || *r.RequestedRevision != q.Revision {
		return ErrUnsafe
	}
	unlock, e := v.claimLock(r.Workspace)
	if e != nil {
		return e
	}
	defer unlock()
	c, e = v.db.Claim(ctx, live.path)
	if e != nil {
		return e
	}
	current, e := decodeV2Registration(c)
	if e != nil || current.Root != r.Root || current.Scope != r.Scope || current.Workspace != r.Workspace {
		return ErrUnsafe
	}
	if current.Slot != nil {
		return nil
	}
	if current.Initial == nil || current.Initial.InitTarget != nil || current.RequestedRevision == nil || *current.RequestedRevision != q.Revision {
		return ErrUnsafe
	}
	_, e = finishV2Registration(ctx, v, live, *current.Initial)
	return e
}
