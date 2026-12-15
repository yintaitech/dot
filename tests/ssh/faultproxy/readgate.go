// CI-only deterministic output gate. Never part of the product executable.
package main

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/hostconfig"
	"github.com/yintaitech/dot/internal/store"
	"github.com/yintaitech/dot/internal/wire"
)

var errReadGate = errors.New("invalid read gate boundary")

// The actual wire writer emits one five-byte header, then its payload.
// Block the writer only after the selected complete protected frame was
// delivered to SSH, while the next ProtectedSender admission cannot run.
type gatedOutput struct {
	ctx       context.Context
	dir       string
	cut       int
	frames    int
	remaining int
	kind      wire.Type
	released  bool
}

func (g *gatedOutput) Write(p []byte) (int, error) {
	if g.remaining == 0 {
		if len(p) != 5 {
			return 0, errReadGate
		}
		g.remaining = int(binary.BigEndian.Uint32(p[:4]))
		g.kind = wire.Type(p[4])
		if g.remaining <= 0 || g.remaining > wire.MaxPayload {
			return 0, errReadGate
		}
		return os.Stdout.Write(p)
	}
	if len(p) != g.remaining {
		return 0, errReadGate
	}
	n, err := os.Stdout.Write(p)
	if err != nil {
		return n, err
	}
	if n != len(p) {
		return n, io.ErrShortWrite
	}
	g.remaining = 0
	if g.kind == wire.HelloAck {
		return n, nil
	}
	g.frames++
	if g.frames != g.cut {
		return n, nil
	}
	if g.kind != wire.Control && g.kind != wire.Bytes {
		return n, errReadGate
	}
	if err := os.WriteFile(filepath.Join(g.dir, "ready"), []byte("ready"), 0600); err != nil {
		return n, err
	}
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := os.Stat(filepath.Join(g.dir, "release")); err == nil {
			g.released = true
			return n, nil
		} else if !os.IsNotExist(err) {
			return n, err
		}
		select {
		case <-g.ctx.Done():
			return n, g.ctx.Err()
		case <-ticker.C:
		}
	}
}

func runReadGate(principal, token, rawCut string) int {
	if _, err := os.Stat("/.dockerenv"); err != nil {
		return 2
	}
	if _, err := history.ParseUUID(token); err != nil {
		return 2
	}
	cut, err := strconv.Atoi(rawCut)
	if err != nil || cut < 1 || cut > 100 {
		return 2
	}
	c, err := hostconfig.Load()
	if err != nil {
		return 2
	}
	id, err := c.ForcedIdentity([]string{"--principal", principal}, os.Getenv("SSH_ORIGINAL_COMMAND"), uint32(os.Geteuid()))
	if err != nil {
		return 2
	}
	os.Clearenv()
	if err := os.Setenv("HOME", "/nonexistent"); err != nil {
		return 2
	}
	cfg, err := pgx.ParseConfig(c.DatabaseURL)
	if err != nil || cfg.Host != "127.0.0.1" || cfg.TLSConfig == nil || cfg.TLSConfig.InsecureSkipVerify ||
		cfg.TLSConfig.ServerName == "" || len(cfg.Fallbacks) != 0 {
		return 2
	}
	cfg.ConnectTimeout = 10 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return 2
	}
	defer conn.Close(context.Background())
	if _, err := conn.Exec(ctx, "SET ROLE dot_runtime"); err != nil {
		return 2
	}
	actor, err := history.ParseUUID(id.PrincipalID)
	if err != nil {
		return 2
	}
	a := store.Authority{Conn: conn, Actor: store.Actor{Principal: actor}}
	g := &gatedOutput{ctx: ctx, dir: "/client-fs/read-gate-" + token, cut: cut}
	// No accepting binding is supplied to this test-only read endpoint.
	err = a.ServeSession(ctx, os.Stdin, g, id, hostconfig.SpoolPath)
	if !g.released {
		return 2
	}
	if err == nil {
		return 0
	}
	if errors.Is(err, store.ErrUnavailable) {
		return 5
	}
	return 2
}
