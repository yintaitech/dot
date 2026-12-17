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

func TestPostgresE63AuthorityAssetBoundary(t *testing.T) {
	if os.Getenv("DOT_E6_RESOURCE_BOUNDARIES") != "1" || os.Getenv("DOT_E1_PG_FIXTURE") != "1" {
		t.Skip("explicit disposable E6 resources PG profile")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	db, err := pgx.Connect(ctx, fixtureDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)
	c := fixtureRuntime(t, ctx)
	owner := fixtureID(3)
	auth := Authority{Conn: c, Actor: Actor{Principal: owner}}
	scope, g, err := auth.CreateStrand(ctx, fixtureID(1), "e63-authority-asset-bytes")
	if err != nil {
		t.Fatal(err)
	}
	exact := 16 * 1024 * 1024
	if exact != history.MaxAssetBytes {
		t.Fatal("L01 contract changed")
	}
	body := bytes.Repeat([]byte{0, 0x7f, 0x80, 0xff}, exact/4)
	ct := history.Content{Length: uint64(len(body)), Digest: binding.Hash(body)}
	id := func() history.UUID {
		t.Helper()
		k, e := history.AllocateUUID()
		if e != nil {
			t.Fatal(e)
		}
		return k
	}
	meta := binding.Metadata([]byte("L01 one exact binary asset"), nil)
	input, h := commitFixture(scope, owner, id(), g, nil, []InputChange{{Path: "exact.bin", Operation: 1, New: &ct}}, meta)
	got, err := auth.Commit(ctx, scope, input, meta, h, map[binding.Digest][]byte{ct.Digest: body})
	if err != nil || got.Status != "ACCEPTED" || got.Accepted == nil || got.Accepted.Sequence != 1 {
		t.Fatal("exact bytes not accepted", got, err)
	}
	observe := func() string {
		t.Helper()
		var snapshot string
		if err := db.QueryRow(ctx, `
SELECT jsonb_build_array(
 (SELECT to_jsonb(s) FROM dot.strands s WHERE repository_id=$1 AND strand_id=$2),
 (SELECT jsonb_agg(to_jsonb(r) ORDER BY seq) FROM dot.revisions r WHERE repository_id=$1 AND strand_id=$2),
 (SELECT jsonb_agg(to_jsonb(a) ORDER BY asset_id) FROM dot.assets a WHERE repository_id=$1 AND strand_id=$2),
 (SELECT jsonb_agg(to_jsonb(v) ORDER BY asset_id,seq) FROM dot.asset_versions v WHERE repository_id=$1 AND strand_id=$2),
 (SELECT jsonb_agg(jsonb_build_array(encode(digest,'hex'),byte_length,encode(sha256(bytes),'hex')) ORDER BY digest) FROM dot.contents WHERE repository_id=$1 AND strand_id=$2),
 (SELECT jsonb_agg(to_jsonb(q) ORDER BY owner_principal_id,request_id) FROM dot.request_results q WHERE repository_id=$1 AND strand_id=$2))::text`, scopeArgs(scope)...).Scan(&snapshot); err != nil {
			t.Fatal(err)
		}
		return snapshot
	}
	var length int64
	var sqlDigest []byte
	if err := db.QueryRow(ctx, "SELECT byte_length,sha256(bytes) FROM dot.contents WHERE repository_id=$1 AND strand_id=$2", scopeArgs(scope)...).Scan(&length, &sqlDigest); err != nil ||
		length != int64(exact) || !bytes.Equal(sqlDigest, ct.Digest[:]) {
		t.Fatal("independent persisted bytes mismatch", length, err)
	}
	reader := Reader{Conn: c}
	pin := *got.Accepted
	manifest, err := reader.Snapshot(ctx, scope, pin)
	if err != nil || len(manifest) != 1 || manifest["exact.bin"].Content != ct {
		t.Fatal(manifest, err)
	}
	before := observe()
	over := append(body, 0x01)
	nc := history.Content{Length: uint64(len(over)), Digest: binding.Hash(over)}
	key := id()
	input, h = commitFixture(scope, owner, key, pin, manifest, []InputChange{{Path: "oversize.bin", Operation: 1, New: &nc}}, meta)
	bad, err := auth.Commit(ctx, scope, input, meta, h, map[binding.Digest][]byte{nc.Digest: over})
	if !errors.Is(err, history.ErrLimit) || bad.Status != "" || observe() != before {
		t.Fatal("one-byte excess changed authority state", bad, err)
	}
	out, err := auth.Result(ctx, scope, owner, key)
	if err != nil || out.Status != "UNKNOWN" || observe() != before {
		t.Fatal("oversize disposition fabricated a terminal", out, err)
	}
	if err := reader.Verify(ctx, scope); err != nil {
		t.Fatal(err)
	}
	t.Log("E6_L01_AUTHORITY_FILE complete exact=16777216 excess=16777217 exact_binary=true unchanged_on_refusal=true")
}
