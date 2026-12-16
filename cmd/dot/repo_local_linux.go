//go:build linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/hostconfig"
	"github.com/yintaitech/dot/internal/store"
	"github.com/yintaitech/dot/internal/wire"
	"github.com/yintaitech/dot/internal/workspace"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// positionalDirectory translates exactly one directory into the already
// typed individual command parser; never scans argument values as commands.
func positionalDirectory(args []string) ([]string, error) {
	out := []string{}
	command := ""
	target := false
	workspaceFlag := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if valueOption(a) {
			if i+1 >= len(args) {
				return nil, store.ErrInvalidInput
			}
			if a == "--workspace" {
				if target || workspaceFlag {
					return nil, store.ErrInvalidInput
				}
				workspaceFlag = true
			}
			out = append(out, a, args[i+1])
			i++
			continue
		}
		if command == "" {
			command = a
			out = append(out, a)
			continue
		}
		if a == "--pending" {
			out = append(out, a)
			continue
		}
		if a == "--" {
			if i+2 != len(args) || target || workspaceFlag {
				return nil, store.ErrInvalidInput
			}
			target = true
			out = append(out, "--workspace", args[i+1])
			break
		}
		if strings.HasPrefix(a, "-") {
			return nil, store.ErrInvalidInput
		}
		if target || workspaceFlag {
			return nil, store.ErrInvalidInput
		}
		target = true
		out = append(out, "--workspace", a)
	}
	return out, nil
}
func localFormat(out io.Writer, command, format string, data any, e error, already bool) int {
	status, code := checkoutStatus(e)
	if already && e == nil {
		status = "ALREADY_MANAGED"
	}
	if errors.Is(e, workspace.ErrNameConflict) {
		status, code = "CONFLICT", 4
	}
	if errors.Is(e, store.ErrUnknown) {
		status, code = "UNKNOWN", 5
	}
	if errors.Is(e, workspace.ErrUnmanaged) || errors.Is(e, workspace.ErrNotRepository) {
		status, code = "INVALID_INPUT", 2
	}
	if format == "human" {
		if _, w := fmt.Fprintln(out, status); w != nil {
			return 7
		}
		if e == nil {
			if _, w := fmt.Fprintln(out, data); w != nil {
				return 7
			}
		} else if _, w := fmt.Fprintln(out, status); w != nil {
			return 7
		}
		return code
	}
	o := map[string]any{"schema": "dot-cli/1", "command": command, "status": status, "data": data}
	if r, ok := data.(workspace.CheckoutResult); ok {
		delete(o, "data")
		if e == nil {
			o["scope"] = map[string]string{"repository_id": r.Repository, "strand_id": r.Strand}
			o["local_state"] = "READY"
			o["data"] = map[string]any{"workspace_uuid": r.Workspace, "revision_id": r.Revision, "sequence": strconv.FormatUint(r.Sequence, 10), "manifest_digest": r.Manifest, "authority_binding": r.Authority, "principal_id": r.Principal, "count": strconv.FormatUint(r.Count, 10)}
			if r.GitRules {
				o["warning"] = "GITIGNORE_NOT_APPLIED"
			}
		}
	}
	if e != nil {
		// Output stable reasons; do not expose paths or raw OS/SQL errors.
		o["reason"] = status
		switch {
		case errors.Is(e, workspace.ErrGitImport):
			o["reason"], o["hint"] = workspace.ErrGitImport.Error(), gitImportHint
		case errors.Is(e, workspace.ErrNameConflict):
			o["reason"] = workspace.ErrNameConflict.Error()
		case errors.Is(e, workspace.ErrUnmanaged):
			o["reason"] = workspace.ErrUnmanaged.Error()
		case errors.Is(e, workspace.ErrAddIncomplete):
			o["reason"] = workspace.ErrAddIncomplete.Error()
		case errors.Is(e, workspace.ErrPublication):
			o["reason"] = workspace.ErrPublication.Error()
		case errors.Is(e, wire.ErrCommitBindingMismatch):
			o["reason"] = wire.ErrCommitBindingMismatch.Error()
		case errors.Is(e, wire.ErrRemoteDenied):
			o["reason"] = wire.ErrRemoteDenied.Error()
		case errors.Is(e, wire.ErrRemoteIntegrity):
			o["reason"] = wire.ErrRemoteIntegrity.Error()

		}
	}

	if format == "jsonl" {
		o["type"] = "complete"
		if e != nil {
			o["type"] = "error"
		}
	}
	if json.NewEncoder(out).Encode(o) != nil {
		return 7
	}
	return code
}
func absoluteLocal(p string) (string, error) {
	for _, part := range strings.Split(p, "/") {
		if part == ".." {
			return "", store.ErrInvalidInput
		}
	}
	if p == "" {
		p = "."
	}
	return filepath.Abs(p)
}

// Repository URLs select an already trusted SSH endpoint. A URL never
// establishes trust in an unconfigured host or chooses a credential.
func validRepoName(s string) bool { _, _, ok := history.SplitRepositoryName(s); return ok }

func repositoryAddress(address string) (string, string, error) {
	endpoint, path, ok := strings.Cut(address, ":")
	user, host, hasUser := strings.Cut(endpoint, "@")
	name, suffix := strings.CutSuffix(path, ".dot")
	if !ok || !hasUser || user == "" || host == "" ||
		strings.ContainsAny(endpoint, "/\\ \t\r\n") || strings.ContainsAny(host, "@:") ||
		!suffix || !validRepoName(name) {
		return "", "", store.ErrInvalidInput
	}
	return endpoint, name, nil
}

func runRepoLifecycle(args []string) int {
	command, format, remote, repo, revision, confirm, explicit := "", "human", "", "", "", "", ""
	positional := []string{}
	seen := map[string]bool{}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if command == "" && (a == "clone" || a == "init" || a == "add" || a == "checkout" || a == "update") {
			command = a
			continue
		}
		if strings.HasPrefix(a, "-") {
			if seen[a] || i+1 >= len(args) {
				return writeInvalidArgs(args)
			}
			seen[a] = true
			i++
			v := args[i]
			if v == "" {
				return writeInvalidArgs(args)
			}
			switch a {
			case "--format":
				format = v
			case "--remote":
				remote = v
			case "--repository":
				repo = v
			case "--revision":
				revision = v
			case "--confirm-instance":
				confirm = v
			case "--workspace":
				explicit = v
			default:
				return writeInvalidArgs(args)
			}
		} else {
			positional = append(positional, a)
		}
	}
	if (format != "human" && format != "json" && format != "jsonl" && format != "summary") || command == "" {
		return writeInvalidArgs(args)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 900*time.Second)
	defer cancel()
	fail := func(e error) int { return localFormat(os.Stdout, command, format, nil, e, false) }
	if command == "init" || command == "clone" {
		if revision != "" || len(positional) > 2 {
			return writeInvalidArgs(args)
		}
		if remote != "" || repo != "" || len(positional) == 0 {
			return writeInvalidArgs(args)
		}
		remote, label, addressErr := repositoryAddress(positional[0])
		if addressErr != nil {
			return fail(addressErr)
		}
		target := ""
		positional = positional[1:]

		if explicit != "" && len(positional) != 0 {
			return writeInvalidArgs(args)
		}
		if len(positional) == 1 {
			target = positional[0]
		} else if explicit != "" {
			target = explicit
		} else if command == "init" {
			target = "."
		} else if _, name, ok := history.SplitRepositoryName(label); ok {
			target = name
		} else {
			return writeInvalidArgs(args)
		}
		target, e := absoluteLocal(target)
		if e != nil {
			return fail(e)
		}
		profile, alias, stage, e := hostconfig.LoadRepoProfile(remote)
		if e != nil {
			return fail(e)
		}
		v, e := workspace.InitializeLocal(ctx, profile, alias, stage, repo, label, target, command, confirm)
		return localFormat(os.Stdout, command, format, v, e, false)
	}
	if remote != "" || repo != "" || confirm != "" || (command == "update" || command == "add") && revision != "" || len(positional) > 1 || explicit != "" && len(positional) != 0 {
		return writeInvalidArgs(args)
	}
	target := explicit
	if len(positional) == 1 {
		target = positional[0]
	}
	implicit := target == ""
	if command == "add" && implicit {
		return writeInvalidArgs(args)
	}
	path, e := absoluteLocal(target)
	if e != nil {
		return fail(e)
	}
	// Scope must come from the current repository; explicit target is same
	// repository and exact first-level root, not another project.
	cwd, e := os.Getwd()
	if e != nil {
		return fail(e)
	}
	c, root, e := workspace.LocalRepositoryConfig(ctx, cwd)
	if e != nil {
		return fail(e)
	}
	name := filepath.Base(path)
	if implicit {
		q, _, _, e := workspace.LocateLocalWorkspace(ctx, path, true)
		if e != nil {
			return fail(e)
		}
		name = filepath.Base(q.Root)
	} else if filepath.Dir(path) != root || !history.ValidStrandName(name) {
		return fail(store.ErrInvalidInput)
	}
	if command == "add" {
		// Repeat of an existing valid binding is local-only (including when
		// remote credentials have disappeared/revoked).
		h := workspace.CheckoutHost{RegistryPath: filepath.Join(root, ".dot")}
		if _, _, _, e := workspace.LocateLocalWorkspace(ctx, path, false); e == nil {
			v, already, e := workspace.LocalAdd(ctx, h, name)
			return localFormat(os.Stdout, command, format, v, e, already)
		}
	}
	h, e := hostconfig.RepoCheckoutHost(c, root)
	if e != nil {
		return fail(e)
	}
	if command == "add" {
		v, already, e := workspace.LocalAdd(ctx, h, name)
		return localFormat(os.Stdout, command, format, v, e, already)
	}
	if command != "checkout" && command != "update" {
		return writeInvalidArgs(args)
	}
	v, e := workspace.LocalCheckout(ctx, h, name, revision, command == "update")
	return writeWorkspaceResult(os.Stdout, command, format, v, e)
}
