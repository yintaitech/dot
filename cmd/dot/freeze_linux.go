//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"time"

	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/hostconfig"
	"github.com/yintaitech/dot/internal/store"
	"github.com/yintaitech/dot/internal/workspace"
)

func writeFreeze(w io.Writer, format string, f workspace.FreezeResult, err error) int {
	if err != nil {
		return writeWorkspaceResult(w, "freeze", format, workspace.CheckoutResult{}, err)
	}
	if format == "human" {
		w = checkedHumanWriter{w}
		_, err := fmt.Fprintf(w, "Frozen %d changes for review.\nRequest: %s\nBase: %s (sequence %s)\nAsset digest: %s\n", len(f.Changes), f.RequestKey.Request, f.BaseRevision, f.BaseSequence, f.AssetDigest)
		if err != nil {
			return 7
		}
		for _, c := range f.Changes {
			if _, err := fmt.Fprintf(w, "%s %s\n", c.Operation, humanField(c.Path)); err != nil {
				return 7
			}
		}
		for _, p := range f.Expansion {
			if _, err := fmt.Fprintf(w, "IGNORE_EXPANSION %s\n", humanField(p)); err != nil {
				return 7
			}
		}
		if _, err := fmt.Fprintln(w, "Use the reviewed input digest, not the asset digest, with 'dot commit --expect' after binding the exact message and context. Plain commit rescans live files."); err != nil {
			return 7
		}
		return 0
	}
	var staged bytes.Buffer
	enc := json.NewEncoder(&staged)
	scope := map[string]string{"repository_id": f.RequestKey.Repository, "strand_id": f.RequestKey.Strand}
	env := map[string]any{"schema": "dot-cli/1", "command": "freeze", "scope": scope, "local_state": "READY"}
	if format == "json" {
		env["status"], env["data"] = "OK", f
		if err := enc.Encode(env); err != nil {
			return 7
		}
	} else {
		changes, assets := f.Changes, f.CandidateManifest
		f.Changes, f.CandidateManifest = nil, nil
		env["type"], env["data"] = "begin", f
		if err := enc.Encode(env); err != nil {
			return 7
		}
		for _, c := range changes {
			if err := enc.Encode(map[string]any{"type": "item", "kind": "change", "data": c}); err != nil {
				return 7
			}
		}
		for _, a := range assets {
			if err := enc.Encode(map[string]any{"type": "item", "kind": "candidate_asset", "data": a}); err != nil {
				return 7
			}
		}
		if err := enc.Encode(map[string]any{
			"type": "complete", "schema": "dot-cli/1", "command": "freeze", "status": "OK",
			"scope": scope, "authority_binding": f.AuthorityBinding, "request_key": f.RequestKey,
			"base_revision_id": f.BaseRevision, "base_sequence": f.BaseSequence,
			"base_manifest_digest": f.BaseManifestDigest, "asset_digest": f.AssetDigest, "validation_view": f.ValidationView,
			"item_count": strconv.Itoa(len(changes) + len(assets)), "change_count": strconv.Itoa(len(changes)),
			"candidate_count": f.CandidateCount,
		}); err != nil {
			return 7
		}
	}
	if staged.Len() > 32*1024*1024 {
		return writeWorkspaceResult(w, "freeze", format, workspace.CheckoutResult{}, history.ErrLimit)
	}
	if _, err := staged.WriteTo(w); err != nil {
		return 7
	}
	return 0
}

func runFreeze(args []string) int {
	o, err := parseObserveArgs(args)
	if err != nil || o.Command != "freeze" {
		return writeFreeze(os.Stdout, o.Format, workspace.FreezeResult{}, store.ErrInvalidInput)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 900*time.Second)
	defer cancel()
	f, err := hostconfig.FreezeLocalWorkspace(ctx, o.Path, o.Implicit)
	return writeFreeze(os.Stdout, o.Format, f, err)
}
