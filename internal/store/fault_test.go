package store

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
)

// Fault transport is test-only. Intercept the real PostgreSQL simple-query
// COMMIT at the socket boundary, not a simulated transaction return value.
// No product hook, network service, or production credential.
type commitCut struct {
	net.Conn
	mode      string
	armed     atomic.Bool
	seen      atomic.Bool
	confirmed atomic.Bool
}

func (c *commitCut) Write(p []byte) (int, error) {
	if c.armed.Load() && len(p) >= 6 && p[0] == 'Q' && int(binary.BigEndian.Uint32(p[1:5])) == len(p)-1 && bytes.EqualFold(p[5:], []byte("commit\x00")) {
		c.seen.Store(true)
		if c.mode == "before" {
			c.Conn.Close()
			return 0, io.ErrClosedPipe
		}
	}
	return c.Conn.Write(p)
}
func (c *commitCut) Read(p []byte) (int, error) {
	if c.mode != "after" || !c.seen.Load() {
		return c.Conn.Read(p)
	}
	// Suppress the complete response. Observe the actual CommandComplete
	// frame COMMIT before closing, so the server has crossed its commit point.
	for {
		var header [5]byte
		if _, e := io.ReadFull(c.Conn, header[:]); e != nil {
			return 0, e
		}
		n := binary.BigEndian.Uint32(header[1:])
		if n < 4 || n > 65536 {
			c.Conn.Close()
			return 0, io.ErrUnexpectedEOF
		}
		payload := make([]byte, n-4)
		if _, e := io.ReadFull(c.Conn, payload); e != nil {
			return 0, e
		}
		if header[0] == 'C' && bytes.Equal(payload, []byte("COMMIT\x00")) {
			c.confirmed.Store(true)
			c.Conn.Close()
			return 0, io.EOF
		}
		if header[0] == 'E' || header[0] == 'Z' {
			c.Conn.Close()
			return 0, io.ErrUnexpectedEOF
		}
	}
}

func recoveryFixture(t *testing.T, ctx context.Context, conn *pgx.Conn, n byte) (history.Scope, Pin) {
	t.Helper()
	s := history.Scope{Repository: fixtureID(1), Strand: fixtureID(n)}
	g := Pin{fixtureID(n + 1), 0}
	d := binding.Hash(binding.Join(binding.Tag("DOT-REVISION-CHANGES-V2"), s.Repository[:], s.Strand[:], g.ID[:], binding.U64(0), binding.U64(0), []byte{0}))
	tx, e := conn.Begin(ctx)
	if e != nil {
		t.Fatal(e)
	}
	defer tx.Rollback(ctx)
	if _, e = tx.Exec(ctx, "INSERT INTO dot.strands(repository_id,strand_id,name,head_seq) VALUES($1,$2,$3,0)", append(scopeArgs(s), wireUUID(s.Strand))...); e != nil {
		t.Fatal(e)
	}
	if _, e = tx.Exec(ctx, "INSERT INTO dot.revisions(repository_id,strand_id,seq,revision_id,change_count,change_digest) VALUES($1,$2,0,$3,0,$4)", append(scopeArgs(s), sqlID(g.ID), d[:])...); e != nil {
		t.Fatal(e)
	}
	if e = tx.Commit(ctx); e != nil {
		t.Fatal(e)
	}
	return s, g
}

const fixtureDSN = "host=/var/run/postgresql user=postgres dbname=postgres sslmode=disable"

func fixtureRuntime(t *testing.T, ctx context.Context) *pgx.Conn {
	t.Helper()
	c, e := pgx.Connect(ctx, fixtureDSN)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = c.Exec(ctx, "SET ROLE dot_runtime"); e != nil {
		c.Close(ctx)
		t.Fatal(e)
	}
	t.Cleanup(func() { c.Close(context.Background()) })
	return c
}
func TestPostgresCommitAckCut(t *testing.T) {
	if os.Getenv("DOT_E1_PG_FIXTURE") != "1" {
		t.Skip("disposable PG fixture only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	normal := fixtureRuntime(t, ctx)
	owner := Actor{Principal: fixtureID(3)}
	a := Authority{Conn: normal, Actor: owner}
	for _, tc := range []struct {
		mode string
		n    byte
	}{{"before", 121}, {"after", 125}} {
		t.Run(tc.mode, func(t *testing.T) {
			s, g := recoveryFixture(t, ctx, normal, tc.n)
			cfg, e := pgx.ParseConfig(fixtureDSN)
			if e != nil {
				t.Fatal(e)
			}
			var cut *commitCut
			cfg.DialFunc = func(ctx context.Context, network, address string) (net.Conn, error) {
				conn, e := (&net.Dialer{}).DialContext(ctx, network, address)
				if e != nil {
					return nil, e
				}
				cut = &commitCut{Conn: conn, mode: tc.mode}
				return cut, nil
			}
			conn, e := pgx.ConnectConfig(ctx, cfg)
			if e != nil {
				t.Fatal(e)
			}
			defer conn.Close(context.Background())
			if _, e = conn.Exec(ctx, "SET ROLE dot_runtime"); e != nil {
				t.Fatal(e)
			}
			data := []byte("socket fault\n")
			content := history.Content{Digest: binding.Hash(data), Length: uint64(len(data))}
			key := fixtureID(tc.n + 2)
			m := binding.Metadata([]byte("fault fixture"), nil)
			desc, d := commitFixture(s, owner.Principal, key, g, nil, []InputChange{{Path: "x", Operation: 1, New: &content}}, m)
			cut.armed.Store(true)
			out, e := (Authority{Conn: conn, Actor: owner}).Commit(ctx, s, desc, m, d, map[binding.Digest][]byte{content.Digest: data})
			if !errors.Is(e, ErrUnknown) || out.Status != "" || !cut.seen.Load() {
				t.Fatal("actual COMMIT cut not observed", out, e)
			}
			if cut.confirmed.Load() != (tc.mode == "after") {
				t.Fatal("unexpected server acknowledgement")
			}
			recovered, e := a.Result(ctx, s, owner.Principal, key)
			if e != nil {
				t.Fatal(e)
			}
			if tc.mode == "after" {
				if recovered.Status != "ACCEPTED" || recovered.Accepted == nil || recovered.Accepted.Sequence != 1 || *recovered.Digest != d {
					t.Fatal(recovered)
				}
				replay, e := a.Commit(ctx, s, desc, m, d, nil)
				if e != nil || replay.Accepted == nil || *replay.Accepted != *recovered.Accepted || *replay.Transaction != *recovered.Transaction {
					t.Fatal(replay, e)
				}
			} else {
				if recovered.Status != "UNKNOWN" {
					t.Fatal(recovered)
				}
				barrier, e := a.Resolve(ctx, s, owner.Principal, key)
				if e != nil || barrier.Reason != "RESOLVED" || barrier.Digest != nil {
					t.Fatal(barrier, e)
				}
				late, e := a.Commit(ctx, s, desc, m, d, nil)
				if e != nil || late.Reason != "RESOLVED" {
					t.Fatal(late, e)
				}
			}
			if e = (Reader{Conn: normal}).Verify(ctx, s); e != nil {
				t.Fatal(e)
			}
		})
	}
}
