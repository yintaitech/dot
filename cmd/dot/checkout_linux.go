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
	"time"

	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/hostconfig"
	"github.com/yintaitech/dot/internal/sshtransport"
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
	case errors.Is(err, workspace.ErrNameConflict):
		return "CONFLICT", 4
	case errors.Is(err, wire.ErrInactivity), errors.Is(err, context.DeadlineExceeded):
		return "RETRYABLE", 8
	case errors.Is(err, history.ErrLimit), errors.Is(err, wire.ErrLogLimit):
		return "LIMIT_EXCEEDED", 8
	case errors.Is(err, history.ErrIntegrity), errors.Is(err, wire.ErrRemoteIntegrity), errors.Is(err, wire.ErrLogIntegrity):
		return "INTEGRITY_ERROR", 6
	case errors.Is(err, store.ErrUnavailable), errors.Is(err, hostconfig.ErrConfig), errors.Is(err, wire.ErrRemoteDenied), errors.Is(err, wire.ErrLogDenied):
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
		var e error
		if err == nil {
			_, e = fmt.Fprintf(w, "OK %s %s sequence %d (%d assets)\n", command, r.Revision, r.Sequence, r.Count)
			if e == nil && r.GitRules {
				_, e = fmt.Fprintln(w, "GITIGNORE_NOT_APPLIED", gitImportHint)
			}
			if e == nil && r.Dirty != nil {
				state := "CLEAN"
				if *r.Dirty {
					state = "DIRTY"
				}
				_, e = fmt.Fprintln(w, state)
				for _, p := range r.Expansion {
					if e != nil {
						break
					}
					_, e = fmt.Fprintf(w, "IGNORE_EXPANSION %s\n", p)
				}
			}
		} else if errors.Is(err, workspace.ErrGitImport) {
			_, e = fmt.Fprintln(w, status, workspace.ErrGitImport, gitImportHint)
		} else {
			_, e = fmt.Fprintln(w, status)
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

func runCheckout(args []string) int {
	o, err := parseCheckoutArgs(args)
	command := o.Command
	if command == "" {
		command = "checkout"
	}
	fail := func(err error) int {
		return writeWorkspaceResult(os.Stdout, command, o.Format, workspace.CheckoutResult{}, err)
	}
	if err != nil {
		return fail(err)
	}
	if o.Command == "update" {
		profile, found, e := hostconfig.LocalCollectionProfile(o.Selection.Root)
		if e != nil {
			return fail(e)
		}
		if found {
			return runCollectionUpdate(o, profile)
		}
		if o.Refresh || o.Format == "summary" {
			return fail(store.ErrInvalidInput)
		}
	}
	if o.Command == "update" || o.Command == "checkout" && (o.Implicit || o.Selection.Repository == "" && o.Repository == "") {
		selection, profile, found, err := hostconfig.LocateRegisteredWorkspace(o.Selection.Root, o.Implicit)
		if err != nil {
			return fail(err)
		}
		if o.Command == "update" && !found {
			return fail(workspace.ErrUnsafe)
		}
		if found {
			o.Selection.Root = selection.Root
			if o.Repository == "" && o.Selection.Repository == "" {
				o.Selection.Repository, o.Selection.Strand = selection.Repository, selection.Strand
			}
			if o.Remote == "" {
				o.Remote = profile
			}
		}
	}
	if o.Selection.Repository == "" && o.Repository == "" {
		return fail(store.ErrInvalidInput)
	}
	h, err := hostconfig.LoadCheckoutClient(o.Remote, o.Selection.Root)
	if err != nil {
		return fail(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 900*time.Second)
	defer cancel()
	if o.Repository != "" {
		q := wire.ScopeRequest{AuthorityID: h.Profile.AuthorityID, ActivationID: h.Profile.ActivationID, Repository: o.Repository, Strand: o.Strand}
		s, err := sshtransport.ResolveScope(ctx, h.Profile, q, h.StageDir)
		if err != nil {
			return fail(store.ErrUnavailable)
		}
		o.Selection.Repository, o.Selection.Strand = s.RepositoryID, s.StrandID
	}
	var r workspace.CheckoutResult
	if o.Command == "init" {
		r, err = workspace.InitExisting(ctx, h, o.Selection)
	} else if o.Command == "update" {
		r, err = workspace.UpdateExisting(ctx, h, o.Selection)
	} else {
		r, err = workspace.CheckoutInitial(ctx, h, o.Selection)
	}
	return writeWorkspaceResult(os.Stdout, command, o.Format, r, err)
}
