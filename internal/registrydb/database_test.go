package registrydb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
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
		return ReserveClaimsLimit(ctx, tx, []Claim{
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
		return ReserveClaimsLimit(ctx, tx, []Claim{{Path: "/outside", Workspace: id(4), Phase: "INITIALIZING", Body: []byte("other")}}, 3)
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
		return ReserveClaimsLimit(ctx, tx, []Claim{{Path: "/outside", Workspace: id(4), Phase: "INITIALIZING", Body: []byte("other")}}, 3)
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

// Injection by SQLite's actual page allocator, not filling the host disk.
// A FULL failure in a writer transaction cannot consume a claim or clear
// previously durable observation evidence.
func TestSQLiteFullRetainsPriorClaimsAndMarker(t *testing.T) {
	ctx := context.Background()
	path, d := fixture(t)
	if e := d.Write(ctx, func(tx *sql.Tx) error {
		if e := ReserveClaims(ctx, tx, []Claim{{Path: "/prior", Workspace: id(1), Phase: "INITIALIZING", Body: []byte("initial")}}); e != nil {
			return e
		}
		return BeginObservation(ctx, tx, Observation{Path: "/repo", Attempt: id(2), Scope: []byte("scope")})
	}); e != nil {
		t.Fatal(e)
	}
	var pages int
	if e := d.QueryRow(ctx, "PRAGMA page_count").Scan(&pages); e != nil {
		t.Fatal(e)
	}
	if e := d.Write(ctx, func(tx *sql.Tx) error {
		if _, e := tx.Exec("PRAGMA max_page_count=" + strconv.Itoa(pages)); e != nil {
			return e
		}
		return ReserveClaims(ctx, tx, []Claim{{Path: "/too-big", Workspace: id(3), Phase: "INITIALIZING", Body: make([]byte, 4<<20)}})
	}); e == nil {
		t.Fatal("allocator quota did not reject")
	}
	other, e := Open(ctx, path, "anchor")
	if e != nil {
		t.Fatal(e)
	}
	defer other.Close()
	if _, e = other.Claim(ctx, "/prior"); e != nil {
		t.Fatal(e)
	}
	if _, e = other.Claim(ctx, "/too-big"); !errors.Is(e, sql.ErrNoRows) {
		t.Fatal("partial claim", e)
	}
	if _, e = other.Observation(ctx, "/repo"); e != nil {
		t.Fatal("lost marker", e)
	}
	if e = other.Verify(ctx); e != nil {
		t.Fatal(e)
	}
}

func TestRegistryIndexedPointAndRangePlans(t *testing.T) {
	ctx := context.Background()
	_, d := fixture(t)
	for _, query := range []string{
		"EXPLAIN QUERY PLAN SELECT workspace FROM claim WHERE path='/example'",
		"EXPLAIN QUERY PLAN SELECT path FROM claim WHERE path>='/example/' AND path<'/example0' LIMIT 1",
		"EXPLAIN QUERY PLAN SELECT path FROM collection WHERE path='/example'",
		"EXPLAIN QUERY PLAN SELECT mount FROM physical_binding WHERE path='/example' AND kind='root'",
	} {
		rows, e := d.Query(ctx, query)
		if e != nil {
			t.Fatal(e)
		}
		found := false
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if e = rows.Scan(&id, &parent, &unused, &detail); e != nil {
				rows.Close()
				t.Fatal(e)
			}
			if strings.Contains(detail, "SEARCH") && strings.Contains(detail, "INDEX") {
				found = true
			}
			if strings.Contains(detail, "SCAN ") {
				rows.Close()
				t.Fatal(query, detail)
			}
		}
		e = rows.Err()
		rows.Close()
		if e != nil || !found {
			t.Fatal(query, e, found)
		}
	}
}

func TestConcurrentAdmissionsShareQuota(t *testing.T) {
	ctx := context.Background()
	path, first := fixture(t)
	second, e := Open(ctx, path, "anchor")
	if e != nil {
		t.Fatal(e)
	}
	defer second.Close()
	start := make(chan struct{})
	results := make(chan error, 2)
	for i, db := range []*DB{first, second} {
		go func(i int, db *DB) {
			<-start
			results <- db.Write(ctx, func(tx *sql.Tx) error {
				return ReserveClaimsLimit(ctx, tx, []Claim{{Path: fmt.Sprintf("/concurrent/%d", i), Workspace: id(byte(i + 1)), Phase: "RESERVED", Body: []byte("claim")}}, 1)
			})
		}(i, db)
	}
	close(start)
	admitted, denied := 0, 0
	for i := 0; i < 2; i++ {
		e := <-results
		if e == nil {
			admitted++
		} else if errors.Is(e, ErrLimit) {
			denied++
		} else {
			t.Fatal(e)
		}
	}
	if admitted != 1 || denied != 1 {
		t.Fatal(admitted, denied)
	}
	if e = first.Verify(ctx); e != nil {
		t.Fatal(e)
	}
}

func TestRegistryOldSchemaVersionRefusedWithoutReset(t *testing.T) {
	ctx := context.Background()
	path, d := fixture(t)
	if e := d.Write(ctx, func(tx *sql.Tx) error {
		if e := ReserveClaimsLimit(ctx, tx, []Claim{{Path: "/original", Workspace: id(4), Phase: "CREATING", Body: []byte("preserve")}}, MaxClaims); e != nil {
			return e
		}
		_, e := tx.Exec("PRAGMA user_version=2")
		return e
	}); e != nil {
		t.Fatal(e)
	}
	if other, e := Open(ctx, path, "anchor"); e == nil {
		other.Close()
		t.Fatal("old version accepted")
	}
	if other, e := Initialize(ctx, path, id(90), "anchor"); e == nil {
		other.Close()
		t.Fatal("old registry overwritten")
	}
	if c, e := d.Claim(ctx, "/original"); e != nil || string(c.Body) != "preserve" {
		t.Fatal(c, e)
	}
}
