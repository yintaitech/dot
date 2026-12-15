package store

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
)

// Actual PG authority accepts a differently bound terminal after the
// advisory need handshake, before our original upload can finish.
func TestPostgresCommitWireBindingRace(t *testing.T) {
	if os.Getenv("DOT_E1_PG_FIXTURE") != "1" {
		t.Skip("disposable PG fixture only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	actor := Actor{Principal: fixtureID(3)}
	a := Authority{Conn: fixtureRuntime(t, ctx), Actor: actor}
	competitor := Authority{Conn: fixtureRuntime(t, ctx), Actor: actor}
	scope, genesis, err := a.CreateStrand(ctx, fixtureID(1), "E3 commit wire binding race")
	if err != nil {
		t.Fatal(err)
	}
	key, err := history.AllocateUUID()
	if err != nil {
		t.Fatal(err)
	}
	id := wire.Identity{AuthorityID: "11111111-1111-4111-8111-111111111111", ActivationID: "22222222-2222-4222-8222-222222222222", PrincipalID: wireUUID(actor.Principal)}
	serving := "v1:" + id.AuthorityID + ":" + id.ActivationID + ":" + strings.Repeat("a", 64)
	q := wire.RecoveryRequest{Operation: "commit", AuthorityID: id.AuthorityID, ActivationID: id.ActivationID, Original: serving, Repository: wireUUID(scope.Repository), Strand: wireUUID(scope.Strand), Owner: id.PrincipalID, Request: wireUUID(key)}
	data := []byte("new bytes")
	c := history.Content{Digest: binding.Hash(data), Length: uint64(len(data))}
	meta := binding.Metadata([]byte("original"), nil)
	desc, digest := commitFixture(scope, actor.Principal, key, genesis, nil, []InputChange{{Path: "facts.md", Operation: 1, New: &c}}, meta)
	in, client := io.Pipe()
	out, server := io.Pipe()
	defer in.Close()
	defer client.Close()
	defer out.Close()
	defer server.Close()
	done := make(chan error, 1)
	spool := t.TempDir()
	go func() { defer server.Close(); done <- a.ServeSession(ctx, in, server, id, spool, serving) }()
	if err := wire.WriteHello(client); err != nil {
		t.Fatal(err)
	}
	if _, err := wire.ReadHelloAck(out, id.AuthorityID, id.ActivationID); err != nil {
		t.Fatal(err)
	}
	if err := wire.WriteRecoveryRequest(client, q); err != nil {
		t.Fatal(err)
	}
	send := func(f wire.Frame) error { return wire.WriteFrame(client, f) }
	for _, v := range []struct {
		kind string
		b    []byte
	}{{"input_digest", digest[:]}, {"descriptor", desc}, {"metadata", meta}} {
		if err := wire.SendCommitBytes(send, v.kind, v.b); err != nil {
			t.Fatal(err)
		}
	}
	need, err := wire.ReadCommitNeed(out)
	if err != nil || len(need) != 1 || need[0] != c.Digest {
		t.Fatal(need, err)
	}
	otherMeta := binding.Metadata([]byte("different terminal"), nil)
	otherDesc, otherDigest := commitFixture(scope, actor.Principal, key, genesis, nil, nil, otherMeta)
	original, err := competitor.Commit(ctx, scope, otherDesc, otherMeta, otherDigest, nil)
	if err != nil || original.Reason != "METADATA_ONLY" {
		t.Fatal(original, err)
	}
	if err := wire.SendCommitBytes(send, "content", data); err != nil {
		t.Fatal(err)
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	if got, err := wire.ReadRecoveryEnd(out, q, serving); !errors.Is(err, wire.ErrCommitBindingMismatch) || got.Status != "" {
		t.Fatal(got, err)
	}
	if err := <-done; !errors.Is(err, ErrBindingMismatch) {
		t.Fatal(err)
	}
	actual, err := competitor.Result(ctx, scope, actor.Principal, key)
	if err != nil || actual.Digest == nil || *actual.Digest != otherDigest || actual.Reason != "METADATA_ONLY" {
		t.Fatal(actual, err)
	}
	var headSeq, count int
	if err := competitor.Conn.QueryRow(ctx, "SELECT head_seq, (SELECT count(*) FROM dot.request_results WHERE repository_id=$1 AND strand_id=$2) FROM dot.strands WHERE repository_id=$1 AND strand_id=$2", scopeArgs(scope)...).Scan(&headSeq, &count); err != nil || headSeq != 0 || count != 1 {
		t.Fatal(headSeq, count, err)
	}
	t.Log("COMMIT_WIRE_BINDING_RACE after upload verified")
}
