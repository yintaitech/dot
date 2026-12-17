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
	"strings"

	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/hostconfig"
	"github.com/yintaitech/dot/internal/store"
	"github.com/yintaitech/dot/internal/wire"
	"github.com/yintaitech/dot/internal/workspace"
)

type checkoutOptions struct {
	Selection  workspace.CheckoutSelection
	Remote     string
	Format     string
	Command    string
	Repository string
	Strand     string
	Implicit   bool
	Refresh    bool
}

func parseCheckoutArgs(args []string) (checkoutOptions, error) {
	o := checkoutOptions{Format: "human"}
	seen := map[string]bool{}
	var positional []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if o.Command == "" && (arg == "checkout" || arg == "init" || arg == "update") {
			o.Command = arg
			continue
		}
		if arg == "--refresh" {
			if seen[arg] {
				return o, store.ErrInvalidInput
			}
			seen[arg] = true
			o.Refresh = true
			continue
		}
		if !strings.HasPrefix(arg, "-") && o.Command != "" {
			positional = append(positional, arg)
			continue
		}
		switch arg {
		case "--repository", "--strand", "--revision", "--workspace", "--remote", "--format":
		default:
			return o, store.ErrInvalidInput
		}
		if seen[arg] || i+1 == len(args) || args[i+1] == "" || strings.HasPrefix(args[i+1], "--") {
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
	if o.Command == "" || (o.Format != "human" && o.Format != "json" && o.Format != "jsonl" && !(o.Command == "update" && o.Format == "summary")) ||
		(o.Command == "init" && seen["--revision"]) || len(positional) > 2 ||
		seen["--repository"] != seen["--strand"] {
		return o, store.ErrInvalidInput
	}
	if o.Refresh && o.Command != "update" {
		return o, store.ErrInvalidInput
	}
	if o.Command == "update" && (len(positional) != 0 || seen["--repository"] || seen["--strand"] || seen["--remote"] || seen["--revision"]) {
		return o, store.ErrInvalidInput
	}
	if len(positional) > 0 {
		if seen["--repository"] || seen["--remote"] {
			return o, store.ErrInvalidInput
		}
		remote, path, ok := strings.Cut(positional[0], ":")
		repo, strand, ok2 := strings.Cut(path, "/")
		if !ok || !ok2 || remote == "" || !wire.ValidLocatorLabel(repo) || !wire.ValidLocatorLabel(strand) {
			return o, store.ErrInvalidInput
		}
		o.Remote, o.Repository, o.Strand = remote, repo, strand
		if len(positional) == 2 {
			if seen["--workspace"] || positional[1] == "" {
				return o, store.ErrInvalidInput
			}
			o.Selection.Root = positional[1]
		}
	}
	if o.Command == "init" && o.Repository == "" && !seen["--repository"] {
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
	o.Implicit = o.Selection.Root == ""
	for _, component := range strings.Split(o.Selection.Root, "/") {
		if component == ".." {
			return o, store.ErrInvalidInput
		}
	}
	// Getwd may consult PWD. Verify the resulting absolute directory
	// through the protected no-symlink resolver before using it.
	if o.Implicit {
		o.Selection.Root = "."
	}
	root, err := filepath.Abs(o.Selection.Root)
	if err != nil || root == "/" || strings.ContainsRune(root, 0) {
		return o, store.ErrInvalidInput
	}
	o.Selection.Root = root
	return o, nil
}

const gitImportHint = "Review .gitignore rules and translate them into the root .dotignore. Add **/.git/ and **/.git on separate lines to exclude Git metadata. Run dot status before committing."

func checkoutStatus(err error) (string, int) {
	switch {
	case err == nil:
		return "OK", 0
	case errors.Is(err, store.ErrInvalidInput), errors.Is(err, workspace.ErrGitImport), errors.Is(err, workspace.ErrUnmanaged), errors.Is(err, workspace.ErrNotRepository):
		return "INVALID_INPUT", 2
	case errors.Is(err, store.ErrUnknown):
		return "UNKNOWN", 5
	case errors.Is(err, workspace.ErrNameConflict), errors.Is(err, workspace.ErrRestoreBaseConflict):
		return "CONFLICT", 4
	case errors.Is(err, wire.ErrInactivity), errors.Is(err, context.DeadlineExceeded):
		return "RETRYABLE", 8
	case errors.Is(err, history.ErrLimit), errors.Is(err, wire.ErrLogLimit):
		return "LIMIT_EXCEEDED", 8
	case errors.Is(err, history.ErrIntegrity), errors.Is(err, wire.ErrRemoteIntegrity), errors.Is(err, wire.ErrLogIntegrity):
		return "INTEGRITY_ERROR", 6
	case errors.Is(err, store.ErrUnavailable), errors.Is(err, os.ErrPermission), errors.Is(err, hostconfig.ErrConfig), errors.Is(err, wire.ErrRemoteDenied), errors.Is(err, wire.ErrLogDenied):
		return "DENIED_OR_UNAVAILABLE", 3
	default:
		// Do not leak paths, protected identifiers or remote stderr on
		// incomplete checkout. No accepting operation occurred.
		return "LOCAL_RECOVERY_REQUIRED", 7
	}
}

func writeCheckoutResult(w io.Writer, format string, r workspace.CheckoutResult, err error) int {
	return writeWorkspaceResult(w, "checkout", format, r, err)
}

func writeWorkspaceResult(w io.Writer, command, format string, r workspace.CheckoutResult, err error) int {
	status, code := checkoutStatus(err)
	if format == "human" {
		w = checkedHumanWriter{w}
		var e error
		if err == nil {
			display := map[string]string{"checkout": "Checked out", "update": "Updated", "restore": "Restored"}[command]
			if display == "" {
				display = "Workspace ready at"
			}
			if command == "update" && r.AlreadyUpToDate {
				_, e = fmt.Fprintln(w, "Already up to date.")
			} else {
				_, e = fmt.Fprintf(w, "%s revision %s (sequence %d, %d assets)\n", display, r.Revision, r.Sequence, r.Count)
			}
			if e == nil && r.GitRules {
				_, e = fmt.Fprintln(w, "GITIGNORE_NOT_APPLIED", gitImportHint)
			}
			if e == nil && r.Dirty != nil {
				state := "CLEAN"
				if *r.Dirty {
					state = "DIRTY"
				}
				if command != "update" || !r.AlreadyUpToDate || *r.Dirty || len(r.Expansion) != 0 {
					_, e = fmt.Fprintln(w, state)
				}
				for _, p := range r.Expansion {
					if e != nil {
						break
					}
					_, e = fmt.Fprintf(w, "IGNORE_EXPANSION %s\n", humanField(p))
				}
			}
		} else {
			reason, hint := localDiagnostic(err, status)
			if errors.Is(err, workspace.ErrRestoreBaseConflict) {
				reason = workspace.ErrRestoreBaseConflict.Error()
			}
			output := humanWriter{out: w}
			output.status(status, reason, hint)
			e = output.err
		}
		if e != nil {
			return 7
		}
		return code
	}
	envelope := map[string]any{"schema": "dot-cli/1", "command": command, "status": status}
	if errors.Is(err, workspace.ErrGitImport) {
		envelope["reason"], envelope["hint"] = workspace.ErrGitImport.Error(), gitImportHint
	}
	if r.GitRules {
		envelope["warning"] = "GITIGNORE_NOT_APPLIED"
	}
	if err == nil {
		envelope["scope"] = map[string]string{"repository_id": r.Repository, "strand_id": r.Strand}
		envelope["local_state"] = "READY"
		data := map[string]any{
			"workspace_uuid": r.Workspace, "revision_id": r.Revision, "sequence": strconv.FormatUint(r.Sequence, 10),
			"manifest_digest": r.Manifest, "authority_binding": r.Authority, "principal_id": r.Principal,
			"count": strconv.FormatUint(r.Count, 10),
		}
		if r.Dirty != nil {
			data["dirty"] = *r.Dirty
			data["ignore_expansion"] = r.Expansion
		}
		envelope["data"] = data
	}
	// Checkout is a bounded summary, not an unbounded manifest stream.
	if e := json.NewEncoder(w).Encode(envelope); e != nil {
		return 7
	}
	return code
}
