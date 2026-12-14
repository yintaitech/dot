package binding

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
)

type vector struct {
	Name     string
	Expected string
}

func TestGolden(t *testing.T) {
	raw, err := os.ReadFile("../../tests/fixtures/golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var want []vector
	if err = json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	u := func(n byte) []byte { b := make([]byte, 16); b[6] = 0x40; b[8] = 0x80; b[15] = n; return b }
	scope := Join(u(1), u(2))
	content := Hash([]byte("hello\n"))
	base := Hash(Join(Tag("DOT-BASE-MANIFEST-V1"), scope, u(5), U64(0), U64(0)))
	prefix := Join(Tag("DOT-ASSET-INPUT-V1"), scope, u(3), u(4), u(5), U64(0), base[:], []byte{0, 0})
	a := Join(prefix, U64(1), LengthBytes([]byte("facts.md")), []byte{1}, content[:], U64(6))
	ad := Hash(a)
	genesis := Hash(Join(Tag("DOT-REVISION-CHANGES-V2"), scope, u(5), U64(0), U64(0), []byte{0}))
	m := Metadata([]byte("修改"), nil)
	input := InputDigest(ad, m)
	rev := Hash(Join(Tag("DOT-REVISION-CHANGES-V2"), scope, u(6), U64(1), U64(1), []byte{1}, u(7), u(3), u(4), U64(0), input[:], MetadataBinding(m), u(8), u(9), []byte{1}, LengthBytes([]byte("facts.md")), []byte{0, 1}, content[:], U64(6)))
	got := map[string]Digest{"content": content, "base": base, "asset": ad, "genesis": genesis, "revision": rev}
	empty := []byte{}
	ctx := []byte("{\"evidence\":\"E1\"}")
	ms := [][]byte{nil, m, Metadata([]byte("修改"), &empty), Metadata([]byte(" 修改 "), &ctx), Metadata([]byte("修改"), &ctx)}
	for i, metadata := range ms {
		name := string(rune('0' + i))
		got["meta"+name] = MetadataDigest(metadata)
		got["input"+name] = InputDigest(ad, metadata)
		got["descriptor"+name] = Hash(Descriptor(a, metadata))
	}
	zero := Hash(Join(prefix, U64(0)))
	got["zero_asset"] = zero
	got["zero_absent"] = InputDigest(zero, nil)
	got["zero_message"] = InputDigest(zero, m)
	if len(want) != 23 || len(got) != len(want) {
		t.Fatalf("vector count want=%d got=%d", len(want), len(got))
	}
	seen := map[string]bool{}
	for _, v := range want {
		d, ok := got[v.Name]
		if !ok || seen[v.Name] || hex.EncodeToString(d[:]) != v.Expected {
			t.Errorf("%s mismatch: %x != %s", v.Name, d, v.Expected)
		}
		seen[v.Name] = true
	}
}
