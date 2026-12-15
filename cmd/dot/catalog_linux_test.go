//go:build linux

package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/yintaitech/dot/internal/wire"
)

func TestCatalogGrammar(t *testing.T) {
	r := "00000000-0000-4000-8000-000000000001"
	s := "00000000-0000-4000-8000-000000000002"
	p := "00000000-0000-4000-8000-000000000003"
	for _, args := range [][]string{
		{"strand", "list"}, {"strand", "create", "--repository", r, "--name", "same name"},
		{"verify", "--repository", r, "--strand", s},
		{"admin", "grant", "--repository", r, "--principal", p, "--role", "admin"},
		{"admin", "grant", "--repository", r, "--principal", p, "--role", "operator"},
		{"admin", "list", "--repository", r}, {"admin", "revoke", "--repository", r, "--principal", p},
	} {
		if _, err := parseCatalogArgs(args); err != nil {
			t.Fatal(args, err)
		}
	}
	for _, args := range [][]string{
		{"strand", "list", "--strand", s}, {"strand", "create", "--name", "x"},
		{"verify", "--authority"}, {"verify", "--repository", r},
		{"admin", "grant", "--repository", r, "--principal", p, "--role", "write"},
		{"admin", "grant", "--repository", r, "--principal", p, "--role", "read"},
		{"admin", "grant", "--repository", r, "--strand", s, "--principal", p, "--role", "admin"},
		{"admin", "list", "--repository", r, "--strand", s},
		{"admin", "revoke", "--repository", r, "--strand", s, "--principal", p},
		{"admin", "list", "--repository", r, "--principal", p},
		{"admin", "revoke", "--repository", r, "--principal", p, "--role", "admin"},
	} {
		if _, err := parseCatalogArgs(args); err == nil {
			t.Fatal("invalid accepted", args)
		}
	}
	var out bytes.Buffer
	o := catalogOptions{Command: "strand list", Format: "jsonl"}
	if err := writeCatalogOutput(&out, o, "fixture", wire.CatalogResult{}); err != nil ||
		!strings.Contains(out.String(), `"type":"complete"`) {
		t.Fatal(out.String(), err)
	}
}
