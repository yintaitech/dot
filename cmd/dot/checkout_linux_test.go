//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/yintaitech/dot/internal/workspace"
)

func TestCheckoutArgsAndEnvelope(t *testing.T) {
	r := "00000000-0000-4000-8000-000000000001"
	s := "00000000-0000-4000-8000-000000000002"
	args := []string{"--format", "json", "checkout", "--repository", r, "--strand", s, "--workspace", "/trusted/work/customer", "--remote", "test"}
	o, err := parseCheckoutArgs(args)
	if err != nil || o.Selection.Repository != r || o.Remote != "test" || o.Format != "json" {
		t.Fatal(o, err)
	}
	for _, extra := range [][]string{{"--remote", "duplicate"}, {"--registry", "/untrusted"}, {"--revision", "123"}, {"--format", "jsonl"}} {
		if _, err := parseCheckoutArgs(append(append([]string{}, args...), extra...)); err == nil {
			t.Fatal("invalid option accepted", extra)
		}
	}
	var output bytes.Buffer
	if code := writeCheckoutResult(&output, "json", workspace.CheckoutResult{Repository: r, Strand: s, Sequence: 9, Count: 2}, nil); code != 0 {
		t.Fatal(code)
	}
	var result struct {
		Schema string `json:"schema"`
		State string `json:"local_state"`
		Data map[string]string `json:"data"`
	}
	if err := json.Unmarshal(output.Bytes(), &result); err != nil || result.Schema != "dot-cli/1" || result.State != "READY" || result.Data["sequence"] != "9" {
		t.Fatal(result, err)
	}
}
