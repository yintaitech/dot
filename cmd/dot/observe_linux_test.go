//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/yintaitech/dot/internal/workspace"
)

func TestObserveMachineOutput(t *testing.T) {
	o, err := parseObserveArgs([]string{"--format", "jsonl", "diff"})
	if err != nil || !o.Implicit || o.Command != "diff" {
		t.Fatal(o, err)
	}
	data := workspace.WorkspaceObservation{
		Phase: "READY", Revision: "fixture", Dirty: true,
		Changes:   []workspace.ObservedChange{{Path: "facts", Operation: "ADD", New: &workspace.ObservedContent{Length: "3"}}},
		Expansion: []string{},
	}
	var b bytes.Buffer
	if code := writeObservation(&b, o, data, nil); code != 0 {
		t.Fatal(code)
	}
	lines := strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatal(b.String())
	}
	for i, want := range []string{"begin", "item", "complete"} {
		var obj map[string]any
		if err := json.Unmarshal([]byte(lines[i]), &obj); err != nil || obj["type"] != want {
			t.Fatal(lines[i], err)
		}
	}
	if _, err := parseObserveArgs([]string{"diff", "--revision", "wrong"}); err == nil {
		t.Fatal("unsupported selector silently accepted")
	}
}
