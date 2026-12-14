package store

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
)

func TestPostgresDetails(t *testing.T) {
	if os.Getenv("DOT_E1_PG_FIXTURE") != "1" {
		t.Skip("disposable PG fixture only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	const dsn = "host=/var/run/postgresql user=postgres dbname=postgres sslmode=disable"
	conn, e := pgx.Connect(ctx, dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer conn.Close(ctx)
	admin, e := pgx.Connect(ctx, dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer admin.Close(ctx)
	if _, e = conn.Exec(ctx, "SET ROLE dot_runtime"); e != nil {
		t.Fatal(e)
	}
	r := Reader{Conn: conn}
	s := history.Scope{Repository: fixtureID(1), Strand: fixtureID(2)}
	p6, p7 := Pin{fixtureID(60), 6}, Pin{fixtureID(70), 7}
	pin, e := r.ResolveRevision(ctx, s, fixtureID(60))
	if e != nil || pin != p6 {
		t.Fatal(pin, e)
	}
	detail, e := r.ReadRevision(ctx, s, p7)
	if e != nil || len(detail.Manifest) != 4 || detail.Revision.Count != 3 {
		t.Fatal(detail, e)
	}
	empty := []byte{}
	exact := binding.Metadata([]byte("  fixture R7  "), &empty)
	if !bytes.Equal(detail.Revision.Transaction.Metadata, exact) {
		t.Fatal("exact metadata")
	}
	txd, e := r.ReadTransaction(ctx, s, fixtureID(71))
	if e != nil || txd.Revision.ID != p7.ID || len(txd.Versions) != 3 || !bytes.Equal(txd.Revision.Transaction.Metadata, exact) {
		t.Fatal(txd, e)
	}
	if txd.Versions[0].Asset != fixtureID(43) || txd.Versions[1].Asset != fixtureID(53) || txd.Versions[1].Content != nil || txd.Versions[2].Asset != fixtureID(75) {
		t.Fatal("transaction identities", txd)
	}
	a, e := r.ReadAsset(ctx, s, fixtureID(8))
	if e != nil || len(a) != 3 || a[0].Version != fixtureID(9) || a[2].Content != nil || a[2].Revision != fixtureID(30) {
		t.Fatal(a, e)
	}
	a, e = r.ReadAsset(ctx, s, fixtureID(43))
	if e != nil || len(a) != 2 || a[0].Version != fixtureID(44) || a[1].Version != fixtureID(73) {
		t.Fatal(a, e)
	}
	for _, x := range []struct {
		path string
		data []byte
	}{{"keep.json", []byte("{\"keep\":true}\n")}, {"binary.dat", []byte{0, 255, 1}}, {"facts.md", []byte("updated\n")}, {"new.md", []byte("hello\n")}} {
		_, b, e := r.ReadPath(ctx, s, p7, x.path)
		if e != nil || !bytes.Equal(b, x.data) {
			t.Fatalf("path %s: %x %v", x.path, b, e)
		}
	}
	old, b, e := r.ReadPath(ctx, s, p6, "empty.md")
	if e != nil || old.Version != fixtureID(54) || len(b) != 0 {
		t.Fatal(old, b, e)
	}
	if _, _, e = r.ReadPath(ctx, s, p7, "empty.md"); !errors.Is(e, ErrUnavailable) {
		t.Fatal("deleted path", e)
	}
	diff, e := r.Diff(ctx, s, p6, p7)
	if e != nil || len(diff) != 3 || diff[0].Path != "empty.md" || diff[0].Operation != 3 || diff[1].Operation != 2 || diff[2].Operation != 1 {
		t.Fatal(diff, e)
	}
	before, e := r.ReadRevision(ctx, s, p6)
	if e != nil || before.Manifest["keep.json"] != detail.Manifest["keep.json"] || before.Manifest["binary.dat"] != detail.Manifest["binary.dat"] {
		t.Fatal("unchanged versions", e)
	}
	for _, tc := range []struct {
		from, to byte
		op       string
		n        int
	}{{9, 23, "MODIFIED", 1}, {23, 33, "DELETED", 1}, {33, 23, "ADDED", 1}, {9, 44, "DIFFERENT_IDENTITIES", 2}, {33, 33, "UNCHANGED", 0}, {33, 44, "DIFFERENT_IDENTITIES", 1}} {
		d, e := r.DiffVersions(ctx, s, fixtureID(tc.from), fixtureID(tc.to))
		if e != nil || d.Operation != tc.op || len(d.Changes) != tc.n || d.From.Version != fixtureID(tc.from) || d.To.Version != fixtureID(tc.to) {
			t.Fatal(d, e)
		}
	}
	two := uint64(2)
	log, e := r.Log(ctx, s, p7, &two)
	if e != nil || len(log.Entries) != 2 || log.Entries[0].Sequence != 7 || log.Entries[1].Sequence != 6 || log.Entries[1].BaseRevisionID != fixtureID(50) {
		t.Fatal(log, e)
	}
	log, e = r.Log(ctx, s, Pin{fixtureID(50), 5}, &two)
	if e != nil || len(log.Entries) != 2 || log.Entries[0].Sequence != 5 || log.Entries[1].Sequence != 4 {
		t.Fatal(log, e)
	}
	log, e = r.Log(ctx, s, Pin{fixtureID(5), 0}, nil)
	if e != nil || len(log.Entries) != 0 {
		t.Fatal(log, e)
	}
	log, e = r.Log(ctx, s, p7, nil)
	if e != nil || len(log.Entries) != 7 || log.Entries[6].BaseRevisionID != fixtureID(5) {
		t.Fatal(log, e)
	}
	for _, other := range []history.Scope{{Repository: s.Repository, Strand: fixtureID(81)}, {Repository: fixtureID(80), Strand: fixtureID(88)}} {
		if e = r.Verify(ctx, other); e != nil {
			t.Fatal("other strand verify", e)
		}
		if _, _, e = r.ReadVersion(ctx, other, fixtureID(9)); !errors.Is(e, ErrUnavailable) {
			t.Fatal("cross version", e)
		}
		if _, e = r.ReadAsset(ctx, other, fixtureID(8)); !errors.Is(e, ErrUnavailable) {
			t.Fatal("cross asset", e)
		}
		if _, e = r.ReadTransaction(ctx, other, fixtureID(7)); !errors.Is(e, ErrUnavailable) {
			t.Fatal("cross transaction", e)
		}
		if _, e = r.ResolveRevision(ctx, other, fixtureID(6)); !errors.Is(e, ErrUnavailable) {
			t.Fatal("cross revision", e)
		}
	}
	snapshot, e := r.ReadSnapshotBytes(ctx, s, p7)
	if e != nil || len(snapshot) != 4 || !bytes.Equal(snapshot["binary.dat"].Bytes, []byte{0, 255, 1}) || snapshot["keep.json"].Entry != detail.Manifest["keep.json"] {
		t.Fatal("full byte snapshot", snapshot, e)
	}
	// Actual returned byte damage must block complete snapshot and scoped reuse.
	hash := binding.Hash([]byte("hello\n"))
	if _, e = admin.Exec(ctx, "UPDATE dot.contents SET bytes=$1 WHERE repository_id=$2 AND strand_id=$3 AND digest=$4", []byte("wrong\n"), sqlID(s.Repository), sqlID(s.Strand), hash[:]); e != nil {
		t.Fatal(e)
	}
	if partial, e := r.ReadSnapshotBytes(ctx, s, p7); !errors.Is(e, history.ErrIntegrity) || partial != nil {
		t.Fatal("partial byte snapshot", partial, e)
	}
	tx, e := conn.Begin(ctx)
	if e != nil {
		t.Fatal(e)
	}
	reuse := ReuseContent(ctx, tx, s, history.Content{Digest: hash, Length: 6}, nil)
	if e = tx.Rollback(ctx); e != nil {
		t.Fatal(e)
	}
	if !errors.Is(reuse, history.ErrIntegrity) {
		t.Fatal("corrupt reuse", reuse)
	}
	sibling := history.Scope{Repository: s.Repository, Strand: fixtureID(81)}
	if _, b, e := r.ReadPath(ctx, sibling, Pin{fixtureID(83), 1}, "facts.md"); e != nil || string(b) != "hello\n" {
		t.Fatal("cross-strand content leak", b, e)
	}
	if _, e = admin.Exec(ctx, "UPDATE dot.contents SET bytes=$1 WHERE repository_id=$2 AND strand_id=$3 AND digest=$4", []byte("hello\n"), sqlID(s.Repository), sqlID(s.Strand), hash[:]); e != nil {
		t.Fatal(e)
	}
	// A same-length historical change cannot be hidden behind a small log limit.
	if _, e = admin.Exec(ctx, "UPDATE dot.assets SET path='replaced.md' WHERE repository_id=$1 AND strand_id=$2 AND asset_id=$3", sqlID(s.Repository), sqlID(s.Strand), sqlID(fixtureID(8))); e != nil {
		t.Fatal(e)
	}
	if _, e = r.Log(ctx, s, p7, &two); !errors.Is(e, history.ErrIntegrity) {
		t.Fatal("short log bypassed prefix", e)
	}
	if _, e = r.ReadTransaction(ctx, s, fixtureID(99)); !errors.Is(e, history.ErrIntegrity) {
		t.Fatal("missing masked corruption", e)
	}
	if _, e = admin.Exec(ctx, "UPDATE dot.assets SET path='facts.md' WHERE repository_id=$1 AND strand_id=$2 AND asset_id=$3", sqlID(s.Repository), sqlID(s.Strand), sqlID(fixtureID(8))); e != nil {
		t.Fatal(e)
	}
	if _, e = admin.Exec(ctx, "UPDATE dot.strands SET head_seq=6 WHERE repository_id=$1 AND strand_id=$2", sqlID(s.Repository), sqlID(s.Strand)); e != nil {
		t.Fatal(e)
	}
	if _, e = r.Snapshot(ctx, s, p6); !errors.Is(e, history.ErrIntegrity) {
		t.Fatal("tail hidden", e)
	}
	if _, e = admin.Exec(ctx, "UPDATE dot.strands SET head_seq=7 WHERE repository_id=$1 AND strand_id=$2", sqlID(s.Repository), sqlID(s.Strand)); e != nil {
		t.Fatal(e)
	}
	if e = r.Verify(ctx, s); e != nil {
		t.Fatal(e)
	}
}
