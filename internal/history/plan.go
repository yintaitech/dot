package history

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"sort"

	"github.com/yintaitech/dot/internal/binding"
)

// Candidate is a complete manifest of exact content descriptors, not a
// partial change list. E2 validates the bound descriptor and exact bytes
// before planning, under its authoritative locks.
type Plan struct {
	Records     []Record
	Manifest    map[string]Entry
	ChangeBytes uint64
}

// AllocateUUID returns a fresh RFC4122 v4 identity, independent of content.
// Persisted scoped uniqueness is enforced by the database; E2 rolls back
// on collision, never publishes an uncommitted identity.
func AllocateUUID() (UUID, error) {
	var id UUID
	if _, e := rand.Read(id[:]); e != nil {
		return UUID{}, e
	}
	id[6] = (id[6] & 0x0f) | 0x40
	id[8] = (id[8] & 0x3f) | 0x80
	return id, nil
}

// PlanChanges derives net changes from a verified baseline and complete
// candidate. It never reads live files, writes DB rows or accepts requests.
// IDs are allocated only for actual changes; existing path identity survives
// modification, and a newly appearing path receives a fresh identity.
// The allocator seam is for deterministic tests. Production uses AllocateUUID.
func PlanChanges(base map[string]Entry, candidate map[string]Content, allocate func() (UUID, error)) (Plan, error) {
	if allocate == nil {
		return Plan{}, fmt.Errorf("nil identity allocator")
	}
	if e := ValidateManifest(base); e != nil {
		return Plan{}, e
	}
	if len(candidate) > MaxLiveAssets {
		return Plan{}, ErrLimit
	}
	planned := make(map[string]Entry, len(candidate))
	paths := make([]string, 0, len(candidate)+len(base))
	var count int
	var size uint64
	for p, c := range candidate {
		if e := ValidatePath(p); e != nil {
			return Plan{}, e
		}
		planned[p] = Entry{Content: c}
		old, ok := base[p]
		if !ok || old.Content != c {
			count++
			size += c.Length
		}
		paths = append(paths, p)
	}
	if e := ValidateManifest(planned); e != nil {
		return Plan{}, e
	}
	for p := range base {
		if _, ok := candidate[p]; !ok {
			count++
			paths = append(paths, p)
		}
	}
	if count > MaxChanges || size > MaxChangeBytes {
		return Plan{}, ErrLimit
	}
	sort.Strings(paths)
	result := Plan{Records: make([]Record, 0, count), Manifest: planned, ChangeBytes: size}
	// Prevent within-plan identity collisions and immediate baseline collisions.
	// E2 must also enforce full retained-history DB uniqueness.
	assets, versions := map[UUID]struct{}{}, map[UUID]struct{}{}
	for _, e := range base {
		assets[e.Asset] = struct{}{}
		versions[e.Version] = struct{}{}
	}
	fresh := func(seen map[UUID]struct{}) (UUID, error) {
		id, e := allocate()
		if e != nil {
			return UUID{}, e
		}
		if id[6]>>4 != 4 || id[8]>>6 != 2 {
			return UUID{}, fmt.Errorf("allocator returned non-v4 UUID")
		}
		if _, ok := seen[id]; ok {
			return UUID{}, fmt.Errorf("allocator returned duplicate UUID")
		}
		seen[id] = struct{}{}
		return id, nil
	}
	for _, p := range paths {
		b, hasOld := base[p]
		c, hasNew := candidate[p]
		if hasOld && hasNew && b.Content == c {
			result.Manifest[p] = b
			continue
		}
		version, e := fresh(versions)
		if e != nil {
			return Plan{}, e
		}
		rec := Record{Version: version, Path: p}
		if hasOld {
			rec.Asset = b.Asset
			prior := b.Version
			rec.Prior = &prior
		} else {
			rec.Asset, e = fresh(assets)
			if e != nil {
				return Plan{}, e
			}
		}
		switch {
		case !hasNew:
			rec.Operation = 3
		case hasOld:
			rec.Operation = 2
		default:
			rec.Operation = 1
		}
		if hasNew {
			content := c
			rec.Content = &content
			result.Manifest[p] = Entry{Asset: rec.Asset, Version: version, Content: content}
		}
		result.Records = append(result.Records, rec)
	}
	sort.Slice(result.Records, func(i, j int) bool { return bytes.Compare(result.Records[i].Asset[:], result.Records[j].Asset[:]) < 0 })
	return result, nil
}

// BaseDigest encodes the complete verified baseline, independent of the
// storage commitment. This is DD-02's BASE-MANIFEST-V1 encoding.
func BaseDigest(scope Scope, revision UUID, seq uint64, manifest map[string]Entry) (binding.Digest, error) {
	var zero binding.Digest
	if seq > MaxRevisions {
		return zero, ErrLimit
	}
	if e := ValidateManifest(manifest); e != nil {
		return zero, e
	}
	paths := make([]string, 0, len(manifest))
	for p := range manifest {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	buf := binding.Join(binding.Tag("DOT-BASE-MANIFEST-V1"), scope.Repository[:], scope.Strand[:], revision[:], binding.U64(seq), binding.U64(uint64(len(paths))))
	for _, p := range paths {
		e := manifest[p]
		buf = append(buf, binding.Join(binding.LengthBytes([]byte(p)), e.Asset[:], e.Version[:], e.Content.Digest[:], binding.U64(e.Content.Length))...)
	}
	return binding.Hash(buf), nil
}
