package sshtransport

import (
	"context"
	"io"
	"os/exec"
	"testing"
	"time"

	"github.com/yintaitech/dot/internal/wire"
)

func TestDiagnosticRequiresAuthorityExit(t *testing.T) {
	for _, tc := range []struct {
		exit string
		want error
	}{
		{"5", wire.ErrRemoteDenied}, {"255", wire.ErrProtocol}, {"0", wire.ErrProtocol},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		idle := wire.NewIdleGuard(ctx, time.Second)
		cmd := exec.CommandContext(idle.Context(), "/bin/sh", "-c", "exit "+tc.exit)
		in, out := io.Pipe()
		if err := cmd.Start(); err != nil {
			cancel()
			idle.Stop()
			t.Fatal(err)
		}
		got := finishExchange(ctx, cancel, idle, cmd, in, out, wire.ErrRemoteDenied)
		cancel()
		if got != tc.want {
			t.Fatal(tc.exit, got)
		}
	}
}
