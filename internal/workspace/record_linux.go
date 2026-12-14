//go:build linux

package workspace

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"io"
	"os"

	"golang.org/x/sys/unix"
)

// RecordDir is a low-level protected record store, not a registry or
// authorization boundary. The host must isolate this directory from editors.
// Callers must verify registration and all referenced artifacts separately.
type RecordDir struct {
	root *Root
	lock int
}

const maxRecord = 32 * 1024 * 1024

// LockRecords acquires the existing stable lock inode. Initialization of
// that inode belongs to protected registration; never recreate it here.
func LockRecords(path string, expected RootIdentity, exclusive bool) (*RecordDir, error) {
	r, err := OpenRoot(path, expected)
	if err != nil {
		return nil, err
	}
	fd, err := r.open("lock", unix.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK)
	if err != nil {
		r.Close()
		return nil, err
	}
	fail := func(err error) (*RecordDir, error) {
		unix.Close(fd)
		r.Close()
		return nil, err
	}
	st, err := stat(fd)
	if err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || st.Mode&0077 != 0 {
		return fail(ErrUnsafe)
	}
	mode := unix.LOCK_SH
	if exclusive {
		mode = unix.LOCK_EX
	}
	if err := unix.Flock(fd, mode|unix.LOCK_NB); err != nil {
		return fail(err)
	}
	if err := r.checkPath("lock", st); err != nil {
		return fail(err)
	}
	return &RecordDir{root: r, lock: fd}, nil
}

func (d *RecordDir) Close() {
	if d.lock >= 0 {
		unix.Close(d.lock)
		d.lock = -1
		d.root.Close()
	}
}

func encodeRecord(payload []byte) ([]byte, error) {
	if len(payload) == 0 || len(payload) > maxRecord {
		return nil, ErrUnsafe
	}
	out := make([]byte, 40, 40+len(payload))
	binary.BigEndian.PutUint64(out[:8], uint64(len(payload)))
	h := sha256.Sum256(payload)
	copy(out[8:40], h[:])
	return append(out, payload...), nil
}

func decodeRecord(raw []byte) ([]byte, error) {
	if len(raw) < 41 || len(raw) > maxRecord+40 || binary.BigEndian.Uint64(raw[:8]) != uint64(len(raw)-40) {
		return nil, ErrUnsafe
	}
	h := sha256.Sum256(raw[40:])
	if !bytes.Equal(h[:], raw[8:40]) {
		return nil, ErrUnsafe
	}
	return raw[40:], nil
}

// ReadRecord verifies only the byte envelope. The caller owns strict JSON
// schema, duplicate-key checks, phase invariants and reachable artifacts.
func (d *RecordDir) ReadRecord() ([]byte, error) {
	if d.lock < 0 {
		return nil, ErrUnsafe
	}
	fd, err := d.root.open("state", unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), "protected-state")
	defer f.Close()
	st, err := stat(fd)
	if err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || st.Mode&0077 != 0 {
		return nil, ErrUnsafe
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxRecord+41))
	if err != nil {
		return nil, err
	}
	if err := d.root.checkPath("state", st); err != nil {
		return nil, err
	}
	return decodeRecord(raw)
}
