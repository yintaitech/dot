//go:build linux

package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/hostconfig"
	"github.com/yintaitech/dot/internal/sshtransport"
	"github.com/yintaitech/dot/internal/store"
	"github.com/yintaitech/dot/internal/wire"
	"github.com/yintaitech/dot/internal/workspace"
)

type commitOptions struct {
	Command  string
	Format   string
	Path     string
	Remote   string
	Implicit bool
	Metadata []byte
	Expect   *binding.Digest
}

func parseCommitArgs(args []string) (commitOptions, error) {
	o := commitOptions{Format: "human", Implicit: true}
	seen := map[string]bool{}
	var message []byte
	var extra *[]byte
	for i := 0; i < len(args); i++ {
		a := args[i]
		if o.Command == "" && (a == "commit" || a == "result" || a == "resolve") {
			o.Command = a
			continue
		}
		if a == "--message" {
			a = "-m"
		}
		if seen[a] {
			return o, store.ErrInvalidInput
		}
		seen[a] = true
		if a == "--pending" {
			continue
		}
		if i+1 >= len(args) {
			return o, store.ErrInvalidInput
		}
		i++
		v := args[i]
		switch a {
		case "-m":
			message = []byte(v)
		case "--context":
			b := []byte(v)
			extra = &b
		case "--expect":
			b, err := hex.DecodeString(v)
			if err != nil || len(b) != 32 || hex.EncodeToString(b) != v {
				return o, store.ErrInvalidInput
			}
			var d binding.Digest
			copy(d[:], b)
			o.Expect = &d
		case "--workspace":
			if v == "" {
				return o, store.ErrInvalidInput
			}
			o.Path, o.Implicit = v, false
		case "--remote":
			o.Remote = v
		case "--format":
			o.Format = v
		default:
			return o, store.ErrInvalidInput
		}
	}
	if o.Command == "" || o.Format != "human" && o.Format != "json" && o.Format != "jsonl" {
		return o, store.ErrInvalidInput
	}
	if o.Command == "commit" {
		if seen["--pending"] || seen["--remote"] || extra != nil && !seen["-m"] {
			return o, store.ErrInvalidInput
		}
		if seen["-m"] {
			o.Metadata = binding.Metadata(message, extra)
		}
	} else if !seen["--pending"] || seen["-m"] || extra != nil || o.Expect != nil || seen["--remote"] && o.Remote == "" {
		return o, store.ErrInvalidInput
	}
	for _, p := range strings.Split(o.Path, "/") {
		if p == ".." {
			return o, store.ErrInvalidInput
		}
	}
	if o.Implicit {
		o.Path = "."
	}
	p, err := filepath.Abs(o.Path)
	if err != nil || p == "/" || strings.ContainsRune(p, 0) {
		return o, store.ErrInvalidInput
	}
	o.Path = p
	return o, nil
}

func writeCommit(w io.Writer, o commitOptions, r workspace.CommitResult, err error) int {
	var authority any
	var local any
	if r.LocalState != "" {
		local = r.LocalState
	}
	status, code := checkoutStatus(err)
	reason := status
	e := r.End
	if e != nil {
		authority, status, reason, code = e.Status, e.Status, e.Reason, 0
		if e.Status == "NOT_ACCEPTED" && o.Command == "commit" && e.Reason != "NO_CHANGES" {
			code = 4
		}
		if err != nil || r.LocalState != "READY" {
			status, code = "LOCAL_RECOVERY_REQUIRED", 7
			local = "FINALIZATION_REQUIRED"
		}
	} else if errors.Is(err, workspace.ErrGitImport) {
		reason = workspace.ErrGitImport.Error()
	} else if errors.Is(err, workspace.ErrNoPending) {
		status, reason, code = "NO_PENDING", "NO_PENDING", 7
	} else if workspace.IsReviewMismatch(err) {
		status, reason, code = "REVIEW_MISMATCH", "REVIEW_MISMATCH", 2
	} else if errors.Is(err, sshtransport.ErrAuthority) {
		authority, status, reason, code = "UNKNOWN", "UNKNOWN", "AUTHORITY_UNVERIFIED", 5
	} else if errors.Is(err, store.ErrBindingMismatch) {
		authority, status, reason, code = "UNKNOWN", "REQUEST_BINDING_MISMATCH", "REQUEST_BINDING_MISMATCH", 9
	} else if errors.Is(err, wire.ErrRemoteDenied) || errors.Is(err, wire.ErrRemoteIntegrity) {
		authority = "UNKNOWN"
	} else if errors.Is(err, store.ErrUnknown) {
		authority, status, reason, code = "UNKNOWN", "UNKNOWN", "UNKNOWN", 5
	}
	env := map[string]any{"schema": "dot-cli/1", "command": o.Command, "status": status,
		"reason": reason, "authority_outcome": authority, "local_state": local}
	if errors.Is(err, workspace.ErrGitImport) {
		env["hint"] = gitImportHint
	}
	if r.Expansion != nil {
		env["ignore_expansion"] = r.Expansion
	}
	if r.ReviewInput != "" {
		env["original_input_digest"] = r.ReviewInput
	}
	if r.Query.Request != "" {
		env["authority_binding"] = r.Query.Original
		env["request"] = map[string]string{"repository_id": r.Query.Repository, "strand_id": r.Query.Strand,
			"principal_id": r.Query.Owner, "request_id": r.Query.Request}
	}
	if e != nil {
		env["serving_authority_binding"] = e.Serving
		if e.Status == "ACCEPTED" {
			env["accepted"] = map[string]any{"transaction_id": e.Transaction, "revision_id": e.Revision,
				"base_revision_id": e.Base, "sequence": e.Sequence, "base_sequence": e.BaseSeq, "input_digest": e.Input}
		} else {
			env["terminal"] = map[string]any{"reason": e.Reason, "input_digest": e.Input,
				"base_revision_id": e.Base, "base_sequence": e.BaseSeq}
		}
	}
	if r.Latest != nil {
		env["latest_disposition"] = r.Latest
	}
	if o.Format == "human" {
		output := humanWriter{out: w}
		if e != nil && e.Status == "ACCEPTED" && e.Revision != nil {
			output.line("Committed revision %s", *e.Revision)
			if status != "ACCEPTED" {
				output.status(status, reason, "Run 'dot result --pending' to reconcile the local workspace.")
			}
		} else if reason == "NO_CHANGES" {
			output.line("No changes to commit.")
		} else {
			hint := ""
			if errors.Is(err, workspace.ErrGitImport) {
				hint = gitImportHint
			}
			if status == "UNKNOWN" && r.Query.Request != "" {
				hint = "Run 'dot result --pending' before repeating this commit."
			}
			output.status(status, reason, hint)
		}
		if r.Query.Request != "" && (o.Command != "commit" || status != "ACCEPTED") {
			output.line("Request: %s", r.Query.Request)
		}
		if output.err != nil {
			return 7
		}
	} else {
		if o.Format == "jsonl" {
			env["type"] = "complete"
		}
		if err := json.NewEncoder(w).Encode(env); err != nil {
			return 7
		}
	}
	return code
}

func runCommit(args []string) int {
	o, err := parseCommitArgs(args)
	if err != nil {
		return writeCommit(os.Stdout, o, workspace.CommitResult{}, err)
	}
	h, q, err := hostconfig.LoadRegisteredClient(o.Path, o.Remote, o.Implicit)
	if err != nil {
		return writeCommit(os.Stdout, o, workspace.CommitResult{}, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 900*time.Second)
	defer cancel()
	var result workspace.CommitResult
	if o.Command == "commit" {
		result, err = workspace.CommitWorkspace(ctx, h, q, o.Metadata, o.Expect, func(input string, paths []string) error {
			if len(paths) == 0 {
				return nil
			}
			if o.Format == "human" {
				for _, path := range paths {
					if _, err := fmt.Fprintf(os.Stderr, "IGNORE_EXPANSION %s input_digest=%s\n", humanField(path), input); err != nil {
						return err
					}
				}
				return nil
			}
			return json.NewEncoder(os.Stderr).Encode(map[string]any{
				"schema": "dot-cli/1", "command": "commit", "event": "warning",
				"reason": "IGNORE_EXPANSION", "input_digest": input, "paths": paths,
			})
		})
	} else {
		result, err = workspace.RecoverPendingWorkspace(ctx, h, q, o.Command)
	}
	return writeCommit(os.Stdout, o, result, err)
}
