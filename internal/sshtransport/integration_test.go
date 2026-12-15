package sshtransport

import (
	"context"
	"encoding/base64"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yintaitech/dot/internal/wire"
)

// Only the disposable SSH/TLS/PG fixture enables this test.
func TestOpenSSHLogFixture(t *testing.T) {
	if os.Getenv("DOT_E3_SSH_FIXTURE") != "1" {
		t.Skip("disposable SSH fixture only")
	}
	stage := privateTransferFixture(t)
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
	q := wire.LogRequest{
		AuthorityID:  p.AuthorityID,
		ActivationID: p.ActivationID,
		RepositoryID: "00000000-0000-4000-8000-000000000001",
		StrandID:     "00000000-0000-4000-8000-000000000002",
		RevisionID:   "00000000-0000-4000-8000-00000000003c",
		Limit:        2,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	run := func(p Profile, q wire.LogRequest, success bool) {
		t.Helper()
		b, err := p.Binding()
		if err != nil {
			t.Fatal(err)
		}
		f, end, err := RunLog(ctx, p, b, q, stage)
		if f != nil {
			defer f.Close()
		}
		if success {
			if err != nil || f == nil || end.ItemCount != 2 || end.RevisionID != q.RevisionID {
				t.Fatal("expected verified remote log", end, err)
			}
		} else if err == nil || f != nil {
			t.Fatal("unverified remote output published")
		}
	}
	run(p, q, true)
	bad := p
	raw, err := base64.StdEncoding.DecodeString(p.HostKey)
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)-1] ^= 1
	bad.HostKey = base64.StdEncoding.EncodeToString(raw)
	run(bad, q, false)
	bad = p
	bad.PrincipalID = q.RepositoryID
	run(bad, q, false)
	bad = p
	bad.ActivationID = q.StrandID
	badQ := q
	badQ.ActivationID = bad.ActivationID
	run(bad, badQ, false)
	badQ = q
	badQ.RevisionID = "00000000-0000-4000-8000-000000000063"
	run(p, badQ, false)
}
