package store

import (
	"bytes"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
)

func fixtureDigest(t *testing.T, s string) binding.Digest {
	t.Helper()
	var d binding.Digest
	b, e := hex.DecodeString(s)
	if e != nil || len(b) != 32 {
		t.Fatal("bad golden constant", e)
	}
	copy(d[:], b)
	return d
}

// Reconstruct the frozen R1 descriptor from independent expected constants,
// never from the output of DecodeInput or the product planner.
func frozenInput(t *testing.T) ([]byte, []byte, binding.Digest, history.Scope, Actor) {
	t.Helper()
	s := history.Scope{Repository: fixtureID(1), Strand: fixtureID(2)}
	actor := Actor{Principal: fixtureID(3)}
	req, base := fixtureID(4), fixtureID(5)
	bd := fixtureDigest(t, "e6ab759922f1871b4be44a71559542423977fa561255591ec64c90cd1d2996db")
	content := fixtureDigest(t, "5891b5b522d5df086d0ff0b110fbd9d21bb4fc7163af34d08286a2e846f6be03")
	a := binding.Join(binding.Tag("DOT-ASSET-INPUT-V1"), s.Repository[:], s.Strand[:], actor.Principal[:], req[:], base[:], binding.U64(0), bd[:], []byte{0, 0}, binding.U64(1), binding.LengthBytes([]byte("facts.md")), []byte{1}, content[:], binding.U64(6))
	if binding.Hash(a) != fixtureDigest(t, "a2dfd844961cc446c0326e1c1ca195d4d1497d224d8c1fc2834495af860114ad") {
		t.Fatal("fixture mismatch")
	}
	m := binding.Metadata([]byte("修改"), nil)
	return a, m, fixtureDigest(t, "d1b45f641c3f504d14328c56f298d2746c2fd702f5afbdbc82e8924aece9ebe4"), s, actor
}

func TestCanonicalInput(t *testing.T) {
	a, m, expected, s, actor := frozenInput(t)
	descriptor := binding.Descriptor(a, m)
	in, e := DecodeInput(descriptor, m, expected, s, actor)
	if e != nil || in.Request != fixtureID(4) || in.Base != (Pin{fixtureID(5), 0}) || len(in.Changes) != 1 || !bytes.Equal(in.Metadata, m) {
		t.Fatal(in, e)
	}
	candidate, e := in.Candidate(nil)
	if e != nil || len(candidate) != 1 || candidate["facts.md"].Length != 6 {
		t.Fatal(candidate, e)
	}
	for _, tc := range []struct {
		name          string
		raw, metadata []byte
		digest        binding.Digest
	}{
		{"wrong digest", descriptor, m, binding.Hash(nil)},
		{"metadata substitution", descriptor, binding.Metadata([]byte("other"), nil), expected},
		{"extra trailing byte", append(bytes.Clone(descriptor), 0), m, expected},
		{"missing metadata", binding.Descriptor(a, nil), nil, binding.InputDigest(binding.Hash(a), nil)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, e := DecodeInput(tc.raw, tc.metadata, tc.digest, s, actor); !errors.Is(e, ErrInvalidInput) {
				t.Fatal(e)
			}
		})
	}
	for n := 0; n < len(descriptor); n++ {
		if _, e := DecodeInput(descriptor[:n], m, expected, s, actor); e == nil {
			t.Fatalf("truncation accepted: %d", n)
		}
	}
	if _, e := DecodeInput(descriptor, m, expected, s, Actor{Principal: fixtureID(9)}); !errors.Is(e, ErrUnavailable) {
		t.Fatal("owner", e)
	}
	other := history.Scope{Repository: s.Repository, Strand: fixtureID(81)}
	if _, e := DecodeInput(descriptor, m, expected, other, actor); !errors.Is(e, ErrUnavailable) {
		t.Fatal("scope", e)
	}
	if _, e := in.Candidate(map[string]history.Entry{"unexpected": {Asset: fixtureID(8), Version: fixtureID(9), Content: history.Content{Digest: binding.Hash(nil)}}}); !errors.Is(e, ErrInvalidInput) {
		t.Fatal("base mismatch", e)
	}
}
func TestInputMetadataValidation(t *testing.T) {
	a, _, _, s, actor := frozenInput(t)
	for _, msg := range [][]byte{nil, []byte(" \t\r\n"), []byte("\u3000\u00a0"), {255}, {0}, bytes.Repeat([]byte("a"), 4097)} {
		m := binding.Metadata(msg, nil)
		if _, e := DecodeInput(binding.Descriptor(a, m), m, binding.InputDigest(binding.Hash(a), m), s, actor); !errors.Is(e, ErrInvalidInput) {
			t.Fatalf("invalid message accepted: %v", e)
		}
	}
	for _, ctx := range [][]byte{nil, {}, []byte("  exact  "), bytes.Repeat([]byte("x"), 32768)} {
		m := binding.Metadata([]byte(" 修改 "), &ctx)
		if _, e := DecodeInput(binding.Descriptor(a, m), m, binding.InputDigest(binding.Hash(a), m), s, actor); e != nil {
			t.Fatal(e)
		}
	}
	m := binding.Metadata([]byte("ok"), nil)
	bad := append(bytes.Clone(a), 0)
	if _, e := DecodeInput(binding.Descriptor(bad, m), m, binding.InputDigest(binding.Hash(bad), m), s, actor); !errors.Is(e, ErrInvalidInput) {
		t.Fatal("trailing A bytes", e)
	}
}
