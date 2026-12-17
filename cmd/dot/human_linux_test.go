//go:build linux

package main

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/yintaitech/dot/internal/hostconfig"
	"github.com/yintaitech/dot/internal/sshtransport"
	"github.com/yintaitech/dot/internal/store"
	"github.com/yintaitech/dot/internal/wire"
	"github.com/yintaitech/dot/internal/workspace"
)

type humanShortSink struct{}

func (humanShortSink) Write([]byte) (int, error) { return 0, nil }

func TestHumanLocalPresentationAndMachineStability(t *testing.T) {
	result := workspace.CheckoutResult{Repository: "r", Strand: "s", Workspace: "w", Revision: "rev", Manifest: "manifest", Sequence: 1}
	cases := []struct {
		format  string
		already bool
		want    string
	}{
		{"human", false, "Added: customer\n"},
		{"human", true, "Already managed: customer\n"},
		{"json", false, `{"command":"add","data":{"authority_binding":"","count":"0","manifest_digest":"manifest","principal_id":"","revision_id":"rev","sequence":"1","workspace_uuid":"w"},"local_state":"READY","schema":"dot-cli/1","scope":{"repository_id":"r","strand_id":"s"},"status":"OK"}` + "\n"},
		{"jsonl", true, `{"command":"add","data":{"authority_binding":"","count":"0","manifest_digest":"manifest","principal_id":"","revision_id":"rev","sequence":"1","workspace_uuid":"w"},"local_state":"READY","schema":"dot-cli/1","scope":{"repository_id":"r","strand_id":"s"},"status":"ALREADY_MANAGED","type":"complete"}` + "\n"},
	}
	for _, c := range cases {
		var b bytes.Buffer
		if code := localFormat(&b, "add", c.format, "customer", result, nil, c.already); code != 0 || b.String() != c.want {
			t.Fatalf("%+v: %d %q", c, code, b.String())
		}
	}
	var b bytes.Buffer
	if got := localFormat(&b, "add", "human", "customer", nil, workspace.ErrNameConflict, false); got != 4 || b.String() != "CONFLICT: NAME_CONFLICT\n" {
		t.Fatalf("%d %q", got, b.String())
	}
	if got := localFormat(humanShortSink{}, "add", "human", "customer", result, nil, false); got != 7 {
		t.Fatal(got)
	}
	if got := humanField("one\n\x1b[31mtwo"); strings.ContainsAny(got, "\n\x1b") || !strings.Contains(got, "\\n\\x1b") {
		t.Fatal(got)
	}
}

func TestHumanWriterWorkflowMatrix(t *testing.T) {
	if !strings.Contains(humanField(" a b "), `" a b "`) {
		t.Fatal("spaces")
	}
	expected := "revision"
	fmtFailure := func(e error) int {
		if e != nil {
			return 7
		}
		return 0
	}
	result := workspace.CheckoutResult{Revision: expected, Sequence: 4, Count: 2}
	end := &wire.RecoveryEnd{Status: "ACCEPTED", Revision: &expected, Transaction: &expected}
	table := []struct {
		name, want string
		run        func(io.Writer) int
		fail       int
	}{
		{"init", "Initialized Dot repository in project", func(w io.Writer) int {
			return localFormat(w, "init", "human", "project", workspace.LocalInitResult{}, nil, false)
		}, 7},
		{"clone", "Cloned project (2 Strands)", func(w io.Writer) int {
			return localFormat(w, "clone", "human", "project", workspace.LocalInitResult{Count: 2}, nil, false)
		}, 7},
		{"checkout", "Checked out revision", func(w io.Writer) int { return writeWorkspaceResult(w, "checkout", "human", result, nil) }, 7},
		{"update", "Updated revision", func(w io.Writer) int { return writeWorkspaceResult(w, "update", "human", result, nil) }, 7},
		{"restore", "Restored revision", func(w io.Writer) int { return writeWorkspaceResult(w, "restore", "human", result, nil) }, 7},
		{"status", "Base: revision", func(w io.Writer) int {
			return writeObservation(w, observeOptions{Command: "status", Format: "human"}, workspace.WorkspaceObservation{Revision: expected}, nil)
		}, 7},
		{"diff", "No changes", func(w io.Writer) int {
			return writeObservation(w, observeOptions{Command: "diff", Format: "human"}, workspace.WorkspaceObservation{Revision: expected}, nil)
		}, 7},
		{"freeze", "Frozen 0 changes for review", func(w io.Writer) int { return writeFreeze(w, "human", workspace.FreezeResult{}, nil) }, 7},
		{"commit", "Committed revision", func(w io.Writer) int {
			return writeCommit(w, commitOptions{Command: "commit", Format: "human"}, workspace.CommitResult{End: end, LocalState: "READY"}, nil)
		}, 7},
		{"result", "Revision: revision", func(w io.Writer) int { return writeRecovery(w, recoveryOptions{Format: "human"}, end, "") }, 5},
		{"resolve", "UNKNOWN", func(w io.Writer) int { return writeRecovery(w, recoveryOptions{Format: "human"}, nil, "UNKNOWN") }, 5},
		{"strand", "No Strands.", func(w io.Writer) int {
			return fmtFailure(writeCatalogOutput(w, catalogOptions{Format: "human"}, "", wire.CatalogResult{Repository: &wire.CatalogRepository{Name: "owner/repo"}, Query: wire.CatalogRequest{Operation: "repository_catalog"}}))
		}, 7},
		{"grant", "Granted operator to principal in repository repo", func(w io.Writer) int {
			return fmtFailure(writeCatalogOutput(w, catalogOptions{Format: "human"}, "", wire.CatalogResult{Query: wire.CatalogRequest{Operation: "admin_grant", Role: "operator", PrincipalID: "principal", RepositoryID: "repo"}}))
		}, 7},
		{"revoke", "Revoked access for principal in repository repo", func(w io.Writer) int {
			return fmtFailure(writeCatalogOutput(w, catalogOptions{Format: "human"}, "", wire.CatalogResult{Query: wire.CatalogRequest{Operation: "admin_revoke", PrincipalID: "principal", RepositoryID: "repo"}}))
		}, 7},
		{"log/error", "INVALID_INPUT", func(w io.Writer) int { return logFailure(w, "human", store.ErrInvalidInput) }, 7},
		{"show", "show at revision", func(w io.Writer) int {
			return fmtFailure(writeDetailOutput(w, detailOptions{Format: "human"}, "", sshtransport.DetailData{Result: wire.DetailResult{Query: wire.DetailRequest{Operation: "show"}, Pin: expected}}))
		}, 7},
		{"verify", "Internal integrity verified", func(w io.Writer) int { return writeOfflineResult(w, "human", "OK", 0, hostconfig.OfflineConfig{}) }, 7},
	}
	for _, c := range table {
		t.Run(c.name, func(t *testing.T) {
			var b bytes.Buffer
			if got := c.run(&b); !strings.Contains(b.String(), c.want) || (got != 0 && c.name != "resolve" && c.name != "log/error") {
				t.Fatalf("exit=%d %q", got, b.String())
			}
			if got := c.run(humanShortSink{}); got != c.fail {
				t.Fatalf("short sink exit=%d want %d", got, c.fail)
			}
		})
	}
}

func TestHumanARMWorkflowMatrix(t *testing.T) {
	for _, c := range []struct {
		command string
		item    any
		want    string
	}{
		{"remote status", &wire.ARMStatus{Lane: "ordinary", Database: "AVAILABLE"}, "Connected to demo"},
		{"repository catalog", wire.CatalogStrand{Name: "demo"}, "demo"},
		{"admin namespace create", wire.ARMItem{Name: "demo"}, "Created namespace: demo"},
		{"admin repository list", wire.ARMItem{Name: "demo", RepositoryID: "r"}, "demo"},
		{"admin principal create", wire.ARMPrincipal{Name: "demo"}, "Created principal: demo"},
		{"admin principal key add", wire.ARMKey{Fingerprint: "fp"}, "Added key: fp"},
		{"admin authority grant", hostconfig.ManagementKey{Enrollment: "id"}, "enrollment id"},
	} {
		var b bytes.Buffer
		o := armOptions{command: c.command, remote: "demo", format: "human"}
		if n := writeARMOutput(&b, io.Discard, o, armEnvelope{Status: "OK"}, []any{c.item}, nil); n != 0 || !strings.Contains(b.String(), c.want) || strings.HasPrefix(b.String(), "{") {
			t.Fatalf("%s %d %q", c.command, n, b.String())
		}
		if n := writeARMOutput(humanShortSink{}, io.Discard, o, armEnvelope{Status: "OK"}, []any{c.item}, nil); n != 5 {
			t.Fatalf("%s %d", c.command, n)
		}
	}
	var b bytes.Buffer
	o := armOptions{command: "admin principal list", format: "human"}
	if n := writeARMOutput(&b, io.Discard, o, armEnvelope{Status: "OK"}, nil, map[string]string{"next_after": "cursor"}); n != 0 || b.String() != "No principals.\nNEXT_AFTER cursor\n" {
		t.Fatalf("%d %q", n, b.String())
	}
	b.Reset()
	if n := writeARMOutput(io.Discard, &b, o, armEnvelope{Status: "UNKNOWN", Reason: "INCOMPLETE", Outcome: "UNKNOWN"}, nil, nil); n != 5 || !strings.Contains(b.String(), "before repeating") {
		t.Fatalf("%d %q", n, b.String())
	}
}

func TestHumanUpdateAlreadyUpToDate(t *testing.T) {
	clean := false
	r := workspace.CheckoutResult{Revision: "rev", Sequence: 2, Count: 2, Dirty: &clean}
	var advanced, noop bytes.Buffer
	if n := writeWorkspaceResult(&advanced, "update", "human", r, nil); n != 0 || !strings.HasPrefix(advanced.String(), "Updated revision rev") {
		t.Fatal(n, advanced.String())
	}
	r.AlreadyUpToDate = true
	if n := writeWorkspaceResult(&noop, "update", "human", r, nil); n != 0 || noop.String() != "Already up to date.\n" {
		t.Fatal(n, noop.String())
	}
	for _, format := range []string{"json", "jsonl"} {
		advanced.Reset()
		noop.Reset()
		writeWorkspaceResult(&noop, "update", format, r, nil)
		r.AlreadyUpToDate = false
		writeWorkspaceResult(&advanced, "update", format, r, nil)
		r.AlreadyUpToDate = true
		if !bytes.Equal(advanced.Bytes(), noop.Bytes()) {
			t.Fatal("machine envelope changed", format)
		}
	}
	if n := writeWorkspaceResult(humanShortSink{}, "update", "human", r, nil); n != 7 {
		t.Fatal(n)
	}
}
