//go:build linux

package workspace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"sort"
	"strings"

	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/store"
	"golang.org/x/sys/unix"
)

// ScanResult is an in-memory observation, not a durable freeze or approval.
type ScanResult struct {
	GitRules  bool
	Files     map[string][]byte
	Changes   []ScanChange
	Expansion []string
	Entries   int
}

type ScanChange struct {
	Path      string
	Operation byte
}

// Git rules cannot be safely copied verbatim to the root Dot matcher.
var ErrGitImport = errors.New("GIT_IMPORT_REVIEW_REQUIRED")

// Scan requires a verified complete baseline and trusted editor quiescence.
// deferred is the optional previous rule (nil means no rule exclusions).
// Carry is read-only; durable publication is a separate responsibility.
func (r *Root) Scan(ctx context.Context, base map[string]store.File, carry []string, deferred []byte) (*ScanResult, error) {
	return r.scan(ctx, base, carry, deferred, false)
}

// Import checks run before registration or publication of a new candidate.
// Reads, recovery, and previously tracked assets keep their original semantics.
func (r *Root) scanForImport(ctx context.Context, base map[string]store.File, carry []string, deferred []byte) (*ScanResult, error) {
	return r.scan(ctx, base, carry, deferred, true)
}

func (r *Root) scan(ctx context.Context, base map[string]store.File, carry []string, deferred []byte, importing bool) (*ScanResult, error) {
	if base == nil {
		return nil, history.ErrIntegrity
	}
	manifest := make(map[string]history.Entry, len(base))
	ancestors := map[string]bool{}
	for path, file := range base {
		manifest[path] = file.Entry
		for i := strings.LastIndexByte(path, '/'); i >= 0; i = strings.LastIndexByte(path[:i], '/') {
			ancestors[path[:i]] = true
		}
	}
	if err := history.ValidateManifest(manifest); err != nil {
		return nil, err
	}
	for _, file := range base {
		if uint64(len(file.Bytes)) != file.Entry.Content.Length || sha256.Sum256(file.Bytes) != file.Entry.Content.Digest {
			return nil, history.ErrIntegrity
		}
	}
	old, err := store.ParseIgnore(base[".dotignore"].Bytes)
	if err != nil {
		return nil, history.ErrIntegrity
	}
	q, err := store.ParseIgnore(deferred)
	if err != nil {
		return nil, history.ErrIntegrity
	}
	if len(carry) > history.MaxLiveAssets {
		return nil, history.ErrLimit
	}
	e := map[string]bool{}
	for _, path := range carry {
		if history.ValidatePath(path) != nil || path == ".dotignore" || e[path] {
			return nil, history.ErrIntegrity
		}
		e[path] = true
	}
	names, err := r.List(".", history.MaxEntries)
	if err != nil {
		return nil, err
	}
	out := &ScanResult{Files: map[string][]byte{}, Entries: len(names)}
	var rule []byte
	for _, name := range names {
		if name == ".dotignore" {
			rule, err = r.ReadFile(name, history.MaxRuleBytes)
			if err != nil {
				return nil, err
			}
			out.Files[name] = rule
			break
		}
	}
	current, err := store.ParseIgnore(rule)
	if err != nil {
		return nil, err
	}
	total := uint64(len(rule))
	var walk func(string, []string) error
	walk = func(parent string, names []string) error {
		for _, name := range names {
			if err := ctx.Err(); err != nil {
				return err
			}
			path := name
			if parent != "." {
				path = parent + "/" + name
			}
			if path == ".dotignore" {
				continue
			}
			_, tracked := base[path]
			required := tracked || ancestors[path]
			if name == ".gitignore" {
				out.GitRules = true
				if _, ok := out.Files[".dotignore"]; importing && !ok && !tracked {
					return ErrGitImport
				}
			}
			// Inspect the entry without opening its content or following links.
			fd, err := r.open(path, unix.O_PATH|unix.O_NOFOLLOW)
			if err != nil {
				return err
			}
			st, err := stat(fd)
			unix.Close(fd)
			if err != nil {
				return err
			}
			if st.Mode&unix.S_IFMT == unix.S_IFDIR {
				if !required && current.ExcludesDirectory(path) {
					continue
				}
				if importing && name == ".git" && !required {
					return ErrGitImport
				}
				children, err := r.List(path, history.MaxEntries-out.Entries)
				if err != nil {
					return err
				}
				out.Entries += len(children)
				if err := walk(path, children); err != nil {
					return err
				}
				continue
			}
			if !required && current.ExcludesLeaf(path) {
				continue
			}
			if importing && !tracked && (name == ".git" || strings.Contains("/"+path, "/.git/")) {
				return ErrGitImport
			}
			if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 {
				return ErrUnsafe
			}
			if !tracked && current.ExcludesLeaf(path) {
				continue
			}
			if len(out.Files) >= history.MaxLiveAssets {
				return history.ErrLimit
			}
			data, err := r.ReadFile(path, min(uint64(history.MaxAssetBytes), uint64(history.MaxLiveBytes)-total))
			if err != nil {
				return err
			}
			total += uint64(len(data))
			out.Files[path] = data
		}
		return nil
	}
	if err := walk(".", names); err != nil {
		return nil, err
	}
	for path, data := range out.Files {
		file, tracked := base[path]
		if !tracked {
			out.Changes = append(out.Changes, ScanChange{path, 1})
			if path != ".dotignore" && (old.ExcludesLeaf(path) || q.ExcludesLeaf(path) || e[path]) {
				out.Expansion = append(out.Expansion, path)
			}
		} else if !bytes.Equal(data, file.Bytes) {
			if sha256.Sum256(data) == file.Entry.Content.Digest {
				return nil, history.ErrIntegrity
			}
			out.Changes = append(out.Changes, ScanChange{path, 2})
		}
	}
	for path := range base {
		if _, ok := out.Files[path]; !ok {
			out.Changes = append(out.Changes, ScanChange{path, 3})
		}
	}
	sort.Slice(out.Changes, func(i, j int) bool { return out.Changes[i].Path < out.Changes[j].Path })
	sort.Strings(out.Expansion)
	if err := r.Check(); err != nil {
		return nil, err
	}
	return out, nil
}
