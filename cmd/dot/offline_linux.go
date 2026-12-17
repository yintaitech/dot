//go:build linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/hostconfig"
	"github.com/yintaitech/dot/internal/store"
)

func parseOfflineArgs(args []string) (string, error) {
	if len(args) == 2 && args[0] == "verify" && args[1] == "--authority" {
		return "human", nil
	}
	if len(args) == 4 && args[0] == "verify" && args[1] == "--authority" && args[2] == "--format" &&
		(args[3] == "human" || args[3] == "json" || args[3] == "jsonl") {
		return args[3], nil
	}
	return "human", store.ErrInvalidInput
}

// A deliberately conservative local maintenance profile: require the
// configured runtime login disabled, no other database client sessions,
// no prepared transactions, and a nonprivileged read-only verifier.
// This is only a local observation; external operator fencing remains
// mandatory throughout the procedure, including other hosts and writers.
func checkOfflineBoundary(ctx context.Context, conn *pgx.Conn, runtimeLogin string) error {
	var safe bool
	err := conn.QueryRow(ctx, `SELECT
 EXISTS(SELECT 1 FROM pg_roles WHERE rolname=$1 AND NOT rolcanlogin)
 AND EXISTS(SELECT 1 FROM pg_roles WHERE rolname=current_user AND rolcanlogin
   AND NOT rolsuper AND NOT rolcreaterole AND NOT rolcreatedb AND NOT rolreplication AND NOT rolbypassrls)
 AND NOT pg_has_role(current_user,'dot_runtime','MEMBER')
 AND NOT pg_has_role(current_user,'dot_bootstrap','MEMBER')
 AND NOT pg_has_role(current_user,'dot_owner','MEMBER')
 AND NOT EXISTS(SELECT 1 FROM pg_stat_activity WHERE datname=current_database()
   AND pid<>pg_backend_pid())
 AND NOT EXISTS(SELECT 1 FROM pg_prepared_xacts WHERE database=current_database())
 AND NOT has_schema_privilege(current_user,'dot','CREATE')
 AND NOT EXISTS(SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
   WHERE n.nspname='dot' AND c.relkind IN ('r','p')
   AND (NOT has_table_privilege(current_user,c.oid,'SELECT')
     OR has_table_privilege(current_user,c.oid,'INSERT,UPDATE,DELETE,TRUNCATE,TRIGGER,REFERENCES')
     OR has_any_column_privilege(current_user,c.oid,'INSERT,UPDATE,REFERENCES')))`, runtimeLogin).Scan(&safe)
	if err != nil || !safe {
		return hostconfig.ErrConfig
	}
	return nil
}

func writeOfflineResult(w io.Writer, format, status string, code int, c hostconfig.OfflineConfig) int {
	if format == "human" {
		w = checkedHumanWriter{w}
		if _, err := fmt.Fprintln(w, status); err != nil {
			return 7
		}
		if code == 0 {
			if _, err := fmt.Fprintln(w, "Internal integrity verified; external fencing, recovery continuity and current authorization require separate operator evidence."); err != nil {
				return 7
			}
		}
		return code
	}
	env := map[string]any{"schema": "dot-cli/1", "command": "verify authority", "status": status}
	if code == 0 {
		env["authority_id"], env["activation_id"] = c.AuthorityID, c.ActivationID
		env["data"] = map[string]any{"integrity": "VERIFIED", "maintenance_evidence": c.Evidence,
			"continuity_verified": false, "external_fencing_verified": false, "authorization_policy_verified": false}
	}
	if format == "jsonl" {
		env["type"] = "complete"
		if code != 0 {
			env["type"] = "error"
		}
	}
	if err := json.NewEncoder(w).Encode(env); err != nil {
		return 7
	}
	return code
}

func runOfflineVerify(args []string) int {
	format, err := parseOfflineArgs(args)
	if err != nil {
		return writeOfflineResult(os.Stdout, format, "INVALID_INPUT", 2, hostconfig.OfflineConfig{})
	}
	c, err := hostconfig.LoadOfflineVerify()
	if err != nil {
		return writeOfflineResult(os.Stdout, format, "DENIED_OR_UNAVAILABLE", 3, c)
	}
	os.Clearenv()
	if err := os.Setenv("HOME", "/nonexistent"); err != nil {
		return 3
	}
	cfg, err := pgx.ParseConfig(c.DatabaseURL)
	if err != nil || cfg.TLSConfig == nil || cfg.TLSConfig.InsecureSkipVerify || cfg.TLSConfig.ServerName == "" || len(cfg.Fallbacks) != 0 {
		return 3
	}
	cfg.ConnectTimeout = 10 * time.Second
	cfg.RuntimeParams["default_transaction_read_only"] = "on"
	ctx, cancel := context.WithTimeout(context.Background(), 900*time.Second)
	defer cancel()
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return writeOfflineResult(os.Stdout, format, "DENIED_OR_UNAVAILABLE", 3, c)
	}
	defer conn.Close(context.Background())
	if err := checkOfflineBoundary(ctx, conn, c.RuntimeLogin); err != nil {
		return writeOfflineResult(os.Stdout, format, "MAINTENANCE_REQUIRED", 3, c)
	}
	err = (store.Reader{Conn: conn}).VerifyAuthorityOffline(ctx)
	if err != nil {
		status, code := "INCOMPLETE", 7
		if errors.Is(err, history.ErrIntegrity) {
			status, code = "INTEGRITY_ERROR", 6
		} else if errors.Is(err, history.ErrLimit) {
			status, code = "LIMIT_EXCEEDED", 8
		}
		return writeOfflineResult(os.Stdout, format, status, code, c)
	}
	// Recheck observed maintenance conditions and protected config.
	if err := checkOfflineBoundary(ctx, conn, c.RuntimeLogin); err != nil {
		return writeOfflineResult(os.Stdout, format, "MAINTENANCE_REQUIRED", 3, c)
	}
	actual, err := hostconfig.LoadOfflineVerify()
	if err != nil || actual != c {
		return writeOfflineResult(os.Stdout, format, "MAINTENANCE_REQUIRED", 3, c)
	}
	return writeOfflineResult(os.Stdout, format, "OK", 0, c)
}
