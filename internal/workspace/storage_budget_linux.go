//go:build linux

package workspace

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/store"
	"golang.org/x/sys/unix"
)

const protectedQuotaBytes uint64 = 2 * 1024 * 1024 * 1024
const maxProtectedEntries = 8 * history.MaxEntries

// storagePlan counts copies, not unique digests. Directory entries,
// temporary state replacement and all retained/orphan artifacts matter.
// Filesystem allocation forecasts are deliberately conservative, not a
// reservation against concurrent writers elsewhere on the filesystem.
type storagePlan struct {
	files []uint64
	dirs  uint64
}

func (p *storagePlan) file(n uint64) {
	p.files = append(p.files, n)
}

func (p *storagePlan) tree(files map[string]store.File) {
	dirs := map[string]bool{}
	for name, f := range files {
		p.file(uint64(len(f.Bytes)))
		for d := filepath.Dir(name); d != "."; d = filepath.Dir(d) {
			dirs[d] = true
		}
	}
	p.dirs += uint64(len(dirs)) + 1
}

func (p *storagePlan) frozenTree(items []manifestItem) error {
	dirs := map[string]bool{}
	for _, item := range items {
		n, ok := parseDecimal(item.Length)
		if !ok || n > history.MaxAssetBytes || history.ValidatePath(item.Path) != nil {
			return history.ErrIntegrity
		}
		p.file(n)
		for d := filepath.Dir(item.Path); d != "."; d = filepath.Dir(d) {
			dirs[d] = true
		}
	}
	p.dirs += uint64(len(dirs)) + 1
	return nil
}

// Charge one directory block per directory plus a conservative allowance
// for directory entries, and round each ordinary file to a filesystem
// block. Zero-length files still consume an inode and directory entry.
func (p storagePlan) estimate(block uint64) (uint64, uint64, error) {
	if block == 0 || block > 65536 || p.dirs > maxProtectedEntries || len(p.files) > maxProtectedEntries {
		return 0, 0, history.ErrLimit
	}
	inodes := p.dirs + uint64(len(p.files))
	if inodes > maxProtectedEntries {
		return 0, 0, history.ErrLimit
	}
	// 512 bytes covers the maximum ext4 directory entry name and
	// record overhead. Round the combined entry allowance to blocks.
	round := func(n uint64) uint64 { return (n + block - 1) / block * block }
	total := p.dirs*block + round(inodes*512)
	if total > protectedQuotaBytes {
		return 0, 0, history.ErrLimit
	}
	for _, n := range p.files {
		if n > protectedQuotaBytes || round(n) > protectedQuotaBytes-total {
			return 0, 0, history.ErrLimit
		}
		total += round(n)
	}
	return total, inodes, nil
}

// Read the entire anchored protected tree, including orphan artifacts and
// sparse logical bytes. Reject unsafe entries and mount crossings without
// following any links or allocating according to file length.
func protectedUsage(ctx context.Context, r *Root) (uint64, error) {
	fd, err := r.open(".", unix.O_RDONLY|unix.O_DIRECTORY)
	if err != nil {
		return 0, err
	}
	total := uint64(0)
	count := 0
	charge := func(st unix.Stat_t) error {
		if st.Size < 0 || st.Blocks < 0 || uint64(st.Blocks) > protectedQuotaBytes/512 {
			return history.ErrLimit
		}
		n := max(uint64(st.Size), uint64(st.Blocks)*512)
		if n > protectedQuotaBytes-total {
			return history.ErrLimit
		}
		total += n
		return nil
	}
	var walk func(int, int) error
	walk = func(fd, depth int) error {
		f := os.NewFile(uintptr(fd), "protected-budget")
		defer f.Close()
		if depth > 48 {
			return history.ErrLimit
		}
		before, err := stat(fd)
		if err != nil {
			return err
		}
		if err := charge(before); err != nil {
			return err
		}
		for {
			names, err := f.Readdirnames(256)
			if err != nil && !errors.Is(err, io.EOF) {
				return err
			}
			for _, name := range names {
				if err := ctx.Err(); err != nil {
					return err
				}
				count++
				if count > maxProtectedEntries {
					return history.ErrLimit
				}
				if history.ValidateRelativePath(name) != nil {
					return ErrUnsafe
				}
				child, err := unix.Openat2(fd, name, &unix.OpenHow{Flags: unix.O_PATH | unix.O_CLOEXEC, Resolve: resolve})
				if err != nil {
					return err
				}
				st, err := stat(child)
				unix.Close(child)
				if err != nil {
					return err
				}
				switch st.Mode & unix.S_IFMT {
				case unix.S_IFREG:
					if st.Nlink != 1 {
						return ErrUnsafe
					}
					if err := charge(st); err != nil {
						return err
					}
				case unix.S_IFDIR:
					dir, err := unix.Openat2(fd, name, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC, Resolve: resolve})
					if err != nil {
						return err
					}
					opened, err := stat(dir)
					if err != nil || !stable(st, opened) {
						unix.Close(dir)
						return ErrUnsafe
					}
					if err := walk(dir, depth+1); err != nil {
						return err
					}
				default:
					return ErrUnsafe
				}
			}
			if errors.Is(err, io.EOF) {
				break
			}
			if len(names) == 0 {
				return ErrUnsafe
			}
		}
		after, err := stat(fd)
		if err != nil || !stable(before, after) {
			return ErrUnsafe
		}
		return nil
	}
	if err := walk(fd, 0); err != nil {
		return 0, err
	}
	return total, r.Check()
}

func checkStorageCapacity(used, additional, diskBytes, diskInodes, needBytes, needInodes uint64) error {
	if used > protectedQuotaBytes || additional > protectedQuotaBytes-used {
		return history.ErrLimit
	}
	if needBytes > diskBytes || needInodes > diskInodes {
		return unix.ENOSPC
	}
	return nil
}

// Preflight under the existing exclusive workspace lock. Include room for
// one growing selected record and its atomic replacement. The live plan
// affects filesystem free space, but is not charged to protected quota.
func preflightProtected(ctx context.Context, d *RecordDir, protected, live storagePlan) error {
	if d.lock < 0 || !d.exclusive || d.uncertain {
		return ErrUnsafe
	}
	used, err := protectedUsage(ctx, d.root)
	if err != nil {
		return err
	}
	var fs unix.Statfs_t
	if err := unix.Fstatfs(d.root.fd, &fs); err != nil {
		return err
	}
	if fs.Bsize <= 0 {
		return ErrUnsafe
	}
	block := uint64(fs.Bsize)
	protected.file(maxRecord + 40)
	protected.file(maxRecord + 40)
	pb, pi, err := protected.estimate(block)
	if err != nil {
		return err
	}
	lb, li, err := live.estimate(block)
	if err != nil {
		return err
	}
	// Saturate the multiplication: larger free space cannot affect
	// this bounded operation's decision.
	free := uint64(fs.Bavail)
	if free > (protectedQuotaBytes*2)/block {
		free = (protectedQuotaBytes * 2) / block
	}
	return checkStorageCapacity(used, pb, free*block, uint64(fs.Ffree), pb+lb, pi+li)
}
