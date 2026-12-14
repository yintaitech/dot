package store

import (
	"bytes"
	"errors"
	"testing"

	"github.com/yintaitech/dot/internal/history"
)

func TestIgnoreGrammar(t *testing.T) {
	rules, e := parseIgnore([]byte("#comment\r\n*.tmp\n**/scratch/\nreports/draft-?.md\ncache/\n with space \n"))
	if e != nil {
		t.Fatal(e)
	}
	for path, want := range map[string]bool{"a.tmp": true, "d/a.tmp": false, "scratch/a": true, "d/scratch/a": true, "scratch": false, "cache/a/b": true, "cache": false, "reports/draft-中.md": true, "reports/draft-ab.md": false, " with space ": true, ".dotignore": false} {
		if rules.excludes(path) != want {
			t.Errorf("%q: want %v", path, want)
		}
	}
	for _, raw := range [][]byte{[]byte("!a"), []byte("/a"), []byte("a//b"), []byte("a/**b"), []byte("a/***/b"), []byte("a/[x]"), []byte("a\\b"), []byte("a/../b"), []byte("a\r"), []byte("a\x00"), []byte{255}, []byte{0xef, 0xbb, 0xbf}} {
		if _, e = parseIgnore(raw); !errors.Is(e, ErrInvalidInput) {
			t.Errorf("invalid rule %q: %v", raw, e)
		}
	}
	if _, e = parseIgnore(bytes.Repeat([]byte("a\n"), 1024)); e != nil {
		t.Fatal(e)
	}
	if _, e = parseIgnore(bytes.Repeat([]byte("a\n"), 1025)); !errors.Is(e, history.ErrLimit) {
		t.Fatal(e)
	}
	if _, e = parseIgnore(append([]byte("#"), bytes.Repeat([]byte("x"), 65535)...)); e != nil {
		t.Fatal(e)
	}
	if _, e = parseIgnore(append([]byte("#"), bytes.Repeat([]byte("x"), 65536)...)); !errors.Is(e, history.ErrLimit) {
		t.Fatal(e)
	}
}

func TestWildcardLiteralStarInFilename(t *testing.T) {
	if !matchComponent("*x", "*abx") || !matchComponent("a*b", "a*xxb") {
		t.Fatal("star wildcard consumed as literal")
	}
}
