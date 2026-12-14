//go:build linux

package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/yintaitech/dot/internal/history"
	"golang.org/x/sys/unix"
)

// The registry is provisioned by the trusted host, outside every live root.
// Its state and lock are never reconstructed from a missing registry.
// This initial registration slice supports existing empty roots only.
type registration struct {
	Workspace string    `json:"workspace_uuid"`
	RootPath  string    `json:"root_path"`
	Root      diskRoot  `json:"root"`
	Slot      *diskRoot `json:"slot"`
}

type registryState struct {
	Version int            `json:"version"`
	Entries []registration `json:"entries"`
}

func encodeRegistry(s registryState) ([]byte, error) {
	if s.Version != 1 || s.Entries == nil || len(s.Entries) > history.MaxEntries {
		return nil, ErrUnsafe
	}
	ids := map[string]bool{}
	roots := map[[2]string]bool{}
	slots := map[[2]string]bool{}
	for i, e := range s.Entries {
		if !validUUID(e.Workspace) || !validAbsolute(e.RootPath) || !e.Root.valid() ||
			(e.Slot != nil && !e.Slot.valid()) || ids[e.Workspace] ||
			(i > 0 && s.Entries[i-1].RootPath >= e.RootPath) {
			return nil, ErrUnsafe
		}
		ids[e.Workspace] = true
		root := [2]string{e.Root.Device, e.Root.Inode}
		if roots[root] {
			return nil, ErrUnsafe
		}
		roots[root] = true
		if e.Slot != nil {
			slot := [2]string{e.Slot.Device, e.Slot.Inode}
			if slots[slot] {
				return nil, ErrUnsafe
			}
			slots[slot] = true
		}
	}
	for _, e := range s.Entries {
		// Look up every proper ancestor, not just adjacent sorted entries.
		for i := strings.LastIndexByte(e.RootPath, '/'); i > 0; i = strings.LastIndexByte(e.RootPath[:i], '/') {
			p := e.RootPath[:i]
			j := sort.Search(len(s.Entries), func(j int) bool { return s.Entries[j].RootPath >= p })
			if j < len(s.Entries) && s.Entries[j].RootPath == p {
				return nil, ErrUnsafe
			}
		}
	}
	for id := range roots {
		if slots[id] {
			return nil, ErrUnsafe
		}
	}
	raw, err := json.Marshal(s)
	if err != nil || len(raw) > maxRecord {
		return nil, ErrUnsafe
	}
	return raw, nil
}

func loadRegistry(d *RecordDir) (registryState, []byte, error) {
	var s registryState
	raw, err := d.ReadRecord()
	if err != nil {
		return s, nil, err
	}
	if err := decodeStrictJSON(raw, &s); err != nil {
		return s, nil, err
	}
	canonical, err := encodeRegistry(s)
	if err != nil || !bytes.Equal(raw, canonical) {
		return s, nil, ErrUnsafe
	}
	return s, raw, nil
}

func syncDir(r *Root) error {
	fd, err := r.open(".", unix.O_RDONLY|unix.O_DIRECTORY)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	if err := unix.Fsync(fd); err != nil {
		return err
	}
	return r.Check()
}

// Verify the exact slot set before registration or lookup. An unfinished
// reservation or orphan directory is not an invitation to adopt it.
func registrySlots(d *RecordDir, s registryState) (*Root, error) {
	slots, err := openChild(d.root, "workspaces")
	if err != nil {
		return nil, err
	}
	fail := func() (*Root, error) {
		slots.Close()
		return nil, ErrUnsafe
	}
	names, err := slots.List(".", history.MaxEntries)
	if err != nil || len(names) != len(s.Entries) {
		return fail()
	}
	byID := map[string]registration{}
	for _, e := range s.Entries {
		if e.Slot == nil || !disjoint(d.root.path, e.RootPath) {
			return fail()
		}
		byID[e.Workspace] = e
	}
	for _, name := range names {
		e, ok := byID[name]
		if !ok {
			return fail()
		}
		slot, err := openChild(slots, name)
		if err != nil {
			return fail()
		}
		actual := rootRecord(slot.id)
		slot.Close()
		if actual != *e.Slot {
			return fail()
		}
	}
	return slots, nil
}

func createProtectedFile(r *Root, name string, data []byte) error {
	if name != "lock" && name != "state" {
		return ErrUnsafe
	}
	if err := r.Check(); err != nil {
		return err
	}
	fd, err := unix.Openat(r.fd, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	n, err := f.Write(data)
	if err != nil {
		return err
	}
	if n != len(data) {
		return io.ErrShortWrite
	}
	if err := f.Sync(); err != nil {
		return err
	}
	st, err := stat(fd)
	if err != nil {
		return err
	}
	return r.checkPath(name, st)
}

// registerExistingEmpty persists reservation BEFORE slot creation. A failure
// retains all evidence and blocks subsequent registration; recovery of a
// partial reservation is deliberately not implemented in this slice.
// The host must already have isolated and quiesced the live root, and must
// have durably provisioned the registry directory and its ancestors.
func registerExistingEmpty(d *RecordDir, live *Root, repository, strand, principal, authority, profile string) (string, error) {
	if d.lock < 0 || !d.exclusive || d.uncertain || !disjoint(d.root.path, live.path) ||
		d.root.id.Device != live.id.Device || d.root.id.Mount != live.id.Mount {
		return "", ErrUnsafe
	}
	s, raw, err := loadRegistry(d)
	if err != nil {
		return "", err
	}
	slots, err := registrySlots(d, s)
	if err != nil {
		return "", err
	}
	defer slots.Close()
	if _, err := live.List(".", 0); err != nil {
		return "", err
	}
	id, err := history.AllocateUUID()
	if err != nil {
		return "", err
	}
	name := uuidText(id)
	initial := stateRecord{
		Version: 1, Workspace: name, RootPath: live.path, Root: rootRecord(live.id),
		Repository: repository, Strand: strand, Principal: principal, Authority: authority,
		Profile: profile, Phase: "INITIALIZING", Carry: []string{},
	}
	payload, err := encodeState(initial)
	if err != nil {
		return "", err
	}
	envelope, err := encodeRecord(payload)
	if err != nil {
		return "", err
	}
	s.Entries = append(s.Entries, registration{Workspace: name, RootPath: live.path, Root: initial.Root})
	sort.Slice(s.Entries, func(i, j int) bool { return s.Entries[i].RootPath < s.Entries[j].RootPath })
	reserved, err := encodeRegistry(s)
	if err != nil {
		return "", err
	}
	if err := syncDir(slots); err != nil {
		return "", err
	}
	if err := d.syncSelectedRecord(raw); err != nil {
		return "", err
	}
	if _, err := live.List(".", 0); err != nil {
		return "", err
	}
	if err := d.ReplaceRecord(reserved); err != nil {
		return "", err
	}
	if err := unix.Mkdirat(slots.fd, name, 0700); err != nil {
		return "", err
	}
	slot, err := openChild(slots, name)
	if err != nil {
		return "", err
	}
	defer slot.Close()
	if err := createProtectedFile(slot, "lock", nil); err != nil {
		return "", err
	}
	if err := createProtectedFile(slot, "state", envelope); err != nil {
		return "", err
	}
	if err := unix.Mkdirat(slot.fd, "generations", 0700); err != nil {
		return "", err
	}
	g, err := openChild(slot, "generations")
	if err != nil {
		return "", err
	}
	err = syncDir(g)
	g.Close()
	if err != nil {
		return "", err
	}
	if err := syncDir(slot); err != nil {
		return "", err
	}
	if err := syncDir(slots); err != nil {
		return "", err
	}
	// Registry lock remains held; acquire the workspace lock second.
	w, err := LockRecords(slot.path, slot.id, true)
	if err != nil {
		return "", err
	}
	defer w.Close()
	if err := w.syncSelectedRecord(payload); err != nil {
		return "", err
	}
	if _, err := live.List(".", 0); err != nil {
		return "", err
	}
	for i := range s.Entries {
		if s.Entries[i].Workspace == name {
			identity := rootRecord(slot.id)
			s.Entries[i].Slot = &identity
		}
	}
	complete, err := encodeRegistry(s)
	if err != nil {
		return "", err
	}
	if err := d.ReplaceRecord(complete); err != nil {
		return "", err
	}
	return name, nil
}

// registeredScan ties READY observation to the actual protected registry.
// It is read-only and never repairs registration or authorizes mutation.
func registeredScan(ctx context.Context, registry *RecordDir, live *Root) (*ScanResult, error) {
	if registry.lock < 0 || registry.uncertain {
		return nil, ErrUnsafe
	}
	s, _, err := loadRegistry(registry)
	if err != nil {
		return nil, err
	}
	slots, err := registrySlots(registry, s)
	if err != nil {
		return nil, err
	}
	defer slots.Close()
	for _, e := range s.Entries {
		if e.RootPath != live.path {
			continue
		}
		if e.Root != rootRecord(live.id) {
			return nil, ErrUnsafe
		}
		slot, err := openChild(slots, e.Workspace)
		if err != nil {
			return nil, err
		}
		defer slot.Close()
		if rootRecord(slot.id) != *e.Slot {
			return nil, ErrUnsafe
		}
		d, err := LockRecords(slot.path, slot.id, false)
		if err != nil {
			return nil, err
		}
		defer d.Close()
		return readyScan(ctx, d, live, e.Workspace)
	}
	return nil, ErrUnsafe
}
