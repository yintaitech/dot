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
	ok(a.SetRepositoryGrant(ctx, s.Repository, user.Principal, Operator))
	ok(u.AdmitRead(ctx, s))
	ok(u.AdmitRead(ctx, sibling))
	ok(u.AdmitResult(ctx, s, user.Principal))
	ok(u.AdmitResult(ctx, sibling, user.Principal))
	deny(u.AdmitResult(ctx, s, owner.Principal))
	deny(u.SetRepositoryGrant(ctx, s.Repository, user.Principal, Admin))
	deny(u.SetRepositoryGrant(ctx, s.Repository, owner.Principal, NoRole))
	deny(u.SetRepositoryGrant(ctx, s.Repository, user.Principal, NoRole))
	ok(a.SetRepositoryGrant(ctx, s.Repository, user.Principal, Admin))
	ok(u.AdmitResult(ctx, s, owner.Principal))
	ok(u.AdmitResult(ctx, sibling, owner.Principal))
	ok(a.SetRepositoryGrant(ctx, s.Repository, user.Principal, Operator))
	deny(u.AdmitResult(ctx, s, owner.Principal))
	ok(a.SetRepositoryGrant(ctx, s.Repository, user.Principal, NoRole))
	deny(u.AdmitRead(ctx, s))
	deny(u.AdmitRead(ctx, sibling))

	// Independent Strand admissions can run while the main Strand is locked.
	ok(a.SetRepositoryGrant(ctx, s.Repository, user.Principal, Operator))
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
	ok(tx.Commit(ctx))
	// Repository revocation serializes with all Strand admissions. Hold
	// the parent exclusively, then prove the waiting caller sees the new ACL.
	tx, e = beginAuthority(ctx, c1)
	if e != nil {
		t.Fatal(e)
	}
	defer tx.Rollback(ctx)
	ok(lockRepository(ctx, tx, s.Repository, true))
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
	if _, e = tx.Exec(ctx, "DELETE FROM dot.repository_grants WHERE repository_id=$1 AND principal_id=$2", sqlID(s.Repository), sqlID(user.Principal)); e != nil {
		t.Fatal(e)
	}
	ok(tx.Commit(ctx))
	select {
	case e = <-done:
		deny(e)
	case <-ctx.Done():
		t.Fatal("admission did not complete")
	}
	deny(u.AdmitResult(ctx, sibling, user.Principal))
}
