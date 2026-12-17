//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/hostconfig"
	"github.com/yintaitech/dot/internal/store"
	"github.com/yintaitech/dot/internal/workspace"
)

type observeOptions struct {
	Command  string
	Format   string
	Path     string
	Implicit bool
}

func parseObserveArgs(args []string) (observeOptions, error) {
	o := observeOptions{Format: "human", Implicit: true}
	seen := map[string]bool{}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if o.Command == "" && (a == "status" || a == "diff" || a == "freeze") {
			o.Command = a
			continue
		}
		if a != "--format" && a != "--workspace" || seen[a] || i+1 >= len(args) || args[i+1] == "" {
			return o, store.ErrInvalidInput
		}
		seen[a] = true
		i++
		if a == "--format" {
			o.Format = args[i]
		} else {
			o.Path, o.Implicit = args[i], false
		}
	}
	if o.Command == "" || o.Format != "human" && o.Format != "json" && o.Format != "jsonl" && !(o.Command == "status" && o.Format == "summary") {
		return o, store.ErrInvalidInput
	}
	for _, part := range strings.Split(o.Path, "/") {
		if part == ".." {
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

func writeObservation(w io.Writer, o observeOptions, data workspace.WorkspaceObservation, err error) int {
	if err != nil {
		return writeWorkspaceResult(w, o.Command, o.Format, workspace.CheckoutResult{}, err)
	}
	if o.Format == "human" {
		w = checkedHumanWriter{w}
		if o.Command == "diff" {
			if _, err := fmt.Fprintf(w, "Changes since %s (sequence %s)\n", data.Revision, data.Sequence); err != nil {
				return 7
			}
			if len(data.Changes) == 0 {
				if _, err := fmt.Fprintln(w, "No changes"); err != nil {
					return 7
				}
			}
		} else {
			state := "CLEAN"
			if data.Dirty {
				state = "DIRTY"
			}
			if _, err := fmt.Fprintf(w, "%s · %s (%d changes)\nBase: %s (sequence %s)\n", data.Phase, state, len(data.Changes), data.Revision, data.Sequence); err != nil {
				return 7
			}
			if data.PendingKey != nil {
				if _, err := fmt.Fprintf(w, "Request %s is pending. Run 'dot result --pending' to check it.\n", data.PendingKey.Request); err != nil {
					return 7
				}
			}
		}
		for _, c := range data.Changes {
			if _, err := fmt.Fprintf(w, "%s %s\n", c.Operation, humanField(c.Path)); err != nil {
				return 7
			}
			if o.Command != "diff" {
				continue
			}
			if c.Old != nil {
				if _, err := fmt.Fprintf(w, "  - %s bytes  sha256=%s  asset=%s  version=%s\n", c.Old.Content.Length, c.Old.Content.Digest, c.Old.Asset, c.Old.Version); err != nil {
					return 7
				}
			}
			if c.New != nil {
				if _, err := fmt.Fprintf(w, "  + %s bytes  sha256=%s\n", c.New.Length, c.New.Digest); err != nil {
					return 7
				}
			}
		}
		if data.GitRules {
			if _, err := fmt.Fprintln(w, "GITIGNORE_NOT_APPLIED  Only the root .dotignore controls exclusions. Review all additions."); err != nil {
				return 7
			}
		}
		for _, p := range data.Expansion {
			if _, err := fmt.Fprintf(w, "IGNORE_EXPANSION %s\n", humanField(p)); err != nil {
				return 7
			}
		}
		return 0
	}
	var staged bytes.Buffer
	enc := json.NewEncoder(&staged)
	scope := map[string]string{"repository_id": data.Repository, "strand_id": data.Strand}
	envelope := map[string]any{"schema": "dot-cli/1", "command": o.Command, "scope": scope, "local_state": data.Phase}
	if o.Format == "json" {
		envelope["status"] = "OK"
		envelope["data"] = data
		if err := enc.Encode(envelope); err != nil {
			return 7
		}
	} else {
		changes := data.Changes
		data.Changes = nil
		envelope["type"], envelope["data"] = "begin", data
		if err := enc.Encode(envelope); err != nil {
			return 7
		}
		for _, c := range changes {
			if err := enc.Encode(map[string]any{"type": "item", "data": c}); err != nil {
				return 7
			}
		}
		if err := enc.Encode(map[string]any{
			"type": "complete", "schema": "dot-cli/1", "command": o.Command, "status": "OK",
			"scope": scope, "revision_id": data.Revision, "item_count": strconv.Itoa(len(changes)),
		}); err != nil {
			return 7
		}
	}
	if staged.Len() > 32*1024*1024 {
		return writeWorkspaceResult(w, o.Command, o.Format, workspace.CheckoutResult{}, history.ErrLimit)
	}
	if _, err := staged.WriteTo(w); err != nil {
		return 7
	}
	return 0
}

func runObserve(args []string) int {
	o, err := parseObserveArgs(args)
	if o.Command == "" {
		o.Command = "status"
	}
	if err != nil || (o.Command != "status" && o.Command != "diff") {
		return writeObservation(os.Stdout, o, workspace.WorkspaceObservation{}, store.ErrInvalidInput)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 900*time.Second)
	defer cancel()
	if o.Command == "status" {
		root, e := workspace.FindLocalRepo(o.Path)
		if e == nil && root == o.Path {
			cfg, x := workspace.InspectLocalRepository(ctx, root)
			if x != nil {
				return localFormat(os.Stdout, "status", o.Format, "", map[string]string{"instance_id": cfg.Instance, "local_state": "INIT_PUBLICATION_UNCERTAIN"}, x, false)
			}
			count := 0
			members := []workspace.LocalOverviewMember{}
			totalBytes := 0
			enc := json.NewEncoder(os.Stdout)
			e = workspace.LocalOverview(ctx, root, func(m workspace.LocalOverviewMember) error {
				count++
				if o.Format == "summary" {
					return nil
				}
				if o.Format == "json" {
					raw, e := json.Marshal(m)
					if e != nil {
						return e
					}
					totalBytes += len(raw) + 1
					if totalBytes > maxLogJSON-512 {
						return history.ErrLimit
					}
					members = append(members, m)
					return nil
				}
				if o.Format == "human" {
					_, e := fmt.Fprintf(checkedHumanWriter{os.Stdout}, "%s  %s\n", humanField(m.Name), m.Phase)
					return e
				}
				return enc.Encode(map[string]any{"schema": "dot-cli/1", "type": "member", "data": m})
			})
			if e != nil {
				return writeObservation(os.Stdout, o, workspace.WorkspaceObservation{}, e)
			}
			if o.Format == "human" {
				_, e = fmt.Fprintf(checkedHumanWriter{os.Stdout}, "Repository ready (%d local Strands)\n", count)
			} else if o.Format == "json" {
				e = enc.Encode(map[string]any{"schema": "dot-cli/1", "command": "status", "status": "OK", "local_state": "READY", "member_count": count, "data": members})
			} else {
				e = enc.Encode(map[string]any{"schema": "dot-cli/1", "type": "complete", "status": "OK", "local_state": "READY", "member_count": count})
			}
			if e != nil {
				return 7
			}
			return 0
		}
	}

	data, err := hostconfig.ObserveLocalWorkspace(ctx, o.Path, o.Implicit)
	return writeObservation(os.Stdout, o, data, err)
}
