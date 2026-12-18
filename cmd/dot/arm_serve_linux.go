//go:build linux

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/armkey"
	"github.com/yintaitech/dot/internal/e4metrics"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/hostconfig"
	"github.com/yintaitech/dot/internal/store"
	"github.com/yintaitech/dot/internal/wire"
)

func runServeManagement(args []string) int {
	c, e := hostconfig.LoadManagement(args, os.Getenv("SSH_ORIGINAL_COMMAND"))
	if e != nil {
		return 3
	}
	os.Clearenv()
	if e = os.Setenv("HOME", "/nonexistent"); e != nil {
		return 3
	}
	cfg, e := pgx.ParseConfig(c.DatabaseURL)
	if e != nil || cfg.TLSConfig == nil || cfg.TLSConfig.InsecureSkipVerify || cfg.TLSConfig.ServerName == "" || len(cfg.Fallbacks) != 0 {
		return 3
	}
	cfg.ConnectTimeout = 10 * time.Second
	cfg.RuntimeParams["statement_timeout"] = "10s"
	cfg.RuntimeParams["lock_timeout"] = "2s"
	ctx, cancel := context.WithTimeout(context.Background(), 900*time.Second)
	defer cancel()
	idle := wire.NewIdleGuard(ctx, wire.IdleTimeout)
	defer idle.Stop()
	ctx = idle.Context()
	in, e := pollableStdio(os.Stdin)
	if e != nil {
		return 3
	}
	defer in.Close()
	out, e := pollableStdio(os.Stdout)
	if e != nil {
		return 3
	}
	defer out.Close()
	stop := context.AfterFunc(ctx, func() { in.Close(); out.Close() })
	defer stop()
	conn, e := pgx.ConnectConfig(ctx, cfg)
	if e != nil {
		return 3
	}
	defer conn.Close(context.Background())
	if _, e = conn.Exec(ctx, "SET ROLE dot_bootstrap"); e != nil || c.Binding.Verify(ctx, conn, "dot_bootstrap") != nil {
		return 3
	}
	actor, e := history.ParseUUID(c.Identity.PrincipalID)
	if e != nil {
		return 3
	}
	admit := func(ctx context.Context, f func() error) error {
		e := hostconfig.WithManagementEnrollment(ctx, c.Identity.PrincipalID, c.Fingerprint, c.Enrollment, func() error {
			b, e := hostconfig.LoadARMBinding(c.Identity.AuthorityID, c.Identity.ActivationID)
			if e != nil || b == nil || *b != c.Binding {
				return hostconfig.ErrConfig
			}
			if e = store.VerifyARMRole(ctx, conn, "dot_bootstrap", actor); e != nil {
				return e
			}
			return f()
		})
		if errors.Is(e, hostconfig.ErrManagementBusy) {
			return store.ErrARMContention
		}
		return e
	}
	keys := store.ARMKeyService{
		CanRetire: hostconfig.EnsureNoManagementEnrollment,
		Enabled: func() bool {
			return hostconfig.ARMKeyEnabled(c.Identity.AuthorityID, c.Identity.ActivationID) && hostconfig.ARMKeyAuditMountReady() && armkey.PackageReady(ctx)
		},
		Run: func(ctx context.Context, q wire.ARMRequest) (string, []wire.ARMKey, error) {
			id, e := history.AllocateUUID()
			if e != nil {
				return "", nil, e
			}
			i := hostconfig.ARMKeyIntent{Version: "1", Operation: strings.TrimPrefix(q.Operation, "arm_key_"), Attempt: fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:]),
				Authority: c.Identity.AuthorityID, Activation: c.Identity.ActivationID, Actor: c.Identity.PrincipalID,
				ManagerFingerprint: c.Fingerprint, Enrollment: c.Enrollment, Target: q.TargetPrincipal, PublicKey: q.PublicKey, Fingerprint: q.Fingerprint}
			status, rows, e := armkey.Launch(ctx, i)
			keys := make([]wire.ARMKey, len(rows))
			for n, row := range rows {
				keys[n] = wire.ARMKey{PrincipalID: row.Principal, Fingerprint: row.Fingerprint, Algorithm: row.Algorithm}
			}
			return status, keys, e
		},
	}
	if e = store.ServeManagementSession(ctx, idle.Reader(e4metrics.TransportReader(in)), idle.Writer(e4metrics.TransportWriter(out)), c.Identity, conn, admit, func() bool { return hostconfig.ARMPrincipalEnabled(c.Identity.AuthorityID, c.Identity.ActivationID) }, keys); e != nil {
		return 5
	}
	if idle.Finish() != nil {
		return 5
	}
	return 0
}
