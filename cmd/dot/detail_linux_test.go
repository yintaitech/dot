//go:build linux

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHistoricalDetailGrammar(t *testing.T) {
	a := "00000000-0000-4000-8000-000000000001"
	b := "00000000-0000-4000-8000-000000000002"
	c := "00000000-0000-4000-8000-000000000003"
	prefix := []string{"--repository", a, "--strand", b}
	for _, args := range [][]string{
		{"show", "--revision", c},
		{"show", "--asset-version", c, "--output", "-"},
		{"show", "--transaction", c, "--format", "jsonl"},
		{"diff", "--from", a, "--to", b},
		{"diff", "--from-version", a, "--to-version", b},
	} {
		if _, err := parseDetailArgs(append(append([]string{}, prefix...), args...)); err != nil {
			t.Fatal(args, err)
		}
	}
	for _, args := range [][]string{
		{"show", "--revision", c, "--asset", b},
		{"show", "--asset", c, "--output", "-"},
		{"show", "--revision", c, "--path", "../x"},
		{"show", "--revision", c, "--output", "-"},
		{"diff", "--from", a, "--to-version", b},
		{"diff", "--from", a, "--to", b, "--workspace", "."},
	} {
		if _, err := parseDetailArgs(append(append([]string{}, prefix...), args...)); err == nil {
			t.Fatal("invalid accepted", args)
		}
	}
}

func TestPublishDetailFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "output")
	if err := os.WriteFile(path, []byte("previous"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := publishDetailFile(path, []byte{0, 255, 1}); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != string([]byte{0, 255, 1}) {
		t.Fatal(b, err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if err := publishDetailFile(link, []byte("bad")); err == nil {
		t.Fatal("symlink accepted")
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != string([]byte{0, 255, 1}) {
		t.Fatal("target modified", b, err)
	}
}
