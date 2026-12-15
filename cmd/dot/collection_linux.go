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
	if !command || o.Format != "human" && o.Format != "json" && o.Format != "jsonl" && o.Format != "summary" {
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
		if len(r.Members) <= 1000 {
			for _, m := range r.Members {
				if _, e := fmt.Fprintf(w, "  %s %q %s %s\n", m.Path, m.Name, m.Revision, m.State); e != nil {
					return 7
				}
			}
		} else if _, e := fmt.Fprintln(w, "Use --format jsonl for the full member listing."); e != nil {
			return 7
		}

		return code
	}
	summary := map[string]any{"repository_id": r.Repository, "repository_name": r.Name, "member_count": len(r.Members), "updated": r.Updated, "skipped": r.Skipped, "batch_sessions": r.BatchSessions, "refresh_required": r.RefreshRequired}
	out := map[string]any{"schema": "dot-cli/1", "command": command, "status": status, "local_state": r.State, "data": summary}
	if format == "jsonl" {
		enc := json.NewEncoder(w)
		for i, m := range r.Members {
			if e := enc.Encode(map[string]any{"schema": "dot-cli/1", "command": command, "type": "member", "index": i, "data": m}); e != nil {
				return 7
			}
		}
		out["type"] = "complete"
		if err != nil {
			out["type"] = "error"
		}
		if e := enc.Encode(out); e != nil {
			return 7
		}
		return code
	}
	if format == "summary" {
		if e := json.NewEncoder(w).Encode(out); e != nil {
			return 7
		}
		return code
	}
	var staged bytes.Buffer
	out["data"] = r
	// Don't marshal a huge aggregate until its independently computed exact
	// size fits. The counted writer never retains member payloads.
	out["data"] = summary
	count := 0
	for _, m := range r.Members {
		b, e := json.Marshal(m)
		if e != nil {
			return 7
		}
		count += len(b) + 1
		if count > maxLogJSON {
			out["status"] = "LIMIT_EXCEEDED"
			out["operation_status"] = status
			if e := json.NewEncoder(w).Encode(out); e != nil {
				return 7
			}
			return 8
		}
	}
	out["data"] = r
	if e := json.NewEncoder(&staged).Encode(out); e != nil {
		return 7
	}
	if staged.Len() > maxLogJSON {
		out["data"] = summary
		out["status"] = "LIMIT_EXCEEDED"
		out["operation_status"] = status
		if e := json.NewEncoder(w).Encode(out); e != nil {
			return 7
		}
		return 8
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
