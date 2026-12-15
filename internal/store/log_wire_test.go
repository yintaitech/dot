package store

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
)

type logCutWriter struct {
	bytes.Buffer
	writes int
	cut    int
	revoke func() error
}

func (w *logCutWriter) Write(p []byte) (int, error) {
	n, err := w.Buffer.Write(p)
	w.writes++
	if err == nil && w.writes == w.cut {
		err = w.revoke()
	}
	return n, err
}

func TestPostgresLogWire(t *testing.T) {
	if os.Getenv("DOT_E1_PG_FIXTURE") != "1" {
		t.Skip("disposable PG fixture only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	const dsn = "host=/var/run/postgresql user=postgres dbname=postgres sslmode=disable"
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	connect := func() *pgx.Conn {
		t.Helper()
		c, err := pgx.Connect(ctx, dsn)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = c.Exec(ctx, "SET ROLE dot_runtime"); err != nil {
			c.Close(ctx)
			t.Fatal(err)
		}
		return c
	}
	c1, c2 := connect(), connect()
	defer c1.Close(ctx)
	defer c2.Close(ctx)
	s := history.Scope{Repository: fixtureID(1), Strand: fixtureID(2)}
	user, err := history.ParseUUID("d034ef00-1234-4123-8123-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = admin.Exec(ctx, "INSERT INTO dot.principals(principal_id,display_label) VALUES($1,'E3 log fixture')", sqlID(user)); err != nil {
		t.Fatal(err)
	}
	a := Authority{Conn: c1, Actor: Actor{Principal: fixtureID(3)}}
	u := Authority{Conn: c2, Actor: Actor{Principal: user}}
	defer a.SetRepositoryGrant(ctx, s.Repository, user, NoRole)
	trusted := wire.Identity{PrincipalID: wireUUID(user), AuthorityID: wireUUID(fixtureID(90)), ActivationID: wireUUID(fixtureID(91))}
	q := wire.LogRequest{AuthorityID: trusted.AuthorityID, ActivationID: trusted.ActivationID, RepositoryID: wireUUID(s.Repository), StrandID: wireUUID(s.Strand), RevisionID: wireUUID(fixtureID(60)), Limit: 2}
	request := func(q wire.LogRequest) *bytes.Buffer {
		t.Helper()
		var b bytes.Buffer
		if err := wire.WriteLogRequest(&b, q); err != nil {
			t.Fatal(err)
		}
		return &b
	}
	dir := t.TempDir()
	var out bytes.Buffer
	if err = u.ServeLog(ctx, request(q), &out, trusted, dir); !errors.Is(err, ErrUnavailable) || out.Len() != 0 {
		t.Fatal("unauthorized output", err)
	}
	grant := func() {
		t.Helper()
		if err := a.SetRepositoryGrant(ctx, s.Repository, user, Operator); err != nil {
			t.Fatal(err)
		}
	}
	grant()
	for _, tc := range []struct {
		pin   byte
		count uint64
	}{
		{60, 2}, {5, 0}, {70, 2},
	} {
		q.RevisionID = wireUUID(fixtureID(tc.pin))
		out.Reset()
		if err = u.ServeLog(ctx, request(q), &out, trusted, dir); err != nil {
			t.Fatal(err)
		}
		var stage bytes.Buffer
		spec, err := wire.ReceiveStream(&out, &stage, "log_items", wire.MaxSpool)
		if err != nil {
			t.Fatal(err)
		}
		end, err := wire.DecodeLogItems(&stage, q, spec)
		if err != nil || end.ItemCount != tc.count || end.RevisionID != q.RevisionID {
			t.Fatal(end, err)
		}
		if err = wire.ReadLogEnd(&out, q, end); err != nil {
			t.Fatal(err)
		}
	}
	q.RevisionID = wireUUID(fixtureID(99))
	out.Reset()
	if err = u.ServeLog(ctx, request(q), &out, trusted, dir); !errors.Is(err, ErrUnavailable) || out.Len() != 0 {
		t.Fatal("missing pin", err)
	}
	q.RevisionID = wireUUID(fixtureID(60))
	// Each frame writes a header then payload. Revoke synchronously after
	// stream_begin, BYTES, or stream_end using a different actual PG session.
	for _, cut := range []int{2, 4, 6} {
		grant()
		w := &logCutWriter{cut: cut, revoke: func() error { return a.SetRepositoryGrant(ctx, s.Repository, user, NoRole) }}
		if err = u.ServeLog(ctx, request(q), w, trusted, dir); !errors.Is(err, ErrUnavailable) || w.writes != cut {
			t.Fatalf("cut %d: %v writes=%d", cut, err, w.writes)
		}
		for {
			f, err := wire.ReadFrame(&w.Buffer)
			if err == io.EOF {
				break
			}
			if err != nil || f.Type == wire.End {
				t.Fatal("disclosed after revocation", err)
			}
		}
	}
	grant()
	bad := request(q)
	bad.WriteByte(0)
	if err = u.ServeLog(ctx, bad, &out, trusted, dir); !errors.Is(err, wire.ErrProtocol) || out.Len() != 0 {
		t.Fatal("trailing request", err)
	}
	// Exercise the actual PG-backed session adapter, including the HELLO
	// boundary, not just the operation handler.
	var hello bytes.Buffer
	if err = wire.WriteHello(&hello); err != nil {
		t.Fatal(err)
	}
	hello.Write(request(q).Bytes())
	var reply bytes.Buffer
	if err = u.ServeLogSession(ctx, bytes.NewReader(hello.Bytes()), &reply, trusted, dir); err != nil {
		t.Fatal(err)
	}
	if ack, err := wire.ReadHelloAck(&reply, trusted.AuthorityID, trusted.ActivationID); err != nil || ack != trusted {
		t.Fatal(ack, err)
	}
	var stage bytes.Buffer
	spec, err := wire.ReceiveStream(&reply, &stage, "log_items", wire.MaxSpool)
	if err != nil {
		t.Fatal(err)
	}
	end, err := wire.DecodeLogItems(&stage, q, spec)
	if err != nil {
		t.Fatal(err)
	}
	if err = wire.ReadLogEnd(&reply, q, end); err != nil {
		t.Fatal(err)
	}
	wrong := trusted
	wrong.PrincipalID = wireUUID(fixtureID(3))
	reply.Reset()
	if err = u.ServeLogSession(ctx, bytes.NewReader(hello.Bytes()), &reply, wrong, dir); !errors.Is(err, wire.ErrProtocol) || reply.Len() != 0 {
		t.Fatal("mismatched trusted actor", err)
	}
	// P07 component boundaries: use the real PG authority and a separate
	// grant session, cutting after every admitted complete frame before END.
	// This is deliberately not claimed as a physical SSH in-flight test.
	for _, detail := range []wire.DetailRequest{
		{Operation: "show", Mode: "revision", First: wireUUID(fixtureID(60)), Path: "facts.md", Raw: true},
		{Operation: "diff", Mode: "revision", First: wireUUID(fixtureID(60)), Second: wireUUID(fixtureID(70))},
	} {
		detail.AuthorityID, detail.ActivationID = trusted.AuthorityID, trusted.ActivationID
		detail.RepositoryID, detail.StrandID = wireUUID(s.Repository), wireUUID(s.Strand)
		makeRequest := func() *bytes.Buffer {
			t.Helper()
			var b bytes.Buffer
			if err := wire.WriteDetailRequest(&b, detail); err != nil {
				t.Fatal(err)
			}
			return &b
		}
		grant()
		var complete bytes.Buffer
		if err := u.ServeDetail(ctx, makeRequest(), &complete, trusted); err != nil {
			t.Fatal(err)
		}
		full := append([]byte(nil), complete.Bytes()...)
		if _, _, err := wire.ReceiveDetail(bytes.NewReader(full), detail); err != nil {
			t.Fatal(err)
		}
		reader := bytes.NewReader(full)
		for frameCount := 1; ; frameCount++ {
			f, err := wire.ReadFrame(reader)
			if err != nil {
				t.Fatal(err)
			}
			if f.Type == wire.End {
				break
			}
			prefix := full[:len(full)-reader.Len()]
			grant()
			w := &logCutWriter{cut: frameCount * 2, revoke: func() error { return a.SetRepositoryGrant(ctx, s.Repository, user, NoRole) }}
			err = u.ServeDetail(ctx, makeRequest(), w, trusted)
			if !errors.Is(err, ErrUnavailable) || w.writes != frameCount*2 || !bytes.Equal(w.Bytes(), prefix) {
				t.Fatalf("%s cut=%d writes=%d error=%v", detail.Operation, frameCount, w.writes, err)
			}
			if _, _, err := wire.ReceiveDetail(bytes.NewReader(w.Bytes()), detail); err == nil {
				t.Fatal("incomplete detail published", detail.Operation, frameCount)
			}
			t.Logf("P07_DETAIL_BOUNDARY operation=%s admitted_frames=%d admitted_wire_bytes=%d post_revoke_bytes=0 end=absent", detail.Operation, frameCount, len(prefix))
		}
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 0 {
		t.Fatal("spool leak", err, files)
	}
}
