//go:build linux

package workspace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"

	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/store"
	"golang.org/x/sys/unix"
)

type manifestItem struct {
	Path    string `json:"path"`
	Asset   string `json:"asset"`
	Version string `json:"version"`
	Length  string `json:"length"`
	Digest  string `json:"sha256"`
}

type baseManifest struct {
	Version    int            `json:"version"`
	Complete   bool           `json:"complete"`
	Repository string         `json:"repository"`
	Strand     string         `json:"strand"`
	Revision   string         `json:"revision"`
	Sequence   string         `json:"sequence"`
	Items      []manifestItem `json:"items"`
}

func digestText(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func verifyManifest(raw []byte, s stateRecord) (map[string]history.Entry, error) {
	if s.Base == nil || digestText(raw) != s.Base.Generation.Digest {
		return nil, history.ErrIntegrity
	}
	var m baseManifest
	if err := decodeStrictJSON(raw, &m); err != nil {
		return nil, err
	}
	canonical, err := json.Marshal(m)
	if err != nil || !bytes.Equal(canonical, raw) || m.Version != 1 || !m.Complete || m.Items == nil ||
		m.Repository != s.Repository || m.Strand != s.Strand || m.Revision != s.Base.Revision ||
		m.Sequence != s.Base.Sequence || decimalText(uint64(len(m.Items))) != s.Base.Count {
		return nil, history.ErrIntegrity
	}
	if len(m.Items) > history.MaxLiveAssets {
		return nil, history.ErrLimit
	}
	entries := make(map[string]history.Entry, len(m.Items))
	assets := map[string]bool{}
	versions := map[string]bool{}
	for i, item := range m.Items {
		if history.ValidatePath(item.Path) != nil || (i > 0 && m.Items[i-1].Path >= item.Path) ||
			!validUUID(item.Asset) || !validUUID(item.Version) || assets[item.Asset] || versions[item.Version] ||
			!validDigest(item.Digest) {
			return nil, history.ErrIntegrity
		}
		n, ok := parseDecimal(item.Length)
		if !ok || n > history.MaxAssetBytes {
			return nil, history.ErrIntegrity
		}
		a, _ := history.ParseUUID(item.Asset)
		v, _ := history.ParseUUID(item.Version)
		h, _ := hex.DecodeString(item.Digest)
		e := history.Entry{Asset: a, Version: v, Content: history.Content{Length: n}}
		copy(e.Content.Digest[:], h)
		entries[item.Path] = e
		assets[item.Asset], versions[item.Version] = true, true
	}
	if err := history.ValidateManifest(entries); err != nil {
		return nil, err
	}
	repo, _ := history.ParseUUID(s.Repository)
	strand, _ := history.ParseUUID(s.Strand)
	rev, _ := history.ParseUUID(s.Base.Revision)
	seq, _ := parseDecimal(s.Base.Sequence)
	d, err := history.BaseDigest(history.Scope{Repository: repo, Strand: strand}, rev, seq, entries)
	if err != nil || hex.EncodeToString(d[:]) != s.Base.ManifestDigest {
		return nil, history.ErrIntegrity
	}
	rule, exists := entries[".dotignore"]
	if exists != (s.Base.Rule != nil) || exists && (decimalText(rule.Content.Length) != s.Base.Rule.Length ||
		hex.EncodeToString(rule.Content.Digest[:]) != s.Base.Rule.Digest) {
		return nil, history.ErrIntegrity
	}
	return entries, nil
}

// openChild anchors a directory below the protected root without crossing a
// mount; the separately opened root must name the very same inode.
func openChild(parent *Root, path string) (*Root, error) {
	fd, err := parent.open(path, unix.O_PATH|unix.O_DIRECTORY)
	if err != nil {
		return nil, err
	}
	defer unix.Close(fd)
	id, err := identity(fd)
	if err != nil || id.Device != parent.id.Device || id.Mount != parent.id.Mount {
		return nil, ErrUnsafe
	}
	child, err := OpenRoot(filepath.Join(parent.path, path), id)
	if err != nil {
		return nil, err
	}
	child.child = parent.child || path != "."
	return child, nil
}

// readBase verifies exact coverage, not merely the listed files. Unknown
// files and empty unexpected directories are rejected in protected views.
func readBase(ctx context.Context, d *RecordDir, s stateRecord) (map[string]store.File, error) {
	g, err := openChild(d.root, "generations/"+s.Base.Generation.ID)
	if err != nil {
		return nil, err
	}
	defer g.Close()
	names, err := g.List(".", 2)
	if err != nil || len(names) != 2 || names[0] != "files" || names[1] != "manifest" {
		return nil, history.ErrIntegrity
	}
	raw, err := g.ReadFile("manifest", history.MaxAssetBytes)
	if err != nil {
		return nil, err
	}
	entries, err := verifyManifest(raw, s)
	if err != nil {
		return nil, err
	}
	root, err := openChild(g, "files")
	if err != nil {
		return nil, err
	}
	defer root.Close()
	parents := map[string]bool{}
	for p := range entries {
		for dir := filepath.Dir(p); dir != "."; dir = filepath.Dir(dir) {
			parents[dir] = true
		}
	}
	files := make(map[string]store.File, len(entries))
	count := 0
	var walk func(string) error
	walk = func(dir string) error {
		names, err := root.List(dir, history.MaxEntries-count)
		if err != nil {
			return err
		}
		count += len(names)
		for _, n := range names {
			if err := ctx.Err(); err != nil {
				return err
			}
			p := n
			if dir != "." {
				p = dir + "/" + n
			}
			if parents[p] {
				if err := walk(p); err != nil {
					return err
				}
				continue
			}
			entry, ok := entries[p]
			if !ok {
				return history.ErrIntegrity
			}
			data, err := root.ReadFile(p, entry.Content.Length)
			if err != nil || uint64(len(data)) != entry.Content.Length || sha256.Sum256(data) != entry.Content.Digest {
				return history.ErrIntegrity
			}
			files[p] = store.File{Entry: entry, Bytes: data}
		}
		return nil
	}
	if err = walk("."); err != nil {
		return nil, err
	}
	if len(files) != len(entries) {
		return nil, history.ErrIntegrity
	}
	if _, err = store.ParseIgnore(files[".dotignore"].Bytes); err != nil {
		return nil, history.ErrIntegrity
	}
	return files, nil
}

// readyScan is the first integrated protected READY read. The caller must
// supply an already verified registry association and enforce editor
// quiescence; this function does not create registrations or authorize
// mutation. Until artifact coordinators exist, reject all extra references.
func readyScan(ctx context.Context, d *RecordDir, live *Root, registeredWorkspace string) (*ScanResult, error) {
	if d.lock < 0 || d.uncertain || !disjoint(d.root.path, live.path) ||
		d.root.id.Device != live.id.Device || d.root.id.Mount != live.id.Mount {
		return nil, ErrUnsafe
	}
	raw, err := d.ReadRecord()
	if err != nil {
		return nil, err
	}
	s, err := decodeState(raw)
	if err != nil {
		return nil, err
	}
	if s.Phase != "READY" || s.Workspace != registeredWorkspace || s.RootPath != live.path ||
		s.Root != rootRecord(live.id) || s.Package != nil || s.Rejected != nil ||
		s.Disposition != nil || s.Deferred != nil {
		return nil, ErrUnsafe
	}
	base, err := readBase(ctx, d, s)
	if err != nil {
		return nil, err
	}
	for _, p := range s.Carry {
		if _, tracked := base[p]; tracked {
			return nil, history.ErrIntegrity
		}
	}
	result, err := live.Scan(ctx, base, s.Carry, nil)
	if err != nil {
		return nil, err
	}
	again, err := d.ReadRecord()
	if err != nil || !bytes.Equal(raw, again) {
		return nil, ErrUnsafe
	}
	return result, nil
}
