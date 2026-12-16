//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"github.com/yintaitech/dot/internal/workspace"
	"strings"
	"testing"
)

func TestCloneArgs(t *testing.T) {
	o, e := parseCloneArgs([]string{"--format", "json", "clone", "fixture:customers", "clone"})
	if e != nil || o.Profile != "fixture" || o.Name != "customers" || o.Format != "json" {
		t.Fatal(o, e)
	}
	for _, a := range [][]string{{"clone", "fixture:repo/customer", "x"}, {"clone", "fixture:repo", "../x"}, {"clone", "fixture:repo"}, {"clone", "fixture:repo", "x", "y"}, {"clone", "fixture:repo", "x", "--remote", "other"}} {
		if _, e := parseCloneArgs(a); e == nil {
			t.Fatal("accepted", a)
		}
	}
	if commandRoute([]string{"--workspace", "clone", "update"}) != "checkout" || commandRoute([]string{"clone", "fixture:repo", "update"}) != "clone" {
		t.Fatal("command route")
	}
	o2, e := parseCheckoutArgs([]string{"update", "--refresh"})
	if e != nil || !o2.Refresh {
		t.Fatal(o2, e)
	}
}

func TestCollectionStreamingOutput(t *testing.T) {
	r := workspace.CollectionResult{Repository: "repo", State: "READY", Members: []workspace.CollectionMember{{Strand: "a", State: "READY"}, {Strand: "b", State: "READY"}}, Updated: 2, BatchSessions: 1}
	var out bytes.Buffer
	if code := writeCollectionResult(&out, "clone", "jsonl", r, nil); code != 0 {
		t.Fatal(code)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatal(lines)
	}
	var result map[string]any
	if e := json.Unmarshal([]byte(lines[2]), &result); e != nil || result["type"] != "complete" || result["status"] != "OK" || result["data"].(map[string]any)["member_count"] != float64(2) {
		t.Fatal(result, e)
	}
	out.Reset()
	if code := writeCollectionResult(&out, "update", "summary", r, nil); code != 0 || strings.Contains(out.String(), "\"members\"") {
		t.Fatal(code, out.String())
	}
	if code := writeCollectionResult(failedCollectionWriter{}, "status", "jsonl", r, nil); code != 7 {
		t.Fatal("failed output claimed success", code)
	}
}

type failedCollectionWriter struct{}

func (failedCollectionWriter) Write([]byte) (int, error) { return 0, errors.New("output failed") }
