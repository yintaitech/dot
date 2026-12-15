package store

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// Diagnostic only, in the disposable SSH fixture. Isolate direct pgx
// TLS connection teardown from OpenSSH and the dot server coordinator.
func TestPostgresTLSLifecycle(t *testing.T) {
	if os.Getenv("DOT_E3_SSH_FIXTURE") != "1" {
		t.Skip("disposable SSH TLS fixture only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cfg, err := pgx.ParseConfig("postgresql://dot_fixture_login:disposable-test-only@127.0.0.1:5432/postgres?sslmode=verify-full&sslrootcert=/etc/dot/rds-ca.pem")
	if err != nil || cfg.TLSConfig == nil || cfg.TLSConfig.InsecureSkipVerify || len(cfg.Fallbacks) != 0 {
		t.Fatal("fixture TLS configuration", err)
	}
	cfg.ConnectTimeout = 10 * time.Second
	for i := 0; i < 3; i++ {
		conn, err := pgx.ConnectConfig(ctx, cfg)
		if err != nil {
			t.Fatal("direct pgx TLS connection", err)
		}
		var pid int32
		var ssl bool
		if err := conn.QueryRow(ctx, "SELECT pg_backend_pid(), ssl FROM pg_stat_ssl WHERE pid=pg_backend_pid()").Scan(&pid, &ssl); err != nil || !ssl {
			conn.Close(ctx)
			t.Fatal("direct pgx TLS query", err)
		}
		t.Logf("direct pgx TLS session %d backend PID=%d", i+1, pid)
		if _, err := conn.Exec(ctx, "SET ROLE dot_runtime"); err != nil {
			conn.Close(ctx)
			t.Fatal(err)
		}
		if err := conn.Close(context.Background()); err != nil {
			t.Fatal("direct pgx TLS close", err)
		}
		// Give the disposable postmaster time to report any child exit;
		// its log is independently checked by the workflow. No retries.
		time.Sleep(150 * time.Millisecond)
	}
}
