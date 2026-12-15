//go:build linux

package main

import (
	"strings"
	"testing"
)

func TestCommitGrammar(t *testing.T) {
	o, err := parseCommitArgs([]string{"commit", "--message", "reviewed", "--context", "", "--expect", strings.Repeat("a", 64)})
	if err != nil || o.Expect == nil || o.Metadata == nil {
		t.Fatal(o, err)
	}
	for _, args := range [][]string{
		{"commit", "--remote", "other"}, {"commit", "--context", "x"}, {"commit", "--pending"},
		{"result", "--pending", "--request", "other"}, {"resolve", "--pending", "-m", "x"},
	} {
		if _, err := parseCommitArgs(args); err == nil {
			t.Fatal("invalid grammar accepted", args)
		}
	}
	if _, err := parseCommitArgs([]string{"result", "--pending", "--remote", "admin"}); err != nil {
		t.Fatal(err)
	}
}
