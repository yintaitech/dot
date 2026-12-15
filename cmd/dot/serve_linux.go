//go:build linux

package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/hostconfig"
	"github.com/yintaitech/dot/internal/store"
	"github.com/yintaitech/dot/internal/wire"
)

// runServe is a private forced-command entry, not a public CLI operation.
// The root-owned OpenSSH configuration must deny shell, alternate commands,
// client environment and forwarding. No config is provisioned by Dot.
func runServe(args []string) int {
	c, err := hostconfig.Load()
	if err != nil {
		return 3
	}
	id, err := c.ForcedIdentity(args, os.Getenv("SSH_ORIGINAL_COMMAND"), uint32(os.Geteuid()))
	if err != nil {
		return 3
	}
	// Do not inherit PG* configuration, service files, or client environment.
	os.Clearenv()
	if err = os.Setenv("HOME", "/nonexistent"); err != nil {
		return 3
	}
	cfg, err := pgx.ParseConfig(c.DatabaseURL)
	if err != nil || cfg.TLSConfig == nil || cfg.TLSConfig.InsecureSkipVerify ||
		cfg.TLSConfig.ServerName == "" || len(cfg.Fallbacks) != 0 {
		return 3
	}
	cfg.ConnectTimeout = 10 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), 900*time.Second)
	defer cancel()
	idle := wire.NewIdleGuard(ctx, wire.IdleTimeout)
	defer idle.Stop()
	ctx = idle.Context()
	stop := context.AfterFunc(ctx, func() {
		os.Stdin.Close()
		os.Stdout.Close()
	})
	defer stop()
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return 3
	}
	defer conn.Close(context.Background())
	if _, err = conn.Exec(ctx, "SET ROLE dot_runtime"); err != nil {
		return 3
	}
	principal, err := history.ParseUUID(id.PrincipalID)
	if err != nil {
		return 3
	}
	a := store.Authority{Conn: conn, Actor: store.Actor{Principal: principal}}
	if err = a.ServeSession(ctx, idle.Reader(os.Stdin), idle.Writer(os.Stdout), id, hostconfig.SpoolPath, "v1:"+c.AuthorityID+":"+c.ActivationID+":"+c.HostKeySHA256); err != nil {
		// Never print database/configuration errors or protected data.
		fmt.Fprintln(os.Stderr, "INCOMPLETE")
		return 5
	}
	if err := idle.Finish(); err != nil {
		return 5
	}
	return 0
}
