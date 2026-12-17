//go:build linux

package sshtransport

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yintaitech/dot/internal/wire"
)

func TestOpenSSHE63PhysicalSpoolAndStage(t *testing.T) {
	if os.Getenv("DOT_E3_SSH_FIXTURE") != "1" || os.Getenv("DOT_E6_RESOURCE_BOUNDARIES") != "1" {
		t.Skip("explicit disposable E6 resources SSH profile")
	}
	host, err := os.ReadFile("/fixture/host.pub")
	if err != nil || len(strings.Fields(string(host))) < 2 {
		t.Fatal("fixture host key", err)
	}
	raw, err := os.ReadFile("/fixture/e63-log-oracle.json")
	if err != nil {
		t.Fatal(err)
	}
	var oracle map[string]json.RawMessage
	if err := json.Unmarshal(raw, &oracle); err != nil {
		t.Fatal(err)
	}
	val := func(k string) string {
		t.Helper()
		var v string
		if e := json.Unmarshal(oracle[k], &v); e != nil || v == "" {
			t.Fatal("oracle value", k, e)
		}
		return v
	}
	number := func(k string) uint64 {
		t.Helper()
		var v uint64
		if e := json.Unmarshal(oracle[k], &v); e != nil || v == 0 {
			t.Fatal("oracle value", k, e)
		}
		return v
	}
	const capBytes = 512 * 1024 * 1024
	if number("exact") != capBytes || number("over") != capBytes+1 || wire.MaxSpool != capBytes {
		t.Fatal("wrong documented cap")
	}
	p := Profile{Host: "127.0.0.1", Port: 2222, User: "dotfixture", IdentityFile: "/fixture/client",
		HostKey: strings.Fields(string(host))[1], AuthorityID: "11111111-1111-4111-8111-111111111111",
		ActivationID: "22222222-2222-4222-8222-222222222222", PrincipalID: "00000000-0000-4000-8000-000000000003"}
	original, err := p.Binding()
	if err != nil {
		t.Fatal(err)
	}
	stage := privateTransferFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	spool := "/var/lib/dot/spool"
	noStageLeftovers := func() {
		t.Helper()
		got, e := os.ReadDir(stage)
		if e != nil || len(got) != 0 {
			t.Fatal("RunLog left client scratch", got, e)
		}
	}
	noLeftovers := func() {
		t.Helper()
		got, e := os.ReadDir(spool)
		if e != nil || len(got) != 0 {
			t.Fatal("Authority spool leftovers", got, e)
		}
	}
	noLeftovers()
	done := make(chan struct{})
	observed := make(chan uint64, 1)
	go func() {
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		var physical uint64
		for {
			select {
			case <-done:
				observed <- physical
				return
			case <-ticker.C:
				_ = filepath.WalkDir(spool, func(path string, d fs.DirEntry, err error) error {
					if err != nil || d.IsDir() || !strings.HasPrefix(d.Name(), "dot-log-") {
						return nil
					}
					if st, err := d.Info(); err == nil && st.Size() == capBytes {
						physical = max(physical, uint64(st.Sys().(*syscall.Stat_t).Blocks)*512)
					}
					return nil
				})
			}
		}
	}()
	q := wire.LogRequest{AuthorityID: p.AuthorityID, ActivationID: p.ActivationID, RepositoryID: val("repository"),
		StrandID: val("strand"), RevisionID: val("exact_pin"), Limit: number("count"), Message: true}
	f, receipt, err := RunLog(ctx, p, original, q, stage)
	close(done)
	serverBytes := <-observed
	if err != nil || f == nil {
		t.Fatal("legal exact spool did not complete", receipt, err)
	}
	defer f.Close()
	if receipt.ItemCount != q.Limit || receipt.RevisionID != q.RevisionID || serverBytes < capBytes {
		t.Fatal("exact pin/count or physical authority spool mismatch", receipt, serverBytes)
	}
	st, err := f.Stat()
	if err != nil || st.Size() != capBytes || uint64(st.Sys().(*syscall.Stat_t).Blocks)*512 < capBytes {
		t.Fatal("actual client stage did not allocate exact logical bytes", st, err)
	}
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil || n != capBytes || hex.EncodeToString(h.Sum(nil)) != val("exact_sha256") {
		t.Fatal("independent entire-stream checksum differs", n, err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	noLeftovers()
	noStageLeftovers()
	q.RevisionID = val("over_pin")
	rejected, terminal, err := RunLog(ctx, p, original, q, stage)
	if rejected != nil {
		rejected.Close()
	}
	if !errors.Is(err, wire.ErrLogLimit) || rejected != nil || terminal.ItemCount != 0 || terminal.RevisionID != "" {
		t.Fatal("one-byte oversize exposed a staged result or completion", rejected, terminal, err)
	}
	noLeftovers()
	noStageLeftovers()
	t.Log("E6_L19_AUTHORITY_LIMIT plus_one=true client_scratch_empty=true")
	t.Log("E6_L17_L19_PHYSICAL_SPOOL complete exact=536870912 excess=536870913 authority_allocated=true client_allocated=true oracle_hash=true no_partial=true spool_reclaimed=true")
}
