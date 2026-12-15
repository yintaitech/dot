package registrydb

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func id(n byte) []byte {
	b := make([]byte, 16)
	b[15] = n
	return b
}
func fixture(t *testing.T) (string, *DB) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "registry.sqlite")
	if e := os.WriteFile(p, nil, 0600); e != nil {
		t.Fatal(e)
	}
	d, e := Initialize(context.Background(), p, id(90), "anchor")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { d.Close() })
	return p, d
}

func TestQuotaReservationReopenAndConversion(t *testing.T) {
	ctx := context.Background()
	path, d := fixture(t)
	collection := id(10)
	if e := d.Write(ctx, func(tx *sql.Tx) error {
		if _, e := tx.Exec("INSERT INTO collection(id,path,body,blocked) VALUES(?,?,?,0)", collection, "/repo", []byte("collection")); e != nil {
			return e
		}
		return reserveClaimsLimit(ctx, tx, []Claim{
			{Path: "/ordinary", Workspace: id(1), Phase: "INITIALIZING", Body: []byte("initial")},
			{Path: "/repo/a", Workspace: id(2), Collection: collection, Strand: id(20), Phase: "RESERVED", Body: []byte("reserved")},
			{Path: "/repo/b", Workspace: id(3), Collection: collection, Strand: id(21), Phase: "RESERVED", Body: []byte("reserved")},
		}, 3)
	}); e != nil {
		t.Fatal(e)
	}
	other, e := Open(ctx, path, "anchor")
	if e != nil {
		t.Fatal(e)
	}
	defer other.Close()
	if e = other.Write(ctx, func(tx *sql.Tx) error {
		return reserveClaimsLimit(ctx, tx, []Claim{{Path: "/outside", Workspace: id(4), Phase: "INITIALIZING", Body: []byte("other")}}, 3)
	}); !errors.Is(e, ErrLimit) {
		t.Fatalf("quota stolen: %v", e)
	}
	if e = other.Write(ctx, func(tx *sql.Tx) error {
		return ConvertClaim(ctx, tx, "/repo/a", id(2), "RESERVED", "CREATING", []byte("exact intent"))
	}); e != nil {
		t.Fatal(e)
	}
	if e = d.Write(ctx, func(tx *sql.Tx) error {
		if e := ConvertClaim(ctx, tx, "/repo/a", id(2), "CREATING", "INITIALIZING", []byte("initial")); e != nil {
			return e
		}
		return ConvertClaim(ctx, tx, "/repo/a", id(2), "INITIALIZING", "REGISTERED", []byte("done"))
	}); e != nil {
		t.Fatal(e)
	}
	if c, e := other.Claim(ctx, "/repo/a"); e != nil || c.Phase != "REGISTERED" || string(c.Body) != "done" {
		t.Fatal(c, e)
	}
	if e = d.Verify(ctx); e != nil {
		t.Fatal(e)
	}
	if e = other.Write(ctx, func(tx *sql.Tx) error {
		return reserveClaimsLimit(ctx, tx, []Claim{{Path: "/outside", Workspace: id(4), Phase: "INITIALIZING", Body: []byte("other")}}, 3)
	}); !errors.Is(e, ErrLimit) {
		t.Fatalf("conversion freed quota: %v", e)
	}
}
func TestFailedBatchRollsBackCounterAndPlan(t *testing.T) {
	ctx := context.Background()
	_, d := fixture(t)
	e := d.Write(ctx, func(tx *sql.Tx) error {
		return ReserveClaims(ctx, tx, []Claim{
			{Path: "/a", Workspace: id(1), Phase: "RESERVED", Body: []byte("reserved")},
			{Path: "/b", Workspace: id(1), Phase: "RESERVED", Body: []byte("conflict")},
		})
	})
	if e == nil {
		t.Fatal("duplicate identity allowed")
	}
	if _, e = d.Claim(ctx, "/a"); !errors.Is(e, sql.ErrNoRows) {
		t.Fatal(e)
	}
	if e = d.Verify(ctx); e != nil {
		t.Fatal(e)
	}
}
func TestWrongAnchorAndSchema(t *testing.T) {
	ctx := context.Background()
	p, d := fixture(t)
	if a, e := Open(ctx, p, "other"); e == nil {
		a.Close()
		t.Fatal("wrong anchor")
	}
	if a, e := Initialize(ctx, p, id(42), "anchor"); e == nil {
		a.Close()
		t.Fatal("reinitialize existing")
	}
	if e := d.Write(ctx, func(tx *sql.Tx) error { _, e := tx.Exec("CREATE TABLE unexpected(x INTEGER)"); return e }); e != nil {
		t.Fatal(e)
	}
	if a, e := Open(ctx, p, "anchor"); e == nil {
		a.Close()
		t.Fatal("unexpected schema")
	}
}
