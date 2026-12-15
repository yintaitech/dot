package store

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestPostgresScopeLocator(t *testing.T) {
	if os.Getenv("DOT_E1_PG_FIXTURE") != "1" {
		t.Skip("disposable PG fixture only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	conn := fixtureRuntime(t, ctx)
	bootstrap, err := pgx.Connect(ctx, fixtureDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer bootstrap.Close(ctx)
	if _, err := bootstrap.Exec(ctx, "SET ROLE dot_bootstrap"); err != nil {
		t.Fatal(err)
	}
	admin, err := pgx.Connect(ctx, fixtureDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	owner := Actor{Principal: fixtureID(3)}
	a := Authority{Conn: conn, Actor: owner}
	repo, err := BootstrapRepository(ctx, bootstrap, "locator fixture", owner.Principal)
	if err != nil {
		t.Fatal(err)
	}
	s, _, err := a.CreateStrand(ctx, repo, "Exact label")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := a.ResolveScope(ctx, "locator fixture", "Exact label"); err != nil || got != s {
		t.Fatal(got, err)
	}
	if _, err := a.ResolveScope(ctx, "locator fixture", "exact label"); !errors.Is(err, ErrUnavailable) {
		t.Fatal("case-folded label", err)
	}
	s2, _, err := a.CreateStrand(ctx, repo, "Exact label")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.ResolveScope(ctx, "locator fixture", "Exact label"); !errors.Is(err, ErrUnavailable) {
		t.Fatal("ambiguous label", err)
	}
	user := fixtureID(196)
	if _, err := admin.Exec(ctx, "INSERT INTO dot.principals VALUES($1,'locator user') ON CONFLICT DO NOTHING", sqlID(user)); err != nil {
		t.Fatal(err)
	}
	if err := a.SetStrandGrant(ctx, s, user, Read); err != nil {
		t.Fatal(err)
	}
	u := Authority{Conn: conn, Actor: Actor{Principal: user}}
	if got, err := u.ResolveScope(ctx, "locator fixture", "Exact label"); err != nil || got != s {
		t.Fatal("hidden duplicate altered authorized lookup", got, err)
	}
	if err := a.SetStrandGrant(ctx, s2, user, Read); err != nil {
		t.Fatal(err)
	}
	if err := u.admitResolvedScope(ctx, s, "locator fixture", "Exact label"); !errors.Is(err, ErrUnavailable) {
		t.Fatal("stale unique resolution admitted", err)
	}
	if err := a.SetStrandGrant(ctx, s2, user, NoRole); err != nil {
		t.Fatal(err)
	}
	if err := a.SetStrandGrant(ctx, s, user, NoRole); err != nil {
		t.Fatal(err)
	}
	if _, err := u.ResolveScope(ctx, "locator fixture", "Exact label"); !errors.Is(err, ErrUnavailable) {
		t.Fatal("revoked scope disclosed", err)
	}
}
