package store

import (
	"fmt"
	"strings"
	"testing"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
)

func TestE63LegalCommitDescriptorUpperBound(t *testing.T) {
	// DD-02 V2: longest record is MODIFY (old Asset/Version and content
	// plus new content). A present rule is a flag and Content identity,
	// not the rule bytes; a present metadata binding is flag/size/digest.
	const (
		content          = 32 + 8
		modify           = 8 + 1024 + 1 + 2*16 + 2*content
		assetHeader      = len("DOT-ASSET-INPUT-V1") + 1 + 5*16 + 8 + 32 + 2*(1+content) + 8
		descriptorHeader = len("DOT-INPUT-DESCRIPTOR-V2") + 1 + 8 + (1 + content)
		upper            = descriptorHeader + assetHeader + history.MaxChanges*modify
	)
	if upper != 1145302 || upper >= wire.MaxCommitDescriptor || wire.MaxCommitDescriptor != 2097152 || maxDescriptor != wire.MaxCommitDescriptor {
		t.Fatal("descriptor cap or grammar budget changed", upper, maxDescriptor, wire.MaxCommitDescriptor)
	}
	s := history.Scope{Repository: fixtureID(1), Strand: fixtureID(2)}
	owner, req := fixtureID(3), fixtureID(4)
	p := Pin{fixtureID(5), 1}
	ids := func(n int) history.UUID {
		d := fixtureID(0)
		d[14], d[15] = byte(n>>8), byte(n)
		return d
	}
	oldContent := history.Content{Digest: binding.Hash([]byte("a")), Length: 1}
	newContent := history.Content{Digest: binding.Hash([]byte("b")), Length: 1}
	rule := []byte("# tracked, no exclusions\n")
	base := map[string]history.Entry{".dotignore": {
		Asset: ids(3000), Version: ids(4000),
		Content: history.Content{Digest: binding.Hash(rule), Length: uint64(len(rule))},
	}}
	changes := make([]InputChange, 0, history.MaxChanges)
	for i := 0; i < history.MaxChanges; i++ {
		path := fmt.Sprintf("%04d", i) + strings.Repeat("a", 251) + "/" + strings.Repeat("b", 255) + "/" + strings.Repeat("c", 255) + "/" + strings.Repeat("d", 254) + "/e"
		if len(path) != 1024 || history.ValidatePath(path) != nil {
			t.Fatal("wrong max path size", len(path))
		}
		old := history.Entry{Asset: ids(i + 100), Version: ids(i + 1300), Content: oldContent}
		base[path] = old
		changes = append(changes, InputChange{Path: path, Operation: 2, Old: &old, New: &newContent})
	}
	contextBytes := []byte("optional context")
	metadata := binding.Metadata([]byte("All assets modified"), &contextBytes)
	raw, digest := commitFixture(s, owner, req, p, base, changes, metadata)
	decoded, err := DecodeInput(raw, metadata, digest, s, Actor{Principal: owner})
	if err != nil || len(raw) != upper || len(decoded.Changes) != len(changes) {
		t.Fatal("maximal legal descriptor failed decode", len(raw), len(decoded.Changes), err)
	}
	target, err := decoded.Candidate(base)
	if err != nil || len(target) != len(base) {
		t.Fatal("maximal descriptor is not a legal full candidate", len(target), err)
	}
	for _, c := range changes {
		if target[c.Path] != newContent {
			t.Fatal("candidate diverged", c.Path)
		}
	}
	t.Logf("E6_L15_DESCRIPTOR_BOUND bytes=%d transport_cap=%d modify_records=%d path_bytes=1024", upper, wire.MaxCommitDescriptor, len(changes))
}
