//go:build linux

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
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
	"golang.org/x/sys/unix"
)

type detailOptions struct {
	Format, Remote, Output, Path string
	Implicit                     bool
	Query                        wire.DetailRequest
}

func parseDetailArgs(args []string) (detailOptions, error) {
	o := detailOptions{Format: "human", Path: ".", Implicit: true}
	seen := map[string]bool{}
	first, second := "", ""
	for i := 0; i < len(args); i++ {
		a := args[i]
		if o.Query.Operation == "" && (a == "show" || a == "diff") {
			o.Query.Operation = a
			continue
		}
		if seen[a] || i+1 >= len(args) || args[i+1] == "" {
			return o, store.ErrInvalidInput
		}
		seen[a] = true
		i++
		v := args[i]
		switch a {
		case "--format":
			o.Format = v
		case "--remote":
			o.Remote = v
		case "--workspace":
			o.Path, o.Implicit = v, false
		case "--repository":
			o.Query.RepositoryID = v
		case "--strand":
			o.Query.StrandID = v
		case "--revision", "--asset-version", "--asset", "--transaction", "--from", "--from-version":
			if first != "" {
				return o, store.ErrInvalidInput
			}
			first, o.Query.First = a, v
		case "--to", "--to-version":
			if second != "" {
				return o, store.ErrInvalidInput
			}
			second, o.Query.Second = a, v
		case "--path":
			o.Query.Path = v
		case "--output":
			o.Output, o.Query.Raw = v, true
		default:
			return o, store.ErrInvalidInput
		}
	}
	if o.Format != "human" && o.Format != "json" && o.Format != "jsonl" || o.Query.Raw && seen["--format"] {
		return o, store.ErrInvalidInput
	}
	if o.Query.Operation == "show" && second == "" {
		switch first {
		case "--revision":
			o.Query.Mode = "revision"
		case "--asset-version":
			o.Query.Mode = "version"
		case "--asset":
			o.Query.Mode = "asset"
		case "--transaction":
			o.Query.Mode = "transaction"
		}
	} else if o.Query.Operation == "diff" {
		switch {
		case first == "--from" && second == "--to":
			o.Query.Mode = "revision"
		case first == "--from-version" && second == "--to-version":
			o.Query.Mode = "version"
		}
	}
	if seen["--repository"] != seen["--strand"] || seen["--repository"] && !o.Implicit {
		return o, store.ErrInvalidInput
	}
	if err := resolveHistoryPath(&o.Path, o.Query.RepositoryID, o.Query.StrandID); err != nil {
		return o, err
	}
	// Validate selectors before looking up the workspace or contacting SSH.
	if !o.Query.ValidSelectors() {
		return o, store.ErrInvalidInput
	}
	if o.Output != "" && o.Output != "-" {
		for _, part := range strings.Split(o.Output, "/") {
			if part == ".." {
				return o, store.ErrInvalidInput
			}
		}
		p, err := filepath.Abs(o.Output)
		if err != nil || p == "/" || strings.ContainsRune(p, 0) {
			return o, store.ErrInvalidInput
		}
		o.Output = p
	}
	return o, nil
}

func historicalDiffArgs(args []string) bool {
	return hasOption(args, "--repository", "--strand", "--from", "--to", "--from-version", "--to-version")
}

func detailFailure(w io.Writer, o detailOptions, err error) int {
	status, code := checkoutStatus(err)
	switch {
	case errors.Is(err, sshtransport.ErrAuthority), errors.Is(err, wire.ErrLogDenied):
		status, code = "DENIED_OR_UNAVAILABLE", 3
	case errors.Is(err, wire.ErrLogIntegrity), errors.Is(err, wire.ErrProtocol):
		status, code = "INTEGRITY_ERROR", 6
	case errors.Is(err, wire.ErrLogLimit):
		status, code = "LIMIT_EXCEEDED", 8
	}
	if o.Query.Raw || o.Format == "human" {
		if _, x := fmt.Fprintln(checkedHumanWriter{w}, status); x != nil {
			return 7
		}
	} else {
		env := map[string]any{"schema": "dot-cli/1", "command": o.Query.Operation, "status": status}
		if o.Format == "jsonl" {
			env["type"] = "error"
		}
		json.NewEncoder(w).Encode(env)
	}
	return code
}

// Publish verified bytes via a same-directory exclusive temporary file,
// fsync and atomic rename. Anchor the parent without symlink traversal.
// Never follow a destination symlink or replace a nonordinary entry.
func publishDetailFile(path string, data []byte) error {
	parent, name := filepath.Dir(path), filepath.Base(path)
	fd, err := unix.Openat2(unix.AT_FDCWD, parent, &unix.OpenHow{
		Flags:   unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC,
		Resolve: unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS,
	})
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil || st.Uid != uint32(os.Geteuid()) || st.Mode&0022 != 0 {
		return store.ErrInvalidInput
	}
	err = unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW)
	if err != nil && !errors.Is(err, unix.ENOENT) {
		return err
	}
	if err == nil && (st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || st.Uid != uint32(os.Geteuid())) {
		return store.ErrInvalidInput
	}
	var key [16]byte
	if _, err := rand.Read(key[:]); err != nil {
		return err
	}
	tmp := ".dot-export-" + hex.EncodeToString(key[:])
	out, err := unix.Openat(fd, tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return err
	}
	defer unix.Unlinkat(fd, tmp, 0)
	f := os.NewFile(uintptr(out), tmp)
	n, err := f.Write(data)
	if err == nil && n != len(data) {
		err = io.ErrShortWrite
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := unix.Renameat(fd, tmp, fd, name); err != nil {
		return err
	}
	return unix.Fsync(fd)
}

func writeDetailOutput(w io.Writer, o detailOptions, original string, d sshtransport.DetailData) error {
	r := d.Result
	if o.Query.Raw {
		if o.Output != "-" {
			return publishDetailFile(o.Output, d.Bytes)
		}
		n, err := w.Write(d.Bytes)
		if err == nil && n != len(d.Bytes) {
			err = io.ErrShortWrite
		}
		return err
	}
	count := len(r.Manifest) + len(r.Versions) + len(r.Changes)
	scope := map[string]string{"repository_id": r.Query.RepositoryID, "strand_id": r.Query.StrandID}
	env := map[string]any{"schema": "dot-cli/1", "command": r.Query.Operation, "scope": scope,
		"authority_binding": original, "revision_id": r.Pin, "sequence": r.PinSequence, "item_count": strconv.Itoa(count)}
	if o.Format == "json" {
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
			err = io.ErrShortWrite
		}
		return err
	}
	if o.Format == "human" {
		w = checkedHumanWriter{w}
		if _, err := fmt.Fprintf(w, "%s at %s (sequence %s)\n", r.Query.Operation, r.Pin, r.PinSequence); err != nil {
			return err
		}
		if r.Revision != nil && r.Revision.Message != nil {
			if _, err := fmt.Fprintln(w, "Message:", strconv.Quote(*r.Revision.Message)); err != nil {
				return err
			}
			if r.Revision.Context != nil {
				if _, err := fmt.Fprintln(w, "Context:", strconv.Quote(*r.Revision.Context)); err != nil {
					return err
				}
			}
		}
		if r.Operation != "" {
			if _, err := fmt.Fprintln(w, r.Operation); err != nil {
				return err
			}
		}
		for _, e := range r.Manifest {
			if _, err := fmt.Fprintf(w, "%s %s %s %s\n", humanField(e.Path), e.Asset, e.Version, e.Content.Digest); err != nil {
				return err
			}
		}
		for _, e := range r.Versions {
			if _, err := fmt.Fprintf(w, "%s %s %s %s %s\n", e.Sequence, e.Kind, humanField(e.Path), e.Asset, e.Version); err != nil {
				return err
			}
		}
		for _, e := range r.Changes {
			if _, err := fmt.Fprintf(w, "%s %s\n", e.Operation, humanField(e.Path)); err != nil {
				return err
			}
		}
		return nil
	}
	if o.Format != "jsonl" {
		return store.ErrInvalidInput
	}
	enc := json.NewEncoder(w)
	header := r
	header.Manifest, header.Versions, header.Changes = nil, nil, nil
	env["type"], env["data"] = "begin", header
	if err := enc.Encode(env); err != nil {
		return err
	}
	for _, e := range r.Manifest {
		if err := enc.Encode(map[string]any{"type": "item", "kind": "manifest", "data": e}); err != nil {
			return err
		}
	}
	for _, e := range r.Versions {
		if err := enc.Encode(map[string]any{"type": "item", "kind": "version", "data": e}); err != nil {
			return err
		}
	}
	for _, e := range r.Changes {
		if err := enc.Encode(map[string]any{"type": "item", "kind": "change", "data": e}); err != nil {
			return err
		}
	}
	delete(env, "data")
	env["type"], env["status"] = "complete", "OK"
	return enc.Encode(env)
}

func runDetail(args []string) int {
	o, err := parseDetailArgs(args)
	failure := func(err error) int {
		w := os.Stdout
		if o.Query.Raw {
			w = os.Stderr
		}
		return detailFailure(w, o, err)
	}
	if err != nil {
		return failure(err)
	}
	p, stage, original, repository, strand, err := hostconfig.LoadHistoryClient(o.Path, o.Remote, o.Implicit, o.Query.RepositoryID, o.Query.StrandID)
	if err != nil {
		return failure(err)
	}
	if o.Query.Raw && o.Output != "-" {
		if err := hostconfig.CheckExportPath(o.Output, p.IdentityFile); err != nil {
			return failure(err)
		}
	}
	o.Query.RepositoryID, o.Query.StrandID = repository, strand
	o.Query.AuthorityID, o.Query.ActivationID = p.AuthorityID, p.ActivationID
	ctx, cancel := context.WithTimeout(context.Background(), 900*time.Second)
	defer cancel()
	d, err := sshtransport.RunDetail(ctx, p, original, o.Query, stage)
	if err != nil {
		return failure(err)
	}
	if err := writeDetailOutput(os.Stdout, o, original, d); err != nil {
		return failure(err)
	}
	return 0
}
