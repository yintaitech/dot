//go:build linux

package workspace

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/registrydb"
	"golang.org/x/sys/unix"
)

const registryDatabaseName = "registry.sqlite"

type registryV2 struct {
	root     *Root
	db       *registrydb.DB
	identity unix.Stat_t
	step     func(string)
}

func registryAnchor(r *Root) string {
	// uint64 values retained exactly, with the physical directory and path
	// bound to the configured anchor, not an inferred workspace marker.
	return r.path + "\n" + decimalText(r.id.Device) + ":" + decimalText(r.id.Inode) + ":" + decimalText(r.id.Mount)
}

func registryPrivateDir(r *Root) error {
	st, e := stat(r.fd)
	if e != nil || st.Uid != uint32(os.Geteuid()) || st.Mode&0777 != 0700 {
		return ErrUnsafe
	}
	return r.Check()
}

func registryFile(r *Root, name string, optional bool) (unix.Stat_t, error) {
	fd, e := r.open(name, unix.O_PATH)
	if optional && errors.Is(e, unix.ENOENT) {
		return unix.Stat_t{}, nil
	}
	if e != nil {
		return unix.Stat_t{}, e
	}
	defer unix.Close(fd)
	st, e := stat(fd)
	// SQLite creates sidecars with the permissions of the database file.
	if e != nil || st.Uid != uint32(os.Geteuid()) || st.Mode&0777 != 0600 || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 {
		return unix.Stat_t{}, ErrUnsafe
	}
	return st, nil
}

func registryFiles(r *Root) (unix.Stat_t, error) {
	if e := registryPrivateDir(r); e != nil {
		return unix.Stat_t{}, e
	}
	// V1 nonempty or unexpected state must not be silently adopted.
	if fd, e := r.open("state", unix.O_PATH); e == nil {
		unix.Close(fd)
		return unix.Stat_t{}, ErrUnsafe
	} else if !errors.Is(e, unix.ENOENT) {
		return unix.Stat_t{}, e
	}
	st, e := registryFile(r, registryDatabaseName, false)
	if e != nil {
		return st, e
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, e = registryFile(r, registryDatabaseName+suffix, true); e != nil {
			return st, e
		}
	}
	return st, nil
}

func (v *registryV2) check() error {
	st, e := registryFiles(v.root)
	if e != nil || st.Dev != v.identity.Dev || st.Ino != v.identity.Ino {
		return ErrUnsafe
	}
	return nil
}
func (v *registryV2) Close() {
	if v.db != nil {
		v.db.Close()
	}
	v.root.Close()
}

func openRegistryV2(ctx context.Context, path string, id RootIdentity) (*registryV2, error) {
	r, e := OpenRoot(path, id)
	if e != nil {
		return nil, e
	}
	st, e := registryFiles(r)
	if e != nil {
		r.Close()
		return nil, e
	}
	for _, name := range []string{"workspaces", "locks", "observations"} {
		child, e := openChild(r, name)
		if e != nil {
			r.Close()
			return nil, e
		}
		e = registryPrivateDir(child)
		child.Close()
		if e != nil {
			r.Close()
			return nil, e
		}
	}
	v := &registryV2{root: r, identity: st}
	v.db, e = registrydb.Open(ctx, filepath.Join(path, registryDatabaseName), registryAnchor(r))
	if e != nil {
		r.Close()
		return nil, e
	}
	if e = v.check(); e != nil {
		v.Close()
		return nil, e
	}
	return v, nil
}

// InitializeRegistryV2 is explicit trusted-client setup, never a recovery
// fallback. Existing registry files, v1 state, staged roots or live slots
// are rejected. An interrupted initialization remains visible for trusted
// offline disposition; it is not overwritten or removed.
func InitializeRegistryV2(ctx context.Context, path string, id RootIdentity) error {
	r, e := OpenRoot(path, id)
	if e != nil {
		return e
	}
	defer r.Close()
	if e = registryPrivateDir(r); e != nil {
		return e
	}
	names, e := r.List(".", 0)
	if e != nil || len(names) != 0 {
		return ErrUnsafe
	}
	fd, e := unix.Openat(r.fd, registryDatabaseName, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if e != nil {
		return e
	}
	if e = unix.Fsync(fd); e != nil {
		unix.Close(fd)
		return e
	}
	unix.Close(fd)
	if e = syncDir(r); e != nil {
		return e
	}
	for _, name := range []string{"workspaces", "locks", "observations"} {
		if e = unix.Mkdirat(r.fd, name, 0700); e != nil {
			return e
		}
		child, e := openChild(r, name)
		if e != nil {
			return e
		}
		e = syncDir(child)
		child.Close()
		if e != nil {
			return e
		}
	}
	u, e := history.AllocateUUID()
	if e != nil {
		return e
	}
	d, e := registrydb.Initialize(ctx, filepath.Join(path, registryDatabaseName), u[:], registryAnchor(r))
	if e != nil {
		return e
	}
	if e = d.Close(); e != nil {
		return e
	}
	if _, e = registryFiles(r); e != nil {
		return e
	}
	return syncDir(r)
}

// SQL values are keyed by binary UUID and canonical bytewise paths; the
// bounded typed JSON per row retains existing exact state validation.
func registryUUID(id string) ([]byte, error) {
	if !validUUID(id) {
		return nil, ErrUnsafe
	}
	v, e := history.ParseUUID(id)
	if e != nil {
		return nil, e
	}
	return v[:], nil
}

type v2Scope struct {
	Repository string `json:"repository"`
	Strand     string `json:"strand"`
	Principal  string `json:"principal"`
	Authority  string `json:"authority"`
	Profile    string `json:"profile"`
}

func scopeV2(s stateRecord) v2Scope {
	return v2Scope{s.Repository, s.Strand, s.Principal, s.Authority, s.Profile}
}
func (s v2Scope) valid() bool {
	return validUUID(s.Repository) && validUUID(s.Strand) && validUUID(s.Principal) && validBinding(s.Authority) && s.Profile != "" && len(s.Profile) <= 1024
}

type v2Registration struct {
	registration
	Scope v2Scope `json:"scope"`
	// Nil denotes genesis admission; a non-nil empty string denotes HEAD.
	RequestedRevision *string `json:"requested_revision"`
}

func decodeV2Registration(c registrydb.Claim) (v2Registration, error) {
	var r v2Registration
	if c.Phase != "INITIALIZING" && c.Phase != "REGISTERED" {
		return r, ErrUnsafe
	}
	if e := decodeStrictJSON(c.Body, &r); e != nil {
		return r, e
	}
	canonical, e := json.Marshal(r)
	if e != nil || !bytes.Equal(canonical, c.Body) {
		return r, ErrUnsafe
	}
	want, e := registryUUID(r.Workspace)
	if e != nil || !bytes.Equal(want, c.Workspace) || c.Path != r.RootPath || !validAbsolute(r.RootPath) || !r.Root.valid() || !r.Scope.valid() {
		return r, ErrUnsafe
	}
	if r.RequestedRevision != nil && *r.RequestedRevision != "" && !validUUID(*r.RequestedRevision) {
		return r, ErrUnsafe
	}
	if c.Phase == "INITIALIZING" {
		if r.Slot != nil || r.Initial == nil || (r.Initial.InitTarget == nil) != (r.RequestedRevision != nil) || !r.Initial.valid() || r.Initial.Phase != "INITIALIZING" || r.Initial.Workspace != r.Workspace || r.Initial.RootPath != r.RootPath || r.Initial.Root != r.Root || scopeV2(*r.Initial) != r.Scope {
			return r, ErrUnsafe
		}
	} else if r.Slot == nil || !r.Slot.valid() || r.Initial != nil {
		return r, ErrUnsafe
	}
	return r, nil
}

// lookup walks only exact ancestors, never the full registrations or slot
// directory. RESERVED/CREATING are deliberately not accepted associations.
func (v *registryV2) lookup(ctx context.Context, path string, implicit bool) (v2Registration, bool, error) {
	var zero v2Registration
	if !validAbsolute(path) || v.check() != nil {
		return zero, false, ErrUnsafe
	}
	for p := path; p != "/"; p = filepath.Dir(p) {
		c, e := v.db.Claim(ctx, p)
		if errors.Is(e, sql.ErrNoRows) {
			if !implicit {
				break
			}
			continue
		}
		if e != nil {
			return zero, false, e
		}
		r, e := decodeV2Registration(c)
		if e != nil {
			return zero, false, e
		}
		if e = v.verifyPhysical(ctx, r.RootPath, "root", r.Root); e != nil {
			return zero, false, e
		}
		if r.Slot != nil {
			if e = v.verifyPhysical(ctx, r.RootPath, "slot", *r.Slot); e != nil {
				return zero, false, e
			}
		}
		return r, true, v.check()
	}
	return zero, false, nil
}

// No parent/child workspace is permitted. All probes use exact key lookup
// or the indexed bytewise prefix interval [path+"/", path+"0"). Collections
// alone may contain explicitly reserved direct UUID children.
func registryPathFree(ctx context.Context, tx *sql.Tx, path string, collectionID []byte) error {
	return registryPathFreeExcept(ctx, tx, path, collectionID, nil)
}
func registryPathFreeExcept(ctx context.Context, tx *sql.Tx, path string, collectionID, observation []byte) error {
	if !validAbsolute(path) {
		return ErrUnsafe
	}
	var actual string
	for p := path; p != "/"; p = filepath.Dir(p) {
		e := tx.QueryRowContext(ctx, "SELECT path FROM claim WHERE path=?", p).Scan(&actual)
		if e == nil {
			return ErrUnsafe
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		var id []byte
		e = tx.QueryRowContext(ctx, "SELECT id FROM collection WHERE path=?", p).Scan(&id)
		if e == nil && (p != filepath.Dir(path) || !bytes.Equal(id, collectionID) || p == path) {
			return ErrUnsafe
		}
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		var pending []byte
		e = tx.QueryRowContext(ctx, "SELECT attempt FROM catalog_observation WHERE path=?", p).Scan(&pending)
		if e == nil && !bytes.Equal(pending, observation) && !(p == filepath.Dir(path) && collectionID != nil) {
			return ErrUnsafe
		}
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			return e
		}
	}
	for _, table := range []string{"claim", "collection", "catalog_observation"} { // fixed trusted table names
		e := tx.QueryRowContext(ctx, "SELECT path FROM "+table+" WHERE path>=? AND path<? LIMIT 1", path+"/", path+"0").Scan(&actual)
		if e == nil {
			return ErrUnsafe
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return e
		}
	}
	return nil
}

func bindRegistryPhysical(ctx context.Context, tx *sql.Tx, path, kind string, id diskRoot) error {
	if !id.valid() {
		return ErrUnsafe
	}
	_, e := tx.ExecContext(ctx, "INSERT INTO physical_binding(device,inode,mount,path,kind) VALUES(?,?,?,?,?)", id.Device, id.Inode, id.Mount, path, kind)
	return e
}

func (v *registryV2) verifyPhysical(ctx context.Context, path, kind string, expected diskRoot) error {
	var got diskRoot
	e := v.db.QueryRow(ctx, "SELECT device,inode,mount FROM physical_binding WHERE path=? AND kind=?", path, kind).Scan(&got.Device, &got.Inode, &got.Mount)
	if e != nil || got != expected {
		return ErrUnsafe
	}
	return nil
}

// openRegisteredV2Slot verifies both the immutable indexed registration
// and the actual protected slot. It does not enumerate sibling slots.
func openRegisteredV2Slot(ctx context.Context, v *registryV2, live *Root, exclusive bool) (*RecordDir, v2Registration, error) {
	var zero v2Registration
	if !disjoint(v.root.path, live.path) || v.root.id.Device != live.id.Device || v.root.id.Mount != live.id.Mount {
		return nil, zero, ErrUnsafe
	}
	r, found, e := v.lookup(ctx, live.path, false)
	if e != nil || !found || r.Root != rootRecord(live.id) || r.Slot == nil {
		return nil, zero, ErrUnsafe
	}
	slots, e := openChild(v.root, "workspaces")
	if e != nil {
		return nil, zero, e
	}
	defer slots.Close()
	slot, e := openChild(slots, r.Workspace)
	if e != nil {
		return nil, zero, e
	}
	defer slot.Close()
	if rootRecord(slot.id) != *r.Slot {
		return nil, zero, ErrUnsafe
	}
	d, e := LockRecords(slot.path, slot.id, exclusive)
	if e != nil {
		return nil, zero, e
	}
	fail := func(e error) (*RecordDir, v2Registration, error) { d.Close(); return nil, zero, e }
	payload, e := d.ReadRecord()
	if e != nil {
		return fail(e)
	}
	state, e := decodeState(payload)
	if e != nil || state.Workspace != r.Workspace || state.RootPath != r.RootPath || state.Root != r.Root || scopeV2(state) != r.Scope {
		return fail(ErrUnsafe)
	}
	if exclusive {
		if e = syncDir(slot); e != nil {
			return fail(e)
		}
		if e = syncDir(slots); e != nil {
			return fail(e)
		}
		if e = d.syncSelectedRecord(payload); e != nil {
			return fail(e)
		}
	}
	if e = v.check(); e != nil {
		return fail(e)
	}
	return d, r, nil
}

// VerifyRegistryV2 is a local integrity check under the host's explicit
// quiescence boundary. It does not authorize remote operations.
func VerifyRegistryV2(ctx context.Context, path string, id RootIdentity) error {
	v, e := openRegistryV2(ctx, path, id)
	if e != nil {
		return e
	}
	defer v.Close()
	return verifyV2Associations(ctx, v)
}

func (v *registryV2) completedStep(name string) {
	if v.step != nil {
		v.step(name)
	}
}

// Conservative local admission forecast; free space is not a reservation
// against other processes. SQLite FULL/durable intent recovery remains the
// authority if actual writes later fail.
func (v *registryV2) preflight(bytes, inodes uint64) error {
	var meta uint64
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		file, e := registryFile(v.root, registryDatabaseName+suffix, suffix != "")
		if e != nil {
			return e
		}
		if file.Size < 0 {
			return ErrUnsafe
		}
		meta += uint64(file.Size)
	}
	if meta > 2<<30 {
		return history.ErrLimit
	}
	var st unix.Statfs_t
	if e := unix.Fstatfs(v.root.fd, &st); e != nil || st.Bsize <= 0 {
		return ErrUnsafe
	}
	if uint64(st.Bavail) < (bytes+uint64(st.Bsize)-1)/uint64(st.Bsize) || st.Ffree < inodes {
		return history.ErrLimit
	}
	return nil
}
