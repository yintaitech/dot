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
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/hostconfig"
	"github.com/yintaitech/dot/internal/store"
)

type principalOptions struct {
	Operation, Name, Principal, KeyFile, Fingerprint, Format string
	ID                                                       history.UUID
	Limit                                                    int
	After                                                    *history.UUID
}

func parsePrincipalArgs(args []string) (principalOptions, error) {
	o := principalOptions{Format: "human", Limit: store.PrincipalDefaultPage}
	if len(args) < 3 || args[0] != "admin" || args[1] != "principal" {
		return o, store.ErrInvalidInput
	}
	i := 3
	o.Operation = args[2]
	if o.Operation == "key" {
		if len(args) < 4 {
			return o, store.ErrInvalidInput
		}
		o.Operation = "key_" + args[3]
		i++
	}
	seen := map[string]bool{}
	for ; i < len(args); i += 2 {
		if i+1 >= len(args) || args[i+1] == "" || seen[args[i]] {
			return o, store.ErrInvalidInput
		}
		seen[args[i]] = true
		v := args[i+1]
		switch args[i] {
		case "--name":
			o.Name = v
		case "--principal":
			o.Principal = v
		case "--key-file":
			o.KeyFile = v
		case "--fingerprint":
			o.Fingerprint = v
		case "--limit":
			n, e := strconv.Atoi(v)
			if e != nil || strconv.Itoa(n) != v || n < 1 || n > store.PrincipalMaxPage {
				return o, store.ErrInvalidInput
			}
			o.Limit = n
		case "--after":
			id, e := history.ParseUUID(v)
			if e != nil {
				return o, store.ErrInvalidInput
			}
			o.After = &id
		case "--format":
			o.Format = v
		default:
			return o, store.ErrInvalidInput
		}
	}
	if o.Format != "human" && o.Format != "json" && o.Format != "jsonl" {
		return o, store.ErrInvalidInput
	}
	if o.Principal != "" {
		id, e := history.ParseUUID(o.Principal)
		if e != nil || id[6]>>4 != 4 || id[8]>>6 != 2 {
			return o, store.ErrInvalidInput
		}
		o.ID = id
	}
	if o.Operation != "list" && (seen["--limit"] || seen["--after"]) {
		return o, store.ErrInvalidInput
	}
	switch o.Operation {
	case "create":
		if o.Name == "" || o.Principal != "" || o.KeyFile != "" || o.Fingerprint != "" {
			return o, store.ErrInvalidInput
		}
	case "list":
		if o.Name != "" || o.Principal != "" || o.KeyFile != "" || o.Fingerprint != "" {
			return o, store.ErrInvalidInput
		}
	case "key_add":
		if o.Name != "" || o.Principal == "" || o.KeyFile == "" || o.Fingerprint != "" {
			return o, store.ErrInvalidInput
		}
	case "key_list":
		if o.Name != "" || o.KeyFile != "" || o.Fingerprint != "" {
			return o, store.ErrInvalidInput
		}
	case "key_revoke":
		if o.Name != "" || o.Principal == "" || o.KeyFile != "" || !hostconfig.ValidKeyFingerprint(o.Fingerprint) {
			return o, store.ErrInvalidInput
		}
	default:
		return o, store.ErrInvalidInput
	}
	return o, nil
}

// Same dedicated root-only TLS bootstrap login already used for repository
// creation. No environment/argument connection or role overrides.
func principalBootstrap(ctx context.Context) (*pgx.Conn, error) {
	dsn, err := hostconfig.LoadBootstrapURL()
	if err != nil {
		return nil, err
	}
	os.Clearenv()
	if err = os.Setenv("HOME", "/nonexistent"); err != nil {
		return nil, err
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil || cfg.TLSConfig == nil || cfg.TLSConfig.InsecureSkipVerify || cfg.TLSConfig.ServerName == "" || len(cfg.Fallbacks) != 0 {
		return nil, hostconfig.ErrConfig
	}
	cfg.ConnectTimeout = 10 * time.Second
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if _, err = conn.Exec(ctx, "SET ROLE dot_bootstrap"); err == nil {
		err = hostconfig.VerifyBootstrapBinding(ctx, conn)
	}
	if err != nil {
		conn.Close(ctx)
		return nil, err
	}
	return conn, nil
}
func principalOutput(o principalOptions, data any, err error) int {
	return writePrincipalOutput(os.Stdout, os.Stderr, o, data, err)
}

func writePrincipalOutput(stdout, stderr io.Writer, o principalOptions, data any, err error) int {
	status, code := "OK", 0
	switch {
	case err == nil:
	case errors.Is(err, store.ErrInvalidInput), errors.Is(err, hostconfig.ErrKeyInput):
		status, code = "INVALID_INPUT", 2
	case errors.Is(err, hostconfig.ErrKeyConflict), errors.Is(err, hostconfig.ErrConfig), errors.Is(err, store.ErrUnavailable):
		status, code = "DENIED_OR_UNAVAILABLE", 3
	case errors.Is(err, history.ErrLimit):
		status, code = "LIMIT_EXCEEDED", 8
	default:
		status, code = "INCOMPLETE", 5
	}
	command := "admin principal " + o.Operation
	if o.Format == "human" {
		if err != nil {
			if _, e := fmt.Fprintln(stderr, status); e != nil {
				return 5
			}
			return code
		}
		var buf bytes.Buffer
		// Format the entire bounded page, then check the actual output write.
		// A short write that loses NEXT_AFTER must not report success.
		switch v := data.(type) {
		case store.PrincipalRecord:
			fmt.Fprintf(&buf, "Created principal: %s  %s\n", humanField(v.Name), v.PrincipalID)
		case store.PrincipalPage:
			if len(v.Principals) == 0 {
				fmt.Fprintln(&buf, "No principals.")
			}
			for _, p := range v.Principals {
				if p.LabelOmitted {
					fmt.Fprintf(&buf, "%s LABEL_OMITTED (%d bytes)\n", p.PrincipalID, p.LabelBytes)
				} else {
					fmt.Fprintf(&buf, "%s  %s\n", humanField(p.Name), p.PrincipalID)
				}
			}
			if v.NextAfter != "" {
				fmt.Fprintf(&buf, "NEXT_AFTER %s\n", v.NextAfter)
			}
		case []hostconfig.PrincipalKey:
			if len(v) == 0 {
				if o.Operation == "key_revoke" {
					fmt.Fprintln(&buf, "Key is not active.")
				} else {
					fmt.Fprintln(&buf, "No ordinary SSH keys.")
				}
			}
			for _, k := range v {
				fmt.Fprintf(&buf, "%s%s  %s  principal %s\n", humanKeyAction(command), k.Fingerprint, k.Algorithm, k.Principal)
			}
		default:
			return 5
		}
		if _, e := buf.WriteTo(stdout); e != nil {
			return 5
		}
		return code
	}

	var buf bytes.Buffer
	env := map[string]any{"schema": "dot-cli/1", "command": command, "status": status}
	if err == nil {
		env["data"] = data
	}
	if o.Format == "jsonl" {
		env["type"] = "complete"
		if err != nil {
			env["type"] = "error"
		}
	}
	if json.NewEncoder(&buf).Encode(env) != nil || buf.Len() > maxLogJSON {
		return 8
	}
	if _, e := buf.WriteTo(stdout); e != nil {
		return 5
	}
	return code
}

func runPrincipalAdmin(args []string) int {
	o, err := parsePrincipalArgs(args)
	if err != nil {
		return principalOutput(o, nil, err)
	}
	if os.Geteuid() != 0 || os.Getenv("SSH_ORIGINAL_COMMAND") != "" {
		return principalOutput(o, nil, hostconfig.ErrConfig)
	}
	// Revocation and local listing remain usable during DB outage. Existing
	// authenticated sessions are not killed; revoke repository access or fence
	// sessions for immediate authority denial.
	if o.Operation == "key_list" || o.Operation == "key_revoke" {
		op := "list"
		if o.Operation == "key_revoke" {
			op = "revoke"
		}
		v, e := hostconfig.ManagePrincipalKeys(op, o.Principal, hostconfig.PrincipalKey{}, o.Fingerprint)
		return principalOutput(o, v, e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 900*time.Second)
	defer cancel()
	var key hostconfig.PrincipalKey
	if o.Operation == "key_add" {
		key, err = hostconfig.ReadPrincipalPublicKey(o.KeyFile)
		if err != nil {
			return principalOutput(o, nil, err)
		}
	}
	conn, err := principalBootstrap(ctx)
	if err != nil {
		return principalOutput(o, nil, err)
	}
	defer conn.Close(context.Background())
	switch o.Operation {
	case "create":
		v, e := store.BootstrapPrincipal(ctx, conn, o.Name)
		return principalOutput(o, v, e)
	case "list":
		v, e := store.BootstrapListPrincipals(ctx, conn, o.Limit, o.After)
		return principalOutput(o, v, e)
	case "key_add":
		if err = store.BootstrapPrincipalExists(ctx, conn, o.ID); err != nil {
			return principalOutput(o, nil, err)
		}
		v, e := hostconfig.ManagePrincipalKeys("add", o.Principal, key, "")
		return principalOutput(o, v, e)
	}
	return principalOutput(o, nil, store.ErrInvalidInput)
}
