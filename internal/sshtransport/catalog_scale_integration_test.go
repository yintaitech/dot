package sshtransport

import (
	"context"
	"encoding/hex"
	"fmt"
	"github.com/yintaitech/dot/internal/binding"
	"github.com/yintaitech/dot/internal/history"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yintaitech/dot/internal/wire"
)

// Explicit separate 200k catalogue boundary on the actual isolated SSH
// connection. Nothing here registers client workspaces or fabricates a pin.
func TestOpenSSHRepositoryCatalogScale(t *testing.T) {
	mode := os.Getenv("DOT_SCALE_CATALOG_BOUNDARY")
	if os.Getenv("DOT_E3_SSH_FIXTURE") != "1" || mode == "" {
		t.Skip("formal catalog boundary only")
	}
	if mode != "200000" && mode != "200001" {
		t.Fatal("unexpected boundary mode")
	}
	key, e := os.ReadFile("/fixture/host.pub")
	if e != nil {
		t.Fatal(e)
	}
	fields := strings.Fields(string(key))
	if len(fields) < 2 {
		t.Fatal("fixture host key")
	}
	p := Profile{Host: "127.0.0.1", Port: 2222, User: "dotfixture", IdentityFile: "/fixture/client", HostKey: fields[1], AuthorityID: "11111111-1111-4111-8111-111111111111", ActivationID: "22222222-2222-4222-8222-222222222222", PrincipalID: "00000000-0000-4000-8000-000000000003"}
	original, e := p.Binding()
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 900*time.Second)
	defer cancel()
	q := wire.CatalogRequest{Operation: "repository_catalog", AuthorityID: p.AuthorityID, ActivationID: p.ActivationID, RepositoryID: "00000000-0000-4000-8aaa-000000000001"}
	start := time.Now()
	r, e := RunCatalog(ctx, p, original, q, privateTransferFixture(t))
	if mode == "200001" {
		if e != wire.ErrLogLimit || r.Repository != nil || r.Strands != nil {
			t.Fatal("overflow returned partial data or wrong error", e)
		}
		t.Logf("SCALE_CATALOG_BOUNDARY count=200001 rejected=LIMIT_EXCEEDED elapsed=%s", time.Since(start))
		return
	}
	if e != nil || r.Repository == nil || r.Repository.RepositoryID != q.RepositoryID || r.Repository.Name != "catalog-scale-boundary" || r.Repository.Role != "admin" || len(r.Strands) != 200000 {
		t.Fatal("complete catalogue", e, len(r.Strands))
	}
	for i, row := range r.Strands {
		n := i + 1
		if row.StrandID != fmt.Sprintf("00000000-0000-4000-8aab-%012x", n) || row.RevisionID != fmt.Sprintf("00000000-0000-4000-8aac-%012x", n) || row.Name != fmt.Sprintf("customer-%06d", n) || row.Sequence != "0" || row.RepositoryID != q.RepositoryID || row.RepositoryName != r.Repository.Name || row.Role != "admin" {
			t.Fatalf("exact catalog member %d: %+v", n, row)
		}
	}
	spec, e := wire.RepositoryCatalogSpec(r)
	if e != nil {
		t.Fatal(e)
	}
	t.Logf("SCALE_CATALOG_BOUNDARY count=200000 sha256=%s encoded_bytes=%d elapsed=%s", spec.Digest, spec.Length, time.Since(start))
}

// Real SSH full then incremental snapshots. All 16 paths share one 16 MiB
// digest, so actual network reuse is high but logical size is 256 MiB/member.
func TestOpenSSHScaleHighReuse(t *testing.T) {
	if os.Getenv("DOT_E3_SSH_FIXTURE") != "1" || os.Getenv("DOT_SCALE_FORMAL") != "1" {
		t.Skip("formal high-reuse fixture only")
	}
	key, e := os.ReadFile("/fixture/host.pub")
	if e != nil {
		t.Fatal(e)
	}
	fields := strings.Fields(string(key))
	if len(fields) < 2 {
		t.Fatal("fixture host key")
	}
	p := Profile{Host: "127.0.0.1", Port: 2222, User: "dotfixture", IdentityFile: "/fixture/client", HostKey: fields[1], AuthorityID: "11111111-1111-4111-8111-111111111111", ActivationID: "22222222-2222-4222-8222-222222222222", PrincipalID: "00000000-0000-4000-8000-000000000003"}
	original, e := p.Binding()
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 900*time.Second)
	defer cancel()
	h := wire.BatchHeader{Operation: "snapshot_batch_v1", Authority: p.AuthorityID, Activation: p.ActivationID, Principal: p.PrincipalID, Repository: "00000000-0000-4000-8aad-000000000001", Plan: strings.Repeat("a", 64)}
	stage := privateTransferFixture(t)
	dir := t.TempDir()
	members := []wire.BatchMember{}
	digests := []binding.Digest{}
	sources := []string{}
	start := time.Now()
	for i := 1; i <= 3; i++ {
		q := wire.SnapshotRequest{AuthorityID: h.Authority, ActivationID: h.Activation, RepositoryID: h.Repository, StrandID: fmt.Sprintf("00000000-0000-4000-8aae-%012x", i), RevisionID: fmt.Sprintf("00000000-0000-4000-8aaf-%012x", i)}
		got, e := RunSnapshot(ctx, p, original, q, stage)
		if e != nil || len(got.Manifest.Entries) != 16 || got.DownloadedBytes != history.MaxAssetBytes || len(got.Contents) != 1 {
			t.Fatal("full logical snapshot", e)
		}
		for d, b := range got.Contents {
			path := filepath.Join(dir, fmt.Sprint(i))
			if e = os.WriteFile(path, b, 0600); e != nil {
				t.Fatal(e)
			}
			digests = append(digests, d)
			sources = append(sources, path)
		}
		q.BaseManifest = hex.EncodeToString(got.Manifest.Digest[:])
		members = append(members, wire.BatchMember{Operation: "batch_member", Request: q, Sequence: "1", BaseBytes: history.MaxLiveBytes})
	}
	next := func(i int) (wire.BatchMember, map[binding.Digest][]byte, error) {
		b, e := os.ReadFile(sources[i])
		return members[i], map[binding.Digest][]byte{digests[i]: b}, e
	}
	accepted, e := RunSnapshotBatch(ctx, p, original, stage, h, 3, next)
	if e != nil || len(accepted) != 2 {
		t.Fatal("logical cap did not stop exact prefix", len(accepted), e)
	}
	for i, got := range accepted {
		if got.Member != members[i] || got.Data.DownloadedBytes != 0 || got.Data.DownloadedStreams != 0 || len(got.Data.Manifest.Entries) != 16 {
			t.Fatal("incorrect incremental member", i)
		}
	}
	accepted = nil
	last, e := RunSnapshotBatch(ctx, p, original, stage, h, 1, func(_ int) (wire.BatchMember, map[binding.Digest][]byte, error) { return next(2) })
	if e != nil || len(last) != 1 || last[0].Member != members[2] || last[0].Data.DownloadedBytes != 0 {
		t.Fatal("next bounded batch", e)
	}
	t.Logf("SCALE_HIGH_REUSE complete logical_target_bytes=%d first_members=2 next_members=1 incremental_content_bytes=0 elapsed=%s", 3*history.MaxLiveBytes, time.Since(start))
}
