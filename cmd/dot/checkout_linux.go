//go:build linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/hostconfig"
	"github.com/yintaitech/dot/internal/store"
	"github.com/yintaitech/dot/internal/workspace"
)

type checkoutOptions struct {
	Selection workspace.CheckoutSelection
	Remote    string
	Format    string
}

func parseCheckoutArgs(args []string) (checkoutOptions, error) {
	o := checkoutOptions{Format: "human"}
	seen := map[string]bool{}
	command := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "checkout" && !command {
			command = true
			continue
		}
		switch arg {
		case "--repository", "--strand", "--revision", "--workspace", "--remote", "--format":
		default:
			return o, store.ErrInvalidInput
		}
		if seen[arg] || i+1 == len(args) || args[i+1] == "" {
			return o, store.ErrInvalidInput
		}
		seen[arg] = true
		i++
		value := args[i]
		switch arg {
		case "--repository":
			o.Selection.Repository = value
		case "--strand":
			o.Selection.Strand = value
		case "--revision":
			o.Selection.Revision = value
		case "--workspace":
			o.Selection.Root = value
		case "--remote":
			o.Remote = value
		case "--format":
			o.Format = value
		}
	}
	if !command || !seen["--repository"] || !seen["--strand"] || !seen["--workspace"] ||
		(o.Format != "human" && o.Format != "json" && o.Format != "jsonl") {
		return o, store.ErrInvalidInput
	}
	for _, id := range []string{o.Selection.Repository, o.Selection.Strand, o.Selection.Revision} {
		if id == "" {
			continue
		}
		parsed, err := history.ParseUUID(id)
		if err != nil || parsed[6]>>4 != 4 || parsed[8]>>6 != 2 {
			return o, store.ErrInvalidInput
		}
	}
	if !filepath.IsAbs(o.Selection.Root) || filepath.Clean(o.Selection.Root) != o.Selection.Root || o.Selection.Root == "/" {
		return o, store.ErrInvalidInput
	}
	return o, nil
}

func checkoutStatus(err error) (string, int) {
	switch {
	case err == nil:
		return "OK", 0
	case errors.Is(err, store.ErrInvalidInput):
		return "INVALID_INPUT", 2
	case errors.Is(err, history.ErrLimit):
		return "LIMIT_EXCEEDED", 8
	case errors.Is(err, history.ErrIntegrity):
		return "INTEGRITY_ERROR", 6
	case errors.Is(err, store.ErrUnavailable), errors.Is(err, hostconfig.ErrConfig):
		return "DENIED_OR_UNAVAILABLE", 3
	default:
		// Do not leak paths, protected identifiers or remote stderr on
		// incomplete checkout. No accepting operation occurred.
		return "LOCAL_RECOVERY_REQUIRED", 7
	}
}

func writeCheckoutResult(w io.Writer, format string, r workspace.CheckoutResult, err error) int {
	status, code := checkoutStatus(err)
	if format == "human" {
		var e error
		if err == nil {
			_, e = fmt.Fprintf(w, "OK checkout %s sequence %d (%d assets)\n", r.Revision, r.Sequence, r.Count)
		} else {
			_, e = fmt.Fprintln(w, status)
		}
		if e != nil {
			return 7
		}
		return code
	}
	envelope := map[string]any{"schema": "dot-cli/1", "command": "checkout", "status": status}
	if err == nil {
		envelope["scope"] = map[string]string{"repository_id": r.Repository, "strand_id": r.Strand}
		envelope["local_state"] = "READY"
		envelope["data"] = map[string]string{
			"workspace_uuid": r.Workspace, "revision_id": r.Revision, "sequence": strconv.FormatUint(r.Sequence, 10),
			"manifest_digest": r.Manifest, "authority_binding": r.Authority, "principal_id": r.Principal,
			"count": strconv.FormatUint(r.Count, 10),
		}
	}
	// Checkout is a bounded summary, not an unbounded manifest stream.
	if e := json.NewEncoder(w).Encode(envelope); e != nil {
		return 7
	}
	return code
}

func runCheckout(args []string) int {
	o, err := parseCheckoutArgs(args)
	if err != nil {
		return writeCheckoutResult(os.Stdout, o.Format, workspace.CheckoutResult{}, err)
	}
	h, err := hostconfig.LoadCheckoutClient(o.Remote, o.Selection.Root)
	if err != nil {
		return writeCheckoutResult(os.Stdout, o.Format, workspace.CheckoutResult{}, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 900*time.Second)
	defer cancel()
	r, err := workspace.CheckoutInitial(ctx, h, o.Selection)
	return writeCheckoutResult(os.Stdout, o.Format, r, err)
}
