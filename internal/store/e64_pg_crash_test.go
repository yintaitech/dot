package store

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
)

const e64CrashRoot = "/tmp/dot-e64-pg"
const e64PGCtl = "/usr/lib/postgresql/17/bin/pg_ctl"
const e64CrashGate = 640217

func e64CrashCommand(t *testing.T, ctx context.Context, args ...string) {
	t.Helper()
	argv := append([]string{"-u", "postgres", "--", e64PGCtl, "-D", e64CrashRoot + "/data", "-w", "-t", "25"}, args...)
	out, err := exec.CommandContext(ctx, "/usr/sbin/runuser", argv...).CombinedOutput()
	if err != nil {
		t.Fatalf("pg_ctl %v: %v: %s", args, err, out)
	}
}

func e64CrashConnect(t *testing.T, ctx context.Context) *pgx.Conn {
	t.Helper()
	db, err := pgx.Connect(ctx, fixtureDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close(context.Background()) })
	return db
}

func e64CutRuntime(t *testing.T, ctx context.Context) (*pgx.Conn, *commitCut) {
	t.Helper()
	cfg, err := pgx.ParseConfig(fixtureDSN)
	if err != nil {
		t.Fatal(err)
	}
	var cut *commitCut
	cfg.DialFunc = func(ctx context.Context, network, address string) (net.Conn, error) {
		raw, err := (&net.Dialer{}).DialContext(ctx, network, address)
		if err != nil {
			return nil, err
		}
		cut = &commitCut{Conn: raw, mode: "after"}
		return cut, nil
	}
	db, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close(context.Background()) })
	if _, err = db.Exec(ctx, "SET ROLE dot_runtime"); err != nil {
		t.Fatal(err)
	}
	return db, cut
}

func e64CrashRows(t *testing.T, ctx context.Context, db *pgx.Conn, s history.Scope) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	for _, table := range []string{"strands", "revisions", "assets", "asset_versions", "contents", "request_results"} {
		rs, err := db.Query(ctx, "SELECT to_jsonb(t)::text FROM dot."+table+" t WHERE repository_id=$1 AND strand_id=$2 ORDER BY to_jsonb(t)::text COLLATE \"C\"", scopeArgs(s)...)
		if err != nil {
			t.Fatal(err)
		}
		out[table], err = pgx.CollectRows(rs, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func TestE64AbnormalPostgresRecovery(t *testing.T) {
	if os.Getenv("DOT_E64_CRASH_CLUSTER") != e64CrashRoot {
		t.Skip("dedicated disposable PostgreSQL 17 crash cluster only")
	}
	for _, p := range []string{"/.dockerenv", e64CrashRoot + "/fixture-owner", e64CrashRoot + "/data/PG_VERSION"} {
		if st, err := os.Lstat(p); err != nil || !st.Mode().IsRegular() {
			t.Fatal("not the isolated crash fixture", p, err)
		}
	}
	if os.Geteuid() != 0 {
		t.Fatal("test wrapper must manage its disposable PG child")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	owner := Actor{Principal: fixtureID(3)}
	for _, c := range []struct {
		name                        string
		seed                        byte
		race, resolveFirst, durable bool
	}{
		{"accepted_lost_reply", 171, false, false, true},
		{"inflight_uncommitted", 175, false, false, false},
		{"race_accept_wins", 179, true, false, true},
		{"race_resolve_wins", 183, true, true, true},
		{"race_both_uncommitted", 187, true, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			watch := e64CrashConnect(t, ctx)
			var system, fsync, synchronous, location string
			var oid uint32
			var started time.Time
			if err := watch.QueryRow(ctx, `SELECT (pg_control_system()).system_identifier::text, oid,
pg_postmaster_start_time(), current_setting('fsync'), current_setting('synchronous_commit'),
current_setting('data_directory') FROM pg_database WHERE datname=current_database()`).Scan(&system, &oid, &started, &fsync, &synchronous, &location); err != nil ||
				fsync != "on" || synchronous != "on" || location != e64CrashRoot+"/data" {
				t.Fatal("cluster identity/durability", system, oid, location, err)
			}
			seed := fixtureRuntime(t, ctx)
			s, g := recoveryFixture(t, ctx, seed, c.seed)
			key := fixtureID(c.seed + 2)
			data := []byte("E6.4 immutable bytes " + c.name)
			content := history.Content{Digest: binding.Hash(data), Length: uint64(len(data))}
			pay := map[binding.Digest][]byte{content.Digest: data}
			meta := binding.Metadata([]byte("E6.4 "+c.name), nil)
			raw, digest := commitFixture(s, owner.Principal, key, g, nil, []InputChange{{Path: "original", Operation: 1, New: &content}}, meta)
			baseRows := e64CrashRows(t, ctx, watch, s)
			commitDB, commitCut := e64CutRuntime(t, ctx)
			resolveDB, resolveCut := e64CutRuntime(t, ctx)
			firstDB, secondDB, firstCut := commitDB, resolveDB, commitCut
			if c.resolveFirst {
				firstDB, secondDB, firstCut = resolveDB, commitDB, resolveCut
			}
			if c.durable {
				firstCut.armed.Store(true)
			}
			// This scoped test-only trigger is after the real Commit has
			// inserted history/assets (or at the real Resolve barrier insert),
			// but before its request result and any durable transaction.
			if _, err := watch.Exec(ctx, "SELECT pg_advisory_lock($1)", int64(e64CrashGate)); err != nil {
				t.Fatal(err)
			}
			commitCh, resolveCh := make(chan raceResponse, 1), make(chan raceResponse, 1)
			commit := func() {
				o, e := (Authority{Conn: commitDB, Actor: owner}).Commit(ctx, s, raw, meta, digest, pay)
				commitCh <- raceResponse{o, e}
			}
			resolve := func() {
				o, e := (Authority{Conn: resolveDB, Actor: owner}).Resolve(ctx, s, owner.Principal, key)
				resolveCh <- raceResponse{o, e}
			}
			firstCh, secondCh := commitCh, resolveCh
			if c.resolveFirst {
				go resolve()
				firstCh, secondCh = resolveCh, commitCh
			} else {
				go commit()
			}
			pid := int32(firstDB.PgConn().PID())
			awaitSQLWait(t, ctx, watch, pid)
			var atInsert bool
			if err := watch.QueryRow(ctx, `SELECT wait_event='advisory' AND query LIKE '%INSERT INTO dot.request_results%' FROM pg_stat_activity WHERE pid=$1`, pid).Scan(&atInsert); err != nil || !atInsert {
				t.Fatal("first transaction did not reach actual terminal INSERT", atInsert, err)
			}
			if c.race {
				if c.resolveFirst {
					go commit()
				} else {
					go resolve()
				}
				other := int32(secondDB.PgConn().PID())
				awaitSQLWait(t, ctx, watch, pid, other)
				var blocked bool
				if err := watch.QueryRow(ctx, "SELECT $1=ANY(pg_blocking_pids($2))", pid, other).Scan(&blocked); err != nil || !blocked {
					t.Fatal("actual second contender not blocked by first", blocked, err)
				}
			}
			if !reflect.DeepEqual(baseRows, e64CrashRows(t, ctx, watch, s)) {
				t.Fatal("uncommitted rows visible")
			}
			beforeCrash := baseRows
			if c.durable {
				if _, err := watch.Exec(ctx, "SELECT pg_advisory_unlock($1)", int64(e64CrashGate)); err != nil {
					t.Fatal(err)
				}
				got := receiveRace(t, ctx, firstCh)
				if !errors.Is(got.err, ErrUnknown) || got.out.Status != "" || !firstCut.confirmed.Load() {
					t.Fatal("server commit reply was not observed and withheld", got, firstCut.confirmed.Load())
				}
				beforeCrash = e64CrashRows(t, ctx, watch, s)
				if len(beforeCrash["request_results"]) != 1 {
					t.Fatal("durable result not visible")
				}
			}
			logBefore, err := os.ReadFile(e64CrashRoot + "/postgres.log")
			if err != nil {
				t.Fatal(err)
			}
			// PostgreSQL immediate mode sends SIGQUIT and skips shutdown
			// checkpoint. The supervisor container remains alive.
			e64CrashCommand(t, ctx, "stop", "-m", "immediate")
			if !c.durable {
				got := receiveRace(t, ctx, firstCh)
				if got.err == nil || got.out.Status != "" {
					t.Fatal("interrupted contender invented terminal", got)
				}
			}
			if c.race {
				got := receiveRace(t, ctx, secondCh)
				if !c.durable && (got.err == nil || got.out.Status != "") {
					t.Fatal("interrupted race invented terminal", got)
				}
				if c.durable && got.err == nil {
					want := "ACCEPTED"
					if c.resolveFirst {
						want = "NOT_ACCEPTED"
					}
					if got.out.Status != want {
						t.Fatal("successful loser differs from durable winner", got)
					}
				}
			}
			e64CrashCommand(t, ctx, "-l", e64CrashRoot+"/postgres.log", "start")
			logAfter, err := os.ReadFile(e64CrashRoot + "/postgres.log")
			if err != nil || !bytes.HasPrefix(logAfter, logBefore) {
				t.Fatal("missing restart log suffix", err)
			}
			suffix := string(logAfter[len(logBefore):])
			if !strings.Contains(suffix, "immediate shutdown") || !strings.Contains(suffix, "automatic recovery in progress") || !strings.Contains(suffix, "redo starts at") {
				t.Fatal("restart did not witness abnormal WAL recovery", suffix)
			}
			after := e64CrashConnect(t, ctx)
			var sid string
			var afterOID uint32
			var restarted time.Time
			if err := after.QueryRow(ctx, `SELECT (pg_control_system()).system_identifier::text,oid,pg_postmaster_start_time()
FROM pg_database WHERE datname=current_database()`).Scan(&sid, &afterOID, &restarted); err != nil || sid != system || oid != afterOID || !restarted.After(started) {
				t.Fatal("did not recover same real PG cluster", sid, afterOID, restarted, err)
			}
			if !reflect.DeepEqual(beforeCrash, e64CrashRows(t, ctx, after, s)) {
				t.Fatal("recovery changed exact scoped rows")
			}
			runtime := fixtureRuntime(t, ctx)
			a := Authority{Conn: runtime, Actor: owner}
			got, err := a.Result(ctx, s, owner.Principal, key)
			if err != nil {
				t.Fatal(err)
			}
			if !c.durable {
				if got.Status != "UNKNOWN" {
					t.Fatal("invented terminal on restart", got)
				}
				got, err = a.Resolve(ctx, s, owner.Principal, key)
				if err != nil {
					t.Fatal(err)
				}
			}
			expectedHead := 0
			if c.durable && !c.resolveFirst {
				expectedHead = 1
				if got.Status != "ACCEPTED" || got.Accepted == nil || got.Accepted.Sequence != 1 || got.Digest == nil || *got.Digest != digest || got.Transaction == nil {
					t.Fatal("original accepting receipt", got)
				}
				// Result exposes the Base sequence; resolve it independently
				// to the stored Base UUID and require the original pinned one.
				var txID, revisionID, baseID string
				var baseSeq, acceptedSeq uint64
				var sqlDigest []byte
				if err := after.QueryRow(ctx, `
SELECT v.transaction_id::text,v.revision_id::text,b.revision_id::text,
       q.base_seq,q.accepted_seq,q.input_digest
FROM dot.request_results q
JOIN dot.revisions v ON (v.repository_id,v.strand_id,v.seq)=(q.repository_id,q.strand_id,q.accepted_seq)
JOIN dot.revisions b ON (b.repository_id,b.strand_id,b.seq)=(q.repository_id,q.strand_id,q.base_seq)
WHERE q.repository_id=$1 AND q.strand_id=$2 AND q.owner_principal_id=$3
  AND q.request_id=$4 AND q.outcome=1 AND q.reason='ACCEPTED'
  AND v.owner_principal_id=q.owner_principal_id AND v.request_id=q.request_id
  AND v.base_seq=q.base_seq`, append(scopeArgs(s), sqlID(owner.Principal), sqlID(key))...).
					Scan(&txID, &revisionID, &baseID, &baseSeq, &acceptedSeq, &sqlDigest); err != nil ||
					got.Owner != owner.Principal || got.Request != key || got.BaseSequence == nil ||
					*got.BaseSequence != baseSeq || baseSeq != g.Sequence || baseID != wireUUID(g.ID) ||
					wireUUID(*got.Transaction) != txID || wireUUID(got.Accepted.ID) != revisionID ||
					got.Accepted.Sequence != acceptedSeq || !bytes.Equal(sqlDigest, got.Digest[:]) {
					t.Fatal("Result differs from independently joined original SQL receipt", got, txID, revisionID, baseID, baseSeq, acceptedSeq, err)
				}
				t.Logf("E6_I02_ORIGINAL_RECEIPT case=%s exact_sql_ids=true exact_base_pin=true", c.name)
				var actual []byte
				if err := after.QueryRow(ctx, "SELECT bytes FROM dot.contents WHERE repository_id=$1 AND strand_id=$2", scopeArgs(s)...).Scan(&actual); err != nil || !bytes.Equal(actual, data) {
					t.Fatal("accepted bytes differ", err)
				}
			} else if got.Status != "NOT_ACCEPTED" || got.Reason != "RESOLVED" || got.Accepted != nil || got.Digest != nil {
				t.Fatal("expected exact rejection barrier", got)
			}
			if bad, err := (Authority{Conn: runtime, Actor: Actor{Principal: fixtureID(239)}}).Result(ctx, s, owner.Principal, key); !errors.Is(err, ErrUnavailable) || bad.Status != "" {
				t.Fatal("foreign principal recovered original request", bad, err)
			}
			terminalRows := e64CrashRows(t, ctx, after, s)
			delayed, err := a.Commit(ctx, s, raw, meta, digest, nil)
			if err != nil || !reflect.DeepEqual(got, delayed) || !reflect.DeepEqual(terminalRows, e64CrashRows(t, ctx, after, s)) {
				t.Fatal("delayed replay rewrote terminal/history", got, delayed, err)
			}
			if len(terminalRows["request_results"]) != 1 || len(terminalRows["revisions"]) != expectedHead+1 || len(terminalRows["assets"]) != expectedHead || len(terminalRows["asset_versions"]) != expectedHead {
				t.Fatal("partial or duplicate visible history")
			}
			if err = (Reader{Conn: runtime}).Verify(ctx, s); err != nil {
				t.Fatal("recovered history invalid", err)
			}
			// Continue with a distinct original key on the exact recovered
			// Base; the terminal of the interrupted request must not change.
			base := map[string]history.Entry{}
			pin := g
			if expectedHead == 1 {
				pin = *got.Accepted
				files, err := (Reader{Conn: runtime}).Snapshot(ctx, s, pin)
				if err != nil {
					t.Fatal(err)
				}
				for path, f := range files {
					base[path] = f
				}
			}
			next := fixtureID(c.seed + 3)
			nextRaw, nextDigest := commitFixture(s, owner.Principal, next, pin, base, []InputChange{{Path: "continuation", Operation: 1, New: &content}}, meta)
			fresh, err := a.Commit(ctx, s, nextRaw, meta, nextDigest, pay)
			if err != nil || fresh.Status != "ACCEPTED" || fresh.Accepted == nil || fresh.Accepted.Sequence != uint64(expectedHead+1) {
				t.Fatal("safe continuation failed", fresh, err)
			}
			recheck, err := a.Result(ctx, s, owner.Principal, key)
			if err != nil || !reflect.DeepEqual(got, recheck) {
				t.Fatal("continuation changed original terminal", recheck, err)
			}
			t.Logf("E6_I02_ABNORMAL_PG case=%s same_cluster=true wal_replay=true durable_before=%t exact_rows=true delayed_replay=true continuation=true", c.name, c.durable)
		})
	}
}
