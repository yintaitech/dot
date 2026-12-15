package store

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/yintaitech/dot/internal/history"
	"github.com/yintaitech/dot/internal/wire"
)

func TestDiagnosticRechecksDisclosure(t *testing.T) {
	var out bytes.Buffer
	g := responseGuard{w: &out}
	denied := func(context.Context) error { return ErrUnavailable }
	if err := g.diagnose(context.Background(), "snapshot", history.ErrIntegrity, denied); !errors.Is(err, history.ErrIntegrity) {
		t.Fatal(err)
	}
	if _, err := wire.ReceiveSnapshot(&out, wire.SnapshotRequest{}); err != wire.ErrRemoteDenied {
		t.Fatal(err)
	}
	// No second diagnostic after even a partial write.
	g.diagnose(context.Background(), "snapshot", ErrUnavailable, denied)
	if out.Len() != 0 {
		t.Fatal("extra frame")
	}
}
