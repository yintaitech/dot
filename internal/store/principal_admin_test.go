package store

import (
	"context"
	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/history"
	"os"
	"testing"
	"time"
)

func TestPostgresPrincipalBootstrap(t *testing.T) {
	if os.Getenv("DOT_E1_PG_FIXTURE") != "1" {
		t.Skip("disposable PG fixture only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	c, err := pgx.Connect(ctx, fixtureDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	if _, err = c.Exec(ctx, "SET ROLE dot_bootstrap"); err != nil {
		t.Fatal(err)
	}
	p, err := BootstrapPrincipal(ctx, c, "principal fixture")
	if err != nil {
		t.Fatal(err)
	}
	p2, err := BootstrapPrincipal(ctx, c, "principal fixture")
	if err != nil || p.PrincipalID == p2.PrincipalID {
		t.Fatal(p, p2, err)
	}
	id, err := history.ParseUUID(p.PrincipalID)
	if err != nil {
		t.Fatal(err)
	}
	if err = BootstrapPrincipalExists(ctx, c, id); err != nil {
		t.Fatal(err)
	}
	rows, err := BootstrapListPrincipals(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range rows {
		if r == p {
			found = true
		}
	}
	if !found {
		t.Fatal("missing principal")
	}
	var count int
	if err = c.QueryRow(ctx, "SELECT count(*) FROM dot.repository_grants WHERE principal_id=$1", sqlID(id)).Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
	runtime := fixtureRuntime(t, ctx)
	if _, err = BootstrapPrincipal(ctx, runtime, "runtime forbidden"); err == nil {
		t.Fatal("runtime created principal")
	}
}
