//go:build linux

package main

import (
	"context"
	"fmt"
	"github.com/yintaitech/dot/internal/e4metrics"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/hostconfig"
	"github.com/yintaitech/dot/internal/store"
	"github.com/yintaitech/dot/internal/wire"
	"golang.org/x/sys/unix"
)

// pollableStdio owns an independently closeable descriptor. Inherited
// blocking stdio is not necessarily registered with Go's netpoller;
// simply closing such an fd from a timer need not unblock a Linux read.
func pollableStdio(source *os.File) (*os.File, error) {
	fd, err := unix.FcntlInt(source.Fd(), unix.F_DUPFD_CLOEXEC, 3)
	if err != nil {
		return nil, err
	}
	if err := unix.SetNonblock(fd, true); err != nil {
		unix.Close(fd)
		return nil, err
	}
	f := os.NewFile(uintptr(fd), "dot-protocol")
	if f == nil {
		unix.Close(fd)
		return nil, hostconfig.ErrConfig
	}
	if err := f.SetDeadline(time.Time{}); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// runServe is a private forced-command entry, not a public CLI operation.
// The root-owned OpenSSH configuration must deny shell, alternate commands,
// client environment and forwarding. No config is provisioned by Dot.
func runServe(args []string) int {
	c, err := hostconfig.Load()
	if err != nil {
		return 3
	}
	bindings, err := c.RecoveryBindings()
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
	in, err := pollableStdio(os.Stdin)
	if err != nil {
		return 3
	}
	defer in.Close()
	out, err := pollableStdio(os.Stdout)
	if err != nil {
		return 3
	}
	defer out.Close()
	stop := context.AfterFunc(ctx, func() {
		in.Close()
		out.Close()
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
	b, err := hostconfig.LoadARMBinding(c.AuthorityID, c.ActivationID)
	if err != nil || (b != nil && b.Verify(ctx, conn, "dot_runtime") != nil) {
		return 3
	}

	principal, err := history.ParseUUID(id.PrincipalID)
	if err != nil || store.RequireActivePrincipal(ctx, conn, principal) != nil {
		return 3
	}
	a := store.Authority{Conn: conn, Actor: store.Actor{Principal: principal}}
	if err = a.ServeSession(ctx, idle.Reader(e4metrics.TransportReader(in)), idle.Writer(e4metrics.TransportWriter(out)), id, hostconfig.SpoolPath, bindings...); err != nil {
		// Never print database/configuration errors or protected data.
		fmt.Fprintln(os.Stderr, "INCOMPLETE")
		return 5
	}
	if err := idle.Finish(); err != nil {
		return 5
	}
	return 0
}
