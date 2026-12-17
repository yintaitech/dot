package store

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
)

func TestPostgresE5TransactionSemantics(t *testing.T) {
	if os.Getenv("DOT_E1_PG_FIXTURE") != "1" {
		t.Skip("disposable PG fixture only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	observer, err := pgx.Connect(ctx, fixtureDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer observer.Close(context.Background())
	lockObserver := observerForE5Wait(t, ctx)
	c1, c2 := fixtureRuntime(t, ctx), fixtureRuntime(t, ctx)
	owner := Actor{Principal: fixtureID(3)}
	a, b := Authority{Conn: c1, Actor: owner}, Authority{Conn: c2, Actor: owner}
	boot, err := pgx.Connect(ctx, fixtureDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer boot.Close(context.Background())
	if _, err = boot.Exec(ctx, "SET ROLE dot_bootstrap"); err != nil {
		t.Fatal(err)
	}
	otherRepo, err := BootstrapRepository(ctx, boot, "fixture/e5-transaction-semantics", owner.Principal)
	if err != nil {
		t.Fatal(err)
	}

	type track struct {
		scope history.Scope
		base  Pin
	}
	create := func(repo history.UUID, name string) track {
		t.Helper()
		s, g, e := a.CreateStrand(ctx, repo, name)
		if e != nil || s.Repository != repo || g.Sequence != 0 {
			t.Fatalf("create strand: %v %v %v", s, g, e)
		}
		return track{s, g}
	}
	left := create(fixtureID(1), "e5-semantic-left")
	right := create(fixtureID(1), "e5-semantic-right")
	other := create(otherRepo, "e5-semantic-other")

	// Independent SQL oracles compare complete persisted rows, not just
	// counts or the Authority's own result. Rejecting cases use all scopes.
	type rows [6]string
	state := func(s history.Scope) rows {
		t.Helper()
		var v rows
		e := observer.QueryRow(ctx, `
SELECT (SELECT to_jsonb(t)::text FROM dot.strands t WHERE repository_id=$1 AND strand_id=$2),
       (SELECT COALESCE(jsonb_agg(to_jsonb(t) ORDER BY seq),'[]')::text FROM dot.revisions t WHERE repository_id=$1 AND strand_id=$2),
       (SELECT COALESCE(jsonb_agg(to_jsonb(t) ORDER BY asset_id),'[]')::text FROM dot.assets t WHERE repository_id=$1 AND strand_id=$2),
       (SELECT COALESCE(jsonb_agg(to_jsonb(t) ORDER BY seq,asset_id),'[]')::text FROM dot.asset_versions t WHERE repository_id=$1 AND strand_id=$2),
       (SELECT COALESCE(jsonb_agg(to_jsonb(t) ORDER BY digest),'[]')::text FROM dot.contents t WHERE repository_id=$1 AND strand_id=$2),
       (SELECT COALESCE(jsonb_agg(to_jsonb(t) ORDER BY owner_principal_id,request_id),'[]')::text FROM dot.request_results t WHERE repository_id=$1 AND strand_id=$2)`, scopeArgs(s)...).Scan(&v[0], &v[1], &v[2], &v[3], &v[4], &v[5])
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	all := func() [3]rows { return [3]rows{state(left.scope), state(right.scope), state(other.scope)} }
	type counts [6]int64
	checkCounts := func(s history.Scope, want counts) {
		t.Helper()
		var n counts
		e := observer.QueryRow(ctx, `
SELECT head_seq,
       (SELECT count(*) FROM dot.revisions WHERE repository_id=$1 AND strand_id=$2),
       (SELECT count(*) FROM dot.assets WHERE repository_id=$1 AND strand_id=$2),
       (SELECT count(*) FROM dot.asset_versions WHERE repository_id=$1 AND strand_id=$2),
       (SELECT count(*) FROM dot.contents WHERE repository_id=$1 AND strand_id=$2),
       (SELECT count(*) FROM dot.request_results WHERE repository_id=$1 AND strand_id=$2)
  FROM dot.strands WHERE repository_id=$1 AND strand_id=$2`, scopeArgs(s)...).Scan(&n[0], &n[1], &n[2], &n[3], &n[4], &n[5])
		if e != nil || n != want {
			t.Fatalf("scope counts %v, want %v: %v", n, want, e)
		}
	}
	type proposal struct {
		key        history.UUID
		descriptor []byte
		digest     binding.Digest
		payload    map[binding.Digest][]byte
	}
	content := func(body []byte) *history.Content {
		return &history.Content{Digest: binding.Hash(body), Length: uint64(len(body))}
	}
	metadata := binding.Metadata([]byte("E5 semantic transaction"), nil)
	build := func(w track, base map[string]history.Entry, changes []InputChange, parts ...[]byte) proposal {
		t.Helper()
		key, e := history.AllocateUUID()
		if e != nil {
			t.Fatal(e)
		}
		d, h := commitFixture(w.scope, owner.Principal, key, w.base, base, changes, metadata)
		p := proposal{key, d, h, map[binding.Digest][]byte{}}
		for _, body := range parts {
			p.payload[binding.Hash(body)] = body
		}
		return p
	}
	add := func(w track, base map[string]history.Entry, path string, body []byte) proposal {
		t.Helper()
		return build(w, base, []InputChange{{Path: path, Operation: 1, New: content(body)}}, body)
	}
	commit := func(x Authority, s history.Scope, p proposal) (Outcome, error) {
		return x.Commit(ctx, s, p.descriptor, metadata, p.digest, p.payload)
	}
	mustAccept := func(s history.Scope, p proposal, seq uint64) Pin {
		t.Helper()
		o, e := commit(a, s, p)
		if e != nil || o.Status != "ACCEPTED" || o.Accepted == nil || o.Accepted.Sequence != seq {
			t.Fatalf("expected accepted sequence %d: %+v %v", seq, o, e)
		}
		return *o.Accepted
	}
	checkReceipt := func(s history.Scope, p proposal, classification int16, wantReason string, wantSeq *int64) {
		t.Helper()
		var n int16
		var reason string
		var digest []byte
		var accepted *int64
		e := observer.QueryRow(ctx, `
SELECT outcome,reason,input_digest,accepted_seq
  FROM dot.request_results WHERE repository_id=$1 AND strand_id=$2 AND owner_principal_id=$3 AND request_id=$4`,
			append(scopeArgs(s), sqlID(owner.Principal), sqlID(p.key))...).Scan(&n, &reason, &digest, &accepted)
		if e != nil || n != classification || reason != wantReason || !bytes.Equal(digest, p.digest[:]) ||
			(wantSeq == nil) != (accepted == nil) || wantSeq != nil && *accepted != *wantSeq {
			t.Fatalf("unexpected receipt: %v %s %x %v %v", n, reason, digest, accepted, e)
		}
	}
	reader := Reader{Conn: c1}
	// Exact SQL delta: every original serialized row survives byte-for-byte;
	// only one head field and the explicitly described new rows may differ.
	checkDelta := func(w track, before rows, accepted Outcome, request proposal, path string, body []byte, conflict *proposal) {
		t.Helper()
		after := state(w.scope)
		if accepted.Accepted == nil || accepted.Transaction == nil {
			t.Fatal("missing accepted pin/transaction")
		}
		seq := w.base.Sequence + 1
		decode := func(b string, v any) {
			t.Helper()
			if e := json.Unmarshal([]byte(b), v); e != nil {
				t.Fatal(e)
			}
		}
		marshal := func(v any) []byte {
			t.Helper()
			b, e := json.Marshal(v)
			if e != nil {
				t.Fatal(e)
			}
			return b
		}
		type fields = map[string]any
		var head, actualHead map[string]json.RawMessage
		decode(before[0], &head)
		decode(after[0], &actualHead)
		if string(head["head_seq"]) != string(marshal(w.base.Sequence)) {
			t.Fatal("oracle pre-state head differs from base")
		}
		head["head_seq"] = marshal(seq)
		if !bytes.Equal(marshal(head), marshal(actualHead)) {
			t.Fatal("unexpected Strand row delta")
		}
		expectedRow := func(col fields) fields {
			col["repository_id"], col["strand_id"] = wireUUID(w.scope.Repository), wireUUID(w.scope.Strand)
			return col
		}
		pin, e := reader.Snapshot(ctx, w.scope, *accepted.Accepted)
		entry, ok := pin[path]
		d := binding.Hash(body)
		if e != nil || !ok || entry.Content != (history.Content{Digest: d, Length: uint64(len(body))}) {
			t.Fatalf("accepted snapshot lacks exact intended new asset: %v", e)
		}
		toBytea := func(b []byte) string { return "\\x" + hex.EncodeToString(b) }
		revision := history.Revision{ID: accepted.Accepted.ID, Sequence: seq, Count: 1, Transaction: &history.Transaction{ID: *accepted.Transaction, Owner: owner.Principal, Request: request.key, Base: w.base.Sequence, Input: request.digest, Metadata: metadata}}
		changeDigest, e := history.Commitment(w.scope, revision, []history.Record{{Asset: entry.Asset, Version: entry.Version, Path: path, Operation: 1, Content: content(body)}})
		if e != nil {
			t.Fatal(e)
		}
		principal := wireUUID(owner.Principal)
		additions := [6][]fields{
			1: {expectedRow(fields{"seq": seq, "revision_id": wireUUID(revision.ID), "base_seq": w.base.Sequence, "transaction_id": wireUUID(*accepted.Transaction), "owner_principal_id": principal, "request_id": wireUUID(request.key), "metadata": toBytea(metadata), "change_count": 1, "change_digest": toBytea(changeDigest[:])})},
			2: {expectedRow(fields{"asset_id": wireUUID(entry.Asset), "path": path, "created_seq": seq})},
			3: {expectedRow(fields{"asset_id": wireUUID(entry.Asset), "seq": seq, "version_id": wireUUID(entry.Version), "kind": 1, "digest": toBytea(d[:])})},
			4: {expectedRow(fields{"digest": toBytea(d[:]), "byte_length": len(body), "bytes": toBytea(body)})},
			5: {expectedRow(fields{"owner_principal_id": principal, "request_id": wireUUID(request.key), "outcome": 1, "reason": "ACCEPTED", "input_digest": toBytea(request.digest[:]), "base_seq": w.base.Sequence, "accepted_seq": seq, "decided_by": principal})},
		}
		if conflict != nil {
			additions[5] = append(additions[5], expectedRow(fields{"owner_principal_id": principal, "request_id": wireUUID(conflict.key), "outcome": 2, "reason": "CONFLICT", "input_digest": toBytea(conflict.digest[:]), "base_seq": nil, "accepted_seq": nil, "decided_by": principal}))
		}
		tables := [6]string{"strands", "revisions", "assets", "asset_versions", "contents", "request_results"}
		for i := 1; i < len(tables); i++ {
			var original, current []json.RawMessage
			decode(before[i], &original)
			decode(after[i], &current)
			remaining := map[string]int{}
			for _, r := range original {
				remaining[string(r)]++
			}
			expected := map[string]int{}
			for _, r := range additions[i] {
				expected[string(marshal(r))]++
			}
			for _, r := range current {
				if remaining[string(r)] > 0 {
					remaining[string(r)]--
					continue
				}
				var newRow map[string]json.RawMessage
				decode(string(r), &newRow)
				stamp := map[int]string{1: "accepted_at", 5: "decided_at"}[i]
				if stamp != "" {
					var ts string
					if e := json.Unmarshal(newRow[stamp], &ts); e != nil || ts == "" {
						t.Fatalf("%s missing %s", tables[i], stamp)
					}
					delete(newRow, stamp)
				}
				k := string(marshal(newRow))
				if expected[k] == 0 {
					t.Fatalf("%s unexpected new or modified row: %s", tables[i], r)
				}
				expected[k]--
			}
			for r, n := range remaining {
				if n != 0 {
					t.Fatalf("%s original row missing: %s", tables[i], r)
				}
			}
			for r, n := range expected {
				if n != 0 {
					t.Fatalf("%s expected row missing: %s", tables[i], r)
				}
			}
		}
	}

	checkBytes := func(s history.Scope, p Pin, path string, want []byte) {
		t.Helper()
		if _, got, e := reader.ReadPath(ctx, s, p, path); e != nil || !bytes.Equal(got, want) {
			t.Fatalf("%s at pin %v: %x, want %x: %v", path, p, got, want, e)
		}
	}

	// The valid control differs from the invalid request only in the
	// supplied bytes; each file is ordinary opaque data, including NUL.
	js, md, bin := []byte("{\"accepted\":true}\n"), []byte("# markdown\n"), []byte{0, 0xff, 0x80, 0x7f}
	changes := []InputChange{
		{Path: "a.json", Operation: 1, New: content(js)},
		{Path: "b.md", Operation: 1, New: content(md)},
		{Path: "z.bin", Operation: 1, New: content(bin)},
	}
	mixed := build(left, nil, changes, js, md, bin)
	{
		before := all()
		mixed.payload[binding.Hash(bin)] = []byte{0, 0xff, 0x80, 0x7e}
		if out, e := commit(a, left.scope, mixed); !errors.Is(e, ErrInvalidInput) || out.Status != "" || all() != before {
			t.Fatalf("mixed invalid bytes changed authoritative state: %+v %v", out, e)
		}
		// With one declared member missing, valid preceding payloads are
		// not left behind by a failed storage transaction either.
		delete(mixed.payload, binding.Hash(bin))
		if out, e := commit(a, left.scope, mixed); e == nil || out.Status != "" || all() != before {
			t.Fatalf("mixed missing member changed authoritative state: %+v %v", out, e)
		}
		mixed.payload[binding.Hash(bin)] = bin
		left.base = mustAccept(left.scope, mixed, 1)
		checkCounts(left.scope, counts{1, 2, 3, 3, 3, 1})
		one := int64(1)
		checkReceipt(left.scope, mixed, 1, "ACCEPTED", &one)
		for _, item := range []struct {
			path string
			body []byte
		}{{"a.json", js}, {"b.md", md}, {"z.bin", bin}} {
			checkBytes(left.scope, left.base, item.path, item.body)
		}
		if state(right.scope) != before[1] || state(other.scope) != before[2] {
			t.Fatal("accepted mixed transaction changed unrelated Strand")
		}
		t.Log("E5C_M06 mixed_json_markdown_binary=true invalid_and_missing_member_no_partial=true")
	}

	{
		before := all()
		for _, target := range []track{right, other} {
			// A valid proposal for one Strand is not accepted under another
			// Strand selector, even though this Principal may write both.
			if out, e := commit(a, target.scope, mixed); !errors.Is(e, ErrUnavailable) || out.Status != "" || all() != before {
				t.Fatalf("scope mismatch produced mutation: %+v %v", out, e)
			}
		}
		for _, w := range []track{right, other} {
			seed := add(w, nil, "a.json", []byte("{\"sibling\":true}\n"))
			pin := mustAccept(w.scope, seed, 1)
			sibling, e := reader.Snapshot(ctx, w.scope, pin)
			if e != nil {
				t.Fatal(e)
			}
			base, e := reader.Snapshot(ctx, left.scope, left.base)
			if e != nil {
				t.Fatal(e)
			}
			valid, wrong := base["b.md"], sibling["a.json"]
			updateA, updateB := []byte("{}\n"), []byte("# amended\n")
			p := build(left, base, []InputChange{{Path: "a.json", Operation: 2, Old: &wrong, New: content(updateA)}, {Path: "b.md", Operation: 2, Old: &valid, New: content(updateB)}}, updateA, updateB)
			unchanged := all()
			if out, e := commit(a, left.scope, p); !errors.Is(e, ErrInvalidInput) || out.Status != "" || all() != unchanged {
				t.Fatalf("foreign old identity had partial effect: %+v %v", out, e)
			}
			if w.scope == right.scope {
				right.base = pin
			} else {
				other.base = pin
			}
		}
		t.Log("E5C_T10 wrong_strand_and_repository_selectors_denied=true foreign_old_identity_no_partial=true")
	}

	{
		base, e := reader.Snapshot(ctx, left.scope, left.base)
		if e != nil {
			t.Fatal(e)
		}
		old := left.base
		body1, body2 := []byte("winner candidate A"), []byte("winner candidate B")
		p1, p2 := add(left, base, "race-a.md", body1), add(left, base, "race-b.md", body2)
		before := all()
		gate, e := observer.Begin(ctx)
		if e != nil {
			t.Fatal(e)
		}
		defer gate.Rollback(ctx)
		if _, e = gate.Exec(ctx, "SELECT 1 FROM dot.strands WHERE repository_id=$1 AND strand_id=$2 FOR UPDATE", scopeArgs(left.scope)...); e != nil {
			t.Fatal(e)
		}
		ca, cb := make(chan raceResponse, 1), make(chan raceResponse, 1)
		go func() { o, e := commit(a, left.scope, p1); ca <- raceResponse{o, e} }()
		go func() { o, e := commit(b, left.scope, p2); cb <- raceResponse{o, e} }()
		awaitSQLWait(t, ctx, lockObserver, int32(c1.PgConn().PID()), int32(c2.PgConn().PID()))
		if e = gate.Commit(ctx); e != nil {
			t.Fatal(e)
		}
		x, y := receiveRace(t, ctx, ca), receiveRace(t, ctx, cb)
		win, lose, wp, lp, path, body := x, y, p1, p2, "race-a.md", body1
		if y.out.Status == "ACCEPTED" {
			win, lose, wp, lp, path, body = y, x, p2, p1, "race-b.md", body2
		}
		if win.err != nil || lose.err != nil || win.out.Status != "ACCEPTED" || win.out.Accepted == nil || win.out.Accepted.Sequence != 2 ||
			lose.out.Status != "NOT_ACCEPTED" || lose.out.Reason != "CONFLICT" || lose.out.Accepted != nil {
			t.Fatalf("expected one accepted winner and one conflict: %+v %+v", win, lose)
		}
		two := int64(2)
		checkReceipt(left.scope, wp, 1, "ACCEPTED", &two)
		checkReceipt(left.scope, lp, 2, "CONFLICT", nil)
		checkCounts(left.scope, counts{2, 3, 4, 4, 4, 3})
		checkDelta(left, before[0], win.out, wp, path, body, &lp)
		left.base = *win.out.Accepted
		checkBytes(left.scope, left.base, path, body)
		rechecked, e := reader.Snapshot(ctx, left.scope, old)
		if e != nil || len(rechecked) != len(base) {
			t.Fatalf("old pin changed: %v %v", rechecked, e)
		}
		for p, v := range base {
			if rechecked[p] != v {
				t.Fatalf("old pin identity changed at %s", p)
			}
		}
		checkBytes(left.scope, old, "z.bin", bin)
		if state(right.scope) != before[1] || state(other.scope) != before[2] {
			t.Fatal("competing writes affected an unrelated Strand")
		}
		t.Log("E5C_T06 same_base_distinct_assets=true observed_both_waiting=true one_accepted_one_conflict=true old_pin_intact=true exact_sql_delta=true")
	}

	{
		lbase, e := reader.Snapshot(ctx, left.scope, left.base)
		if e != nil {
			t.Fatal(e)
		}
		rbase, e := reader.Snapshot(ctx, right.scope, right.base)
		if e != nil {
			t.Fatal(e)
		}
		leftBody, rightBody := []byte("independent left"), []byte("independent right")
		lp, rp := add(left, lbase, "independent.md", leftBody), add(right, rbase, "independent.md", rightBody)
		oldLeft, oldRight := left.base, right.base
		before := all()
		gate, e := observer.Begin(ctx)
		if e != nil {
			t.Fatal(e)
		}
		defer gate.Rollback(ctx)
		if _, e = gate.Exec(ctx, "SELECT 1 FROM dot.strands WHERE repository_id=$1 AND strand_id=$2 FOR UPDATE", scopeArgs(left.scope)...); e != nil {
			t.Fatal(e)
		}
		ca, cb := make(chan raceResponse, 1), make(chan raceResponse, 1)
		go func() { o, e := commit(a, left.scope, lp); ca <- raceResponse{o, e} }()
		awaitSQLWait(t, ctx, lockObserver, int32(c1.PgConn().PID()))
		go func() { o, e := commit(b, right.scope, rp); cb <- raceResponse{o, e} }()
		// Right must finish before the left row lock is released, not
		// merely accept after being serialized behind a repository gate.
		wait, stop := context.WithTimeout(ctx, 8*time.Second)
		defer stop()
		y := receiveRace(t, wait, cb)
		if y.err != nil || y.out.Status != "ACCEPTED" || y.out.Accepted == nil || y.out.Accepted.Sequence != oldRight.Sequence+1 {
			t.Fatalf("independent right Strand could not finish: %+v", y)
		}
		if e = gate.Commit(ctx); e != nil {
			t.Fatal(e)
		}
		x := receiveRace(t, ctx, ca)
		if x.err != nil || x.out.Status != "ACCEPTED" || x.out.Accepted == nil || x.out.Accepted.Sequence != oldLeft.Sequence+1 {
			t.Fatalf("left Strand did not finish: %+v", x)
		}
		lseq, rseq := int64(oldLeft.Sequence+1), int64(oldRight.Sequence+1)
		checkReceipt(left.scope, lp, 1, "ACCEPTED", &lseq)
		checkReceipt(right.scope, rp, 1, "ACCEPTED", &rseq)
		checkCounts(left.scope, counts{3, 4, 5, 5, 5, 4})
		checkCounts(right.scope, counts{2, 3, 2, 2, 2, 2})
		checkBytes(left.scope, *x.out.Accepted, "independent.md", leftBody)
		checkBytes(right.scope, *y.out.Accepted, "independent.md", rightBody)
		checkBytes(left.scope, oldLeft, "z.bin", bin)
		checkBytes(right.scope, oldRight, "a.json", []byte("{\"sibling\":true}\n"))
		checkDelta(left, before[0], x.out, lp, "independent.md", leftBody, nil)
		checkDelta(right, before[1], y.out, rp, "independent.md", rightBody, nil)
		if state(other.scope) != before[2] {
			t.Fatal("unexpected Strand mutation after concurrent commits")
		}
		t.Log("E5C_T06 independent_same_repository_strands=true second_finished_while_first_locked=true exact_receipts_and_old_bytes=true exact_sql_delta=true")
	}
	// E6.2 inherits the explicit S1/R1 zero-history base requirement.
	// Exercise the same contention only on a separate empty Genesis, then
	// prove a stale no-op conflicts before the no-change classifier runs.
	{
		empty := create(fixtureID(1), "e6-empty-first-write")
		peers := all()
		noOp := func(pin Pin, m []byte, reason string) {
			t.Helper()
			before := state(empty.scope)
			key, e := history.AllocateUUID()
			if e != nil {
				t.Fatal(e)
			}
			d, h := commitFixture(empty.scope, owner.Principal, key, pin, nil, nil, m)
			o, e := a.Commit(ctx, empty.scope, d, m, h, nil)
			if e != nil || o.Status != "NOT_ACCEPTED" || o.Reason != reason || o.Accepted != nil ||
				o.Digest == nil || *o.Digest != h {
				t.Fatalf("empty candidate terminal: got %+v %v, want %s", o, e, reason)
			}
			checkReceipt(empty.scope, proposal{key: key, digest: h}, 2, reason, nil)
			after := state(empty.scope)
			for n := range before[:5] {
				if before[n] != after[n] {
					t.Fatal("empty candidate changed history", n)
				}
			}
			// Filter the one expected new terminal in independent SQL and
			// compare every prior receipt byte-for-byte.
			var oldOnly string
			if e := observer.QueryRow(ctx, `SELECT COALESCE(jsonb_agg(to_jsonb(q) ORDER BY owner_principal_id,request_id),'[]')::text
FROM dot.request_results q WHERE repository_id=$1 AND strand_id=$2 AND request_id<>$3`,
				append(scopeArgs(empty.scope), sqlID(key))...).Scan(&oldOnly); e != nil || oldOnly != before[5] {
				t.Fatal("empty candidate rewrote earlier receipts", oldOnly, e)
			}
		}
		noOp(empty.base, nil, "NO_CHANGES")
		noOp(empty.base, metadata, "METADATA_ONLY")
		before := state(empty.scope)
		bodyA, bodyB := []byte("first writer A"), []byte("first writer B")
		pa, pb := add(empty, nil, "first-a.md", bodyA), add(empty, nil, "first-b.md", bodyB)
		gate, e := observer.Begin(ctx)
		if e != nil {
			t.Fatal(e)
		}
		defer gate.Rollback(ctx)
		if _, e := gate.Exec(ctx, "SELECT 1 FROM dot.strands WHERE repository_id=$1 AND strand_id=$2 FOR UPDATE", scopeArgs(empty.scope)...); e != nil {
			t.Fatal(e)
		}
		ca, cb := make(chan raceResponse, 1), make(chan raceResponse, 1)
		go func() { o, e := commit(a, empty.scope, pa); ca <- raceResponse{o, e} }()
		go func() { o, e := commit(b, empty.scope, pb); cb <- raceResponse{o, e} }()
		awaitSQLWait(t, ctx, lockObserver, int32(c1.PgConn().PID()), int32(c2.PgConn().PID()))
		if e := gate.Commit(ctx); e != nil {
			t.Fatal(e)
		}
		win, lose := receiveRace(t, ctx, ca), receiveRace(t, ctx, cb)
		winner, loser, path, body := pa, pb, "first-a.md", bodyA
		if lose.out.Status == "ACCEPTED" {
			win, lose, winner, loser, path, body = lose, win, pb, pa, "first-b.md", bodyB
		}
		if win.err != nil || lose.err != nil || win.out.Status != "ACCEPTED" || win.out.Accepted == nil ||
			win.out.Accepted.Sequence != 1 || lose.out.Status != "NOT_ACCEPTED" || lose.out.Reason != "CONFLICT" ||
			lose.out.Accepted != nil {
			t.Fatal("first write must have exactly one winner", win, lose)
		}
		checkDelta(empty, before, win.out, winner, path, body, &loser)
		checkBytes(empty.scope, *win.out.Accepted, path, body)
		old, e := reader.Snapshot(ctx, empty.scope, empty.base)
		if e != nil || len(old) != 0 {
			t.Fatal("original Genesis changed", old, e)
		}
		noOp(empty.base, nil, "CONFLICT")
		noOp(empty.base, metadata, "CONFLICT")
		checkCounts(empty.scope, counts{1, 2, 1, 1, 1, 6})
		if all() != peers {
			t.Fatal("empty-Strand cases changed unrelated scopes")
		}
		t.Log("E6_S1_EMPTY_FIRST_WRITE complete genesis_noop=true metadata_only=true one_winner=true stale_noop_conflict=true exact_sql_delta=true")
	}
	for _, s := range []history.Scope{left.scope, right.scope, other.scope} {
		if e := reader.Verify(ctx, s); e != nil {
			t.Fatal(e)
		}
	}
}

func observerForE5Wait(t *testing.T, ctx context.Context) *pgx.Conn {
	t.Helper()
	c, e := pgx.Connect(ctx, fixtureDSN)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { c.Close(context.Background()) })
	return c
}
