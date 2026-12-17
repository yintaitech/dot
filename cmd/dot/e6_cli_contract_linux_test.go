//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/yintaitech/dot/internal/store"
	"github.com/yintaitech/dot/internal/wire"
	"github.com/yintaitech/dot/internal/workspace"
)

// The separate TestOpenSSHCommitFixture proves the genuine protected
// existing-key mismatch, unchanged authority and original receipt. Here
// exercise the exact CLI formatter reached by commitWorkspace, without
// introducing a public command that can resubmit a pending candidate.
func TestE6CLIBindingMismatchOutput(t *testing.T) {
	const original = "v1:11111111-1111-4111-8111-111111111111:22222222-2222-4222-8222-222222222222:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	query := wire.RecoveryRequest{
		Operation: "commit", Original: original,
		Repository: "00000000-0000-4000-8000-000000000001",
		Strand:     "00000000-0000-4000-8000-000000000002",
		Owner:      "00000000-0000-4000-8000-000000000003",
		Request:    "00000000-0000-4000-8000-000000000004",
	}
	for _, format := range []string{"json", "jsonl"} {
		t.Run(format, func(t *testing.T) {
			var out bytes.Buffer
			code := writeCommit(&out, commitOptions{Command: "commit", Format: format}, workspace.CommitResult{
				Query: query, LocalState: "PENDING",
			}, store.ErrBindingMismatch)
			var env map[string]any
			if code != 9 || json.Unmarshal(out.Bytes(), &env) != nil || bytes.Count(out.Bytes(), []byte{'\n'}) != 1 {
				t.Fatal(code, out.String())
			}
			if env["schema"] != "dot-cli/1" || env["command"] != "commit" ||
				env["status"] != "REQUEST_BINDING_MISMATCH" || env["reason"] != env["status"] ||
				env["authority_outcome"] != "UNKNOWN" || env["local_state"] != "PENDING" ||
				env["authority_binding"] != original || env["serving_authority_binding"] != nil ||
				env["accepted"] != nil || env["terminal"] != nil {
				t.Fatal(env)
			}
			request, ok := env["request"].(map[string]any)
			if !ok || len(request) != 4 || request["repository_id"] != query.Repository ||
				request["strand_id"] != query.Strand || request["principal_id"] != query.Owner ||
				request["request_id"] != query.Request {
				t.Fatal(request)
			}
			if format == "jsonl" && env["type"] != "complete" || format == "json" && env["type"] != nil {
				t.Fatal(env)
			}
		})
	}
}
