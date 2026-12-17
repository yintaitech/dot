//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/yintaitech/dot/internal/wire"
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

func TestHumanStatusAndDiff(t *testing.T) {
	data := workspace.WorkspaceObservation{Phase: "PENDING", Dirty: true, Revision: "base", Sequence: "7",
		PendingKey: &wire.RecoveryRequest{Request: "key"},
		Changes: []workspace.ObservedChange{
			{Operation: "MODIFY", Path: "picture", Old: &workspace.ObservedEntry{Asset: "a", Version: "v", Content: workspace.ObservedContent{Length: "1", Digest: "before"}}, New: &workspace.ObservedContent{Length: "2", Digest: "after"}},
			{Operation: "DELETE", Path: "removed", Old: &workspace.ObservedEntry{}},
			{Operation: "ADD", Path: "added", New: &workspace.ObservedContent{}},
		}}
	var status, diff bytes.Buffer
	if writeObservation(&status, observeOptions{Command: "status", Format: "human"}, data, nil) != 0 ||
		writeObservation(&diff, observeOptions{Command: "diff", Format: "human"}, data, nil) != 0 {
		t.Fatal("output failed")
	}
	if !strings.Contains(status.String(), "PENDING · DIRTY (3 changes)\nBase: base (sequence 7)") || !strings.Contains(status.String(), "dot result --pending") || strings.Contains(status.String(), "sha256=") {
		t.Fatal(status.String())
	}
	for _, want := range []string{"- 1 bytes  sha256=before", "asset=a  version=v", "+ 2 bytes  sha256=after", "ADD added", "DELETE removed"} {
		if !strings.Contains(diff.String(), want) {
			t.Fatal(diff.String())
		}
	}
}
