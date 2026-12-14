package store

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
)

type raceResponse struct {
	out Outcome
	err error
}

func awaitSQLWait(t *testing.T, ctx context.Context, observer *pgx.Conn, pids ...int32) {
	t.Helper()
	wait, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	for {
		var n int
		if e := observer.QueryRow(wait, "SELECT count(*) FROM pg_stat_activity WHERE pid=ANY($1) AND wait_event_type='Lock'", pids).Scan(&n); e != nil {
			t.Fatal(e)
		}
		if n == len(pids) {
			return
		}
		select {
		case <-time.After(10 * time.Millisecond):
		case <-wait.Done():
			t.Fatal("actual lock waits not observed")
		}
	}
}
func receiveRace(t *testing.T, ctx context.Context, ch <-chan raceResponse) raceResponse {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-ctx.Done():
		t.Fatal(ctx.Err())
		return raceResponse{}
	}
}
func TestPostgresResolveAndRevocationRaces(t *testing.T) {
	if os.Getenv("DOT_E1_PG_FIXTURE") != "1" {
		t.Skip("disposable PG fixture only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	c1, c2, c3 := fixtureRuntime(t, ctx), fixtureRuntime(t, ctx), fixtureRuntime(t, ctx)
	observer, e := pgx.Connect(ctx, fixtureDSN)
	if e != nil {
		t.Fatal(e)
	}
	defer observer.Close(ctx)
	owner := Actor{Principal: fixtureID(3)}
	a, b := Authority{Conn: c1, Actor: owner}, Authority{Conn: c2, Actor: owner}
	data := []byte("race\n")
	content := history.Content{Digest: binding.Hash(data), Length: uint64(len(data))}
	payload := map[binding.Digest][]byte{content.Digest: data}
	m := binding.Metadata([]byte("race fixture"), nil)
	change := []InputChange{{Path: "race.md", Operation: 1, New: &content}}
	count := func(s history.Scope, wantHead, wantResults int64) {
		t.Helper()
		var head, results int64
		if e := observer.QueryRow(ctx, "SELECT head_seq,(SELECT count(*) FROM dot.request_results WHERE repository_id=$1 AND strand_id=$2) FROM dot.strands WHERE repository_id=$1 AND strand_id=$2", scopeArgs(s)...).Scan(&head, &results); e != nil || head != wantHead || results != wantResults {
			t.Fatal(head, results, e)
		}
	}
	for _, tc := range []struct {
		name        string
		n           byte
		commitFirst bool
	}{{"commit-first", 131, true}, {"resolve-first", 135, false}} {
		t.Run(tc.name, func(t *testing.T) {
			s, g := recoveryFixture(t, ctx, c3, tc.n)
			key := fixtureID(tc.n + 2)
			raw, d := commitFixture(s, owner.Principal, key, g, nil, change, m)
			gate, e := c3.Begin(ctx)
			if e != nil {
				t.Fatal(e)
			}
			defer gate.Rollback(ctx)
			if e = lockRepository(ctx, gate, s.Repository, false); e != nil {
				t.Fatal(e)
			}
			if e = lockStrand(ctx, gate, s, true); e != nil {
				t.Fatal(e)
			}
			commitCh, resolveCh := make(chan raceResponse, 1), make(chan raceResponse, 1)
			commit := func() { o, e := a.Commit(ctx, s, raw, m, d, payload); commitCh <- raceResponse{o, e} }
			resolve := func() { o, e := b.Resolve(ctx, s, owner.Principal, key); resolveCh <- raceResponse{o, e} }
			if tc.commitFirst {
				go commit()
				awaitSQLWait(t, ctx, observer, int32(c1.PgConn().PID()))
				go resolve()
			} else {
				go resolve()
				awaitSQLWait(t, ctx, observer, int32(c2.PgConn().PID()))
				go commit()
			}
			awaitSQLWait(t, ctx, observer, int32(c1.PgConn().PID()), int32(c2.PgConn().PID()))
			if e = gate.Commit(ctx); e != nil {
				t.Fatal(e)
			}
			x, y := receiveRace(t, ctx, commitCh), receiveRace(t, ctx, resolveCh)
			if x.err != nil || y.err != nil {
				t.Fatal(x, y)
			}
			// PostgreSQL may choose either legitimate serialization, but cannot
			// create contradictory outcomes or two terminal records.
			if x.out.Status != y.out.Status {
				t.Fatal(x, y)
			}
			if x.out.Status == "ACCEPTED" {
				if x.out.Accepted == nil || y.out.Accepted == nil || *x.out.Accepted != *y.out.Accepted || *x.out.Transaction != *y.out.Transaction {
					t.Fatal(x, y)
				}
				count(s, 1, 1)
			} else {
				if x.out.Reason != "RESOLVED" || y.out.Reason != "RESOLVED" || x.out.Digest != nil || y.out.Digest != nil {
					t.Fatal(x, y)
				}
				count(s, 0, 1)
			}
			if e = (Reader{Conn: c3}).Verify(ctx, s); e != nil {
				t.Fatal(e)
			}
		})
	}
	t.Run("revoke-before-accept", func(t *testing.T) {
		s, g := recoveryFixture(t, ctx, c3, 139)
		user := fixtureID(143)
		if _, e := observer.Exec(ctx, "INSERT INTO dot.principals VALUES($1,'race user') ON CONFLICT DO NOTHING", sqlID(user)); e != nil {
			t.Fatal(e)
		}
		if e = a.SetStrandGrant(ctx, s, user, Write); e != nil {
			t.Fatal(e)
		}
		u := Authority{Conn: c2, Actor: Actor{Principal: user}}
		key := fixtureID(141)
		raw, d := commitFixture(s, user, key, g, nil, change, m)
		gate, e := c3.Begin(ctx)
		if e != nil {
			t.Fatal(e)
		}
		defer gate.Rollback(ctx)
		if e = lockRepository(ctx, gate, s.Repository, false); e != nil {
			t.Fatal(e)
		}
		if e = lockStrand(ctx, gate, s, true); e != nil {
			t.Fatal(e)
		}
		ch := make(chan raceResponse, 1)
		go func() { o, e := u.Commit(ctx, s, raw, m, d, payload); ch <- raceResponse{o, e} }()
		awaitSQLWait(t, ctx, observer, int32(c2.PgConn().PID()))
		if _, e = gate.Exec(ctx, "DELETE FROM dot.strand_grants WHERE repository_id=$1 AND strand_id=$2 AND principal_id=$3", append(scopeArgs(s), sqlID(user))...); e != nil {
			t.Fatal(e)
		}
		if e = gate.Commit(ctx); e != nil {
			t.Fatal(e)
		}
		response := receiveRace(t, ctx, ch)
		if !errors.Is(response.err, ErrUnavailable) || response.out.Status != "" {
			t.Fatal(response)
		}
		count(s, 0, 0)
		if o, e := a.Result(ctx, s, user, key); e != nil || o.Status != "UNKNOWN" {
			t.Fatal(o, e)
		}
		if e = a.SetStrandGrant(ctx, s, user, Write); e != nil {
			t.Fatal(e)
		}
		o, e := u.Commit(ctx, s, raw, m, d, payload)
		if e != nil || o.Status != "ACCEPTED" {
			t.Fatal(o, e)
		}
		if e = a.SetStrandGrant(ctx, s, user, Read); e != nil {
			t.Fatal(e)
		}
		if _, e = u.Result(ctx, s, user, key); !errors.Is(e, ErrUnavailable) {
			t.Fatal(e)
		}
		if _, e = u.Resolve(ctx, s, user, key); !errors.Is(e, ErrUnavailable) {
			t.Fatal(e)
		}
		if o, e = a.Result(ctx, s, user, key); e != nil || o.Status != "ACCEPTED" {
			t.Fatal(o, e)
		}
		count(s, 1, 1)
	})
}
