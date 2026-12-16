package store

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
)

// Use actual authorization and storage on the disposable PG authority.
// Revocation occurs only after a complete first (or final) member was read.
// The integrity fault is restored before any other tests observe it.
func TestPostgresSnapshotBatchDiagnostics(t *testing.T) {
	if os.Getenv("DOT_E1_PG_FIXTURE") != "1" {
		t.Skip("disposable PG fixture only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	admin, e := pgx.Connect(ctx, fixtureDSN)
	if e != nil {
		t.Fatal(e)
	}
	defer admin.Close(ctx)
	bootstrap, e := pgx.Connect(ctx, fixtureDSN)
	if e != nil {
		t.Fatal(e)
	}
	defer bootstrap.Close(ctx)
	if _, e = bootstrap.Exec(ctx, "SET ROLE dot_bootstrap"); e != nil {
		t.Fatal(e)
	}
	owner := Authority{Conn: fixtureRuntime(t, ctx), Actor: Actor{Principal: fixtureID(3)}}
	repo, e := BootstrapRepository(ctx, bootstrap, "fixture/batch diagnostics", owner.Actor.Principal)
	if e != nil {
		t.Fatal(e)
	}
	user, e := history.AllocateUUID()
	if e != nil {
		t.Fatal(e)
	}
	if _, e = admin.Exec(ctx, "INSERT INTO dot.principals VALUES($1,'batch diagnostic operator')", sqlID(user)); e != nil {
		t.Fatal(e)
	}
	reader := Authority{Conn: fixtureRuntime(t, ctx), Actor: Actor{Principal: user}}
	id := wire.Identity{AuthorityID: "11111111-1111-4111-8111-111111111111", ActivationID: "22222222-2222-4222-8222-222222222222", PrincipalID: wireUUID(user)}
	h := wire.BatchHeader{Operation: "snapshot_batch_v1", Authority: id.AuthorityID, Activation: id.ActivationID, Principal: id.PrincipalID, Repository: wireUUID(repo), Plan: strings.Repeat("a", 64)}
	members := []wire.BatchMember{}
	for i := 0; i < 2; i++ {
		s, p, e := owner.CreateStrand(ctx, repo, "batch diagnostic member"+string(rune('0'+i)))
		if e != nil {
			t.Fatal(e)
		}
		members = append(members, wire.BatchMember{Operation: "batch_member", Request: wire.SnapshotRequest{AuthorityID: h.Authority, ActivationID: h.Activation, RepositoryID: h.Repository, StrandID: wireUUID(s.Strand), RevisionID: wireUUID(p.ID)}, Sequence: "0"})
	}
	sort.Slice(members, func(i, j int) bool { return members[i].Request.StrandID < members[j].Request.StrandID })
	for _, mode := range []string{"accept-denied", "second-denied", "second-integrity", "final-denied"} {
		t.Run(mode, func(t *testing.T) {
			if e := owner.SetRepositoryGrant(ctx, repo, user, Operator); e != nil {
				t.Fatal(e)
			}
			revoke := func() {
				if e := owner.SetRepositoryGrant(ctx, repo, user, NoRole); e != nil {
					t.Fatal(e)
				}
			}
			if mode == "accept-denied" {
				revoke()
			}
			in, client := io.Pipe()
			out, server := io.Pipe()
			defer in.Close()
			defer client.Close()
			defer out.Close()
			defer server.Close()
			done := make(chan error, 1)
			go func() { defer server.Close(); defer in.Close(); done <- reader.ServeSnapshotBatch(ctx, in, server, id) }()
			if e := wire.WriteBatchHeader(client, h); e != nil {
				t.Fatal(e)
			}
			e := wire.ReadBatchAccept(out, h)
			if mode == "accept-denied" {
				if e != wire.ErrRemoteDenied {
					t.Fatal("initial authorization", e)
				}
				if e = <-done; !errors.Is(e, ErrUnavailable) {
					t.Fatal(e)
				}
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			b := &wire.BatchBudget{}
			for i, m := range members {
				if i == 1 && mode == "second-denied" {
					revoke()
				}
				if i == 1 && mode == "second-integrity" {
					strand, _ := history.ParseUUID(m.Request.StrandID)
					var original []byte
					if e := admin.QueryRow(ctx, "SELECT change_digest FROM dot.revisions WHERE repository_id=$1 AND strand_id=$2 AND seq=0", sqlID(repo), sqlID(strand)).Scan(&original); e != nil {
						t.Fatal(e)
					}
					wrong := bytes.Clone(original)
					wrong[0] ^= 1
					if _, e := admin.Exec(ctx, "UPDATE dot.revisions SET change_digest=$1 WHERE repository_id=$2 AND strand_id=$3 AND seq=0", wrong, sqlID(repo), sqlID(strand)); e != nil {
						t.Fatal(e)
					}
					defer func() {
						if _, e := admin.Exec(ctx, "UPDATE dot.revisions SET change_digest=$1 WHERE repository_id=$2 AND strand_id=$3 AND seq=0", original, sqlID(repo), sqlID(strand)); e != nil {
							t.Error(e)
						}
					}()
				}
				if e := b.Admit(h, m); e != nil {
					t.Fatal(e)
				}
				if e := wire.WriteBatchMember(client, m); e != nil {
					t.Fatal(e)
				}
				got, e := wire.ReceiveBatchSnapshot(out, client, m, nil, b)
				if i == 1 && (mode == "second-denied" || mode == "second-integrity") {
					want, serverWant := wire.ErrRemoteDenied, ErrUnavailable
					if mode == "second-integrity" {
						want, serverWant = wire.ErrRemoteIntegrity, history.ErrIntegrity
					}
					if e != want || got.Contents != nil {
						t.Fatal("member diagnostic", e)
					}
					if e = <-done; !errors.Is(e, serverWant) {
						t.Fatal("authority outcome", e)
					}
					return
				}
				if e != nil || got.Manifest.Sequence != 0 {
					t.Fatal("member", e)
				}
			}
			if mode != "final-denied" {
				t.Fatal("unexpected path")
			}
			revoke()
			if e := wire.WriteBatchFinish(client, h, b); e != nil {
				t.Fatal(e)
			}
			if e := client.Close(); e != nil {
				t.Fatal(e)
			}
			if e := wire.ReadBatchEnd(out, h, b); e != wire.ErrRemoteDenied {
				t.Fatal("final authorization", e)
			}
			if e := <-done; !errors.Is(e, ErrUnavailable) {
				t.Fatal(e)
			}
		})
	}
}
