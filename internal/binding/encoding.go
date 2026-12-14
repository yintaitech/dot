// Package binding contains only E0 canonical primitive encoders.
// It is not a CLI, server, authorization validator or acceptance engine.
package binding

import (
	"crypto/sha256"
	"encoding/binary"
)

type Digest [32]byte

func Hash(b []byte) Digest { return sha256.Sum256(b) }
func Tag(s string) []byte  { return append([]byte(s), 0) }
func U64(n uint64) []byte  { var b [8]byte; binary.BigEndian.PutUint64(b[:], n); return b[:] }
func Join(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}
func LengthBytes(b []byte) []byte { return Join(U64(uint64(len(b))), b) }

// Metadata encodes already validated exact bytes. nil context differs from empty.
// Validation of user inputs and complete candidate semantics is later work.
func Metadata(message []byte, context *[]byte) []byte {
	c := []byte{0}
	if context != nil {
		c = Join([]byte{1}, LengthBytes(*context))
	}
	return Join(Tag("DOT-COMMIT-METADATA-V1"), LengthBytes(message), c)
}
func MetadataBinding(m []byte) []byte {
	if m == nil {
		return []byte{0}
	}
	h := Hash(m)
	return Join([]byte{1}, U64(uint64(len(m))), h[:])
}
func MetadataDigest(m []byte) Digest {
	return Hash(Join(Tag("DOT-METADATA-BINDING-V1"), MetadataBinding(m)))
}
func InputDigest(a Digest, m []byte) Digest {
	d := MetadataDigest(m)
	return Hash(Join(Tag("DOT-INPUT-BINDING-V2"), a[:], d[:]))
}
func Descriptor(a, m []byte) []byte {
	return Join(Tag("DOT-INPUT-DESCRIPTOR-V2"), LengthBytes(a), MetadataBinding(m))
}
