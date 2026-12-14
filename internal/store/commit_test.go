package store

import (
	"context"
	"errors"
	"os"
	"sort"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
)

// Independent fixture encoder from DD-02, separate from input decoder and
// planner. The test supplies old identities from independently checked state.
func commitFixture(s history.Scope, owner, req history.UUID, p Pin, base map[string]history.Entry, changes []InputChange, m []byte) ([]byte, binding.Digest) {
	paths := make([]string, 0, len(base))
	for path := range base {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	baseline := binding.Join(binding.Tag("DOT-BASE-MANIFEST-V1"), s.Repository[:], s.Strand[:], p.ID[:], binding.U64(p.Sequence), binding.U64(uint64(len(paths))))
	for _, path := range paths {
		e := base[path]
		baseline = append(baseline, binding.Join(binding.LengthBytes([]byte(path)), e.Asset[:], e.Version[:], e.Content.Digest[:], binding.U64(e.Content.Length))...)
	}
	bd := binding.Hash(baseline)
	old, has := base[".dotignore"]
	var oldRule, newRule *history.Content
	if has {
		c := old.Content
		oldRule = &c
		newRule = &c
	}
	for _, x := range changes {
		if x.Path == ".dotignore" {
			newRule = x.New
		}
	}
	rule := func(c *history.Content) []byte {
		if c == nil {
			return []byte{0}
		}
		return binding.Join([]byte{1}, binding.U64(c.Length), c.Digest[:])
	}
	a := binding.Join(binding.Tag("DOT-ASSET-INPUT-V1"), s.Repository[:], s.Strand[:], owner[:], req[:], p.ID[:], binding.U64(p.Sequence), bd[:], rule(oldRule), rule(newRule), binding.U64(uint64(len(changes))))
	for _, x := range changes {
		a = append(a, binding.Join(binding.LengthBytes([]byte(x.Path)), []byte{x.Operation})...)
		if x.Old != nil {
			a = append(a, binding.Join(x.Old.Asset[:], x.Old.Version[:], x.Old.Content.Digest[:], binding.U64(x.Old.Content.Length))...)
		}
		if x.New != nil {
			a = append(a, binding.Join(x.New.Digest[:], binding.U64(x.New.Length))...)
		}
	}
	return binding.Descriptor(a, m), binding.InputDigest(binding.Hash(a), m)
}

func TestPostgresAtomicCommit(t *testing.T) {
	if os.Getenv("DOT_E1_PG_FIXTURE") != "1" {
		t.Skip("disposable PG fixture only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	const dsn = "host=/var/run/postgresql user=postgres dbname=postgres sslmode=disable"
	admin, e := pgx.Connect(ctx, dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer admin.Close(ctx)
	conn, e := pgx.Connect(ctx, dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer conn.Close(ctx)
	if _, e = conn.Exec(ctx, "SET ROLE dot_runtime"); e != nil {
		t.Fatal(e)
	}
	s := history.Scope{Repository: fixtureID(1), Strand: fixtureID(101)}
	actor := Actor{Principal: fixtureID(3)}
	a := Authority{Conn: conn, Actor: actor}
	reader := Reader{Conn: conn}
	g := Pin{fixtureID(102), 0}
	digest := binding.Hash(binding.Join(binding.Tag("DOT-REVISION-CHANGES-V2"), s.Repository[:], s.Strand[:], g.ID[:], binding.U64(0), binding.U64(0), []byte{0}))
	tx, e := conn.Begin(ctx)
	if e != nil {
		t.Fatal(e)
	}
	defer tx.Rollback(ctx)
	if _, e = tx.Exec(ctx, "INSERT INTO dot.strands(repository_id,strand_id,name,head_seq) VALUES($1,$2,'E2 fixture',0)", scopeArgs(s)...); e != nil {
		t.Fatal(e)
	}
	if _, e = tx.Exec(ctx, "INSERT INTO dot.revisions(repository_id,strand_id,seq,revision_id,change_count,change_digest) VALUES($1,$2,0,$3,0,$4)", append(scopeArgs(s), sqlID(g.ID), digest[:])...); e != nil {
		t.Fatal(e)
	}
	if e = tx.Commit(ctx); e != nil {
		t.Fatal(e)
	}
	// Count actual rows in every acceptance table, including head.
	type counts [6]int64
	state := func() counts {
		t.Helper()
		var v counts
		e := admin.QueryRow(ctx, `SELECT
 (SELECT head_seq FROM dot.strands WHERE repository_id=$1 AND strand_id=$2),
 (SELECT count(*) FROM dot.revisions WHERE repository_id=$1 AND strand_id=$2),
 (SELECT count(*) FROM dot.assets WHERE repository_id=$1 AND strand_id=$2),
 (SELECT count(*) FROM dot.asset_versions WHERE repository_id=$1 AND strand_id=$2),
 (SELECT count(*) FROM dot.contents WHERE repository_id=$1 AND strand_id=$2),
 (SELECT count(*) FROM dot.request_results WHERE repository_id=$1 AND strand_id=$2)`, scopeArgs(s)...).Scan(&v[0], &v[1], &v[2], &v[3], &v[4], &v[5])
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	content := func(b []byte) *history.Content {
		return &history.Content{Digest: binding.Hash(b), Length: uint64(len(b))}
	}
	ruleBytes := []byte("*.tmp\n")
	b := []byte("one\n")
	rule, file := content(ruleBytes), content(b)
	changes := []InputChange{{Path: ".dotignore", Operation: 1, New: rule}, {Path: "facts.md", Operation: 1, New: file}}
	m := binding.Metadata([]byte("first commit"), nil)
	req := fixtureID(103)
	desc, d := commitFixture(s, actor.Principal, req, g, nil, changes, m)
	payload := map[binding.Digest][]byte{rule.Digest: ruleBytes, file.Digest: b}
	start := state()
	if _, e = a.Commit(ctx, s, desc, m, d, map[binding.Digest][]byte{file.Digest: []byte("bad!")}); !errors.Is(e, ErrInvalidInput) || state() != start {
		t.Fatal("bad bytes", e, state())
	}
	accepted, e := a.Commit(ctx, s, desc, m, d, payload)
	if e != nil || accepted.Status != "ACCEPTED" || accepted.Accepted == nil || accepted.Accepted.Sequence != 1 {
		t.Fatal(accepted, e)
	}
	if state() != (counts{1, 2, 2, 2, 2, 1}) {
		t.Fatal(state())
	}
	p := *accepted.Accepted
	if e = reader.Verify(ctx, s); e != nil {
		t.Fatal(e)
	}
	base, e := reader.Snapshot(ctx, s, p)
	if e != nil || len(base) != 2 {
		t.Fatal(base, e)
	}
	if _, data, e := reader.ReadPath(ctx, s, p, "facts.md"); e != nil || string(data) != "one\n" {
		t.Fatal(data, e)
	}
	original := state()
	replay, e := a.Commit(ctx, s, desc, m, d, nil)
	if e != nil || replay.Accepted == nil || *replay.Accepted != p || *replay.Transaction != *accepted.Transaction || state() != original {
		t.Fatal(replay, e, state())
	}
	changedMetadata := binding.Metadata([]byte("changed"), nil)
	otherDesc, otherDigest := commitFixture(s, actor.Principal, req, g, nil, changes, changedMetadata)
	if _, e = a.Commit(ctx, s, otherDesc, changedMetadata, otherDigest, payload); !errors.Is(e, ErrBindingMismatch) || state() != original {
		t.Fatal("binding mismatch", e)
	}
	// A new excluded path must fail without publishing content or terminal.
	excluded := []InputChange{{Path: "bad.tmp", Operation: 1, New: file}}
	x, xd := commitFixture(s, actor.Principal, fixtureID(104), p, base, excluded, m)
	if _, e = a.Commit(ctx, s, x, m, xd, nil); !errors.Is(e, ErrInvalidInput) || state() != original {
		t.Fatal("excluded path", e)
	}
	// Inject real SQL error AFTER revision/asset/content writes using a
	// test-only admin trigger on terminal insertion. No runtime fault hook.
	if _, e = admin.Exec(ctx, `CREATE FUNCTION dot.e2_fixture_fail() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN IF NEW.strand_id='00000000-0000-4000-8000-000000000065'::uuid THEN RAISE EXCEPTION 'E2 fixture terminal insertion fault'; END IF; RETURN NEW; END$$; CREATE TRIGGER e2_fixture_fail BEFORE INSERT ON dot.request_results FOR EACH ROW EXECUTE FUNCTION dot.e2_fixture_fail()`); e != nil {
		t.Fatal(e)
	}
	cleanup := func() {
		if _, e := admin.Exec(ctx, "DROP TRIGGER IF EXISTS e2_fixture_fail ON dot.request_results; DROP FUNCTION IF EXISTS dot.e2_fixture_fail()"); e != nil {
			t.Fatal(e)
		}
	}
	defer cleanup()
	b2 := []byte("two\n")
	c2 := content(b2)
	old := base["facts.md"]
	mod := []InputChange{{Path: "facts.md", Operation: 2, Old: &old, New: c2}}
	y, yd := commitFixture(s, actor.Principal, fixtureID(105), p, base, mod, m)
	if _, e = a.Commit(ctx, s, y, m, yd, map[binding.Digest][]byte{c2.Digest: b2}); !errors.Is(e, ErrUnknown) || state() != original {
		t.Fatal("partial state after SQL fault", e, state())
	}
	if e = reader.Verify(ctx, s); e != nil {
		t.Fatal(e)
	}
	cleanup()
	out, e := a.Commit(ctx, s, y, m, yd, map[binding.Digest][]byte{c2.Digest: b2})
	if e != nil || out.Accepted == nil || out.Accepted.Sequence != 2 {
		t.Fatal(out, e)
	}
	newer, e := reader.Snapshot(ctx, s, *out.Accepted)
	if e != nil || newer["facts.md"].Asset != old.Asset || newer["facts.md"].Version == old.Version {
		t.Fatal(newer, e)
	}
	if state() != (counts{2, 3, 2, 3, 3, 2}) {
		t.Fatal(state())
	}
	// Original accepted replay after head advanced.
	replay, e = a.Commit(ctx, s, desc, m, d, nil)
	if e != nil || *replay.Accepted != p {
		t.Fatal(replay, e)
	}
	// Stale bound request terminal, no accepted change.
	stale, sd := commitFixture(s, actor.Principal, fixtureID(106), p, base, mod, m)
	rejected, e := a.Commit(ctx, s, stale, m, sd, nil)
	if e != nil || rejected.Status != "NOT_ACCEPTED" || rejected.Reason != "CONFLICT" || state() != (counts{2, 3, 2, 3, 3, 3}) {
		t.Fatal(rejected, e, state())
	}
	no, nd := commitFixture(s, actor.Principal, fixtureID(107), *out.Accepted, newer, nil, nil)
	rejected, e = a.Commit(ctx, s, no, nil, nd, nil)
	if e != nil || rejected.Reason != "NO_CHANGES" {
		t.Fatal(rejected, e)
	}
	meta, md := commitFixture(s, actor.Principal, fixtureID(108), *out.Accepted, newer, nil, m)
	rejected, e = a.Commit(ctx, s, meta, m, md, nil)
	if e != nil || rejected.Reason != "METADATA_ONLY" || state() != (counts{2, 3, 2, 3, 3, 5}) {
		t.Fatal(rejected, e, state())
	}
	if e = reader.Verify(ctx, s); e != nil {
		t.Fatal(e)
	}
}
