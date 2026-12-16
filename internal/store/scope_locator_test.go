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
	repo, err := BootstrapRepository(ctx, bootstrap, "fixture/locator fixture", owner.Principal)
	if err != nil {
		t.Fatal(err)
	}
	s, _, err := a.CreateStrand(ctx, repo, "Exact label")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := a.ResolveScope(ctx, "fixture/locator fixture", "Exact label"); err != nil || got != s {
		t.Fatal(got, err)
	}
	if _, err := a.ResolveScope(ctx, "fixture/locator fixture", "exact label"); !errors.Is(err, ErrUnavailable) {
		t.Fatal("case-folded label", err)
	}
	_, _, err = a.CreateStrand(ctx, repo, "Exact label")
	if err == nil {
		t.Fatal("duplicate Strand name accepted")
	}
	if got, err := a.ResolveScope(ctx, "fixture/locator fixture", "Exact label"); err != nil || got != s {
		t.Fatal(got, err)
	}
	user := fixtureID(196)
	if _, err := admin.Exec(ctx, "INSERT INTO dot.principals VALUES($1,'locator user') ON CONFLICT DO NOTHING", sqlID(user)); err != nil {
		t.Fatal(err)
	}
	// Separate Repository with the same exact names stays hidden unless
	// authorized. All duplicate Strands in an authorized repo are visible.
	other, e := BootstrapRepository(ctx, bootstrap, "other/locator fixture", owner.Principal)
	if e != nil {
		t.Fatal(e)
	}
	otherStrand, _, e := a.CreateStrand(ctx, other, "Exact label")
	if e != nil {
		t.Fatal(e)
	}
	u := Authority{Conn: conn, Actor: Actor{Principal: user}}
	if e = a.SetRepositoryGrant(ctx, other, user, Operator); e != nil {
		t.Fatal(e)
	}
	if got, e := u.ResolveScope(ctx, "other/locator fixture", "Exact label"); e != nil || got != otherStrand {
		t.Fatal(got, e)
	}
	if e = a.SetRepositoryGrant(ctx, repo, user, Operator); e != nil {
		t.Fatal(e)
	}
	if e = u.admitResolvedScope(ctx, otherStrand, "other/locator fixture", "Exact label"); e != nil {
		t.Fatal("stale unique resolution admitted", e)
	}
	if e = a.SetRepositoryGrant(ctx, repo, user, NoRole); e != nil {
		t.Fatal(e)
	}
	if e = a.SetRepositoryGrant(ctx, other, user, NoRole); e != nil {
		t.Fatal(e)
	}
	if _, e = u.ResolveScope(ctx, "fixture/locator fixture", "Exact label"); !errors.Is(e, ErrUnavailable) {
		t.Fatal(e)
	}
}
