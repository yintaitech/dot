//go:build linux

package workspace

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io"
	"os"
	"strconv"

	"github.com/yintaitech/dot/internal/history"
	"golang.org/x/sys/unix"
)

// A selected state still atomically advances the cursor after each action.
// Only directory identities grow: persist them in a bounded, intent-bound
// chain of fixed-width records, not in the repeatedly replaced state.
const checkoutLogName = "directory-progress"
const checkoutLogEntryBytes = 64 // index, device, inode, mount, SHA-256

type checkoutLogRef struct {
	Count  string `json:"count"`
	Digest string `json:"sha256"`
}

func (r *checkoutLogRef) valid() bool {
	if r == nil {
		return true
	}
	n, ok := parseDecimal(r.Count)
	return ok && n <= history.MaxEntries && validDigest(r.Digest)
}

type checkoutJournal struct {
	stage *Root
	f     *os.File
	count uint64
	hash  [32]byte
	tail  []byte
}

func (j *checkoutJournal) close() {
	if j != nil {
		j.f.Close()
	}
}
func (j *checkoutJournal) digest() string { return hex.EncodeToString(j.hash[:]) }

func createCheckoutLog(stage *Root) error {
	if err := stage.Check(); err != nil {
		return err
	}
	fd, err := unix.Openat(stage.fd, checkoutLogName, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), checkoutLogName)
	defer f.Close()
	if err := f.Sync(); err != nil {
		return err
	}
	st, err := stat(fd)
	if err != nil {
		return err
	}
	return stage.checkPath(checkoutLogName, st)
}

func checkoutLogEntry(prior [32]byte, i uint64, dir diskRoot) ([checkoutLogEntryBytes]byte, error) {
	var b [checkoutLogEntryBytes]byte
	if !dir.valid() {
		return b, ErrUnsafe
	}
	dev, _ := parseDecimal(dir.Device)
	ino, _ := parseDecimal(dir.Inode)
	mount, _ := parseDecimal(dir.Mount)
	binary.BigEndian.PutUint64(b[:8], i)
	binary.BigEndian.PutUint64(b[8:16], dev)
	binary.BigEndian.PutUint64(b[16:24], ino)
	binary.BigEndian.PutUint64(b[24:32], mount)
	h := sha256.New()
	h.Write([]byte("dot-checkout-directory-v1\x00"))
	h.Write(prior[:])
	h.Write(b[:32])
	copy(b[32:], h.Sum(nil))
	return b, nil
}

// Inspect only a protected regular single-link file. Read at most the
// selected prefix and one possible unselected record; never silently
// discard a suffix. Verify and sync before any dependent mutation.
func openCheckoutLog(stage *Root, seed string, n uint64, expected string, tailAllowed bool) (*checkoutJournal, []diskRoot, error) {
	if n > history.MaxEntries || !validDigest(seed) || !validDigest(expected) {
		return nil, nil, ErrUnsafe
	}
	fd, err := stage.open(checkoutLogName, unix.O_PATH)
	if err != nil {
		return nil, nil, err
	}
	defer unix.Close(fd)
	st, err := stat(fd)
	if err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || st.Mode&0777 != 0600 {
		return nil, nil, ErrUnsafe
	}
	min := int64(n) * checkoutLogEntryBytes
	max := min
	if tailAllowed {
		max += checkoutLogEntryBytes
	}
	if st.Size < min || st.Size > max {
		return nil, nil, ErrUnsafe
	}
	var fs unix.Statfs_t
	if unix.Statfs("/proc/self/fd", &fs) != nil || fs.Type != unix.PROC_SUPER_MAGIC {
		return nil, nil, ErrUnsafe
	}
	rw, err := unix.Open("/proc/self/fd/"+strconv.Itoa(fd), unix.O_RDWR|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	f := os.NewFile(uintptr(rw), checkoutLogName)
	fail := func(e error) (*checkoutJournal, []diskRoot, error) { f.Close(); return nil, nil, e }
	opened, err := stat(rw)
	if err != nil || !stable(st, opened) {
		return fail(ErrUnsafe)
	}
	data, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil || int64(len(data)) != st.Size {
		return fail(ErrUnsafe)
	}
	j := &checkoutJournal{stage: stage, f: f, count: n}
	b, _ := hex.DecodeString(seed)
	copy(j.hash[:], b)
	dirs := make([]diskRoot, 0, n)
	for i := uint64(0); i < n; i++ {
		rec := data[i*checkoutLogEntryBytes : (i+1)*checkoutLogEntryBytes]
		dir := diskRoot{decimalText(binary.BigEndian.Uint64(rec[8:16])), decimalText(binary.BigEndian.Uint64(rec[16:24])), decimalText(binary.BigEndian.Uint64(rec[24:32]))}
		want, err := checkoutLogEntry(j.hash, i, dir)
		if err != nil || !bytes.Equal(rec, want[:]) {
			return fail(ErrUnsafe)
		}
		copy(j.hash[:], want[32:])
		dirs = append(dirs, dir)
	}
	if j.digest() != expected {
		return fail(ErrUnsafe)
	}
	j.tail = append([]byte(nil), data[min:]...)
	if err := stage.checkPath(checkoutLogName, st); err != nil {
		return fail(err)
	}
	if err := f.Sync(); err != nil {
		return fail(err)
	}
	if err := stage.checkPath(checkoutLogName, st); err != nil {
		return fail(err)
	}
	return j, dirs, nil
}

// The only admissible unselected bytes must match the exact next record
// for a verified, re-synced in-flight directory. Complete a matching
// partial suffix without deleting evidence; reject every mismatch.
func (j *checkoutJournal) appendDir(i uint64, dir diskRoot) error {
	if j.count != i || i >= history.MaxEntries {
		return ErrUnsafe
	}
	rec, err := checkoutLogEntry(j.hash, i, dir)
	if err != nil || !bytes.HasPrefix(rec[:], j.tail) {
		return ErrUnsafe
	}
	st, err := stat(int(j.f.Fd()))
	offset := int64(i)*checkoutLogEntryBytes + int64(len(j.tail))
	if err != nil || st.Size != offset || st.Mode&0777 != 0600 || st.Nlink != 1 || j.stage.checkPath(checkoutLogName, st) != nil {
		return ErrUnsafe
	}
	if len(j.tail) < len(rec) {
		n, err := j.f.WriteAt(rec[len(j.tail):], offset)
		if err != nil {
			return err
		}
		if n != len(rec)-len(j.tail) {
			return io.ErrShortWrite
		}
	}
	if err := j.f.Sync(); err != nil {
		return err
	}
	// Confirm the exact bytes for the action before selecting its cursor.
	var selected [checkoutLogEntryBytes]byte
	if _, err := j.f.ReadAt(selected[:], int64(i)*checkoutLogEntryBytes); err != nil || selected != rec {
		return ErrUnsafe
	}
	after, err := stat(int(j.f.Fd()))
	if err != nil || after.Dev != st.Dev || after.Ino != st.Ino || after.Mode != st.Mode || after.Nlink != 1 || after.Size != int64(i+1)*checkoutLogEntryBytes || j.stage.checkPath(checkoutLogName, after) != nil {
		return ErrUnsafe
	}
	copy(j.hash[:], rec[32:])
	j.count++
	j.tail = nil
	return nil
}

func openCheckoutProgress(stage *Root, s stateRecord, actions []checkoutAction) (*checkoutJournal, *checkoutProgress, error) {
	if s.Checkout == nil || s.Transition == nil {
		return nil, nil, ErrUnsafe
	}
	p := *s.Checkout
	n, ok := parseDecimal(p.Cursor)
	if !ok || n > uint64(len(actions)) {
		return nil, nil, ErrUnsafe
	}
	if p.Log == nil {
		if err := absentUpdatePath(stage, checkoutLogName); err != nil {
			return nil, nil, err
		}
		return nil, &p, nil
	}
	dirs := uint64(0)
	for dirs < n && actions[dirs].Dir {
		dirs++
	}
	allowTail := n < uint64(len(actions)) && actions[n].Dir
	j, identities, err := openCheckoutLog(stage, s.Transition.Digest, dirs, *p.Log, allowTail)
	if err != nil {
		return nil, nil, err
	}
	p.Dirs = identities
	return j, &p, nil
}
