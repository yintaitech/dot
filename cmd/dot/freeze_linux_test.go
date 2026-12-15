//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/yintaitech/dot/internal/workspace"
)

func TestFreezeOutputBinding(t *testing.T) {
	f := workspace.FreezeResult{
		BindingVersion: 2, AuthorityBinding: "original", AssetDigest: "asset",
		RequestKey:   workspace.FrozenKey{Repository: "r", Strand: "s", Owner: "o", Request: "q"},
		BaseRevision: "base", BaseSequence: "1", CandidateCount: "1", CandidateComplete: true,
		Changes:           []workspace.ObservedChange{{Path: "x", Operation: "ADD"}},
		CandidateManifest: []workspace.FrozenAsset{{Path: "x"}}, Expansion: []string{},
	}
	for _, format := range []string{"json", "jsonl"} {
		var b bytes.Buffer
		if code := writeFreeze(&b, format, f, nil); code != 0 {
			t.Fatal(code)
		}
		if strings.Contains(b.String(), "input_digest") || strings.Contains(b.String(), "metadata") {
			t.Fatal("freeze emitted final binding")
		}
		lines := strings.Split(strings.TrimSpace(b.String()), "\n")
		if format == "jsonl" {
			if len(lines) != 4 {
				t.Fatal(b.String())
			}
			var end map[string]any
			if err := json.Unmarshal([]byte(lines[3]), &end); err != nil || end["type"] != "complete" || end["asset_digest"] != "asset" {
				t.Fatal(end, err)
			}
		}
	}
	if _, err := parseObserveArgs([]string{"freeze", "-m", "no metadata"}); err == nil {
		t.Fatal("metadata accepted")
	}
}
