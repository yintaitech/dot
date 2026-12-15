package store

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
)

var ErrInvalidInput = errors.New("INVALID_INPUT")

type InputChange struct {
	Path      string
	Operation byte
	Old       *history.Entry
	New       *history.Content
}
type Input struct {
	Scope            history.Scope
	Owner, Request   history.UUID
	Base             Pin
	Baseline         binding.Digest
	OldRule, NewRule *history.Content
	Changes          []InputChange
	Metadata         []byte
	Digest           binding.Digest
}

// Bounded canonical decoder. Maximum asset-side descriptor is below 2 MiB:
// 1000 path records with 1024-byte paths and fixed-width fields.
const maxDescriptor = 2 * 1024 * 1024

type decoder struct {
	b   []byte
	err error
}

func (d *decoder) take(n uint64) []byte {
	if d.err != nil || n > uint64(len(d.b)) {
		d.err = ErrInvalidInput
		return nil
	}
	x := d.b[:int(n)]
	d.b = d.b[int(n):]
	return x
}
func (d *decoder) u64() uint64 {
	b := d.take(8)
	if b == nil {
		return 0
	}
	return binary.BigEndian.Uint64(b)
}
func (d *decoder) flag() byte {
	b := d.take(1)
	if b == nil {
		return 255
	}
	return b[0]
}
func (d *decoder) id() history.UUID {
	var v history.UUID
	copy(v[:], d.take(16))
	if v[6]>>4 != 4 || v[8]>>6 != 2 {
		d.err = ErrInvalidInput
	}
	return v
}
func (d *decoder) digest() binding.Digest { var v binding.Digest; copy(v[:], d.take(32)); return v }
func (d *decoder) tag(s string) {
	if !bytes.Equal(d.take(uint64(len(s)+1)), binding.Tag(s)) {
		d.err = ErrInvalidInput
	}
}
func (d *decoder) content() history.Content {
	return history.Content{Digest: d.digest(), Length: d.u64()}
}
func (d *decoder) rule() *history.Content {
	switch d.flag() {
	case 0:
		return nil
	case 1:
		n := d.u64()
		h := d.digest()
		return &history.Content{Digest: h, Length: n}
	default:
		d.err = ErrInvalidInput
		return nil
	}
}
func (d *decoder) field(max uint64) []byte {
	n := d.u64()
	if n > max {
		d.err = ErrInvalidInput
		return nil
	}
	return d.take(n)
}
func (d *decoder) complete() bool { return d.err == nil && len(d.b) == 0 }
func whiteSpace(r rune) bool {
	return r >= 9 && r <= 13 || r == 0x20 || r == 0x85 || r == 0xa0 || r == 0x1680 || r >= 0x2000 && r <= 0x200a || r == 0x2028 || r == 0x2029 || r == 0x202f || r == 0x205f || r == 0x3000
}
func validText(b []byte) bool { return utf8.Valid(b) && bytes.IndexByte(b, 0) < 0 }

// ValidateCommitMetadata lets the local coordinator reject invalid input
// before it replaces a prior approved package; DecodeInput still checks
// the same canonical bytes independently on both sides.
func ValidateCommitMetadata(m []byte, changed bool) error {
	return validateMetadata(m, changed)
}

func validateMetadata(m []byte, changed bool) error {
	if m == nil {
		if changed {
			return ErrInvalidInput
		}
		return nil
	}
	d := decoder{b: m}
	d.tag("DOT-COMMIT-METADATA-V1")
	msg := d.field(4096)
	if !validText(msg) {
		return ErrInvalidInput
	}
	nonblank := false
	for _, r := range string(msg) {
		if !whiteSpace(r) {
			nonblank = true
			break
		}
	}
	if !nonblank {
		return ErrInvalidInput
	}
	switch d.flag() {
	case 0:
	case 1:
		if !validText(d.field(32768)) {
			return ErrInvalidInput
		}
	default:
		return ErrInvalidInput
	}
	if !d.complete() {
		return ErrInvalidInput
	}
	return nil
}

// DecodeInput independently recomputes the full binding from exact bytes.
// Scope and owner are checked against the trusted admission arguments, never
// used to derive caller authority. No DB write or terminal is created here.
func DecodeInput(descriptor, metadata []byte, claimed binding.Digest, s history.Scope, actor Actor) (Input, error) {
	var out Input
	if len(descriptor) > maxDescriptor || len(metadata) > 36928 {
		return out, history.ErrLimit
	}
	outer := decoder{b: descriptor}
	outer.tag("DOT-INPUT-DESCRIPTOR-V2")
	raw := outer.field(maxDescriptor)
	if outer.err != nil || !bytes.Equal(outer.b, binding.MetadataBinding(metadata)) {
		return out, ErrInvalidInput
	}
	d := decoder{b: raw}
	d.tag("DOT-ASSET-INPUT-V1")
	out.Scope = history.Scope{Repository: d.id(), Strand: d.id()}
	out.Owner = d.id()
	out.Request = d.id()
	out.Base = Pin{d.id(), d.u64()}
	out.Baseline = d.digest()
	out.OldRule = d.rule()
	out.NewRule = d.rule()
	count := d.u64()
	if d.err != nil {
		return Input{}, ErrInvalidInput
	}
	if out.Scope != s || out.Owner != actor.Principal {
		return Input{}, ErrUnavailable
	}
	if count > history.MaxChanges || out.Base.Sequence > history.MaxRevisions {
		return Input{}, history.ErrLimit
	}
	if e := validateMetadata(metadata, count > 0); e != nil {
		return Input{}, e
	}
	if binding.InputDigest(binding.Hash(raw), metadata) != claimed {
		return Input{}, ErrInvalidInput
	}
	out.Changes = make([]InputChange, 0, count)
	var total uint64
	var prev string
	for i := uint64(0); i < count; i++ {
		path := string(d.field(1024))
		op := d.flag()
		if history.ValidatePath(path) != nil || (i > 0 && path <= prev) {
			return Input{}, ErrInvalidInput
		}
		prev = path
		x := InputChange{Path: path, Operation: op}
		if op == 2 || op == 3 {
			old := history.Entry{Asset: d.id(), Version: d.id(), Content: d.content()}
			x.Old = &old
			if old.Content.Length > history.MaxAssetBytes {
				return Input{}, history.ErrLimit
			}
		}
		if op == 1 || op == 2 {
			c := d.content()
			x.New = &c
			if c.Length > history.MaxAssetBytes {
				return Input{}, history.ErrLimit
			}
			total += c.Length
		}
		if op < 1 || op > 3 || d.err != nil || op == 2 && x.Old.Content == *x.New {
			return Input{}, ErrInvalidInput
		}
		if total > history.MaxChangeBytes {
			return Input{}, history.ErrLimit
		}
		out.Changes = append(out.Changes, x)
	}
	if !d.complete() {
		return Input{}, ErrInvalidInput
	}
	for _, c := range []*history.Content{out.OldRule, out.NewRule} {
		if c != nil && c.Length > history.MaxRuleBytes {
			return Input{}, history.ErrLimit
		}
	}
	if metadata != nil {
		out.Metadata = bytes.Clone(metadata)
	}
	out.Digest = claimed
	return out, nil
}
func ruleMatches(c *history.Content, entry history.Content, ok bool) bool {
	return c == nil && !ok || c != nil && ok && *c == entry
}

// Candidate reconstructs the complete net manifest from the verified base,
// checking every bound old identity and rule descriptor. Actual rule grammar
// and byte verification must also succeed under E2 before acceptance.
func (in Input) Candidate(base map[string]history.Entry) (map[string]history.Content, error) {
	d, e := history.BaseDigest(in.Scope, in.Base.ID, in.Base.Sequence, base)
	if e != nil {
		return nil, e
	}
	if d != in.Baseline {
		return nil, fmt.Errorf("%w: baseline binding", ErrInvalidInput)
	}
	old, ok := base[".dotignore"]
	if !ruleMatches(in.OldRule, old.Content, ok) {
		return nil, ErrInvalidInput
	}
	out := make(map[string]history.Content, len(base))
	for p, x := range base {
		out[p] = x.Content
	}
	// Defensively require canonical order even if a trusted internal caller
	// constructs an Input without using DecodeInput.
	prev := ""
	for i, x := range in.Changes {
		if history.ValidatePath(x.Path) != nil || i > 0 && x.Path <= prev {
			return nil, ErrInvalidInput
		}
		prev = x.Path
		old, ok := base[x.Path]
		switch x.Operation {
		case 1:
			if ok || x.Old != nil || x.New == nil {
				return nil, ErrInvalidInput
			}
		case 2, 3:
			if !ok || x.Old == nil || *x.Old != old || x.Operation == 2 && (x.New == nil || *x.New == old.Content) || x.Operation == 3 && x.New != nil {
				return nil, ErrInvalidInput
			}
		default:
			return nil, ErrInvalidInput
		}
		if x.New == nil {
			delete(out, x.Path)
		} else {
			out[x.Path] = *x.New
		}
	}
	rule, ok := out[".dotignore"]
	if !ruleMatches(in.NewRule, rule, ok) {
		return nil, ErrInvalidInput
	}
	projected := make(map[string]history.Entry, len(out))
	for p, c := range out {
		projected[p] = history.Entry{Content: c}
	}
	if e = history.ValidateManifest(projected); e != nil {
		if errors.Is(e, history.ErrIntegrity) {
			return nil, ErrInvalidInput
		}
		return nil, e
	}
	return out, nil
}
