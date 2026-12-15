//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/hostconfig"
	"github.com/yintaitech/dot/internal/sshtransport"
	"github.com/yintaitech/dot/internal/store"
	"github.com/yintaitech/dot/internal/wire"
	"github.com/yintaitech/dot/internal/workspace"
)

type cloneOptions struct{ Profile, Repository, Name, Root, Format string }

func parseCloneArgs(args []string) (cloneOptions, error) {
	o := cloneOptions{Format: "human"}
	seen := map[string]bool{}
	var pos []string
	command := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !command && a == "clone" {
			command = true
			continue
		}
		if command && !strings.HasPrefix(a, "-") {
			pos = append(pos, a)
			continue
		}
		if seen[a] || i+1 == len(args) || args[i+1] == "" {
			return o, store.ErrInvalidInput
		}
		seen[a] = true
		i++
		v := args[i]
		switch a {
		case "--format":
			o.Format = v
		case "--workspace":
			o.Root = v
		case "--remote":
			o.Profile = v
		case "--repository":
			o.Repository = v
		default:
			return o, store.ErrInvalidInput
		}
	}
	if !command || o.Format != "human" && o.Format != "json" && o.Format != "jsonl" {
		return o, store.ErrInvalidInput
	}
	if o.Repository != "" {
		id, e := history.ParseUUID(o.Repository)
		if e != nil || id[6]>>4 != 4 || id[8]>>6 != 2 || len(pos) > 1 {
			return o, store.ErrInvalidInput
		}
	} else {
		if len(pos) == 0 || o.Profile != "" {
			return o, store.ErrInvalidInput
		}
		profile, name, ok := strings.Cut(pos[0], ":")
		if !ok || profile == "" || !wire.ValidLocatorLabel(name) {
			return o, store.ErrInvalidInput
		}
		o.Profile = profile
		o.Name = name
		pos = pos[1:]
	}
	if len(pos) > 1 || len(pos) == 1 && o.Root != "" {
		return o, store.ErrInvalidInput
	}
	if len(pos) == 1 {
		o.Root = pos[0]
	}
	if o.Root == "" {
		return o, store.ErrInvalidInput
	}
	for _, part := range strings.Split(o.Root, "/") {
		if part == ".." {
			return o, store.ErrInvalidInput
		}
	}
	var err error
	o.Root, err = filepath.Abs(o.Root)
	if err != nil || o.Root == "/" {
		return o, store.ErrInvalidInput
	}
	return o, nil
}
func writeCollectionResult(w io.Writer, command, format string, r workspace.CollectionResult, err error) int {
	status, code := checkoutStatus(err)
	switch {
	case errors.Is(err, wire.ErrLogDenied), errors.Is(err, sshtransport.ErrAuthority):
		status, code = "DENIED_OR_UNAVAILABLE", 3
	case errors.Is(err, wire.ErrLogIntegrity), errors.Is(err, wire.ErrProtocol):
		status, code = "INTEGRITY_ERROR", 6
	case errors.Is(err, wire.ErrLogLimit):
		status, code = "LIMIT_EXCEEDED", 8
	}
	if r.State == "" {
		r.State = "INCOMPLETE"
	}
	if format == "human" {
		if _, e := fmt.Fprintf(w, "%s %s %s (%d Strands, %d transferred, %d unchanged)\n", status, r.State, r.Repository, len(r.Members), r.Updated, r.Skipped); e != nil {
			return 7
		}
		for _, m := range r.Members {
			if _, e := fmt.Fprintf(w, "  %s %q %s %s\n", m.Path, m.Name, m.Revision, m.State); e != nil {
				return 7
			}
		}
		return code
	}
	var staged bytes.Buffer
	enc := json.NewEncoder(&staged)
	out := map[string]any{"schema": "dot-cli/1", "command": command, "status": status, "local_state": r.State, "data": r}
	if format == "jsonl" {
		out["type"] = "complete"
		if err != nil {
			out["type"] = "error"
		}
	}
	if e := enc.Encode(out); e != nil {
		return 7
	}
	if staged.Len() > maxLogJSON {
		return writeWorkspaceResult(w, command, format, workspace.CheckoutResult{}, history.ErrLimit)
	}
	if _, e := staged.WriteTo(w); e != nil {
		return 7
	}
	return code
}
func runClone(args []string) int {
	o, e := parseCloneArgs(args)
	if e != nil {
		return writeCollectionResult(os.Stdout, "clone", o.Format, workspace.CollectionResult{}, e)
	}
	h, e := hostconfig.LoadCheckoutClient(o.Profile, o.Root)
	if e != nil {
		return writeCollectionResult(os.Stdout, "clone", o.Format, workspace.CollectionResult{}, e)
	}
	// Each remote exchange retains its existing bounded deadline; the
	// collection may contain many independent Strand exchanges.
	r, e := workspace.SyncCollection(context.Background(), h, o.Root, o.Repository, o.Name, true)
	return writeCollectionResult(os.Stdout, "clone", o.Format, r, e)
}
func runCollectionUpdate(o checkoutOptions, profile string) int {
	h, e := hostconfig.LoadCheckoutClient(profile, o.Selection.Root)
	if e != nil {
		return writeCollectionResult(os.Stdout, "update", o.Format, workspace.CollectionResult{}, e)
	}
	r, e := workspace.SyncCollection(context.Background(), h, o.Selection.Root, "", "", false, o.Refresh)
	return writeCollectionResult(os.Stdout, "update", o.Format, r, e)
}
