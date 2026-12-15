package registrydb

import (
	"context"
	"database/sql"
	"testing"
)

func TestObservationResumeAndWatermarkRegression(t *testing.T) {
	ctx := context.Background()
	p, d := fixture(t)
	c := id(91)
	if e := d.Write(ctx, func(tx *sql.Tx) error {
		_, e := tx.Exec("INSERT INTO collection(id,path,body,blocked) VALUES(?,?,?,0)", c, "/repo", []byte("scope"))
		return e
	}); e != nil {
		t.Fatal(e)
	}
	observe := func(a byte, n int64) (Observation, Generation) {
		t.Helper()
		o := Observation{Path: "/repo", Attempt: id(a), Scope: []byte("verified scope")}
		if e := d.Write(ctx, func(tx *sql.Tx) error { return BeginObservation(ctx, tx, o) }); e != nil {
			t.Fatal(e)
		}
		o.Count = sql.NullInt64{Int64: n, Valid: true}
		o.Digest = make([]byte, 32)
		o.Digest[31] = a
		g := Generation{ID: o.Attempt, Collection: c, Digest: o.Digest, Count: int(n)}
		if e := d.Write(ctx, func(tx *sql.Tx) error {
			if e := VerifyObservation(ctx, tx, o); e != nil {
				return e
			}
			return BeginGeneration(ctx, tx, o.Path, g)
		}); e != nil {
			t.Fatal(e)
		}
		return o, g
	}
	publish := func(o Observation, g Generation, old []byte) error {
		return d.Write(ctx, func(tx *sql.Tx) error {
			if e := RejectRegression(ctx, tx, old, g.ID); e != nil {
				return e
			}
			if e := SealGeneration(ctx, tx, g.ID, g.Digest, g.Count); e != nil {
				return e
			}
			if _, e := tx.Exec("UPDATE collection SET observed=? WHERE id=?", g.ID, c); e != nil {
				return e
			}
			return FinishObservation(ctx, tx, o.Path, o.Attempt)
		})
	}
	member := func(n byte, seq int64) Member {
		return Member{Strand: id(n), Revision: id(n + 50), Sequence: seq, Name: "customer"}
	}
	o, g := observe(1, 2)
	if e := d.Write(ctx, func(tx *sql.Tx) error { return StageMembers(ctx, tx, g.ID, []Member{member(11, 1)}) }); e != nil {
		t.Fatal(e)
	}
	if e := publish(o, g, nil); e == nil {
		t.Fatal("partial published")
	}
	other, e := Open(ctx, p, "anchor")
	if e != nil {
		t.Fatal(e)
	}
	defer other.Close()
	if got, e := other.Observation(ctx, o.Path); e != nil || got.Count.Int64 != 2 {
		t.Fatal(got, e)
	}
	if e = other.Write(ctx, func(tx *sql.Tx) error {
		return BeginObservation(ctx, tx, Observation{Path: o.Path, Attempt: id(7), Scope: o.Scope})
	}); e == nil {
		t.Fatal("pending observation replaced")
	}
	if e = other.Write(ctx, func(tx *sql.Tx) error { return StageMembers(ctx, tx, g.ID, []Member{member(11, 1), member(12, 1)}) }); e != nil {
		t.Fatal(e)
	}
	if e = publish(o, g, nil); e != nil {
		t.Fatal(e)
	}
	o2, g2 := observe(2, 3)
	if e = d.Write(ctx, func(tx *sql.Tx) error {
		return StageMembers(ctx, tx, g2.ID, []Member{member(11, 1), member(12, 1), member(13, 2)})
	}); e != nil {
		t.Fatal(e)
	}
	if e = publish(o2, g2, g.ID); e != nil {
		t.Fatal(e)
	}
	o3, g3 := observe(3, 2)
	if e = d.Write(ctx, func(tx *sql.Tx) error { return StageMembers(ctx, tx, g3.ID, []Member{member(11, 1), member(12, 1)}) }); e != nil {
		t.Fatal(e)
	}
	if e = publish(o3, g3, g2.ID); e == nil {
		t.Fatal("catalog shrink accepted")
	}
	if got, e := other.Observation(ctx, o.Path); e != nil || got.Count.Int64 != 2 {
		t.Fatal("regression erased pending evidence", got, e)
	}
}
