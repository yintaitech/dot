package store

import (
	"testing"

	"github.com/yintaitech/dot/internal/binding"
)

func TestCatalogCommitMessage(t *testing.T) {
	context := []byte("not exposed")
	valid := binding.Metadata([]byte("latest update"), &context)
	for _, tc := range []struct {
		name     string
		metadata []byte
		sequence int64
		message  string
		ok       bool
	}{
		{"genesis", nil, 0, "", true},
		{"genesis with metadata", valid, 0, "", false},
		{"commit", valid, 1, "latest update", true},
		{"missing", nil, 1, "", false},
		{"truncated", valid[:len(valid)-1], 1, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := catalogCommitMessage(tc.metadata, tc.sequence)
			if (err == nil) != tc.ok || got != tc.message {
				t.Fatal(got, err)
			}
		})
	}
}
