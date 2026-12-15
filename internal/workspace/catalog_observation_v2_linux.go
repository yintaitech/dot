//go:build linux

package workspace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/registrydb"
	"github.com/yintaitech/dot/internal/wire"
	"golang.org/x/sys/unix"
)

type v2ObservationScope struct {
	Path      string   `json:"path"`
	Parent    diskRoot `json:"parent"`
	Repo      string   `json:"repository"`
	Name      string   `json:"name"`
	Authority string   `json:"active_authority"`
	Original  string   `json:"original_authority"`
	Principal string   `json:"principal"`
	Profile   string   `json:"profile"`
	Plan      string   `json:"prior_plan"`
	Observed  string   `json:"prior_observed"`
}

func (s v2ObservationScope) valid() bool {
	return validAbsolute(s.Path) && s.Parent.valid() && (validUUID(s.Repo) && s.Name == "" || s.Repo == "" && s.Name != "") && validBinding(s.Authority) && validBinding(s.Original) && validUUID(s.Principal) && s.Profile != "" && len(s.Profile) <= 1024 && (s.Plan == "" || validUUID(s.Plan)) && (s.Observed == "" || validUUID(s.Observed))
}

type v2ObservationSeal struct {
	Attempt      string             `json:"attempt"`
	Scope        v2ObservationScope `json:"scope"`
	Bytes        int                `json:"bytes"`
	SourceDigest string             `json:"source_digest"`
	PinsDigest   string             `json:"pins_digest"`
	Count        int                `json:"count"`
}

func v2AttemptText(id []byte) (string, error) {
	if len(id) != 16 {
		return "", ErrUnsafe
	}
	var u history.UUID
	copy(u[:], id)
	s := uuidText(u)
	if !validUUID(s) {
		return "", ErrUnsafe
	}
	return s, nil
}
func readBoundedRegistryFile(dir *Root, name string, limit int) ([]byte, error) {
	// Read only an anchored immutable regular file; no traversal, devices,
	// symlinks or hardlinks. A catalogue is larger than per-asset limits.
	fd, e := dir.open(name, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW)
	if e != nil {
		return nil, e
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	st, e := stat(fd)
	if e != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Mode&0777 != 0400 || st.Nlink != 1 || st.Size < 0 || st.Size > int64(limit) || st.Uid != uint32(os.Geteuid()) {
		return nil, ErrUnsafe
	}
	data, e := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if e != nil || len(data) != int(st.Size) {
		return nil, ErrUnsafe
	}
	if e = dir.checkPath(name, st); e != nil {
		return nil, e
	}
	return data, nil
}
func validateV2Catalog(s v2ObservationScope, r wire.CatalogResult) error {
	binding := strings.Split(s.Authority, ":")
	if len(binding) != 4 || r.Query.Operation != "repository_catalog" || r.Query.AuthorityID != binding[1] || r.Query.ActivationID != binding[2] || r.Query.RepositoryID != s.Repo || r.Query.Name != s.Name || r.Query.StrandID != "" || r.Query.PrincipalID != "" || r.Query.Role != "" || r.Grants == nil {
		return ErrUnsafe
	}
	if !s.valid() || r.Repository == nil || !validUUID(r.Repository.RepositoryID) || r.Repository.Name == "" || r.Repository.Role != "admin" && r.Repository.Role != "operator" || s.Repo != "" && r.Repository.RepositoryID != s.Repo || s.Name != "" && r.Repository.Name != s.Name || r.Strands == nil || len(r.Strands) > wire.MaxRepositoryCatalogRows || len(r.Grants) != 0 || r.Pin != nil {
		return ErrUnsafe
	}
	for _, m := range r.Strands {
		if m.RepositoryID != r.Repository.RepositoryID || m.RepositoryName != r.Repository.Name || m.Role != r.Repository.Role {
			return ErrUnsafe
		}
	}
	if !validCollectionPins(catalogPins(r)) {
		return ErrUnsafe
	}
	return nil
}
func pinsDigestV2(pins []collectionPin) ([]byte, error) {
	if !validCollectionPins(pins) {
		return nil, ErrUnsafe
	}
	h := sha256.New()
	h.Write([]byte{'['})
	for i, p := range pins {
		if i > 0 {
			h.Write([]byte{','})
		}
		raw, e := json.Marshal(p)
		if e != nil {
			return nil, e
		}
		h.Write(raw)
	}
	h.Write([]byte{']'})
	return h.Sum(nil), nil
}

func beginV2Observation(ctx context.Context, v *registryV2, scope v2ObservationScope) (registrydb.Observation, error) {
	var zero registrydb.Observation
	if !scope.valid() || v.check() != nil {
		return zero, ErrUnsafe
	}
	scopeBytes, e := json.Marshal(scope)
	if e != nil {
		return zero, e
	}
	existing, e := v.db.Observation(ctx, scope.Path)
	if e == nil {
		if !bytes.Equal(existing.Scope, scopeBytes) {
			return zero, ErrUnsafe
		}
		return existing, nil
	}
	if !errors.Is(e, sql.ErrNoRows) {
		return zero, e
	}
	id, e := history.AllocateUUID()
	if e != nil {
		return zero, e
	}
	o := registrydb.Observation{Path: scope.Path, Attempt: id[:], Scope: scopeBytes}
	e = v.db.Write(ctx, func(tx *sql.Tx) error {
		if e := v.check(); e != nil {
			return e
		}
		if scope.Plan == "" && scope.Observed == "" {
			if _, e := collectionV2In(ctx, tx, scope.Path); errors.Is(e, sql.ErrNoRows) {
				if e = registryPathFree(ctx, tx, scope.Path, nil); e != nil {
					return e
				}
			} else if e != nil {
				return e
			}
		}
		if e := v.preflight(wire.MaxSpool+64*1024*1024, 5); e != nil {
			return e
		}
		return registrydb.BeginObservation(ctx, tx, o)
	})
	return o, e
}

// Spool is never a fetch fallback. If an admitted attempt has no valid
// completion seal after interruption, the collection remains blocked.
// This intentionally trades availability for a non-forgotten watermark.
func sealV2Observation(v *registryV2, o registrydb.Observation, scope v2ObservationScope, r wire.CatalogResult) error {
	if e := validateV2Catalog(scope, r); e != nil {
		return e
	}
	name, e := v2AttemptText(o.Attempt)
	if e != nil {
		return e
	}
	parent, e := openChild(v.root, "observations")
	if e != nil {
		return e
	}
	defer parent.Close()
	dir, e := mkdirGeneration(parent, name)
	if e != nil {
		return e
	}
	defer dir.Close()
	spec, e := wire.RepositoryCatalogSpec(r)
	if e != nil {
		return e
	}
	if e = newGenerationStream(dir, "catalog", func(w io.Writer) error {
		h := sha256.New()
		n, e := io.Copy(io.MultiWriter(w, h), wire.CatalogEncoding(r))
		if e != nil {
			return e
		}
		if uint64(n) != spec.Length || fmtDigest(h.Sum(nil)) != spec.Digest {
			return ErrUnsafe
		}
		return nil
	}); e != nil {
		return e
	}
	if e = syncDir(dir); e != nil {
		return e
	}
	pins := catalogPins(r)
	pinned, e := pinsDigestV2(pins)
	if e != nil {
		return e
	}
	seal := v2ObservationSeal{name, scope, int(spec.Length), spec.Digest, fmtDigest(pinned), len(pins)}
	meta, e := json.Marshal(seal)
	if e != nil {
		return e
	}
	// A complete marker is durable only after both files and ancestors sync.
	if e = newGenerationFile(dir, "seal", meta); e != nil {
		return e
	}
	if e = syncDir(dir); e != nil {
		return e
	}
	if e = syncDir(parent); e != nil {
		return e
	}
	return v.check()
}
func fmtDigest(b []byte) string {
	const h = "0123456789abcdef"
	p := make([]byte, len(b)*2)
	for i, x := range b {
		p[2*i] = h[x>>4]
		p[2*i+1] = h[x&15]
	}
	return string(p)
}
func loadV2Observation(ctx context.Context, v *registryV2, o registrydb.Observation) (wire.CatalogResult, []byte, error) {
	var zero wire.CatalogResult
	name, e := v2AttemptText(o.Attempt)
	if e != nil {
		return zero, nil, e
	}
	var scope v2ObservationScope
	if e = decodeStrictJSON(o.Scope, &scope); e != nil || !scope.valid() || scope.Path != o.Path {
		return zero, nil, ErrUnsafe
	}
	parent, e := openChild(v.root, "observations")
	if e != nil {
		return zero, nil, e
	}
	defer parent.Close()
	dir, e := openChild(parent, name)
	if e != nil {
		return zero, nil, e
	}
	defer dir.Close()
	meta, e := readBoundedRegistryFile(dir, "seal", 16384)
	if e != nil {
		return zero, nil, e
	}
	var seal v2ObservationSeal
	if e = decodeStrictJSON(meta, &seal); e != nil || seal.Attempt != name || seal.Scope != scope || seal.Bytes < 0 || seal.Bytes > wire.MaxSpool || !validDigest(seal.SourceDigest) {
		return zero, nil, ErrUnsafe
	}
	fd, e := dir.open("catalog", unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW)
	if e != nil {
		return zero, nil, e
	}
	f := os.NewFile(uintptr(fd), "catalog")
	defer f.Close()
	st, e := stat(fd)
	if e != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Mode&0777 != 0400 || st.Nlink != 1 || st.Size != int64(seal.Bytes) || st.Uid != uint32(os.Geteuid()) {
		return zero, nil, ErrUnsafe
	}
	parts := strings.Split(scope.Authority, ":")
	if len(parts) != 4 {
		return zero, nil, ErrUnsafe
	}
	query := wire.CatalogRequest{Operation: "repository_catalog", AuthorityID: parts[1], ActivationID: parts[2], RepositoryID: scope.Repo, Name: scope.Name}
	result, e := wire.DecodeRepositoryCatalog(f, query, wire.StreamSpec{Kind: "catalog_result", Length: uint64(seal.Bytes), Digest: seal.SourceDigest})
	if e != nil {
		return zero, nil, e
	}
	if e = dir.checkPath("catalog", st); e != nil {
		return zero, nil, e
	}
	if e = validateV2Catalog(scope, result); e != nil {
		return zero, nil, e
	}
	pins := catalogPins(result)
	digest, e := pinsDigestV2(pins)
	if e != nil || seal.Count != len(pins) || seal.PinsDigest != fmtDigest(digest) {
		return zero, nil, ErrUnsafe
	}
	// Re-establish the complete spool durability barrier before marking
	// verified. The database tracks canonical pin digest; seal binds raw bytes.
	for _, f := range []string{"catalog", "seal"} {
		fd, e := dir.open(f, unix.O_RDONLY|unix.O_NOFOLLOW)
		if e != nil {
			return zero, nil, e
		}
		e = unix.Fsync(fd)
		unix.Close(fd)
		if e != nil {
			return zero, nil, e
		}
	}
	if e = syncDir(dir); e != nil {
		return zero, nil, e
	}
	if e = syncDir(parent); e != nil {
		return zero, nil, e
	}
	o.Digest = digest
	o.Count = sql.NullInt64{Int64: int64(len(pins)), Valid: true}
	e = v.db.Write(ctx, func(tx *sql.Tx) error { return registrydb.VerifyObservation(ctx, tx, o) })
	if e != nil {
		return zero, nil, e
	}
	return result, digest, v.check()
}

// Observation retirement is admitted only in the transaction that removes
// the verified observation marker. The exact protected directory inode is
// retained until deletion and parent fsync finish; interruption retains the
// cleanup record, never an instruction to delete an unreferenced name alone.
func observationRetirementAnchor(v *registryV2, o registrydb.Observation) (diskRoot, error) {
	var zero diskRoot
	name, e := v2AttemptText(o.Attempt)
	if e != nil {
		return zero, e
	}
	parent, e := openChild(v.root, "observations")
	if e != nil {
		return zero, e
	}
	defer parent.Close()
	dir, e := openChild(parent, name)
	if e != nil {
		return zero, e
	}
	defer dir.Close()
	if e = registryPrivateDir(dir); e != nil {
		return zero, e
	}
	return rootRecord(dir.id), nil
}
func queueV2ObservationRetirement(ctx context.Context, tx *sql.Tx, o registrydb.Observation, anchor diskRoot) error {
	if !anchor.valid() {
		return ErrUnsafe
	}
	_, e := tx.ExecContext(ctx, "INSERT INTO catalog_retirement(path,attempt,device,inode,mount) VALUES(?,?,?,?,?)", o.Path, o.Attempt, anchor.Device, anchor.Inode, anchor.Mount)
	return e
}

// The collection lock serializes cleanup with the next observation. No
// enumeration of unrelated collections or arbitrary filesystem names.
func retirePendingV2Observations(ctx context.Context, v *registryV2, path string) error {
	for {
		rows, e := v.db.Query(ctx, "SELECT attempt FROM catalog_retirement WHERE path=? ORDER BY attempt LIMIT 64", path)
		if e != nil {
			return e
		}
		var batch [][]byte
		for rows.Next() {
			var attempt []byte
			if e = rows.Scan(&attempt); e != nil {
				rows.Close()
				return e
			}
			batch = append(batch, attempt)
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return e
		}
		if len(batch) == 0 {
			return nil
		}
		for _, attempt := range batch {
			if e = retireV2Observation(ctx, v, registrydb.Observation{Path: path, Attempt: attempt}); e != nil {
				return e
			}
		}
	}
}

func retireV2Observation(ctx context.Context, v *registryV2, o registrydb.Observation) error {
	var anchor diskRoot
	if e := v.db.QueryRow(ctx, "SELECT device,inode,mount FROM catalog_retirement WHERE path=? AND attempt=?", o.Path, o.Attempt).Scan(&anchor.Device, &anchor.Inode, &anchor.Mount); e != nil || !anchor.valid() {
		return ErrUnsafe
	}
	var referenced int
	if e := v.db.QueryRow(ctx, "SELECT count(*) FROM catalog_observation WHERE attempt=?", o.Attempt).Scan(&referenced); e != nil || referenced != 0 {
		return ErrUnsafe
	}
	name, e := v2AttemptText(o.Attempt)
	if e != nil {
		return e
	}
	parent, e := openChild(v.root, "observations")
	if e != nil {
		return e
	}
	defer parent.Close()
	dir, e := openChild(parent, name)
	if e != nil && !errors.Is(e, unix.ENOENT) {
		return e
	}
	if dir != nil {
		defer dir.Close()
		if rootRecord(dir.id) != anchor || registryPrivateDir(dir) != nil {
			return ErrUnsafe
		}
		names, e := dir.List(".", 2)
		if e != nil {
			return e
		}
		for _, n := range names {
			if n != "catalog" && n != "seal" {
				return ErrUnsafe
			}
			fd, e := dir.open(n, unix.O_PATH)
			if e != nil {
				return e
			}
			st, e := stat(fd)
			unix.Close(fd)
			if e != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || st.Mode&0777 != 0400 || st.Uid != uint32(os.Geteuid()) {
				return ErrUnsafe
			}
			if e = dir.checkPath(n, st); e != nil {
				return e
			}
			if e = unix.Unlinkat(dir.fd, n, 0); e != nil {
				return e
			}
		}
		if e = syncDir(dir); e != nil {
			return e
		}
		if e = dir.Check(); e != nil {
			return e
		}
		if e = unix.Unlinkat(parent.fd, name, unix.AT_REMOVEDIR); e != nil {
			return e
		}
	}
	// Even an already-absent target may be the result of a crash between
	// rmdir and fsync. Reestablish durability before retiring the queue row.
	if e = syncDir(parent); e != nil {
		return e
	}
	return v.db.Write(ctx, func(tx *sql.Tx) error {
		r, e := tx.ExecContext(ctx, "DELETE FROM catalog_retirement WHERE path=? AND attempt=? AND device=? AND inode=? AND mount=? AND NOT EXISTS(SELECT 1 FROM catalog_observation WHERE attempt=?)", o.Path, o.Attempt, anchor.Device, anchor.Inode, anchor.Mount, o.Attempt)
		if e != nil {
			return e
		}
		n, e := r.RowsAffected()
		if e != nil || n != 1 {
			return ErrUnsafe
		}
		return nil
	})
}
