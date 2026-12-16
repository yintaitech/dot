package registrydb

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRepositoryLocalIsolationAndIntent(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	create := func(instance string) (string, *RepoDB, RepoMeta) {
		p := filepath.Join(t.TempDir(), "registry.sqlite")
		if e := os.WriteFile(p, nil, 0600); e != nil {
			t.Fatal(e)
		}
		m := RepoMeta{Instance: instance, Repository: "00000000-0000-4000-8000-000000000001", ConfigDigest: "isolated-test"}
		d, e := InitializeRepo(ctx, p, m)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { d.Close() })
		return p, d, m
	}
	p, a, am := create("00000000-0000-4000-8000-000000000002")
	_, b, _ := create("00000000-0000-4000-8000-000000000003")
	w := WorkspaceRow{ID: "00000000-0000-4000-8000-000000000004", Name: "customer", Strand: "00000000-0000-4000-8000-000000000005", Phase: "ADD_INTENT", Root: []byte("anchor")}
	add := func(tx *sql.Tx) error {
		if e := ReserveLocal(ctx, tx, w); e != nil {
			return e
		}
		_, e := tx.ExecContext(ctx, "INSERT INTO add_intent VALUES(?,?,?)", w.ID, "00000000-0000-4000-8000-000000000006", []byte("intent"))
		return e
	}
	// Hold A's SQLite write transaction and synchronously create the same
	// named member in a different Repo instance. No global database lock.
	if e := a.Write(ctx, func(tx *sql.Tx) error {
		if e := add(tx); e != nil {
			return e
		}
		return b.Write(ctx, add)
	}); e != nil {
		t.Fatal(e)
	}
	if e := a.Write(ctx, add); e == nil {
		t.Fatal("duplicate local workspace accepted")
	}
	if e := a.VerifyRepo(ctx); e != nil {
		t.Fatal(e)
	}
	if e := b.VerifyRepo(ctx); e != nil {
		t.Fatal(e)
	}
	if e := a.Close(); e != nil {
		t.Fatal(e)
	}
	reopened, e := OpenRepo(ctx, p, am)
	if e != nil {
		t.Fatal(e)
	}
	defer reopened.Close()
	got, e := reopened.Workspace(ctx, w.Name)
	if e != nil || got.Phase != "ADD_INTENT" || got.Strand != w.Strand {
		t.Fatal(got, e)
	}
	am.Instance = "00000000-0000-4000-8000-000000000099"
	if d, e := OpenRepo(ctx, p, am); e == nil {
		d.Close()
		t.Fatal("wrong repository instance adopted")
	}
}
