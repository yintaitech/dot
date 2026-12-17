//go:build linux

package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/hostconfig"
	"github.com/yintaitech/dot/internal/store"
)

type bootstrapOptions struct {
	Name      string
	Admin     history.UUID
	Format    string
	Namespace bool
}

// Accept only the exact local operator command. No remote, database URL,
// role or credential overrides, nor a public SSH operation.
func parseBootstrapArgs(args []string) (bootstrapOptions, error) {
	o := bootstrapOptions{Format: "human"}
	if len(args) < 3 || args[0] != "admin" || (args[1] != "repository" && args[1] != "namespace") || args[2] != "create" {
		return o, store.ErrInvalidInput
	}
	o.Namespace = args[1] == "namespace"
	seen := map[string]bool{}
	for i := 3; i < len(args); i += 2 {
		if i+1 == len(args) || seen[args[i]] || args[i+1] == "" {
			return o, store.ErrInvalidInput
		}
		seen[args[i]] = true
		switch args[i] {
		case "--name":
			o.Name = args[i+1]
		case "--admin":
			var err error
			o.Admin, err = history.ParseUUID(args[i+1])
			if err != nil || o.Admin[6]>>4 != 4 || o.Admin[8]>>6 != 2 {
				return o, store.ErrInvalidInput
			}
		case "--format":
			o.Format = args[i+1]
		default:
			return o, store.ErrInvalidInput
		}
	}
	if !seen["--name"] || (o.Namespace && seen["--admin"]) || (!o.Namespace && !seen["--admin"]) || !utf8.ValidString(o.Name) || strings.ContainsRune(o.Name, 0) ||
		(o.Format != "human" && o.Format != "json" && o.Format != "jsonl") {
		return o, store.ErrInvalidInput
	}
	if o.Namespace {
		if !history.ValidRepositoryComponent(o.Name) {
			return o, store.ErrInvalidInput
		}
	} else {
		if _, _, ok := history.SplitRepositoryName(o.Name); !ok {
			return o, store.ErrInvalidInput
		}
	}
	return o, nil
}

func runRepositoryCreate(args []string) int {
	o, err := parseBootstrapArgs(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, "INVALID_INPUT")
		return 2
	}
	// Root operator only, even if an untrusted client can invoke the binary.
	if os.Geteuid() != 0 || os.Getenv("SSH_ORIGINAL_COMMAND") != "" {
		fmt.Fprintln(os.Stderr, "DENIED_OR_UNAVAILABLE")
		return 3
	}
	dsn, err := hostconfig.LoadBootstrapURL()
	if err != nil {
		return 3
	}
	os.Clearenv()
	if err := os.Setenv("HOME", "/nonexistent"); err != nil {
		return 3
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil || cfg.TLSConfig == nil || cfg.TLSConfig.InsecureSkipVerify ||
		cfg.TLSConfig.ServerName == "" || len(cfg.Fallbacks) != 0 {
		return 3
	}
	cfg.ConnectTimeout = 10 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), 900*time.Second)
	defer cancel()
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return 3
	}
	defer conn.Close(context.Background())
	if _, err := conn.Exec(ctx, "SET ROLE dot_bootstrap"); err != nil || hostconfig.VerifyBootstrapBinding(ctx, conn) != nil {
		return 3
	}
	var id history.UUID
	command, key := "admin repository create", "repository_id"
	if o.Namespace {
		command, key = "admin namespace create", "namespace_id"
		id, err = store.BootstrapNamespace(ctx, conn, o.Name)
	} else {
		id, err = store.BootstrapRepository(ctx, conn, o.Name, o.Admin)
	}
	if err != nil {
		// No automatic retry: a lost SQL completion is not proof that
		// creation failed. Operator must inspect actual catalog state.
		fmt.Fprintln(os.Stderr, "INCOMPLETE")
		return 5
	}
	h := hex.EncodeToString(id[:])
	repository := h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
	if o.Format == "human" {
		kind := "repository"
		if o.Namespace {
			kind = "namespace"
		}
		if _, err := fmt.Fprintf(checkedHumanWriter{os.Stdout}, "Created %s: %s (%s)\n", kind, humanField(o.Name), repository); err != nil {
			return 5
		}
	} else if err := json.NewEncoder(os.Stdout).Encode(map[string]any{
		"schema": "dot-cli/1", "command": command, "status": "OK",
		"data": map[string]string{key: repository},
	}); err != nil {
		return 5
	}
	return 0
}
