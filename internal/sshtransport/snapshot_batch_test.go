package sshtransport

import (
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
)

func TestSnapshotBatchTwoMembersAndTerminal(t *testing.T) {
	id := func(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012x", n) }
	p := Profile{AuthorityID: id(1), ActivationID: id(2), PrincipalID: id(3)}
	h := wire.BatchHeader{Operation: "snapshot_batch_v1", Authority: p.AuthorityID, Activation: p.ActivationID, Principal: p.PrincipalID, Repository: id(4), Plan: strings.Repeat("a", 64)}
	a := []byte("reused")
	d := binding.Hash(a)
	b := []byte("new")
	db := binding.Hash(b)
	members := []wire.BatchMember{}
	manifests := []wire.SnapshotManifest{}
	contents := []map[binding.Digest][]byte{}
	for i := 0; i < 2; i++ {
		q := wire.SnapshotRequest{AuthorityID: h.Authority, ActivationID: h.Activation, RepositoryID: h.Repository, StrandID: id(10 + i), RevisionID: id(20 + i)}
		m := wire.BatchMember{Operation: "batch_member", Request: q, Sequence: "1"}
		if i == 1 {
			m.Request.BaseManifest = strings.Repeat("b", 64)
			m.BaseBytes = uint64(len(a))
		}
		repo, _ := history.ParseUUID(q.RepositoryID)
		strand, _ := history.ParseUUID(q.StrandID)
		rev, _ := history.ParseUUID(q.RevisionID)
		asset, _ := history.ParseUUID(id(30 + i))
		v, _ := history.ParseUUID(id(40 + i))
		asset2, _ := history.ParseUUID(id(50 + i))
		v2, _ := history.ParseUUID(id(60 + i))
		entries := map[string]history.Entry{"a": {Asset: asset, Version: v, Content: history.Content{Digest: d, Length: uint64(len(a))}}, "b": {Asset: asset2, Version: v2, Content: history.Content{Digest: db, Length: uint64(len(b))}}}
		md, e := history.BaseDigest(history.Scope{Repository: repo, Strand: strand}, rev, 1, entries)
		if e != nil {
			t.Fatal(e)
		}
		members = append(members, m)
		manifests = append(manifests, wire.SnapshotManifest{Revision: rev, Sequence: 1, Entries: entries, Digest: md})
		contents = append(contents, map[binding.Digest][]byte{d: a, db: b})
	}
	for _, mode := range []string{"ok", "missing-end", "wrong-end", "member-truncated", "trailing", "accept-denied", "member-denied", "member-integrity", "final-denied", "diagnostic-trailing"} {
		t.Run(mode, func(t *testing.T) {
			inR, inW := io.Pipe()
			outR, outW := io.Pipe()
			defer inW.Close()
			defer outR.Close()
			done := make(chan error, 1)
			go func() {
				defer inR.Close()
				defer outW.Close()
				run := func() error {
					if e := wire.ReadHello(inR); e != nil {
						return e
					}
					who := wire.Identity{PrincipalID: p.PrincipalID, AuthorityID: p.AuthorityID, ActivationID: p.ActivationID}
					if e := wire.WriteHelloAck(outW, who); e != nil {
						return e
					}
					budget := &wire.BatchBudget{}
					r, w := budget.Reader(inR), budget.Writer(outW)
					got, e := wire.ReadBatchHeader(r, who)
					if e != nil || got != h {
						return wire.ErrProtocol
					}
					if mode == "accept-denied" {
						return wire.WriteDiagnostic(w, h.Operation, wire.ErrRemoteDenied)
					}
					if e = wire.WriteFrame(w, wire.BatchAccept(h)); e != nil {
						return e
					}
					for i := range members {
						m, end, e := wire.ReadBatchNext(r)
						if e != nil || end != nil || m != members[i] {
							return wire.ErrProtocol
						}
						if e = budget.Admit(h, m); e != nil {
							return e
						}
						if i == 1 && mode == "member-denied" {
							return wire.WriteDiagnostic(w, m.Request.Operation(), wire.ErrRemoteDenied)
						}
						if i == 1 && mode == "member-integrity" {
							return wire.WriteDiagnostic(w, m.Request.Operation(), wire.ErrRemoteIntegrity)
						}
						if mode == "member-truncated" && i == 1 {
							return nil
						}
						if e = wire.SendBatchSnapshot(func(f wire.Frame) error { return wire.WriteFrame(w, f) }, r, m, manifests[i], contents[i], budget); e != nil {
							return e
						}
					}
					_, finish, e := wire.ReadBatchNext(r)
					if e != nil || finish == nil || *finish != budget.Finish(h, "batch_request_end") || wire.RequireEOF(r) != nil {
						return wire.ErrProtocol
					}
					if mode == "final-denied" || mode == "diagnostic-trailing" {
						if e = wire.WriteDiagnostic(w, h.Operation, wire.ErrRemoteDenied); e != nil {
							return e
						}
						if mode == "diagnostic-trailing" {
							_, e = w.Write([]byte{42})
						}
						return e
					}
					if mode == "missing-end" {
						return nil
					}
					end := wire.BatchEnd(h, budget)
					if mode == "wrong-end" {
						end.Payload = []byte(`{"operation":"batch_end"}`)
					}
					if e = wire.WriteFrame(w, end); e != nil {
						return e
					}
					if mode == "trailing" {
						_, e = w.Write([]byte{42})
					}
					return e
				}
				done <- run()
			}()
			result, e := exchangeBatch(inW, outR, p, h, 2, func(i int) (wire.BatchMember, map[binding.Digest][]byte, error) {
				if i == 1 {
					return members[i], map[binding.Digest][]byte{d: a}, nil
				}
				return members[i], nil, nil
			})
			if mode == "ok" {
				if e != nil || len(result) != 2 || result[0].Data.DownloadedBytes != uint64(len(a)+len(b)) || result[1].Data.DownloadedBytes != uint64(len(b)) {
					t.Fatal(result, e)
				}
			} else if e == nil || result != nil {
				t.Fatal("partial batch returned data", mode, e)
			}
			switch mode {
			case "accept-denied", "member-denied", "final-denied":
				if e != wire.ErrRemoteDenied {
					t.Fatal("lost denial", e)
				}
			case "member-integrity":
				if e != wire.ErrRemoteIntegrity {
					t.Fatal("lost integrity diagnostic", e)
				}
			case "diagnostic-trailing":
				if e != wire.ErrProtocol {
					t.Fatal("invalid terminal diagnostic", e)
				}
			}
			inW.Close()
			outR.Close()
			select {
			case e = <-done:
				if mode == "ok" && e != nil {
					t.Fatal(e)
				}
			case <-time.After(time.Second):
				t.Fatal("server did not terminate")
			}
		})
	}
}
