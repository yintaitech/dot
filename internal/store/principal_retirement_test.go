package store

import (
	"context"
	"errors"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
)

func TestPostgresPrincipalRetirementInvariants(t *testing.T) {
	if os.Getenv("DOT_E1_PG_FIXTURE") != "1" {
		t.Skip("disposable PG fixture only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()
	open := func(role string) *pgx.Conn {
		t.Helper()
		conn, err := pgx.Connect(ctx, fixtureDSN)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close(context.Background()) })
		if role != "" {
			if _, err := conn.Exec(ctx, "SET ROLE "+role); err != nil {
				t.Fatal(err)
			}
		}
		return conn
	}
	root, bootstrap, retiring := open(""), open("dot_bootstrap"), open("dot_bootstrap")
	repo, manager := fixtureID(1), fixtureID(3)
	admin := Authority{Conn: open("dot_runtime"), Actor: Actor{Principal: manager}}
	create := func(name string) history.UUID {
		p, err := BootstrapPrincipal(ctx, bootstrap, name)
		if err != nil {
			t.Fatal(err)
		}
		id, err := history.ParseUUID(p.PrincipalID)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	type querier interface {
		QueryRow(context.Context, string, ...any) pgx.Row
	}
	retire := func(q querier, id history.UUID) (string, error) {
		var status string
		err := q.QueryRow(ctx, "SELECT dot.retire_principal($1,$2)", sqlID(id), sqlID(manager)).Scan(&status)
		return status, err
	}
	waitLock := func(c *pgx.Conn) {
		wait, stop := context.WithTimeout(ctx, 5*time.Second)
		defer stop()
		for {
			var blocking bool
			err := root.QueryRow(wait, "SELECT COALESCE((SELECT wait_event_type='Lock' FROM pg_stat_activity WHERE pid=$1),false)", int32(c.PgConn().PID())).Scan(&blocking)
			if err != nil {
				t.Fatal(err)
			}
			if blocking {
				return
			}
			select {
			case <-time.After(10 * time.Millisecond):
			case <-wait.Done():
				t.Fatal("concurrent operation never waited for the row lock")
			}
		}
	}
	// Both relative orders must produce exactly one permissible result.
	first := create("retirement fixture grant first")
	grantTx, err := admin.Conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer grantTx.Rollback(ctx)
	if _, err = grantTx.Exec(ctx, "INSERT INTO dot.repository_grants(repository_id,principal_id,role) VALUES($1,$2,2)", sqlID(repo), sqlID(first)); err != nil {
		t.Fatal(err)
	}
	retireDone := make(chan error, 1)
	go func() {
		s, e := retire(retiring, first)
		if e == nil && s != "HAS_REPOSITORY_GRANTS" {
			e = errors.New("expected committed grant to block retirement")
		}
		retireDone <- e
	}()
	waitLock(retiring)
	if err = grantTx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err = <-retireDone; err != nil {
		t.Fatal(err)
	}
	if err = admin.SetRepositoryGrant(ctx, repo, first, NoRole); err != nil {
		t.Fatal(err)
	}

	second := create("retirement fixture retire first")
	retireTx, err := retiring.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer retireTx.Rollback(ctx)
	if s, e := retire(retireTx, second); e != nil || s != "RETIRED" {
		t.Fatal(s, e)
	}
	grantDone := make(chan error, 1)
	go func() { grantDone <- admin.SetRepositoryGrant(ctx, repo, second, Operator) }()
	waitLock(admin.Conn)
	if err = retireTx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err = <-grantDone; err == nil {
		t.Fatal("grant was created for inactive Principal")
	}
	var grants int
	if err = root.QueryRow(ctx, "SELECT count(*) FROM dot.repository_grants WHERE principal_id=$1", sqlID(second)).Scan(&grants); err != nil || grants != 0 {
		t.Fatal(grants, err)
	}
	t.Log("DOT_PRINCIPAL_RETIREMENT_PG_SERIALIZED grant_first=true retire_first=true")

	owner := create("retirement fixture historical operator")
	if err = admin.SetRepositoryGrant(ctx, repo, owner, Operator); err != nil {
		t.Fatal(err)
	}
	scope, base, err := admin.CreateStrand(ctx, repo, "retirement historical owner regression")
	if err != nil {
		t.Fatal(err)
	}
	ownerAuth := Authority{Conn: open("dot_runtime"), Actor: Actor{Principal: owner}}
	key, err := history.AllocateUUID()
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte("immutable historical revision\n")
	content := history.Content{Digest: binding.Hash(payload), Length: uint64(len(payload))}
	approvalContext := []byte("original approval context")
	metadata := binding.Metadata([]byte("retirement history"), &approvalContext)
	desc, digest := commitFixture(scope, owner, key, base, nil, []InputChange{{Path: "facts.md", Operation: 1, New: &content}}, metadata)
	accepted, err := ownerAuth.Commit(ctx, scope, desc, metadata, digest, map[binding.Digest][]byte{content.Digest: payload})
	if err != nil || accepted.Status != "ACCEPTED" || accepted.Accepted == nil {
		t.Fatal(accepted, err)
	}
	readSQL := func() string {
		t.Helper()
		var record string
		err := root.QueryRow(ctx, `SELECT jsonb_build_array(to_jsonb(r),to_jsonb(q), p.display_label)::text
   FROM dot.revisions r JOIN dot.request_results q USING (repository_id,strand_id,owner_principal_id,request_id)
   JOIN dot.principals p ON p.principal_id=r.owner_principal_id
   WHERE r.repository_id=$1 AND r.strand_id=$2 AND r.request_id=$3`, append(scopeArgs(scope), sqlID(key))...).Scan(&record)
		if err != nil {
			t.Fatal(err)
		}
		return record
	}
	before := readSQL()
	if err = admin.SetRepositoryGrant(ctx, repo, owner, NoRole); err != nil {
		t.Fatal(err)
	}
	if s, e := retire(retiring, owner); e != nil || s != "RETIRED" {
		t.Fatal(s, e)
	}
	if err = RequireActivePrincipal(ctx, ownerAuth.Conn, owner); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	for _, op := range []func(context.Context, history.Scope, history.UUID, history.UUID) (Outcome, error){admin.Result, admin.Resolve} {
		r, e := op(ctx, scope, owner, key)
		if e != nil || !reflect.DeepEqual(accepted, r) {
			t.Fatal(r, e)
		}
	}
	if err = admin.AdmitRead(ctx, scope); err != nil {
		t.Fatal(err)
	}
	files, err := (Reader{Conn: admin.Conn}).ReadSnapshotBytes(ctx, scope, *accepted.Accepted)
	if err != nil || string(files["facts.md"].Bytes) != string(payload) {
		t.Fatal(files, err)
	}
	if _, err = ownerAuth.Result(ctx, scope, owner, key); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if got := readSQL(); got != before {
		t.Fatal("accepted transaction or historical identity changed")
	}
	t.Log("DOT_PRINCIPAL_RETIREMENT_HISTORY immutable_receipt=true scoped_admin_result_resolve=true exact_snapshot=true label_preserved=true")
}
