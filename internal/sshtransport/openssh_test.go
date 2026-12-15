package sshtransport

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/yintaitech/dot/internal/wire"
)

// Runs only inside the disposable network-none SSH/PG container.
func TestOpenSSHLog(t *testing.T) {
	if os.Getenv("DOT_E3_SSH_FIXTURE") != "1" {
		t.Skip("isolated SSH fixture only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	key := func(path string) string {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		fields := strings.Fields(string(b))
		if len(fields) < 2 || fields[0] != "ssh-ed25519" {
			t.Fatal("bad fixture public key")
		}
		return fields[1]
	}
	p := Profile{
		Host:         "127.0.0.1",
		Port:         2222,
		User:         "dotfixture",
		IdentityFile: "/fixture-client/client",
		HostKey:      key("/fixture-client/host.pub"),
		AuthorityID:  "11111111-1111-4111-8111-111111111111",
		ActivationID: "22222222-2222-4222-8222-222222222222",
		PrincipalID:  "00000000-0000-4000-8000-000000000003",
	}
	q := wire.LogRequest{
		AuthorityID:  p.AuthorityID,
		ActivationID: p.ActivationID,
		RepositoryID: "00000000-0000-4000-8000-000000000001",
		StrandID:     "00000000-0000-4000-8000-000000000002",
		RevisionID:   "00000000-0000-4000-8000-00000000003c",
		Limit:        2,
	}
	binding, err := p.Binding()
	if err != nil {
		t.Fatal(err)
	}
	f, end, err := RunLog(ctx, p, binding, q, "/fixture-client")
	if os.Getenv("DOT_E3_SSH_EXPECT_DENIED") == "1" {
		if f != nil {
			f.Close()
			t.Fatal("denied session returned staged data")
		}
		if err == nil {
			t.Fatal("denied session succeeded")
		}
		return
	}
	if err != nil || f == nil {
		t.Fatal("real SSH log failed", err)
	}
	defer f.Close()
	if end.RevisionID != q.RevisionID || end.ItemCount != 2 {
		t.Fatal("wrong historical pin or count", end)
	}
	decoded, err := wire.DecodeLogItems(f, q, end.Stream)
	if err != nil || decoded != end {
		t.Fatal(decoded, err)
	}

	for _, change := range []func(*Profile){
		func(p *Profile) { p.HostKey = key("/fixture-client/wrong.pub") },
		func(p *Profile) { p.PrincipalID = q.RepositoryID },
		func(p *Profile) { p.ActivationID = q.StrandID },
	} {
		bad := p
		change(&bad)
		b, err := bad.Binding()
		if err != nil {
			t.Fatal(err)
		}
		query := q
		query.ActivationID = bad.ActivationID
		f, _, err := RunLog(ctx, bad, b, query, "/fixture-client")
		if f != nil {
			f.Close()
			t.Fatal("unverified SSH identity returned data")
		}
		if err == nil {
			t.Fatal("unverified SSH identity accepted")
		}
	}
	if f, _, err := RunLog(ctx, p, "v1:wrong", q, "/fixture-client"); f != nil || !errors.Is(err, ErrAuthority) {
		t.Fatal("changed original binding", err)
	}
	args, err := p.sshArgs("/fixture-client/known_hosts")
	if err != nil {
		t.Fatal(err)
	}
	args[len(args)-1] = "printf UNRESTRICTED"
	cmd := exec.CommandContext(ctx, "/usr/bin/ssh", args...)
	out, err := cmd.Output()
	if err == nil || len(out) != 0 {
		t.Fatal("alternate SSH command was not rejected")
	}
}
