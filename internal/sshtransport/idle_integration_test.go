package sshtransport

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yintaitech/dot/internal/wire"
)

// Real sshd continues to answer transport-level keepalives. With HELLO
// completed but no CONTROL, the server must close the application session
// at the fixed idle budget without returning a protected frame.
func TestOpenSSHIdleFixture(t *testing.T) {
	if os.Getenv("DOT_E3_SSH_FIXTURE") != "1" {
		t.Skip("disposable SSH fixture only")
	}
	key, err := os.ReadFile("/fixture/host.pub")
	if err != nil {
		t.Fatal(err)
	}
	fields := strings.Fields(string(key))
	if len(fields) < 2 {
		t.Fatal("fixture host key")
	}
	p := Profile{
		Host:         "127.0.0.1",
		Port:         2222,
		User:         "dotfixture",
		IdentityFile: "/fixture/client",
		HostKey:      fields[1],
		AuthorityID:  "11111111-1111-4111-8111-111111111111",
		ActivationID: "22222222-2222-4222-8222-222222222222",
		PrincipalID:  "00000000-0000-4000-8000-000000000003",
	}
	dir, err := os.MkdirTemp("/fixture", "idle-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	known := filepath.Join(dir, "known_hosts")
	if err := os.WriteFile(known, []byte("dot-pinned-authority ssh-ed25519 "+p.HostKey+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	args, err := p.sshArgs(known)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/ssh", args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C"}
	cmd.Stderr = io.Discard
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); cmd.Wait() }()
	if err := wire.WriteHello(in); err != nil {
		t.Fatal(err)
	}
	id, err := wire.ReadHelloAck(out, p.AuthorityID, p.ActivationID)
	if err != nil || id.PrincipalID != p.PrincipalID {
		t.Fatal("hello failed", err)
	}
	start := time.Now()
	if _, err := wire.ReadFrame(out); err != io.EOF {
		t.Fatal("idle session emitted a protected frame or wrong termination", err)
	}
	elapsed := time.Since(start)
	if err := cmd.Wait(); err == nil || ctx.Err() != nil {
		t.Fatal("idle session did not fail independently of client watchdog", err)
	}
	if elapsed < 55*time.Second || elapsed > 75*time.Second {
		t.Fatal("unexpected inactivity duration", elapsed)
	}
	t.Logf("real SSH application idle closed after %s", elapsed)
}
