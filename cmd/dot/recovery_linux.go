//go:build linux

package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"time"

	"github.com/yintaitech/dot/internal/hostconfig"
	"github.com/yintaitech/dot/internal/sshtransport"
	"github.com/yintaitech/dot/internal/store"
	"github.com/yintaitech/dot/internal/wire"
)

type recoveryOptions struct {
	Remote string
	Format string
	Query  wire.RecoveryRequest
}

func parseRecoveryArgs(args []string) (recoveryOptions, error) {
	o := recoveryOptions{Format: "human"}
	seen := map[string]bool{}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if o.Query.Operation == "" && (a == "result" || a == "resolve") {
			o.Query.Operation = a
			continue
		}
		if i+1 >= len(args) || seen[a] || args[i+1] == "" {
			return o, store.ErrInvalidInput
		}
		seen[a] = true
		i++
		v := args[i]
		switch a {
		case "--remote":
			o.Remote = v
		case "--authority":
			o.Query.Original = v
		case "--repository":
			o.Query.Repository = v
		case "--strand":
			o.Query.Strand = v
		case "--owner":
			o.Query.Owner = v
		case "--request":
			o.Query.Request = v
		case "--format":
			o.Format = v
		default:
			return o, store.ErrInvalidInput
		}
	}
	if o.Query.Operation == "" || o.Remote == "" || o.Format != "human" && o.Format != "json" && o.Format != "jsonl" {
		return o, store.ErrInvalidInput
	}
	parts := strings.Split(o.Query.Original, ":")
	if len(parts) != 4 {
		return o, store.ErrInvalidInput
	}
	o.Query.AuthorityID, o.Query.ActivationID = parts[1], parts[2]
	if err := wire.WriteRecoveryRequest(io.Discard, o.Query); err != nil {
		return o, store.ErrInvalidInput
	}
	return o, nil
}

// Detached recovery never publishes or clears local state.
func writeRecovery(w io.Writer, o recoveryOptions, e *wire.RecoveryEnd, reason string) int {
	env := map[string]any{
		"schema": "dot-cli/1", "command": o.Query.Operation, "local_state": nil,
		"authority_outcome": "UNKNOWN", "authority_binding": o.Query.Original,
		"serving_authority_binding": nil, "status": "UNKNOWN", "reason": reason,
		"request": map[string]string{
			"repository_id": o.Query.Repository, "strand_id": o.Query.Strand,
			"principal_id": o.Query.Owner, "request_id": o.Query.Request,
		},
	}
	code := 5
	switch reason {
	case wire.ErrRemoteDenied.Error():
		env["status"], code = reason, 3
	case wire.ErrRemoteIntegrity.Error():
		env["status"], code = reason, 6
	case "INVALID_INPUT":
		env["status"], env["authority_outcome"], code = reason, nil, 2
	}
	if e != nil {
		env["serving_authority_binding"] = e.Serving
		env["authority_outcome"], env["status"], env["reason"] = e.Status, e.Status, e.Reason
		switch e.Status {
		case "ACCEPTED":
			code = 0
			env["accepted"] = map[string]any{
				"transaction_id": e.Transaction, "revision_id": e.Revision, "base_revision_id": e.Base,
				"sequence": e.Sequence, "base_sequence": e.BaseSeq, "input_digest": e.Input,
			}
		case "NOT_ACCEPTED":
			code = 0
			env["terminal"] = map[string]any{"reason": e.Reason, "input_digest": e.Input,
				"base_revision_id": e.Base, "base_sequence": e.BaseSeq}
		}
	}
	if o.Format == "human" {
		output := humanWriter{out: w}
		status := env["status"].(string)
		diagnostic := env["reason"].(string)
		output.status(status, diagnostic, "")
		if o.Query.Request != "" {
			output.line("Request: %s", o.Query.Request)
		}
		if e != nil && e.Revision != nil {
			output.line("Revision: %s", *e.Revision)
		}
		if e != nil && e.Transaction != nil {
			output.line("Transaction: %s", *e.Transaction)
		}
		if output.err != nil {
			return 5
		}
	} else {
		if o.Format == "jsonl" {
			env["type"] = "complete"
		}
		if err := json.NewEncoder(w).Encode(env); err != nil {
			return 5
		}
	}
	return code
}

func runRecovery(args []string) int {
	o, err := parseRecoveryArgs(args)
	if err != nil {
		return writeRecovery(os.Stdout, o, nil, "INVALID_INPUT")
	}
	p, stage, err := hostconfig.LoadRecoveryClient(o.Remote)
	if err != nil {
		return writeRecovery(os.Stdout, o, nil, "AUTHORITY_UNVERIFIED")
	}
	if !p.AllowsOriginal(o.Query.Original) {
		return writeRecovery(os.Stdout, o, nil, "AUTHORITY_UNVERIFIED")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 900*time.Second)
	defer cancel()
	e, err := sshtransport.RunRecovery(ctx, p, o.Query, stage)
	if err == wire.ErrRemoteDenied || err == wire.ErrRemoteIntegrity {
		return writeRecovery(os.Stdout, o, nil, err.Error())
	}
	if err != nil {
		return writeRecovery(os.Stdout, o, nil, "UNKNOWN")
	}
	return writeRecovery(os.Stdout, o, &e, "")
}
