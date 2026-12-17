//go:build linux

package main

import (
	"bufio"
	"bytes"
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
)

type logOptions struct {
	Format, Remote, Path string
	Implicit             bool
	Query                wire.LogRequest
}

func parseLogArgs(args []string) (logOptions, error) {
	o := logOptions{Format: "human", Implicit: true, Path: "."}
	seen := map[string]bool{}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "log" && !seen[a] {
			seen[a] = true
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
		case "--revision":
			o.Query.RevisionID = v
		case "--limit":
			for _, c := range v {
				if c < '0' || c > '9' {
					return o, store.ErrInvalidInput
				}
			}
			digits := strings.TrimLeft(v, "0")
			if digits == "" {
				return o, store.ErrInvalidInput
			}
			if len(digits) > 6 || len(digits) == 6 && digits > "100000" {
				return o, history.ErrLimit
			}
			n, err := strconv.ParseUint(digits, 10, 64)
			if err != nil {
				return o, store.ErrInvalidInput
			}
			o.Query.Limit = n
		default:
			return o, store.ErrInvalidInput
		}
	}
	if !seen["log"] || o.Format != "human" && o.Format != "json" && o.Format != "jsonl" ||
		seen["--repository"] != seen["--strand"] || seen["--repository"] && !o.Implicit {
		return o, store.ErrInvalidInput
	}
	if id := o.Query.RevisionID; id != "" {
		u, err := history.ParseUUID(id)
		if err != nil || u == (history.UUID{}) {
			return o, store.ErrInvalidInput
		}
	}
	if err := resolveHistoryPath(&o.Path, o.Query.RepositoryID, o.Query.StrandID); err != nil {
		return o, err
	}
	o.Query.Message = o.Format == "human"
	return o, nil
}

// Explicit scope is independent of the current directory. Workspace
// lookup uses an absolute path and never cleans away parent traversal.
func resolveHistoryPath(path *string, repository, strand string) error {
	if repository != "" || strand != "" {
		for _, id := range []string{repository, strand} {
			u, err := history.ParseUUID(id)
			if err != nil || u == (history.UUID{}) {
				return store.ErrInvalidInput
			}
		}
		return nil
	}
	for _, part := range strings.Split(*path, "/") {
		if part == ".." {
			return store.ErrInvalidInput
		}
	}
	p, err := filepath.Abs(*path)
	if err != nil || strings.ContainsRune(p, 0) || p == "/" {
		return store.ErrInvalidInput
	}
	*path = p
	return nil
}

const maxLogJSON = 32 * 1024 * 1024

// The stream has already passed independent pin/count/chain/digest, END,
// EOF and SSH exit verification. Bounded JSON is prepared completely
// before any success output; JSONL never emits a false complete marker.
func writeLogOutput(w io.Writer, o logOptions, original string, completion wire.LogCompletion, r io.ReadSeeker) error {
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return err
	}
	actual, err := wire.DecodeLogItems(r, o.Query, completion.Stream)
	if err != nil || actual != completion {
		return history.ErrIntegrity
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return err
	}
	reader := bufio.NewReaderSize(r, wire.MaxLogLine)
	raw, err := reader.ReadBytes('\n')
	var pin wire.LogPin
	if err != nil || json.Unmarshal(raw, &pin) != nil {
		return history.ErrIntegrity
	}
	scope := map[string]string{"repository_id": completion.RepositoryID, "strand_id": completion.StrandID}
	env := map[string]any{"schema": "dot-cli/1", "command": "log", "scope": scope,
		"authority_binding": original, "revision_id": pin.RevisionID, "sequence": pin.Sequence,
		"item_count": strconv.FormatUint(completion.ItemCount, 10)}
	var staged bytes.Buffer
	switch o.Format {
	case "json":
		env["status"] = "OK"
		head, err := json.Marshal(env)
		if err != nil {
			return err
		}
		staged.Write(head[:len(head)-1])
		staged.WriteString(",\"data\":[")
	case "jsonl":
		env["type"] = "begin"
		if err := json.NewEncoder(w).Encode(env); err != nil {
			return err
		}
	case "human":
		w = checkedHumanWriter{w}
		if _, err := fmt.Fprintf(w, "History at %s (sequence %s)\n", pin.RevisionID, pin.Sequence); err != nil {
			return err
		}
	default:
		return store.ErrInvalidInput
	}
	for i := uint64(0); i < completion.ItemCount; i++ {
		raw, err := reader.ReadBytes('\n')
		if err != nil {
			return history.ErrIntegrity
		}
		raw = raw[:len(raw)-1]
		switch o.Format {
		case "json":
			if staged.Len()+len(raw)+3 > maxLogJSON {
				return history.ErrLimit
			}
			if i > 0 {
				staged.WriteByte(',')
			}
			staged.Write(raw)
		case "jsonl":
			if err := json.NewEncoder(w).Encode(map[string]any{"type": "item", "data": json.RawMessage(raw)}); err != nil {
				return err
			}
		case "human":
			var item wire.HumanLogItem
			if err := json.Unmarshal(raw, &item); err != nil {
				return history.ErrIntegrity
			}
			// Quote control characters in untrusted messages, while
			// preserving exact text including whitespace and newlines.
			if _, err := fmt.Fprintf(w, "%s %s %s\n", item.Sequence, item.RevisionID, humanField(item.Message)); err != nil {
				return err
			}
		}
	}
	if err := wire.RequireEOF(reader); err != nil {
		return history.ErrIntegrity
	}
	if o.Format == "json" {
		staged.WriteString("]}\n")
		if staged.Len() > maxLogJSON {
			return history.ErrLimit
		}
		_, err := staged.WriteTo(w)
		return err
	}
	if o.Format == "jsonl" {
		env["type"], env["status"] = "complete", "OK"
		return json.NewEncoder(w).Encode(env)
	}
	return nil
}

func logFailure(w io.Writer, format string, err error) int {
	status, code := checkoutStatus(err)
	switch {
	case errors.Is(err, sshtransport.ErrAuthority), errors.Is(err, wire.ErrLogDenied):
		status, code = "DENIED_OR_UNAVAILABLE", 3
	case errors.Is(err, wire.ErrLogIntegrity), errors.Is(err, wire.ErrProtocol):
		status, code = "INTEGRITY_ERROR", 6
	case errors.Is(err, wire.ErrLogLimit):
		status, code = "LIMIT_EXCEEDED", 8
	}
	if format == "human" {
		if _, x := fmt.Fprintln(checkedHumanWriter{w}, status); x != nil {
			return 7
		}
	} else {
		env := map[string]any{"schema": "dot-cli/1", "command": "log", "status": status}
		if format == "jsonl" {
			env["type"] = "error"
		}
		json.NewEncoder(w).Encode(env)
	}
	return code
}

func runLog(args []string) int {
	o, err := parseLogArgs(args)
	if err != nil {
		// A typed parser can reject an earlier option before reaching a
		// valid trailing --format. Preserve machine diagnostics using the
		// same argument-aware format discovery as positional errors.
		format, _ := invalidArgEnvelope(args)
		if format == "json" || format == "jsonl" {
			o.Format = format
		}
		return logFailure(os.Stdout, o.Format, err)
	}
	p, stage, original, repository, strand, err := hostconfig.LoadHistoryClient(o.Path, o.Remote, o.Implicit, o.Query.RepositoryID, o.Query.StrandID)
	if err != nil {
		return logFailure(os.Stdout, o.Format, err)
	}
	o.Query.RepositoryID, o.Query.StrandID = repository, strand
	o.Query.AuthorityID, o.Query.ActivationID = p.AuthorityID, p.ActivationID
	ctx, cancel := context.WithTimeout(context.Background(), 900*time.Second)
	defer cancel()
	f, c, err := sshtransport.RunLog(ctx, p, original, o.Query, stage)
	if err != nil {
		return logFailure(os.Stdout, o.Format, err)
	}
	defer f.Close()
	if err := writeLogOutput(os.Stdout, o, original, c, f); err != nil {
		return logFailure(os.Stdout, o.Format, err)
	}
	return 0
}
