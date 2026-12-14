package store

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/history"
)

// Disposable PG fixture only. Actual operations use nonowner dot_runtime;
// the fixture admin registers synthetic principals, never product grants.
func TestPostgresAuthorityAdmission(t *testing.T) {
	if os.Getenv("DOT_E1_PG_FIXTURE") != "1" {
		t.Skip("disposable PG fixture only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	const dsn = "host=/var/run/postgresql user=postgres dbname=postgres sslmode=disable"
	admin, e := pgx.Connect(ctx, dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer admin.Close(ctx)
	connect := func() *pgx.Conn {
		c, e := pgx.Connect(ctx, dsn)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = c.Exec(ctx, "SET ROLE dot_runtime"); e != nil {
			c.Close(ctx)
			t.Fatal(e)
		}
		return c
	}
	c1, c2 := connect(), connect()
	defer c1.Close(ctx)
	defer c2.Close(ctx)
	s := history.Scope{Repository: fixtureID(1), Strand: fixtureID(2)}
	sibling := history.Scope{Repository: fixtureID(1), Strand: fixtureID(81)}
	owner := Actor{Principal: fixtureID(3)}
	user := Actor{Principal: fixtureID(95)}
	if _, e = admin.Exec(ctx, "INSERT INTO dot.principals(principal_id,display_label) VALUES($1,'E2 synthetic')", sqlID(user.Principal)); e != nil {
		t.Fatal(e)
	}
	a := Authority{Conn: c1, Actor: owner}
	u := Authority{Conn: c2, Actor: user}
	deny := func(e error) {
		t.Helper()
		if !errors.Is(e, ErrUnavailable) {
			t.Fatal("expected unavailable", e)
		}
	}
	ok := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	deny(u.AdmitRead(ctx, s))
	ok(a.SetStrandGrant(ctx, s, user.Principal, Read))
	ok(u.AdmitRead(ctx, s))
	deny(u.AdmitResult(ctx, s, user.Principal))
	deny(u.SetStrandGrant(ctx, s, owner.Principal, NoRole))
	deny(u.AdmitRead(ctx, sibling))
	ok(a.SetStrandGrant(ctx, s, user.Principal, Write))
	ok(u.AdmitResult(ctx, s, user.Principal))
	deny(u.AdmitResult(ctx, s, owner.Principal))
	ok(a.SetStrandGrant(ctx, s, user.Principal, Admin))
	ok(u.AdmitResult(ctx, s, owner.Principal))
	deny(u.SetRepositoryAdmin(ctx, s.Repository, user.Principal, true))
	deny(u.SetStrandGrant(ctx, sibling, user.Principal, Admin))
	// Inherited repository Admin is not removed by deleting a direct grant.
	ok(a.SetRepositoryAdmin(ctx, s.Repository, user.Principal, true))
	ok(a.SetStrandGrant(ctx, s, user.Principal, NoRole))
	ok(u.AdmitResult(ctx, sibling, owner.Principal))
	ok(a.SetRepositoryAdmin(ctx, s.Repository, user.Principal, false))
	deny(u.AdmitRead(ctx, s))
	deny(u.AdmitRead(ctx, sibling))

	// Independent Strand admissions can run while the main Strand is locked.
	ok(a.SetStrandGrant(ctx, s, user.Principal, Write))
	ok(a.SetStrandGrant(ctx, sibling, user.Principal, Write))
	tx, e := beginAuthority(ctx, c1)
	if e != nil {
		t.Fatal(e)
	}
	defer tx.Rollback(ctx)
	ok(lockRepository(ctx, tx, s.Repository, false))
	ok(lockStrand(ctx, tx, s, true))
	short, stop := context.WithTimeout(ctx, 3*time.Second)
	ok(u.AdmitResult(short, sibling, user.Principal))
	stop()
	// Simulate a revocation while a fresh admission waits for the same Strand.
	// Confirm the actual waiting SQL backend, then commit the grant change.
	done := make(chan error, 1)
	go func() { done <- u.AdmitResult(ctx, s, user.Principal) }()
	waitCtx, stopWait := context.WithTimeout(ctx, 5*time.Second)
	defer stopWait()
	for {
		var waiting bool
		e = admin.QueryRow(waitCtx, "SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE pid=$1 AND wait_event_type='Lock')", int32(c2.PgConn().PID())).Scan(&waiting)
		if e != nil {
			t.Fatal("admission did not wait", e)
		}
		if waiting {
			break
		}
		select {
		case err := <-done:
			t.Fatal("admission escaped lock", err)
		case <-time.After(10 * time.Millisecond):
		case <-waitCtx.Done():
			t.Fatal("wait not observed")
		}
	}
	if _, e = tx.Exec(ctx, "DELETE FROM dot.strand_grants WHERE repository_id=$1 AND strand_id=$2 AND principal_id=$3", append(scopeArgs(s), sqlID(user.Principal))...); e != nil {
		t.Fatal(e)
	}
	ok(tx.Commit(ctx))
	select {
	case e = <-done:
		deny(e)
	case <-ctx.Done():
		t.Fatal("admission did not complete")
	}
	ok(u.AdmitResult(ctx, sibling, user.Principal))
	ok(a.SetStrandGrant(ctx, sibling, user.Principal, NoRole))
}
