//go:build linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"time"

	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/hostconfig"
	"github.com/yintaitech/dot/internal/sshtransport"
	"github.com/yintaitech/dot/internal/store"
	"github.com/yintaitech/dot/internal/wire"
	"github.com/yintaitech/dot/internal/workspace"
)

type catalogOptions struct {
	Command, Remote, Format string
	Query                   wire.CatalogRequest
}

func parseCatalogArgs(args []string) (catalogOptions, error) {
	o := catalogOptions{Format: "human"}
	seen := map[string]bool{}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if o.Command == "" {
			switch a {
			case "strand", "admin":
				if i+1 >= len(args) {
					return o, store.ErrInvalidInput
				}
				i++
				o.Command = a + " " + args[i]
				o.Query.Operation = a + "_" + args[i]
				continue
			case "verify":
				o.Command, o.Query.Operation = a, a
				continue
			}
		}
		if seen[a] || i+1 >= len(args) || args[i+1] == "" {
			return o, store.ErrInvalidInput
		}
		seen[a] = true
		i++
		v := args[i]
		switch a {
		case "--remote":
			o.Remote = v
		case "--format":
			o.Format = v
		case "--repository":
			o.Query.RepositoryID = v
		case "--strand":
			o.Query.StrandID = v
		case "--name":
			o.Query.Name = v
		case "--principal":
			o.Query.PrincipalID = v
		case "--role":
			o.Query.Role = v
		default:
			return o, store.ErrInvalidInput
		}
	}
	if o.Format != "human" && o.Format != "json" && o.Format != "jsonl" {
		return o, store.ErrInvalidInput
	}
	q := o.Query
	q.AuthorityID, q.ActivationID = "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222"
	if wire.WriteCatalogRequest(io.Discard, q) != nil {
		return o, store.ErrInvalidInput
	}
	return o, nil
}

func catalogMutation(q wire.CatalogRequest) bool {
	return q.Operation == "strand_create" || q.Operation == "admin_grant" || q.Operation == "admin_revoke"
}

func catalogFailure(w io.Writer, o catalogOptions, err error, contacted bool) int {
	status, code := checkoutStatus(err)
	switch {
	case errors.Is(err, wire.ErrLogDenied), errors.Is(err, sshtransport.ErrAuthority):
		status, code = "DENIED_OR_UNAVAILABLE", 3
	case errors.Is(err, wire.ErrLogIntegrity):
		status, code = "INTEGRITY_ERROR", 6
	case errors.Is(err, wire.ErrLogLimit):
		status, code = "LIMIT_EXCEEDED", 8
	case contacted && catalogMutation(o.Query):
		// A lost completion is not a negative acknowledgment. Never
		// automatically repeat catalog creation or grant mutation.
		status, code = "INCOMPLETE", 5
	case errors.Is(err, wire.ErrProtocol):
		status, code = "INTEGRITY_ERROR", 6
	}
	if o.Format == "human" {
		fmt.Fprintln(w, status)
	} else {
		env := map[string]any{"schema": "dot-cli/1", "command": o.Command, "status": status}
		if o.Format == "jsonl" {
			env["type"] = "error"
		}
		json.NewEncoder(w).Encode(env)
	}
	return code
}

func writeCatalogOutput(w io.Writer, o catalogOptions, original string, r wire.CatalogResult) error {
	env := map[string]any{"schema": "dot-cli/1", "command": o.Command, "authority_binding": original,
		"item_count": strconv.Itoa(len(r.Strands) + len(r.Grants)), "scope": map[string]string{"repository_id": r.Query.RepositoryID, "strand_id": r.Query.StrandID}}
	if r.Pin != nil {
		env["revision_id"], env["sequence"] = r.Pin.RevisionID, r.Pin.Sequence
	}
	switch o.Format {
	case "json":
		env["status"], env["data"] = "OK", r
		raw, err := json.Marshal(env)
		if err != nil {
			return err
		}
		if len(raw)+1 > maxLogJSON {
			return history.ErrLimit
		}
		raw = append(raw, '\n')
		n, err := w.Write(raw)
		if err == nil && n != len(raw) {
			return io.ErrShortWrite
		}
		return err
	case "jsonl":
		env["type"] = "begin"
		enc := json.NewEncoder(w)
		if err := enc.Encode(env); err != nil {
			return err
		}
		for _, s := range r.Strands {
			if err := enc.Encode(map[string]any{"type": "item", "kind": "strand", "data": s}); err != nil {
				return err
			}
		}
		for _, g := range r.Grants {
			if err := enc.Encode(map[string]any{"type": "item", "kind": "grant", "data": g}); err != nil {
				return err
			}
		}
		env["type"], env["status"] = "complete", "OK"
		return enc.Encode(env)
	case "human":
		output := humanWriter{out: w}
		switch r.Query.Operation {
		case "admin_grant":
			output.line("Granted %s to %s in repository %s", r.Query.Role, r.Query.PrincipalID, r.Query.RepositoryID)
			return output.err
		case "admin_revoke":
			output.line("Revoked access for %s in repository %s", r.Query.PrincipalID, r.Query.RepositoryID)
			return output.err
		}
		last := ""
		if r.Repository != nil {
			output.line("Repository: %s (%s, %s)", humanField(r.Repository.Name), r.Repository.RepositoryID, r.Repository.Role)
			last = r.Repository.RepositoryID
		}
		for _, s := range r.Strands {
			if s.RepositoryID != last {
				output.line("Repository: %s (%s)", humanField(s.RepositoryName), s.RepositoryID)
				last = s.RepositoryID
			}
			output.line("  %s  %s  revision %s (sequence %s, %s)", humanField(s.Name), s.StrandID, s.RevisionID, s.Sequence, s.Role)
		}
		for _, g := range r.Grants {
			output.line("Principal: %s  %s  (%s)", g.PrincipalID, g.Role, g.Source)
		}
		if r.Pin != nil {
			output.line("Revision: %s (sequence %s)", r.Pin.RevisionID, r.Pin.Sequence)
		} else if len(r.Strands) == 0 && len(r.Grants) == 0 {
			if r.Query.Operation == "strand_list" || r.Query.Operation == "repository_catalog" {
				output.line("No Strands.")
			} else {
				output.line("No grants.")
			}
		}
		return output.err
	default:
		return store.ErrInvalidInput
	}
}

func runCatalog(args []string) int {
	o, err := parseCatalogArgs(args)
	if err != nil || o.Query.Operation == "strand_create" {
		if err == nil {
			err = store.ErrInvalidInput
		}
		return catalogFailure(os.Stdout, o, err, false)
	}
	var originalBound string
	if o.Query.Operation == "strand_list" && o.Query.RepositoryID == "" && o.Remote == "" {
		cwd, e := os.Getwd()
		if e != nil {
			return catalogFailure(os.Stdout, o, e, false)
		}
		c, _, e := workspace.LocalRepositoryConfig(context.Background(), cwd)
		if e != nil {
			return catalogFailure(os.Stdout, o, e, false)
		}
		o.Remote = c.Profile
		o.Query.RepositoryID = c.Repository
		o.Query.Operation = "repository_catalog"
		originalBound = c.Authority
	}
	p, stage, err := hostconfig.LoadCatalogClient(o.Remote)
	if err != nil {
		return catalogFailure(os.Stdout, o, err, false)
	}
	original, err := p.Binding()
	if originalBound != "" {
		if !p.AllowsOriginal(originalBound) {
			return catalogFailure(os.Stdout, o, sshtransport.ErrAuthority, false)
		}
		original = originalBound
	}
	if err != nil {
		return catalogFailure(os.Stdout, o, err, false)
	}
	o.Query.AuthorityID, o.Query.ActivationID = p.AuthorityID, p.ActivationID
	ctx, cancel := context.WithTimeout(context.Background(), 900*time.Second)
	defer cancel()
	r, err := sshtransport.RunCatalog(ctx, p, original, o.Query, stage)
	if err != nil {
		return catalogFailure(os.Stdout, o, err, true)
	}
	if err := writeCatalogOutput(os.Stdout, o, original, r); err != nil {
		return catalogFailure(os.Stdout, o, err, true)
	}
	return 0
}
