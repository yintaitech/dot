package store

import (
	"bytes"
	"context"
	"os"
	"testing"
	"time"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
)

// Like the per-frame revocation control, this writer creates a deterministic
// gap at a completed protected BYTES frame. It does not simulate the database
// write: a different real PG session commits before the next frame is admitted.
type e5AdvanceWriter struct {
	bytes.Buffer
	parsed  int
	advance func()
	fired   bool
}

func (w *e5AdvanceWriter) Write(p []byte) (int, error) {
	n, err := w.Buffer.Write(p)
	if err != nil || w.fired {
		return n, err
	}
	r := bytes.NewReader(w.Buffer.Bytes()[w.parsed:])
	if f, e := wire.ReadFrame(r); e == nil {
		w.parsed = w.Buffer.Len() - r.Len()
		if f.Type == wire.Bytes {
			w.fired = true
			w.advance()
		}
	}
	return n, err
}

func TestPostgresE5PinnedStreamAcrossHeadAdvance(t *testing.T) {
	if os.Getenv("DOT_E1_PG_FIXTURE") != "1" {
		t.Skip("disposable PG fixture only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	reader := fixtureRuntime(t, ctx)
	writer := fixtureRuntime(t, ctx)
	actor := Actor{Principal: fixtureID(3)}
	read := Authority{Conn: reader, Actor: actor}
	write := Authority{Conn: writer, Actor: actor}
	trusted := wire.Identity{PrincipalID: wireUUID(actor.Principal), AuthorityID: wireUUID(fixtureID(90)), ActivationID: wireUUID(fixtureID(91))}
	for i, kind := range []string{"snapshot", "log"} {
		t.Run(kind, func(t *testing.T) {
			s, genesis, err := write.CreateStrand(ctx, fixtureID(1), "e5-pinned-stream-"+kind)
			if err != nil {
				t.Fatal(err)
			}
			const path = "facts.md"
			commit := func(req byte, pin Pin, base map[string]history.Entry, data []byte) Pin {
				t.Helper()
				payload := history.Content{Length: uint64(len(data)), Digest: binding.Hash(data)}
				change := InputChange{Path: path, Operation: 1, New: &payload}
				if base != nil {
					previous := base[path]
					change.Operation, change.Old = 2, &previous
				}
				m := binding.Metadata([]byte("e5 pinned stream"), nil)
				desc, digest := commitFixture(s, actor.Principal, fixtureID(req), pin, base, []InputChange{change}, m)
				got, err := write.Commit(ctx, s, desc, m, digest, map[binding.Digest][]byte{payload.Digest: data})
				if err != nil || got.Status != "ACCEPTED" || got.Accepted == nil || got.Accepted.Sequence != pin.Sequence+1 {
					t.Fatalf("head advance failed: %+v %v", got, err)
				}
				return *got.Accepted
			}
			oldBytes := []byte("original pinned bytes\n")
			newBytes := []byte("later head bytes\n")
			first := commit(byte(240+i*2), genesis, nil, oldBytes)
			oldManifest, err := (Reader{Conn: writer}).Snapshot(ctx, s, first)
			if err != nil || len(oldManifest) != 1 || oldManifest[path].Content.Digest != binding.Hash(oldBytes) {
				t.Fatal("fixture old manifest", oldManifest, err)
			}
			spool := t.TempDir()
			serve := func(dst interface{ Write([]byte) (int, error) }, revision string) {
				t.Helper()
				var q bytes.Buffer
				if kind == "snapshot" {
					err := wire.WriteSnapshotRequest(&q, wire.SnapshotRequest{AuthorityID: trusted.AuthorityID, ActivationID: trusted.ActivationID, RepositoryID: wireUUID(s.Repository), StrandID: wireUUID(s.Strand), RevisionID: revision})
					if err != nil {
						t.Fatal(err)
					}
					if err := read.ServeSnapshot(ctx, &q, dst, trusted); err != nil {
						t.Fatal(err)
					}
				} else {
					err := wire.WriteLogRequest(&q, wire.LogRequest{AuthorityID: trusted.AuthorityID, ActivationID: trusted.ActivationID, RepositoryID: wireUUID(s.Repository), StrandID: wireUUID(s.Strand), RevisionID: revision})
					if err != nil {
						t.Fatal(err)
					}
					if err := read.ServeLog(ctx, &q, dst, trusted, spool); err != nil {
						t.Fatal(err)
					}
				}
			}
			verify := func(raw []byte, revision string, pin Pin, want []byte) {
				t.Helper()
				stream := bytes.NewReader(raw)
				if kind == "snapshot" {
					q := wire.SnapshotRequest{AuthorityID: trusted.AuthorityID, ActivationID: trusted.ActivationID, RepositoryID: wireUUID(s.Repository), StrandID: wireUUID(s.Strand), RevisionID: revision}
					snap, err := wire.ReceiveSnapshot(stream, q)
					entry := snap.Manifest.Entries[path]
					if err != nil || stream.Len() != 0 || snap.Manifest.Revision != pin.ID || snap.Manifest.Sequence != pin.Sequence || len(snap.Manifest.Entries) != 1 || !bytes.Equal(snap.Contents[entry.Content.Digest], want) {
						t.Fatal("snapshot pin, bytes or completion changed", snap, err)
					}
				} else {
					q := wire.LogRequest{AuthorityID: trusted.AuthorityID, ActivationID: trusted.ActivationID, RepositoryID: wireUUID(s.Repository), StrandID: wireUUID(s.Strand), RevisionID: revision}
					var items bytes.Buffer
					spec, err := wire.ReceiveStream(stream, &items, "log_items", wire.MaxSpool)
					if err != nil {
						t.Fatal(err)
					}
					end, err := wire.DecodeLogItems(&items, q, spec)
					if err != nil || end.RevisionID != wireUUID(pin.ID) || end.ItemCount != pin.Sequence {
						t.Fatal("log pin or item count changed", end, err)
					}
					if err := wire.ReadLogEnd(stream, q, end); err != nil || stream.Len() != 0 {
						t.Fatal("log lacks verified END and EOF", err)
					}
				}
			}
			var initial bytes.Buffer
			serve(&initial, "")
			verify(initial.Bytes(), "", first, oldBytes)
			var second Pin
			mid := &e5AdvanceWriter{advance: func() {
				second = commit(byte(241+i*2), first, oldManifest, newBytes)
			}}
			serve(mid, "")
			if !mid.fired || !bytes.Equal(mid.Bytes(), initial.Bytes()) {
				t.Fatal("head did not advance in-flight, or the original same-request wire bytes changed")
			}
			verify(mid.Bytes(), "", first, oldBytes)
			var then, now bytes.Buffer
			serve(&then, wireUUID(first.ID))
			verify(then.Bytes(), wireUUID(first.ID), first, oldBytes)
			serve(&now, "")
			verify(now.Bytes(), "", second, newBytes)
			t.Logf("E5C_PIN_ADVANCE operation=%s cut=after_first_bytes old_sequence=%d fresh_sequence=%d exact_original_stream=true complete_end_and_eof=true", kind, first.Sequence, second.Sequence)
		})
	}
}
