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

// Pause the real first COMMIT response after server CommandComplete, before
// pgx sees it. Unlike commitCut, forward the exact response after revocation.
// This creates a deterministic interval after durability and before admission.
type disclosureGate struct {
	net.Conn
	armed, seen, paused atomic.Bool
	reached, release    chan struct{}
	pending             []byte
	ctx                 context.Context
}

func (g *disclosureGate) Write(p []byte) (int, error) {
	if g.armed.Load() && !g.paused.Load() && len(p) >= 6 && p[0] == 'Q' && int(binary.BigEndian.Uint32(p[1:5])) == len(p)-1 && bytes.EqualFold(p[5:], []byte("commit\x00")) {
		g.seen.Store(true)
	}
	return g.Conn.Write(p)
}
func (g *disclosureGate) Read(p []byte) (int, error) {
	if len(g.pending) > 0 {
		n := copy(p, g.pending)
		g.pending = g.pending[n:]
		return n, nil
	}
	if !g.seen.Load() || g.paused.Load() {
		return g.Conn.Read(p)
	}
	for {
		var header [5]byte
		if _, e := io.ReadFull(g.Conn, header[:]); e != nil {
			return 0, e
		}
		n := binary.BigEndian.Uint32(header[1:])
		if n < 4 || n > 65536 {
			return 0, io.ErrUnexpectedEOF
		}
		payload := make([]byte, n-4)
		if _, e := io.ReadFull(g.Conn, payload); e != nil {
			return 0, e
		}
		g.pending = append(g.pending, header[:]...)
		g.pending = append(g.pending, payload...)
		if header[0] == 'C' && bytes.Equal(payload, []byte("COMMIT\x00")) {
			g.paused.Store(true)
			close(g.reached)
			select {
			case <-g.release:
			case <-g.ctx.Done():
				return 0, g.ctx.Err()
			}
			n := copy(p, g.pending)
			g.pending = g.pending[n:]
			return n, nil
		}
		if header[0] == 'E' || header[0] == 'Z' {
			return 0, io.ErrUnexpectedEOF
		}
	}
}

func TestPostgresRevokeBeforeDisclosure(t *testing.T) {
	if os.Getenv("DOT_E1_PG_FIXTURE") != "1" {
		t.Skip("disposable PG fixture only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	normal := fixtureRuntime(t, ctx)
	owner := Actor{Principal: fixtureID(3)}
	a := Authority{Conn: normal, Actor: owner}
	observer, e := pgx.Connect(ctx, fixtureDSN)
	if e != nil {
		t.Fatal(e)
	}
	defer observer.Close(ctx)
	for _, tc := range []struct {
		name    string
		n       byte
		repo    bool
		resolve bool
	}{{"strand commit", 181, false, false}, {"repository commit", 185, true, false}, {"resolve", 189, false, true}} {
		t.Run(tc.name, func(t *testing.T) {
			s, g := recoveryFixture(t, ctx, normal, tc.n)
			user := fixtureID(tc.n + 2)
			key := fixtureID(tc.n + 3)
			if _, e = observer.Exec(ctx, "INSERT INTO dot.principals VALUES($1,'disclosure fixture') ON CONFLICT DO NOTHING", sqlID(user)); e != nil {
				t.Fatal(e)
			}
			if tc.repo {
				e = a.SetRepositoryGrant(ctx, s.Repository, user, Admin)
			} else {
				e = a.SetRepositoryGrant(ctx, s.Repository, user, Operator)
			}
			if e != nil {
				t.Fatal(e)
			}
			cfg, e := pgx.ParseConfig(fixtureDSN)
			if e != nil {
				t.Fatal(e)
			}
			var gate *disclosureGate
			cfg.DialFunc = func(ctx context.Context, network, address string) (net.Conn, error) {
				c, e := (&net.Dialer{}).DialContext(ctx, network, address)
				if e != nil {
					return nil, e
				}
				gate = &disclosureGate{Conn: c, reached: make(chan struct{}), release: make(chan struct{}), ctx: ctx}
				return gate, nil
			}
			conn, e := pgx.ConnectConfig(ctx, cfg)
			if e != nil {
				t.Fatal(e)
			}
			defer conn.Close(context.Background())
			if _, e = conn.Exec(ctx, "SET ROLE dot_runtime"); e != nil {
				t.Fatal(e)
			}
			u := Authority{Conn: conn, Actor: Actor{Principal: user}}
			b := []byte("durable but withheld")
			content := history.Content{Digest: binding.Hash(b), Length: uint64(len(b))}
			m := binding.Metadata([]byte("disclosure fixture"), nil)
			raw, d := commitFixture(s, user, key, g, nil, []InputChange{{Path: "x", Operation: 1, New: &content}}, m)
			gate.armed.Store(true)
			ch := make(chan raceResponse, 1)
			go func() {
				var out Outcome
				var e error
				if tc.resolve {
					out, e = u.Resolve(ctx, s, user, key)
				} else {
					out, e = u.Commit(ctx, s, raw, m, d, map[binding.Digest][]byte{content.Digest: b})
				}
				ch <- raceResponse{out, e}
			}()
			released := false
			defer func() {
				if !released {
					close(gate.release)
				}
			}()
			select {
			case <-gate.reached:
			case x := <-ch:
				t.Fatal("response escaped gate", x)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			// Server commit has been acknowledged to the test socket; a different
			// connection must actually see the durable terminal before revoke.
			durable, e := a.Result(ctx, s, user, key)
			if e != nil {
				t.Fatal(e)
			}
			want := "ACCEPTED"
			if tc.resolve {
				want = "NOT_ACCEPTED"
			}
			if durable.Status != want {
				t.Fatal(durable)
			}
			if tc.repo {
				e = a.SetRepositoryGrant(ctx, s.Repository, user, NoRole)
			} else {
				e = a.SetRepositoryGrant(ctx, s.Repository, user, NoRole)
			}
			if e != nil {
				t.Fatal(e)
			}
			close(gate.release)
			released = true
			response := receiveRace(t, ctx, ch)
			if !errors.Is(response.err, ErrUnavailable) || response.out.Status != "" {
				t.Fatal("disclosed after revoke", response)
			}
			if _, e = u.Result(ctx, s, user, key); !errors.Is(e, ErrUnavailable) {
				t.Fatal("revoked result", e)
			}
			after, e := a.Result(ctx, s, user, key)
			if e != nil || after.Status != want {
				t.Fatal(after, e)
			}
			if !tc.resolve && (*after.Accepted != *durable.Accepted || *after.Transaction != *durable.Transaction || *after.Digest != d) {
				t.Fatal("durable identity changed", after)
			}
			if tc.resolve && (after.Reason != "RESOLVED" || after.Digest != nil) {
				t.Fatal(after)
			}
			if e = (Reader{Conn: normal}).Verify(ctx, s); e != nil {
				t.Fatal(e)
			}
		})
	}
}
